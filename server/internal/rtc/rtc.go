// Package rtc answers a browser's WebRTC offer, waits for the two DataChannels
// the browser creates (an unreliable "probe" channel and a reliable "control"
// channel), runs a probe session over them and manages the session's lifetime.
package rtc

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/logging"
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
	// ends. When Start returns an error, Ended has already been called
	// (synchronously) by the time Start returns. On a completed run Ended
	// fires when the probe run returns, BEFORE Done is called, so Done must
	// not depend on anything Ended tears down.
	Ended func()
	// Done receives the result of a completed run and returns the test ID
	// sent to the client. It is not called when the run doesn't complete.
	// If it returns an error, no test ID is sent and the session closes.
	Done func(probe.Result) (testID string, err error)
}

// Errors returned by Start. Start's errors never carry Pion's error text,
// which can contain the client's candidate addresses; callers must still not
// log the error text of Start alongside request data.
var (
	// ErrBusy is returned when MaxSessions sessions are active.
	ErrBusy = errors.New("rtc: too many active tests")
	// ErrBadOffer is returned when the offer cannot be negotiated.
	ErrBadOffer = errors.New("rtc: bad offer")
)

var (
	errClosed        = errors.New("rtc: server closed")
	errGatherTimeout = errors.New("rtc: ICE gathering timed out")
	errBadPublicIP   = errors.New("rtc: PublicIP is not an IP address")
	// errPeerConnection replaces Pion's error when a peer connection can't
	// be created.
	errPeerConnection = errors.New("rtc: could not create a peer connection")
)

const (
	probeLabel   = "probe"
	controlLabel = "control"
	// doneLinger keeps the connection up after the done message so it
	// reaches the client before the connection closes.
	doneLinger = time.Second
)

// quiet makes Pion never print anything.
var quiet = &logging.DefaultLoggerFactory{Writer: io.Discard, DefaultLogLevel: logging.LogLevelDisabled}

// Server owns the shared WebRTC API and UDP port, and all live sessions.
type Server struct {
	cfg   Config
	mux   ice.UDPMux
	newPC func(webrtc.Configuration) (*webrtc.PeerConnection, error) // the shared API's NewPeerConnection; replaced in tests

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
	if cfg.PublicIP != "" && net.ParseIP(cfg.PublicIP) == nil {
		return nil, errBadPublicIP
	}

	conn, err := net.ListenUDP("udp", &net.UDPAddr{Port: cfg.UDPPort})
	if err != nil {
		return nil, err
	}
	mux := webrtc.NewICEUDPMux(quiet.NewLogger("ice"), conn)

	se := webrtc.SettingEngine{LoggerFactory: quiet}
	se.SetICEUDPMux(mux)
	se.SetIncludeLoopbackCandidate(cfg.IncludeLoopback)
	if cfg.PublicIP != "" {
		err := se.SetICEAddressRewriteRules(webrtc.ICEAddressRewriteRule{
			External:        []string{cfg.PublicIP},
			AsCandidateType: webrtc.ICECandidateTypeHost,
			Mode:            webrtc.ICEAddressRewriteReplace,
		})
		if err != nil {
			_ = mux.Close()
			return nil, err
		}
	}

	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))
	return &Server{
		cfg:      cfg,
		mux:      mux,
		newPC:    api.NewPeerConnection,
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
// The probe run continues in the background once the client's "probe" and
// "control" channels are open.
func (s *Server) Start(offerSDP string, o StartOpts) (string, error) {
	ended := sync.OnceFunc(func() {
		if o.Ended != nil {
			o.Ended()
		}
	})

	pc, err := s.newPC(webrtc.Configuration{})
	if err != nil {
		ended()
		return "", errPeerConnection
	}
	ctx, cancel := context.WithCancel(context.Background())
	ss := &session{
		srv: s, opts: o, ended: ended, pc: pc, ctx: ctx, cancel: cancel,
		probeOpen: make(chan struct{}), controlOpen: make(chan struct{}),
	}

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

	// The accepted channels. Each is set in the DataChannel callback before
	// its open channel is closed, and read only after that.
	mu          sync.Mutex
	probeDC     *webrtc.DataChannel
	controlDC   *webrtc.DataChannel
	probeOpen   chan struct{}
	controlOpen chan struct{}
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
	pc.OnDataChannel(ss.accept)

	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offerSDP}); err != nil {
		return "", ErrBadOffer
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return "", ErrBadOffer
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(answer); err != nil {
		return "", ErrBadOffer
	}
	timer := time.NewTimer(ss.srv.cfg.OpenTimeout)
	defer timer.Stop()
	select {
	case <-gathered:
	case <-ss.ctx.Done():
		return "", errClosed
	case <-timer.C:
		return "", errGatherTimeout
	}
	return pc.LocalDescription().SDP, nil
}

// accept takes the first valid "probe" (unordered, no retransmits) and the
// first valid "control" (ordered, reliable) channel; anything else is ignored.
func (ss *session) accept(dc *webrtc.DataChannel) {
	var slot **webrtc.DataChannel
	var opened chan struct{}
	switch {
	case dc.Label() == probeLabel && isUnreliable(dc):
		slot, opened = &ss.probeDC, ss.probeOpen
	case dc.Label() == controlLabel && isReliable(dc):
		slot, opened = &ss.controlDC, ss.controlOpen
	default:
		return
	}

	ss.mu.Lock()
	defer ss.mu.Unlock()
	if *slot != nil {
		return
	}
	*slot = dc
	dc.OnClose(ss.cancel)
	dc.OnOpen(sync.OnceFunc(func() { close(opened) }))
}

func isUnreliable(dc *webrtc.DataChannel) bool {
	rt := dc.MaxRetransmits()
	return !dc.Ordered() && rt != nil && *rt == 0 && dc.MaxPacketLifeTime() == nil
}

func isReliable(dc *webrtc.DataChannel) bool {
	return dc.Ordered() && dc.MaxRetransmits() == nil && dc.MaxPacketLifeTime() == nil
}

// router sends probes on the unreliable channel and every other message on
// the reliable one, so a lost datagram can't lose a phase change or the
// test ID.
type router struct {
	probe, control *webrtc.DataChannel
}

func (r router) Send(b []byte) error {
	if len(b) > 0 && b[0] == probe.MsgProbe {
		return r.probe.Send(b)
	}
	return r.control.Send(b)
}

// run waits for both channels to open, runs the probe session, reports the
// result and closes the session.
func (ss *session) run() {
	defer ss.close()

	timer := time.NewTimer(ss.srv.cfg.OpenTimeout)
	defer timer.Stop()
	for _, opened := range []chan struct{}{ss.probeOpen, ss.controlOpen} {
		select {
		case <-opened:
		case <-timer.C:
			return
		case <-ss.ctx.Done():
			return
		}
	}

	ss.mu.Lock()
	out := router{probe: ss.probeDC, control: ss.controlDC}
	ss.mu.Unlock()

	ps := probe.NewSession(ss.srv.cfg.Probe(ss.opts.Load), out, probe.Hooks{
		BeforePhase: ss.opts.BeforePhase,
		Ended:       ss.ended,
	})
	out.probe.OnMessage(func(m webrtc.DataChannelMessage) {
		if !m.IsString {
			ps.HandleEcho(m.Data)
		}
	})

	res, err := ps.Run(ss.ctx)
	if err != nil || ss.opts.Done == nil {
		return
	}
	id, err := ss.opts.Done(res)
	if err != nil {
		return
	}
	if err := out.Send(probe.EncodeDone(id)); err != nil {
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
