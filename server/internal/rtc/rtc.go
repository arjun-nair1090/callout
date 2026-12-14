// Package rtc answers a browser's WebRTC offer, waits for the unreliable
// "probe" DataChannel the browser creates, runs a probe session over it and
// manages the session's lifetime.
package rtc

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"

	"github.com/arjun-nair1090/callout/server/internal/probe"
)

// Config configures a Server. Zero OpenTimeout, MaxSessions and Probe take
// the production defaults (10 s, 50, probe.DefaultConfig).
type Config struct {
	PublicIP        string        // NAT 1:1 host candidate when non-empty (Oracle VMs sit behind 1:1 NAT)
	UDPPort         int           // single UDP port via ICE UDP mux (prod 50000; 0 = random for tests)
	IncludeLoopback bool          // tests only
	OpenTimeout     time.Duration // 10s
	MaxSessions     int           // 50
	Probe           func(load bool) probe.Config
}

// StartOpts are the per-test callbacks.
type StartOpts struct {
	Load        bool
	BeforePhase func(name string) bool
	// Ended is called exactly once for every Start call, however the session
	// ends. When Start returns an error, Ended has been called already.
	Ended func()
	// Done receives the result of a completed run and returns the test ID
	// sent to the client. It is not called when the run doesn't complete.
	Done func(probe.Result) (testID string, err error)
}

// ErrBusy is returned by Start when MaxSessions sessions are active.
var ErrBusy = errors.New("rtc: too many active tests")

var errClosed = errors.New("rtc: server closed")

const (
	channelLabel = "probe"
	// doneLinger keeps the connection up after the done message so it
	// reaches the client before the connection closes.
	doneLinger = time.Second
)

// Server owns the shared WebRTC API and UDP port, and all live sessions.
type Server struct {
	cfg Config
	api *webrtc.API
	mux ice.UDPMux

	mu       sync.Mutex
	sessions map[*session]struct{}
	closed   bool
	wg       sync.WaitGroup // one per session until it is fully finished
}

// NewServer listens on cfg.UDPPort and returns a Server ready to Start.
func NewServer(cfg Config) (*Server, error) {
	if cfg.OpenTimeout <= 0 {
		cfg.OpenTimeout = 10 * time.Second
	}
	if cfg.MaxSessions <= 0 {
		cfg.MaxSessions = 50
	}
	if cfg.Probe == nil {
		cfg.Probe = probe.DefaultConfig
	}

	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: cfg.UDPPort})
	if err != nil {
		return nil, err
	}
	mux := webrtc.NewICEUDPMux(nil, conn)

	var se webrtc.SettingEngine
	se.SetICEUDPMux(mux)
	se.SetIncludeLoopbackCandidate(cfg.IncludeLoopback)
	if cfg.PublicIP != "" {
		se.SetNAT1To1IPs([]string{cfg.PublicIP}, webrtc.ICECandidateTypeHost)
	}

	return &Server{
		cfg:      cfg,
		api:      webrtc.NewAPI(webrtc.WithSettingEngine(se)),
		mux:      mux,
		sessions: make(map[*session]struct{}),
	}, nil
}

// Active returns the number of sessions between Start and cleanup.
func (s *Server) Active() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

// Close ends every live session, waits for them to finish and releases the
// UDP port.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	live := make([]*session, 0, len(s.sessions))
	for ss := range s.sessions {
		live = append(live, ss)
	}
	s.mu.Unlock()

	for _, ss := range live {
		ss.close()
	}
	s.wg.Wait()
	return s.mux.Close()
}

