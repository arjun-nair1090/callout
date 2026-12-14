package probe

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// echoPlan decides how the fake client answers one probe. It returns the
// echoes to send (nil = drop) and a delay before sending them.
type echoPlan func(seq uint32, phase string, probe []byte) (echoes [][]byte, delay time.Duration)

// fakeSender records every message and echoes probes back via HandleEcho on
// a goroutine, like a remote browser would.
type fakeSender struct {
	mu      sync.Mutex
	msgs    [][]byte
	phase   string
	session *Session
	plan    echoPlan
	failOn  int // fail the Nth Send call (1-based); 0 = never
	calls   int
}

func (f *fakeSender) Send(b []byte) error {
	c := append([]byte(nil), b...)
	f.mu.Lock()
	f.calls++
	if f.failOn > 0 && f.calls == f.failOn {
		f.mu.Unlock()
		return errSendFailed
	}
	f.msgs = append(f.msgs, c)
	if len(c) > 0 && c[0] == MsgPhase {
		var p struct{ Phase string }
		if err := json.Unmarshal(c[1:], &p); err == nil {
			f.phase = p.Phase
		}
	}
	phase := f.phase
	s := f.session
	f.mu.Unlock()

	if len(c) == 0 || c[0] != MsgProbe || len(c) < 5 {
		return nil
	}
	seq := binary.BigEndian.Uint32(c[1:5])
	echoes, delay := [][]byte{c}, time.Duration(0)
	if f.plan != nil {
		echoes, delay = f.plan(seq, phase, c)
	}
	if len(echoes) == 0 {
		return nil
	}
	go func() {
		if delay > 0 {
			time.Sleep(delay)
		}
		for _, e := range echoes {
			s.HandleEcho(e)
		}
	}()
	return nil
}

func (f *fakeSender) messages() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.msgs...)
}

var errSendFailed = errors.New("send failed")

func fastConfig(phases ...Phase) Config {
	if len(phases) == 0 {
		phases = []Phase{{"idle", 100, 0}, {"download", 50, 10}, {"upload", 50, 10}}
	}
	return Config{
		Phases:        phases,
		Interval:      time.Millisecond,
		Timeout:       50 * time.Millisecond,
		PacketSize:    100,
		ProgressEvery: 10,
	}
}

var idleOnly = Phase{"idle", 100, 0}

type harness struct {
	sender *fakeSender
	sess   *Session
	ended  atomic.Int32
}

func newHarness(cfg Config, plan echoPlan, before func(string) bool) *harness {
	h := &harness{sender: &fakeSender{plan: plan}}
	h.sess = NewSession(cfg, h.sender, Hooks{
		BeforePhase: before,
		Ended:       func() { h.ended.Add(1) },
	})
	h.sender.session = h.sess
	return h
}

func (h *harness) run(t *testing.T) Result {
	t.Helper()
	res, err := h.sess.Run(context.Background())
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if n := h.ended.Load(); n != 1 {
		t.Fatalf("Ended called %d times, want 1", n)
	}
	return res
}

// phaseMsgs returns the phase names announced, in order.
func phaseMsgs(t *testing.T, msgs [][]byte) []string {
	t.Helper()
	var names []string
	for _, m := range msgs {
		if m[0] != MsgPhase {
			continue
		}
		var p struct {
			Phase   string  `json:"phase"`
			Seconds float64 `json:"seconds"`
		}
		if err := json.Unmarshal(m[1:], &p); err != nil {
			t.Fatalf("bad phase message %q: %v", m[1:], err)
		}
		names = append(names, p.Phase)
	}
	return names
}

func TestIdleOnly(t *testing.T) {
	h := newHarness(fastConfig(idleOnly), nil, nil)
	res := h.run(t)
	if res.Idle.Sent != 100 || res.Idle.Received != 100 {
		t.Fatalf("Idle sent/received = %d/%d, want 100/100", res.Idle.Sent, res.Idle.Received)
	}
	if res.Download != nil || res.Upload != nil {
		t.Fatalf("Download/Upload = %v/%v, want nil", res.Download, res.Upload)
	}
}

func TestDropEveryTenth(t *testing.T) {
	plan := func(seq uint32, _ string, p []byte) ([][]byte, time.Duration) {
		if seq%10 == 0 {
			return nil, 0
		}
		return [][]byte{p}, 0
	}
	res := newHarness(fastConfig(idleOnly), plan, nil).run(t)
	if res.Idle.LossPct != 10 {
		t.Fatalf("LossPct = %v, want 10", res.Idle.LossPct)
	}
}

