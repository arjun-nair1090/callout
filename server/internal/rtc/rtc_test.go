package rtc

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"

	"github.com/arjun-nair1090/callout/server/internal/probe"
)

// fastProbe is a short probe run: 100 idle probes, plus 40-probe loaded
// phases with 5 warm-up probes each when load is set.
func fastProbe(load bool) probe.Config {
	phases := []probe.Phase{{Name: "idle", Count: 100, Warmup: 0}}
	if load {
		phases = append(phases,
			probe.Phase{Name: "download", Count: 40, Warmup: 5},
			probe.Phase{Name: "upload", Count: 40, Warmup: 5},
		)
	}
	return probe.Config{
		Phases:        phases,
		Interval:      5 * time.Millisecond,
		Timeout:       300 * time.Millisecond,
		PacketSize:    100,
		ProgressEvery: 10,
	}
}

func newTestServer(t *testing.T, mod func(*Config)) *Server {
	t.Helper()
	cfg := Config{
		UDPPort:         0,
		IncludeLoopback: true,
		OpenTimeout:     5 * time.Second,
		MaxSessions:     10,
		Probe:           fastProbe,
	}
	if mod != nil {
		mod(&cfg)
	}
	s, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// clientOpts controls how the in-process browser stand-in behaves.
type clientOpts struct {
	drop       func(seq uint32) bool // true = don't echo this probe
	leaveAfter int                   // close the connection after this many probes; 0 = never
}

// client is an in-process Pion peer that plays the browser's part: it
// creates the "probe" channel and echoes probes back unchanged.
type client struct {
	pc     *webrtc.PeerConnection
	dc     *webrtc.DataChannel
	testID chan string

	mu     sync.Mutex
	phases []string
	probes int
}

func newClient(t *testing.T, o clientOpts) *client {
	t.Helper()
	var se webrtc.SettingEngine
	se.SetIncludeLoopbackCandidate(true)
	se.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	se.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
	api := webrtc.NewAPI(webrtc.WithSettingEngine(se))

	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatalf("client NewPeerConnection: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })

	ordered := false
	retransmits := uint16(0)
	dc, err := pc.CreateDataChannel("probe", &webrtc.DataChannelInit{
		Ordered:        &ordered,
		MaxRetransmits: &retransmits,
	})
	if err != nil {
		t.Fatalf("client CreateDataChannel: %v", err)
	}

	c := &client{pc: pc, dc: dc, testID: make(chan string, 1)}
	dc.OnMessage(func(m webrtc.DataChannelMessage) {
		if m.IsString || len(m.Data) == 0 {
			return
		}
		switch m.Data[0] {
		case probe.MsgProbe:
			if len(m.Data) < 5 {
				return
			}
			seq := binary.BigEndian.Uint32(m.Data[1:5])
			c.mu.Lock()
			c.probes++
			n := c.probes
			c.mu.Unlock()
			if o.leaveAfter > 0 && n >= o.leaveAfter {
				if n == o.leaveAfter {
					go func() { _ = pc.Close() }()
				}
				return
			}
			if o.drop != nil && o.drop(seq) {
				return
			}
			_ = dc.Send(m.Data)
		case probe.MsgPhase:
			var p struct{ Phase string }
			if err := json.Unmarshal(m.Data[1:], &p); err == nil {
				c.mu.Lock()
				c.phases = append(c.phases, p.Phase)
				c.mu.Unlock()
			}
		case probe.MsgDone:
			var d struct {
				TestID string `json:"testId"`
			}
			if err := json.Unmarshal(m.Data[1:], &d); err == nil {
				select {
				case c.testID <- d.TestID:
				default:
				}
			}
		}
	})
	return c
}

// offer creates the client's complete (non-trickle) offer SDP.
func (c *client) offer(t *testing.T) string {
	t.Helper()
	offer, err := c.pc.CreateOffer(nil)
	if err != nil {
		t.Fatalf("CreateOffer: %v", err)
	}
	gathered := webrtc.GatheringCompletePromise(c.pc)
	if err := c.pc.SetLocalDescription(offer); err != nil {
		t.Fatalf("client SetLocalDescription: %v", err)
	}
	<-gathered
	return c.pc.LocalDescription().SDP
}

// connect runs the offer/answer exchange against s.
func (c *client) connect(t *testing.T, s *Server, o StartOpts) {
	t.Helper()
	answer, err := s.Start(c.offer(t), o)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := c.pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeAnswer, SDP: answer}); err != nil {
		t.Fatalf("client SetRemoteDescription: %v", err)
	}
}