// Start answers offerSDP and returns the complete (non-trickle) answer SDP.
// The probe run continues in the background once the client's "probe"
// channel opens.
func (s *Server) Start(offerSDP string, o StartOpts) (string, error) {
	ended := sync.OnceFunc(func() {
		if o.Ended != nil {
			o.Ended()
		}
	})

	pc, err := s.api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		ended()
		return "", err
	}
	ctx, cancel := context.WithCancel(context.Background())
	ss := &session{srv: s, opts: o, ended: ended, pc: pc, ctx: ctx, cancel: cancel, opened: make(chan struct{})}

	s.mu.Lock()
	switch {
	case s.closed:
		err = errClosed
	case len(s.sessions) >= s.cfg.MaxSessions:
		err = ErrBusy
	default:
		s.sessions[ss] = struct{}{}
		s.wg.Add(1)
	}
	s.mu.Unlock()
	if err != nil {
		ss.close()
		return "", err
	}

	answer, err := ss.negotiate(offerSDP)
	if err != nil {
		ss.close()
		s.wg.Done()
		return "", err
	}
	go func() {
		defer s.wg.Done()
		ss.run()
	}()
	return answer, nil
}

type session struct {
	srv    *Server
	opts   StartOpts
	ended  func() // once-wrapped StartOpts.Ended
	ctx    context.Context
	cancel context.CancelFunc

	pc        *webrtc.PeerConnection
	closeOnce sync.Once

	// Set in the DataChannel callback before opened is closed.
	channelOnce sync.Once
	dc          *webrtc.DataChannel
	probe       *probe.Session
	opened      chan struct{}
}

// negotiate answers the offer and returns the answer SDP once ICE gathering
// is complete.
func (ss *session) negotiate(offerSDP string) (string, error) {
	pc := ss.pc
	pc.OnConnectionStateChange(func(st webrtc.PeerConnectionState) {
		switch st {
		case webrtc.PeerConnectionStateFailed,
			webrtc.PeerConnectionStateDisconnected,
			webrtc.PeerConnectionStateClosed:
			ss.cancel()
		}
	})
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != channelLabel {
			return
		}
		ss.channelOnce.Do(func() { ss.attach(dc) })
	})

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerSDP}); err != nil {
		return "", err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return "", err
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return "", err
	}
	timer := time.NewTimer(ss.srv.cfg.OpenTimeout)
	defer timer.Stop()
	select {
	case <-gathered:
	case <-ss.ctx.Done():
		return "", ss.ctx.Err()
	case <-timer.C:
		return "", errors.New("rtc: ICE gathering timed out")
	}
	return pc.LocalDescription().SDP, nil
}

// attach wires the client's probe channel to a new probe session.
func (ss *session) attach(dc *webrtc.DataChannel) {
	ss.dc = dc
	ss.probe = probe.NewSession(ss.srv.cfg.Probe(ss.opts.Load), dc, probe.Hooks{
		BeforePhase: ss.opts.BeforePhase,
		Ended:       ss.ended,
	})
	ps := ss.probe
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		if !m.IsString {
			ps.HandleEcho(m.Data)
		}
	})
	dc.OnClose(ss.cancel)
	dc.OnOpen(sync.OnceFunc(func() { close(ss.opened) }))
}

// run waits for the channel to open, runs the probe session, reports the
// result and closes the session.
func (ss *session) run() {
	defer ss.close()

	timer := time.NewTimer(ss.srv.cfg.OpenTimeout)
	select {
	case <-ss.opened:
		timer.Stop()
	case <-timer.C:
		return
	case <-ss.ctx.Done():
		timer.Stop()
		return
	}

	res, err := ss.probe.Run(ss.ctx)
	if err != nil || ss.opts.Done == nil {
		return
	}
	id, err := ss.opts.Done(res)
	if err != nil {
		return
	}
	if err := ss.dc.Send(probe.EncodeDone(id)); err != nil {
		return
	}
	linger := time.NewTimer(doneLinger)
	defer linger.Stop()
	select {
	case <-linger.C:
	case <-ss.ctx.Done():
	}
}

// close tears the session down and fires Ended; safe to call more than once.
func (ss *session) close() {
	ss.closeOnce.Do(func() {
		ss.cancel()
		_ = ss.pc.Close()
		ss.ended()
		ss.srv.mu.Lock()
		delete(ss.srv.sessions, ss)
		ss.srv.mu.Unlock()
	})
}