func TestTamperedNonceIsLost(t *testing.T) {
	plan := func(seq uint32, _ string, p []byte) ([][]byte, time.Duration) {
		e := append([]byte(nil), p...)
		switch {
		case seq%2 == 0:
			e[5] ^= 0xff // nonce byte
		case seq%4 == 1:
			e = e[:len(e)-1] // wrong length
		}
		return [][]byte{e}, 0
	}
	res := newHarness(fastConfig(idleOnly), plan, nil).run(t)
	if res.Idle.Received != 25 {
		t.Fatalf("Received = %d, want 25", res.Idle.Received)
	}
}

func TestLateEchoIsLost(t *testing.T) {
	plan := func(_ uint32, _ string, p []byte) ([][]byte, time.Duration) {
		return [][]byte{p}, 100 * time.Millisecond
	}
	res := newHarness(fastConfig(idleOnly), plan, nil).run(t)
	if res.Idle.Received != 0 || res.Idle.LossPct != 100 {
		t.Fatalf("Received = %d, LossPct = %v; want 0, 100", res.Idle.Received, res.Idle.LossPct)
	}
}

func TestDuplicateEchoCountedOnce(t *testing.T) {
	plan := func(_ uint32, _ string, p []byte) ([][]byte, time.Duration) {
		return [][]byte{p, p, p}, 0
	}
	res := newHarness(fastConfig(idleOnly), plan, nil).run(t)
	if res.Idle.Received != 100 || res.Idle.LossPct != 0 {
		t.Fatalf("Received = %d, LossPct = %v; want 100, 0", res.Idle.Received, res.Idle.LossPct)
	}
}

func TestPhasesAndWarmup(t *testing.T) {
	plan := func(_ uint32, phase string, p []byte) ([][]byte, time.Duration) {
		if phase == "download" {
			return [][]byte{p}, 30 * time.Millisecond
		}
		return [][]byte{p}, 0
	}
	h := newHarness(fastConfig(), plan, nil)
	res := h.run(t)
	if res.Download == nil || res.Upload == nil {
		t.Fatalf("Download/Upload nil: %v/%v", res.Download, res.Upload)
	}
	if res.Idle.Sent != 100 || res.Download.Sent != 40 || res.Upload.Sent != 40 {
		t.Fatalf("Sent idle/download/upload = %d/%d/%d, want 100/40/40",
			res.Idle.Sent, res.Download.Sent, res.Upload.Sent)
	}
	got := phaseMsgs(t, h.sender.messages())
	want := []string{"idle", "download", "upload"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("phase messages = %v, want %v", got, want)
	}
	if res.Download.MedianMs < res.Idle.MedianMs+25 {
		t.Fatalf("Download median %.2f ms, idle median %.2f ms; want download >= idle+25",
			res.Download.MedianMs, res.Idle.MedianMs)
	}
}

func TestPhaseMessageSeconds(t *testing.T) {
	h := newHarness(fastConfig(idleOnly), nil, nil)
	h.run(t)
	for _, m := range h.sender.messages() {
		if m[0] != MsgPhase {
			continue
		}
		var p map[string]any
		if err := json.Unmarshal(m[1:], &p); err != nil {
			t.Fatal(err)
		}
		if p["phase"] != "idle" || p["seconds"] != 0.1 {
			t.Fatalf("phase message = %s, want phase idle, seconds 0.1", m[1:])
		}
		return
	}
	t.Fatal("no phase message sent")
}

func TestBeforePhaseSkips(t *testing.T) {
	var asked []string
	before := func(name string) bool {
		asked = append(asked, name)
		return name != "download"
	}
	h := newHarness(fastConfig(), nil, before)
	res := h.run(t)
	if res.Download != nil || res.Upload != nil {
		t.Fatalf("Download/Upload = %v/%v, want nil", res.Download, res.Upload)
	}
	if res.Idle.Sent != 100 || res.Idle.Received != 100 {
		t.Fatalf("Idle sent/received = %d/%d, want 100/100", res.Idle.Sent, res.Idle.Received)
	}
	if got := phaseMsgs(t, h.sender.messages()); len(got) != 1 || got[0] != "idle" {
		t.Fatalf("phase messages = %v, want [idle]", got)
	}
	if len(asked) != 2 || asked[0] != "idle" || asked[1] != "download" {
		t.Fatalf("BeforePhase asked %v, want [idle download]", asked)
	}
	probes := 0
	for _, m := range h.sender.messages() {
		if m[0] == MsgProbe {
			probes++
		}
	}
	if probes != 100 {
		t.Fatalf("sent %d probes, want 100", probes)
	}
}