func (c *client) seenPhases() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.phases...)
}

// recorder captures the StartOpts callbacks.
type recorder struct {
	ended   atomic.Int32
	done    atomic.Int32
	results chan probe.Result
}

func newRecorder() *recorder { return &recorder{results: make(chan probe.Result, 1)} }

func (r *recorder) opts(load bool, testID string) StartOpts {
	return StartOpts{
		Load:  load,
		Ended: func() { r.ended.Add(1) },
		Done: func(res probe.Result) (string, error) {
			r.done.Add(1)
			r.results <- res
			return testID, nil
		},
	}
}

func waitResult(t *testing.T, r *recorder, d time.Duration) probe.Result {
	t.Helper()
	select {
	case res := <-r.results:
		return res
	case <-time.After(d):
		t.Fatalf("Done not called within %v", d)
		return probe.Result{}
	}
}

func waitTestID(t *testing.T, c *client, d time.Duration) string {
	t.Helper()
	select {
	case id := <-c.testID:
		return id
	case <-time.After(d):
		t.Fatalf("client got no done message within %v", d)
		return ""
	}
}

func waitInactive(t *testing.T, s *Server, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for s.Active() != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("Active() = %d after %v, want 0", s.Active(), d)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEndToEnd(t *testing.T) {
	s := newTestServer(t, nil)
	r := newRecorder()
	c := newClient(t, clientOpts{})
	c.connect(t, s, r.opts(false, "test-123"))

	if got := s.Active(); got != 1 {
		t.Errorf("Active() during test = %d, want 1", got)
	}
	res := waitResult(t, r, 10*time.Second)
	if res.Idle.Sent != 100 || res.Idle.Received != 100 {
		t.Errorf("Idle sent/received = %d/%d, want 100/100", res.Idle.Sent, res.Idle.Received)
	}
	if res.Download != nil || res.Upload != nil {
		t.Errorf("loaded phases ran without load: %+v %+v", res.Download, res.Upload)
	}
	if id := waitTestID(t, c, 5*time.Second); id != "test-123" {
		t.Errorf("testId = %q, want test-123", id)
	}
	waitInactive(t, s, 3*time.Second)
	if n := r.ended.Load(); n != 1 {
		t.Errorf("Ended called %d times, want 1", n)
	}
	if n := r.done.Load(); n != 1 {
		t.Errorf("Done called %d times, want 1", n)
	}
}

func TestEndToEndWithLoadPhases(t *testing.T) {
	s := newTestServer(t, nil)
	r := newRecorder()
	var mu sync.Mutex
	var before []string
	o := r.opts(true, "load-1")
	o.BeforePhase = func(name string) bool {
		mu.Lock()
		before = append(before, name)
		mu.Unlock()
		return true
	}
	c := newClient(t, clientOpts{})
	c.connect(t, s, o)

	res := waitResult(t, r, 10*time.Second)
	if res.Idle.Received != 100 {
		t.Errorf("Idle.Received = %d, want 100", res.Idle.Received)
	}
	if res.Download == nil || res.Upload == nil {
		t.Fatalf("Download/Upload = %v/%v, want both non-nil", res.Download, res.Upload)
	}
	if res.Download.Sent != 35 || res.Upload.Sent != 35 {
		t.Errorf("Download/Upload sent = %d/%d, want 35/35", res.Download.Sent, res.Upload.Sent)
	}
	if id := waitTestID(t, c, 5*time.Second); id != "load-1" {
		t.Errorf("testId = %q, want load-1", id)
	}
	want := []string{"idle", "download", "upload"}
	if got := c.seenPhases(); !slices.Equal(got, want) {
		t.Errorf("client saw phases %v, want %v", got, want)
	}
	mu.Lock()
	gotBefore := append([]string(nil), before...)
	mu.Unlock()
	if !slices.Equal(gotBefore, want) {
		t.Errorf("BeforePhase saw %v, want %v", gotBefore, want)
	}
	waitInactive(t, s, 3*time.Second)
	if n := r.ended.Load(); n != 1 {
		t.Errorf("Ended called %d times, want 1", n)
	}
}

func TestEndToEndWithDrops(t *testing.T) {
	s := newTestServer(t, nil)
	r := newRecorder()
	c := newClient(t, clientOpts{drop: func(seq uint32) bool { return seq%10 == 0 }})
	c.connect(t, s, r.opts(false, "drops"))

	res := waitResult(t, r, 10*time.Second)
	if res.Idle.Sent != 100 || res.Idle.Received != 90 {
		t.Errorf("Idle sent/received = %d/%d, want 100/90", res.Idle.Sent, res.Idle.Received)
	}
	waitInactive(t, s, 3*time.Second)
	if n := r.ended.Load(); n != 1 {
		t.Errorf("Ended called %d times, want 1", n)
	}
}

func TestClientLeavesMidTest(t *testing.T) {
	s := newTestServer(t, nil)
	r := newRecorder()
	c := newClient(t, clientOpts{leaveAfter: 20})
	c.connect(t, s, r.opts(false, "never"))

	waitInactive(t, s, 5*time.Second)
	if n := r.ended.Load(); n != 1 {
		t.Errorf("Ended called %d times, want 1", n)
	}
	if n := r.done.Load(); n != 0 {
		t.Errorf("Done called %d times, want 0", n)
	}
}

func TestNeverConnects(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.OpenTimeout = 500 * time.Millisecond })
	r := newRecorder()
	c := newClient(t, clientOpts{})
	if _, err := s.Start(c.offer(t), r.opts(false, "never")); err != nil {
		t.Fatalf("Start: %v", err)
	}
	// The client goes away before ICE can connect.
	if err := c.pc.Close(); err != nil {
		t.Fatalf("client Close: %v", err)
	}
	if got := s.Active(); got != 1 {
		t.Errorf("Active() before OpenTimeout = %d, want 1", got)
	}

	waitInactive(t, s, 2500*time.Millisecond)
	if n := r.ended.Load(); n != 1 {
		t.Errorf("Ended called %d times, want 1", n)
	}
	if n := r.done.Load(); n != 0 {
		t.Errorf("Done called %d times, want 0", n)
	}
}

