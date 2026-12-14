// Package probe runs the server side of a phased RTT/loss measurement over an
// unreliable channel: the server sends sequenced, nonce-tagged probes, the
// client echoes them unchanged, and the server times the round trips.
package probe

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"math"
	"sync"
	"time"

	"github.com/arjun-nair1090/callout/server/internal/stats"
)

// Message types (first byte of every message on the channel).
const (
	MsgProbe    byte = 0x01
	MsgDone     byte = 0x02
	MsgProgress byte = 0x03
	MsgPhase    byte = 0x04
)

const (
	nonceLen  = 8
	headerLen = 1 + 4 + nonceLen // type + seq + nonce
)

// Phase is one measurement phase: "idle", "download" or "upload". The first
// Warmup probes are sent but excluded from the phase's summary.
type Phase struct {
	Name          string
	Count, Warmup int
}

// Config controls a Session.
type Config struct {
	Phases            []Phase
	Interval, Timeout time.Duration
	// PacketSize is the probe length in bytes (at least the 13-byte header).
	PacketSize int
	// ProgressEvery sends a progress message every N probes; 0 disables it.
	ProgressEvery int
}

// DefaultConfig returns the production configuration. With load, the
// download and upload phases follow the idle phase.
func DefaultConfig(load bool) Config {
	phases := []Phase{{Name: "idle", Count: 600, Warmup: 0}}
	if load {
		phases = append(phases,
			Phase{Name: "download", Count: 200, Warmup: 20},
			Phase{Name: "upload", Count: 200, Warmup: 20},
		)
	}
	return Config{
		Phases:        phases,
		Interval:      50 * time.Millisecond,
		Timeout:       time.Second,
		PacketSize:    100,
		ProgressEvery: 10,
	}
}

// Result holds per-phase summaries. Download and Upload are nil when the
// phase did not run.
type Result struct {
	Idle             stats.Summary
	Download, Upload *stats.Summary
}

// Hooks lets the caller observe and gate the session.
type Hooks struct {
	// BeforePhase is called before each phase; false skips this phase and
	// every later one. Nil means always run.
	BeforePhase func(name string) bool
	// Ended is called exactly once when Run returns, on every path.
	Ended func()
}

// Sender delivers one message to the client.
type Sender interface {
	Send([]byte) error
}

type probeState struct {
	nonce    [nonceLen]byte
	sentAt   time.Time // carries the monotonic clock reading
	sent     bool
	answered bool
	rttMs    float64
}

// Session is a single probe run. Run must be called at most once; HandleEcho
// may be called concurrently with Run and after it returns.
type Session struct {
	cfg   Config
	out   Sender
	hooks Hooks
	size  int

	mu       sync.Mutex
	probes   []probeState // indexed by seq
	recent   []float64    // matched RTTs (ms) since the last progress message
	finished bool
}

// NewSession creates a session that sends through out.
func NewSession(cfg Config, out Sender, h Hooks) *Session {
	total := 0
	for _, p := range cfg.Phases {
		total += max(p.Count, 0)
	}
	return &Session{
		cfg:    cfg,
		out:    out,
		hooks:  h,
		size:   max(cfg.PacketSize, headerLen),
		probes: make([]probeState, total),
	}
}

// HandleEcho processes one message from the client. Only an echo whose
// length, seq and nonce match an unanswered probe, arriving within Timeout of
// sending, is counted; anything else is ignored.
func (s *Session) HandleEcho(msg []byte) {
	now := time.Now()
	if len(msg) != s.size || msg[0] != MsgProbe {
		return
	}
	seq := binary.BigEndian.Uint32(msg[1:5])

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.finished || uint64(seq) >= uint64(len(s.probes)) {
		return
	}
	p := &s.probes[seq]
	if !p.sent || p.answered || !bytes.Equal(p.nonce[:], msg[5:headerLen]) {
		return
	}
	rtt := now.Sub(p.sentAt)
	if rtt < 0 || rtt > s.cfg.Timeout {
		return
	}
	p.answered = true
	p.rttMs = float64(rtt) / float64(time.Millisecond)
	s.recent = append(s.recent, math.Round(p.rttMs*10)/10)
}

