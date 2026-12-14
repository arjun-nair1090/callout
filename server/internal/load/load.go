// Package load gates the busy-line phase: one-time tokens, a server-side byte
// meter and a global limit on concurrent busy-line phases.
package load

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// MaxStreams is the most concurrent load streams allowed per direction.
const MaxStreams = 4

// warmup is the leading part of a phase excluded from Mbps.
const warmup = time.Second

// Registry maps one-time tokens to their test's Meter.
type Registry struct {
	mu     sync.Mutex
	meters map[string]*Meter
}

func NewRegistry() *Registry {
	return &Registry{meters: make(map[string]*Meter)}
}

// New issues a fresh 32-hex-char token and its Meter.
func (r *Registry) New() (string, *Meter) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("load: crypto/rand failed: " + err.Error())
	}
	token := hex.EncodeToString(b[:])
	m := NewMeter(time.Now)
	r.mu.Lock()
	r.meters[token] = m
	r.mu.Unlock()
	return token, m
}

func (r *Registry) Get(token string) (*Meter, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.meters[token]
	return m, ok
}

func (r *Registry) Remove(token string) {
	r.mu.Lock()
	delete(r.meters, token)
	r.mu.Unlock()
}

// Len returns the number of live tokens.
func (r *Registry) Len() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.meters)
}

// span records one phase's run: when it started and, once ended, when it ended.
type span struct {
	start time.Time
	end   time.Time
	ended bool
}

// Meter counts bytes per direction for one test.
type Meter struct {
	now func() time.Time

	mu    sync.Mutex
	phase string
	spans map[string]*span
	open  map[string]int
	total map[string]int64
	warm  map[string]int64 // bytes counted within a phase's first warmup
}

func NewMeter(now func() time.Time) *Meter {
	return &Meter{
		now:   now,
		spans: make(map[string]*span),
		open:  make(map[string]int),
		total: make(map[string]int64),
		warm:  make(map[string]int64),
	}
}

// SetPhase ends the current phase (if any) and starts name. An empty name
// only ends the current phase.
func (m *Meter) SetPhase(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if name == m.phase {
		return
	}
	t := m.now()
	if sp, ok := m.spans[m.phase]; ok && m.phase != "" && !sp.ended {
		sp.end, sp.ended = t, true
	}
	m.phase = name
	if name != "" {
		m.spans[name] = &span{start: t}
		m.total[name], m.warm[name] = 0, 0
	}
}

func (m *Meter) Phase() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.phase
}

// Acquire reserves a stream for dir. It succeeds only while the phase is dir
// and fewer than MaxStreams are open. The release func is idempotent.
func (m *Meter) Acquire(dir string) (release func(), ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.phase != dir || dir == "" || m.open[dir] >= MaxStreams {
		return nil, false
	}
	m.open[dir]++
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			m.open[dir]--
			m.mu.Unlock()
		})
	}, true
}

// Add counts n bytes for dir, only while the phase is dir.
func (m *Meter) Add(dir string, n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.phase != dir || dir == "" {
		return
	}
	m.total[dir] += n
	if m.now().Sub(m.spans[dir].start) < warmup {
		m.warm[dir] += n
	}
}

// Bytes returns every byte counted for dir, warm-up included.
func (m *Meter) Bytes(dir string) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.total[dir]
}

// Mbps is the post-warm-up throughput of dir's phase; 0 if it never ran or
// has no post-warm-up time.
func (m *Meter) Mbps(dir string) float64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	sp, ok := m.spans[dir]
	if !ok {
		return 0
	}
	end := sp.end
	if !sp.ended {
		end = m.now()
	}
	dur := end.Sub(sp.start) - warmup
	if dur <= 0 {
		return 0
	}
	return float64(m.total[dir]-m.warm[dir]) * 8 / 1e6 / dur.Seconds()
}

// Slots limits concurrent busy-line phases server-wide.
type Slots struct {
	mu   sync.Mutex
	max  int
	used int
}

func NewSlots(max int) *Slots { return &Slots{max: max} }

func (s *Slots) TryAcquire() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used >= s.max {
		return false
	}
	s.used++
	return true
}

func (s *Slots) Release() {
	s.mu.Lock()
	if s.used > 0 {
		s.used--
	}
	s.mu.Unlock()
}