func TestBusy(t *testing.T) {
	s := newTestServer(t, func(c *Config) { c.MaxSessions = 1 })
	first := newRecorder()
	c1 := newClient(t, clientOpts{})
	if _, err := s.Start(c1.offer(t), first.opts(false, "a")); err != nil {
		t.Fatalf("first Start: %v", err)
	}

	second := newRecorder()
	c2 := newClient(t, clientOpts{})
	_, err := s.Start(c2.offer(t), second.opts(false, "b"))
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second Start err = %v, want ErrBusy", err)
	}
	if got := s.Active(); got != 1 {
		t.Errorf("Active() = %d, want 1", got)
	}
	if n := second.ended.Load(); n != 1 {
		t.Errorf("rejected session's Ended called %d times, want 1", n)
	}
}

func TestBadOfferEndsSession(t *testing.T) {
	s := newTestServer(t, nil)
	r := newRecorder()
	if _, err := s.Start("not an sdp", r.opts(false, "x")); err == nil {
		t.Fatal("Start with a bad offer succeeded")
	}
	if got := s.Active(); got != 0 {
		t.Errorf("Active() = %d, want 0", got)
	}
	if n := r.ended.Load(); n != 1 {
		t.Errorf("Ended called %d times, want 1", n)
	}
}

func TestCloseEndsLiveSessions(t *testing.T) {
	s := newTestServer(t, nil)
	r := newRecorder()
	c := newClient(t, clientOpts{})
	c.connect(t, s, r.opts(false, "x"))

	// Close mid-run: wait until the idle phase has started.
	deadline := time.Now().Add(5 * time.Second)
	for len(c.seenPhases()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("idle phase did not start within 5s")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := s.Active(); got != 0 {
		t.Errorf("Active() after Close = %d, want 0", got)
	}
	if n := r.ended.Load(); n != 1 {
		t.Errorf("Ended called %d times, want 1", n)
	}
	if n := r.done.Load(); n != 0 {
		t.Errorf("Done called %d times, want 0", n)
	}
}