func TestProgressMessages(t *testing.T) {
	h := newHarness(fastConfig(idleOnly), nil, nil)
	h.run(t)
	type progress struct {
		Phase string    `json:"phase"`
		Done  int       `json:"done"`
		Total int       `json:"total"`
		RTTs  []float64 `json:"rtts"`
	}
	var ps []progress
	for _, m := range h.sender.messages() {
		if m[0] != MsgProgress {
			continue
		}
		var p progress
		if err := json.Unmarshal(m[1:], &p); err != nil {
			t.Fatalf("bad progress %q: %v", m[1:], err)
		}
		ps = append(ps, p)
	}
	if len(ps) != 10 {
		t.Fatalf("got %d progress messages, want 10", len(ps))
	}
	for i, p := range ps {
		if p.Done != (i+1)*10 || p.Total != 100 || p.Phase != "idle" {
			t.Fatalf("progress %d = %+v", i, p)
		}
		for _, r := range p.RTTs {
			if r < 0 || r*10 != float64(int64(r*10)) {
				t.Fatalf("progress %d rtt %v not a non-negative 1-decimal value", i, r)
			}
		}
	}
}

func TestProgressTotalCountsAllPhases(t *testing.T) {
	h := newHarness(fastConfig(), nil, func(n string) bool { return n == "idle" })
	h.run(t)
	for _, m := range h.sender.messages() {
		if m[0] != MsgProgress {
			continue
		}
		var p struct{ Total int }
		if err := json.Unmarshal(m[1:], &p); err != nil {
			t.Fatal(err)
		}
		if p.Total != 200 {
			t.Fatalf("total = %d, want 200", p.Total)
		}
	}
}

func TestProbeSize(t *testing.T) {
	h := newHarness(fastConfig(), nil, nil)
	h.run(t)
	var next uint32
	nonces := map[string]bool{}
	for _, m := range h.sender.messages() {
		if m[0] != MsgProbe {
			continue
		}
		if len(m) != 100 {
			t.Fatalf("probe length %d, want 100", len(m))
		}
		if seq := binary.BigEndian.Uint32(m[1:5]); seq != next {
			t.Fatalf("seq %d, want %d (global across phases)", seq, next)
		}
		next++
		nonces[string(m[5:13])] = true
		for _, b := range m[13:] {
			if b != 0 {
				t.Fatal("padding not zero")
			}
		}
	}
	if next != 200 {
		t.Fatalf("sent %d probes, want 200", next)
	}
	if len(nonces) != 200 {
		t.Fatalf("%d distinct nonces, want 200", len(nonces))
	}
}

func TestCancel(t *testing.T) {
	h := newHarness(fastConfig(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, cancel)
	defer cancel()
	_, err := h.sess.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if n := h.ended.Load(); n != 1 {
		t.Fatalf("Ended called %d times, want 1", n)
	}
}

func TestSendErrorEndsRun(t *testing.T) {
	h := newHarness(fastConfig(), nil, nil)
	h.sender.failOn = 20
	_, err := h.sess.Run(context.Background())
	if !errors.Is(err, errSendFailed) {
		t.Fatalf("err = %v, want send error", err)
	}
	if n := h.ended.Load(); n != 1 {
		t.Fatalf("Ended called %d times, want 1", n)
	}
}

func TestHandleEchoIgnoresGarbage(t *testing.T) {
	s := NewSession(fastConfig(idleOnly), &fakeSender{}, Hooks{})
	unsent := make([]byte, 100)
	unsent[0] = MsgProbe // seq 0, zero nonce, never sent
	outOfRange := append([]byte(nil), unsent...)
	binary.BigEndian.PutUint32(outOfRange[1:5], 0xffffffff)
	for _, m := range [][]byte{nil, {}, {MsgProbe}, {MsgDone, 1, 2}, make([]byte, 100), unsent, outOfRange} {
		s.HandleEcho(m) // must not panic or count
	}
	if len(s.recent) != 0 {
		t.Fatalf("garbage counted as %d echoes", len(s.recent))
	}
}

func TestDefaultConfig(t *testing.T) {
	c := DefaultConfig(false)
	if len(c.Phases) != 1 || c.Phases[0] != (Phase{"idle", 600, 0}) {
		t.Fatalf("phases = %v", c.Phases)
	}
	if c.Interval != 50*time.Millisecond || c.Timeout != time.Second || c.PacketSize != 100 || c.ProgressEvery != 10 {
		t.Fatalf("config = %+v", c)
	}
	c = DefaultConfig(true)
	want := []Phase{{"idle", 600, 0}, {"download", 200, 20}, {"upload", 200, 20}}
	if len(c.Phases) != 3 || c.Phases[0] != want[0] || c.Phases[1] != want[1] || c.Phases[2] != want[2] {
		t.Fatalf("phases = %v, want %v", c.Phases, want)
	}
}

func TestEncodeDone(t *testing.T) {
	b := EncodeDone(`a"b`)
	if b[0] != MsgDone {
		t.Fatalf("type = %#x", b[0])
	}
	var d map[string]string
	if err := json.Unmarshal(b[1:], &d); err != nil || d["testId"] != `a"b` || len(d) != 1 {
		t.Fatalf("payload %s, err %v", b[1:], err)
	}
}