// Run sends every phase's probes, waits Timeout after the last one, sends a
// final progress message with any RTTs not yet reported, and returns the
// per-phase summaries. It returns ctx.Err() if ctx is cancelled
// and the Sender's error if a send fails.
func (s *Session) Run(ctx context.Context) (Result, error) {
	if s.hooks.Ended != nil {
		defer s.hooks.Ended()
	}
	defer s.finish()

	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	ticker := time.NewTicker(max(s.cfg.Interval, time.Nanosecond))
	defer ticker.Stop()

	total := len(s.probes)
	var seq uint32
	ran := 0   // number of phases that ran
	last := "" // name of the last phase that ran
	for _, ph := range s.cfg.Phases {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if s.hooks.BeforePhase != nil && !s.hooks.BeforePhase(ph.Name) {
			if seq > 0 {
				// Tell the client now that the rest is skipped: the total
				// becomes the probes actually sent.
				total = int(seq)
				if err := s.sendProgress(last, int(seq), total); err != nil {
					return Result{}, err
				}
			}
			break
		}
		last = ph.Name
		count := max(ph.Count, 0)
		secs := (time.Duration(count) * s.cfg.Interval).Seconds()
		if err := s.sendJSON(MsgPhase, phaseMsg{Phase: ph.Name, Seconds: secs}); err != nil {
			return Result{}, err
		}
		for range count {
			if seq > 0 {
				select {
				case <-ctx.Done():
					return Result{}, ctx.Err()
				case <-ticker.C:
				}
			}
			if err := s.sendProbe(seq); err != nil {
				return Result{}, err
			}
			seq++
			if s.cfg.ProgressEvery > 0 && int(seq)%s.cfg.ProgressEvery == 0 {
				if err := s.sendProgress(ph.Name, int(seq), total); err != nil {
					return Result{}, err
				}
			}
		}
		ran++
	}

	if seq > 0 {
		t := time.NewTimer(s.cfg.Timeout)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return Result{}, ctx.Err()
		case <-t.C:
		}
	}
	s.finish()
	if seq > 0 {
		// Flush the RTTs matched since the last progress message, including
		// those that arrived during the final wait.
		if err := s.sendProgress(last, int(seq), total); err != nil {
			return Result{}, err
		}
	}
	return s.result(ran), nil
}

// finish stops HandleEcho from counting further echoes.
func (s *Session) finish() {
	s.mu.Lock()
	s.finished = true
	s.mu.Unlock()
}

func (s *Session) sendProbe(seq uint32) error {
	msg := make([]byte, s.size)
	msg[0] = MsgProbe
	binary.BigEndian.PutUint32(msg[1:5], seq)
	if _, err := rand.Read(msg[5:headerLen]); err != nil {
		return err
	}

	s.mu.Lock()
	p := &s.probes[seq]
	copy(p.nonce[:], msg[5:headerLen])
	p.sentAt = time.Now()
	p.sent = true
	s.mu.Unlock()

	return s.out.Send(msg)
}

type phaseMsg struct {
	Phase   string  `json:"phase"`
	Seconds float64 `json:"seconds"`
}

// progressMsg reports probes sent so far. Total counts every planned phase
// until BeforePhase skips one; from then on it is the probes actually sent.
type progressMsg struct {
	Phase string    `json:"phase"`
	Done  int       `json:"done"`
	Total int       `json:"total"`
	RTTs  []float64 `json:"rtts"`
}

func (s *Session) sendProgress(phase string, done, total int) error {
	s.mu.Lock()
	rtts := s.recent
	s.recent = nil
	s.mu.Unlock()
	if rtts == nil {
		rtts = []float64{}
	}
	return s.sendJSON(MsgProgress, progressMsg{Phase: phase, Done: done, Total: total, RTTs: rtts})
}

func (s *Session) sendJSON(typ byte, v any) error {
	return s.out.Send(encode(typ, v))
}

// result summarises the first ran phases. Call only after finish.
func (s *Session) result(ran int) Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	var res Result
	start := 0
	for _, ph := range s.cfg.Phases[:ran] {
		count := max(ph.Count, 0)
		warm := min(max(ph.Warmup, 0), count)
		var rtts []float64
		for _, p := range s.probes[start+warm : start+count] {
			if p.answered {
				rtts = append(rtts, p.rttMs)
			}
		}
		sum := stats.Summarize(count-warm, rtts)
		start += count
		switch ph.Name {
		case "idle":
			res.Idle = sum
		case "download":
			res.Download = &sum
		case "upload":
			res.Upload = &sum
		}
	}
	return res
}

// EncodeDone builds the message telling the client the test is complete.
func EncodeDone(testID string) []byte {
	return encode(MsgDone, struct {
		TestID string `json:"testId"`
	}{testID})
}

func encode(typ byte, v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		// Only fixed struct types with string/number fields are encoded here.
		panic(err)
	}
	return append([]byte{typ}, b...)
}
