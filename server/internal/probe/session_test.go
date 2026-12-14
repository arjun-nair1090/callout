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
	// failedType is the type byte of the message whose Send failed.
	failedType byte
}

func (f *fakeSender) Send(b []byte) error {
	c := append([]byte(nil), b...)
	f.mu.Lock()
	f.calls++
	if f.failOn > 0 && f.calls == f.failOn {
		if len(c) > 0 {
			f.failedType = c[0]
		}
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
	if res.Download.Received != 40 {
		t.Fatalf("Download.Received = %d, want 40", res.Download.Received)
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

// Download warm-up probes are seqs 100..109 in the default fast config
// (idle 100 probes, then download 50 with 10 warm-up).
func isDownloadWarmup(seq uint32) bool { return seq >= 100 && seq < 110 }

func TestDroppedWarmupIsNotLoss(t *testing.T) {
	plan := func(seq uint32, _ string, p []byte) ([][]byte, time.Duration) {
		if isDownloadWarmup(seq) {
			return nil, 0
		}
		return [][]byte{p}, 0
	}
	res := newHarness(fastConfig(), plan, nil).run(t)
	if res.Download == nil {
		t.Fatal("Download nil")
	}
	if res.Download.LossPct != 0 || res.Download.Sent != 40 || res.Download.Received != 40 {
		t.Fatalf("Download = %+v, want 40/40 received, 0%% loss", *res.Download)
	}
}

func TestSlowWarmupDoesNotAffectRTT(t *testing.T) {
	// 40 ms is within Timeout, so these echoes would be counted (10 of 50
	// probes, pushing P95 to ~40 ms) if warm-up were not excluded.
	plan := func(seq uint32, _ string, p []byte) ([][]byte, time.Duration) {
		if isDownloadWarmup(seq) {
			return [][]byte{p}, 40 * time.Millisecond
		}
		return [][]byte{p}, 0
	}
	res := newHarness(fastConfig(), plan, nil).run(t)
	if res.Download == nil {
		t.Fatal("Download nil")
	}
	d := *res.Download
	if d.LossPct != 0 || d.Received != 40 {
		t.Fatalf("Download = %+v, want 40 received, 0%% loss", d)
	}
	if d.MedianMs >= 25 || d.P95Ms >= 25 {
		t.Fatalf("Download median %.2f ms, P95 %.2f ms; warm-up delay leaked into the summary", d.MedianMs, d.P95Ms)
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

type progress struct {
	Phase string    `json:"phase"`
	Done  int       `json:"done"`
	Total int       `json:"total"`
	RTTs  []float64 `json:"rtts"`
}

func progressMsgs(t *testing.T, msgs [][]byte) []progress {
	t.Helper()
	var ps []progress
	for _, m := range msgs {
		if m[0] != MsgProgress {
			continue
		}
		var p progress
		if err := json.Unmarshal(m[1:], &p); err != nil {
			t.Fatalf("bad progress %q: %v", m[1:], err)
		}
		if p.RTTs == nil {
			t.Fatalf("progress %s: rtts must be an array, not null/missing", m[1:])
		}
		ps = append(ps, p)
	}
	return ps
}

func TestProgressMessages(t *testing.T) {
	h := newHarness(fastConfig(idleOnly), nil, nil)
	h.run(t)
	ps := progressMsgs(t, h.sender.messages())
	// One every 10 probes, plus the final flush after the Timeout wait.
	if len(ps) != 11 {
		t.Fatalf("got %d progress messages, want 11", len(ps))
	}
	for i, p := range ps {
		wantDone := min((i+1)*10, 100)
		if p.Done != wantDone || p.Total != 100 || p.Phase != "idle" {
			t.Fatalf("progress %d = %+v, want done %d, total 100, phase idle", i, p, wantDone)
		}
		for _, r := range p.RTTs {
			if r < 0 || r*10 != float64(int64(r*10)) {
				t.Fatalf("progress %d rtt %v not a non-negative 1-decimal value", i, r)
			}
		}
	}
}

func TestFinalProgressFlush(t *testing.T) {
	// Echoes take 20 ms, so the tail of the run is matched during the final
	// Timeout wait and must still reach the client.
	plan := func(_ uint32, _ string, p []byte) ([][]byte, time.Duration) {
		return [][]byte{p}, 20 * time.Millisecond
	}
	h := newHarness(fastConfig(idleOnly), plan, nil)
	res := h.run(t)
	msgs := h.sender.messages()
	if last := msgs[len(msgs)-1]; last[0] != MsgProgress {
		t.Fatalf("last message type %#x, want progress", last[0])
	}
	ps := progressMsgs(t, msgs)
	final := ps[len(ps)-1]
	if final.Done != 100 || final.Total != 100 || final.Phase != "idle" {
		t.Fatalf("final progress = %+v", final)
	}
	if len(final.RTTs) == 0 {
		t.Fatal("final progress has no rtts; tail of the run was not flushed")
	}
	reported := 0
	for _, p := range ps {
		reported += len(p.RTTs)
	}
	if reported != res.Idle.Received {
		t.Fatalf("progress reported %d rtts, Received = %d; want every matched echo reported once",
			reported, res.Idle.Received)
	}
}

func TestNoFinalProgressWhenNothingSent(t *testing.T) {
	h := newHarness(fastConfig(), nil, func(string) bool { return false })
	h.run(t)
	if n := len(h.sender.messages()); n != 0 {
		t.Fatalf("sent %d messages, want 0", n)
	}
}

func TestProgressTotalCountsAllPhases(t *testing.T) {
	h := newHarness(fastConfig(), nil, nil)
	h.run(t)
	for _, p := range progressMsgs(t, h.sender.messages()) {
		if p.Total != 200 {
			t.Fatalf("total = %d, want 200", p.Total)
		}
	}
}

// When later phases are skipped, the client is told at once: a progress
// message with the total cut to the probes actually sent, so its progress
// bar can finish and the skipped phases be marked.
func TestSkippedPhasesCutTheTotal(t *testing.T) {
	h := newHarness(fastConfig(), nil, func(n string) bool { return n == "idle" })
	h.run(t)
	ps := progressMsgs(t, h.sender.messages())
	if len(ps) < 3 {
		t.Fatalf("got %d progress messages", len(ps))
	}
	for _, p := range ps[:len(ps)-2] {
		if p.Total != 200 {
			t.Fatalf("progress before the skip %+v, want total 200", p)
		}
	}
	// The message sent at the skip, then the final flush.
	for _, p := range ps[len(ps)-2:] {
		if p.Total != 100 || p.Done != 100 || p.Phase != "idle" {
			t.Fatalf("progress after the skip %+v, want done 100 total 100 phase idle", p)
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
	// Idle-only send order: 1 phase message, then per 10 probes the probes
	// followed by a progress message (sends 2-11 probes, 12 progress, ...),
	// and finally the flush progress as send 1+100+10+1 = 112.
	cases := []struct {
		name     string
		failOn   int
		wantType byte
	}{
		{"phase message", 1, MsgPhase},
		{"probe", 20, MsgProbe},
		{"first progress", 12, MsgProgress},
		{"final progress flush", 112, MsgProgress},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(fastConfig(idleOnly), nil, nil)
			h.sender.failOn = tc.failOn
			_, err := h.sess.Run(context.Background())
			if !errors.Is(err, errSendFailed) {
				t.Fatalf("err = %v, want send error", err)
			}
			if got := h.sender.failedType; got != tc.wantType {
				t.Fatalf("failed send was type %#x, want %#x", got, tc.wantType)
			}
			if n := h.ended.Load(); n != 1 {
				t.Fatalf("Ended called %d times, want 1", n)
			}
			if n := len(h.sender.messages()); n != tc.failOn-1 {
				t.Fatalf("%d messages sent after the failure point, want none (got %d total)", n-(tc.failOn-1), n)
			}
		})
	}
}

func TestCancelDuringFinalWait(t *testing.T) {
	cfg := fastConfig(Phase{"idle", 10, 0})
	cfg.Timeout = 5 * time.Second
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	plan := func(seq uint32, _ string, p []byte) ([][]byte, time.Duration) {
		if seq == 9 { // last probe: Run is about to enter the final wait
			time.AfterFunc(30*time.Millisecond, cancel)
		}
		return [][]byte{p}, 0
	}
	h := newHarness(cfg, plan, nil)
	start := time.Now()
	_, err := h.sess.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if el := time.Since(start); el > 2*time.Second {
		t.Fatalf("Run took %v; the final wait ignored cancellation", el)
	}
	if n := h.ended.Load(); n != 1 {
		t.Fatalf("Ended called %d times, want 1", n)
	}
	probes := 0
	for _, m := range h.sender.messages() {
		if m[0] == MsgProbe {
			probes++
		}
	}
	if probes != 10 {
		t.Fatalf("sent %d probes, want all 10 before the wait", probes)
	}
	// No final flush on cancellation: only the regular progress at done=10.
	if ps := progressMsgs(t, h.sender.messages()); len(ps) != 1 {
		t.Fatalf("got %d progress messages, want 1 (no flush after cancel)", len(ps))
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
