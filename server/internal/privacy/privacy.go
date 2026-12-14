// Package privacy derives anonymous daily-rotating tester IDs from client IPs
// and rate-limits by key. IPs are never stored or logged.
package privacy

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"sync"
	"time"
)

// ist is a fixed UTC+05:30 zone so no tzdata is required.
var ist = time.FixedZone("IST", 5*3600+30*60)

func istDate(t time.Time) string { return t.In(ist).Format("2006-01-02") }

// Hasher produces tester IDs using an in-memory secret rotated at IST midnight.
type Hasher struct {
	now func() time.Time

	mu     sync.Mutex
	date   string
	secret []byte
}

// NewHasher returns a Hasher using now as its clock.
func NewHasher(now func() time.Time) *Hasher {
	return &Hasher{now: now}
}

func (h *Hasher) currentSecret() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	if d := istDate(h.now()); h.secret == nil || d != h.date {
		s := make([]byte, 32)
		if _, err := rand.Read(s); err != nil {
			panic("privacy: crypto/rand failed")
		}
		h.secret, h.date = s, d
	}
	return h.secret
}

// TesterID returns 32 lowercase hex chars identifying ip for the current IST
// day. IPv4 hashes 4 bytes; IPv6 hashes the /64 prefix.
func (h *Hasher) TesterID(ip netip.Addr) string {
	ip = ip.Unmap()
	var key []byte
	if ip.Is4() {
		b := ip.As4()
		key = b[:]
	} else {
		b := ip.As16()
		key = b[:8]
	}
	mac := hmac.New(sha256.New, h.currentSecret())
	mac.Write(key)
	return hex.EncodeToString(mac.Sum(nil)[:16])
}

// Limiter is a per-key sliding-window rate limiter.
type Limiter struct {
	max    int
	window time.Duration
	now    func() time.Time

	mu        sync.Mutex
	hits      map[string][]time.Time
	lastSweep time.Time
}

// NewLimiter allows at most max events per key within window.
func NewLimiter(max int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{max: max, window: window, now: now, hits: map[string][]time.Time{}}
}

// Allow records an event for key and reports whether it is within the limit.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	ts := l.prune(l.hits[key], now)
	if len(ts) >= l.max {
		l.hits[key] = ts
		return false
	}
	l.hits[key] = append(ts, now)
	return true
}

// Refund removes key's most recent event, for an action that did not go
// ahead after Allow counted it.
func (l *Limiter) Refund(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ts := l.hits[key]
	switch len(ts) {
	case 0:
	case 1:
		delete(l.hits, key)
	default:
		l.hits[key] = ts[:len(ts)-1]
	}
}

func (l *Limiter) prune(ts []time.Time, now time.Time) []time.Time {
	cut := now.Add(-l.window)
	i := 0
	for i < len(ts) && !ts[i].After(cut) {
		i++
	}
	return ts[i:]
}

// sweep drops keys with no live timestamps, at most once per window.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < l.window {
		return
	}
	l.lastSweep = now
	for k, ts := range l.hits {
		if len(l.prune(ts, now)) == 0 {
			delete(l.hits, k)
		}
	}
}

func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.hits)
}
