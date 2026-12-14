package load

import (
	"math"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)}
}

func TestTokenLookupAndRemove(t *testing.T) {
	r := NewRegistry()
	tok, m := r.New()
	if len(tok) != 32 {
		t.Fatalf("token length = %d, want 32", len(tok))
	}
	for _, c := range tok {
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			t.Fatalf("token %q is not lowercase hex", tok)
		}
	}
	got, ok := r.Get(tok)
	if !ok || got != m {
		t.Fatalf("Get(%q) = %v, %v; want the meter", tok, got, ok)
	}
	tok2, _ := r.New()
	if tok2 == tok {
		t.Fatal("tokens must be unique")
	}
	if _, ok := r.Get("nope"); ok {
		t.Fatal("unknown token must not be found")
	}
	r.Remove(tok)
	if _, ok := r.Get(tok); ok {
		t.Fatal("removed token must not be found")
	}
	if _, ok := r.Get(tok2); !ok {
		t.Fatal("other token must survive removal")
	}
}

func TestAcquireRequiresMatchingPhase(t *testing.T) {
	m := NewMeter(newFakeClock().now)
	if _, ok := m.Acquire("download"); ok {
		t.Fatal("Acquire must fail before any phase is set")
	}
	m.SetPhase("upload")
	if _, ok := m.Acquire("download"); ok {
		t.Fatal("Acquire(download) must fail during upload")
	}
	rel, ok := m.Acquire("upload")
	if !ok {
		t.Fatal("Acquire(upload) must succeed during upload")
	}
	rel()
}

func TestAcquireMaxStreams(t *testing.T) {
	m := NewMeter(newFakeClock().now)
	m.SetPhase("download")
	var rels []func()
	for i := 0; i < MaxStreams; i++ {
		rel, ok := m.Acquire("download")
		if !ok {
			t.Fatalf("acquire %d failed", i)
		}
		rels = append(rels, rel)
	}
	if _, ok := m.Acquire("download"); ok {
		t.Fatal("5th acquire must fail")
	}
	rels[0]()
	rels[0]() // double release must not free a second slot
	rel, ok := m.Acquire("download")
	if !ok {
		t.Fatal("acquire after release must succeed")
	}
	if _, ok := m.Acquire("download"); ok {
		t.Fatal("double release must not decrement twice")
	}
	rel()
}

func TestAddOnlyDuringPhase(t *testing.T) {
	m := NewMeter(newFakeClock().now)
	m.Add("download", 100) // no phase yet
	m.SetPhase("download")
	m.Add("download", 10)
	m.Add("upload", 50) // wrong phase
	m.SetPhase("upload")
	m.Add("download", 70) // phase ended
	if got := m.Bytes("download"); got != 10 {
		t.Fatalf("download bytes = %d, want 10", got)
	}
	if got := m.Bytes("upload"); got != 0 {
		t.Fatalf("upload bytes = %d, want 0", got)
	}
	if m.Phase() != "upload" {
		t.Fatalf("Phase() = %q", m.Phase())
	}
}

func TestMbpsExcludesWarmup(t *testing.T) {
	c := newFakeClock()
	m := NewMeter(c.now)
	if got := m.Mbps("download"); got != 0 {
		t.Fatalf("never-run phase Mbps = %v, want 0", got)
	}
	m.SetPhase("download")
	m.Add("download", 1_000_000) // inside warm-up
	c.advance(time.Second)
	m.Add("download", 9_000_000)
	c.advance(9 * time.Second)
	if got := m.Mbps("download"); math.Abs(got-8.0) > 1e-9 {
		t.Fatalf("running Mbps = %v, want 8", got)
	}
	m.SetPhase("")
	c.advance(time.Hour) // must not change an ended phase
	if got := m.Mbps("download"); math.Abs(got-8.0) > 1e-9 {
		t.Fatalf("ended Mbps = %v, want 8", got)
	}
	if got := m.Bytes("download"); got != 10_000_000 {
		t.Fatalf("Bytes = %d, want 10000000 including warm-up", got)
	}
}

func TestMbpsShortPhaseIsZero(t *testing.T) {
	c := newFakeClock()
	m := NewMeter(c.now)
	m.SetPhase("upload")
	m.Add("upload", 5_000_000)
	c.advance(time.Second)
	if got := m.Mbps("upload"); got != 0 {
		t.Fatalf("Mbps = %v, want 0 when duration <= warm-up", got)
	}
}

func TestSlots(t *testing.T) {
	s := NewSlots(2)
	if !s.TryAcquire() || !s.TryAcquire() {
		t.Fatal("first two must succeed")
	}
	if s.TryAcquire() {
		t.Fatal("third must fail")
	}
	s.Release()
	if !s.TryAcquire() {
		t.Fatal("must succeed after release")
	}
	z := NewSlots(0)
	if z.TryAcquire() {
		t.Fatal("max 0 must always fail")
	}
}

func TestConcurrentUse(t *testing.T) {
	r := NewRegistry()
	s := NewSlots(2)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, m := r.New()
			m.SetPhase("download")
			for j := 0; j < 100; j++ {
				if rel, ok := m.Acquire("download"); ok {
					m.Add("download", 10)
					rel()
				}
				_ = m.Mbps("download")
				if s.TryAcquire() {
					s.Release()
				}
			}
			r.Get(tok)
			r.Remove(tok)
		}()
	}
	wg.Wait()
}

func TestRegistryLen(t *testing.T) {
	r := NewRegistry()
	if r.Len() != 0 {
		t.Fatalf("Len = %d, want 0", r.Len())
	}
	tok, _ := r.New()
	r.New()
	if r.Len() != 2 {
		t.Fatalf("Len = %d, want 2", r.Len())
	}
	r.Remove(tok)
	if r.Len() != 1 {
		t.Fatalf("Len = %d, want 1", r.Len())
	}
}
