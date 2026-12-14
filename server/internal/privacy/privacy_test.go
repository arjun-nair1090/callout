package privacy

import (
	"net/netip"
	"regexp"
	"testing"
	"time"
)

func clock(t *time.Time) func() time.Time { return func() time.Time { return *t } }

func TestTesterIDStableWithinDay(t *testing.T) {
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	h := NewHasher(clock(&now))
	ip := netip.MustParseAddr("203.0.113.9")
	a := h.TesterID(ip)
	now = now.Add(5 * time.Hour)
	if b := h.TesterID(ip); a != b {
		t.Fatalf("id changed within a day: %s vs %s", a, b)
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(a) {
		t.Fatalf("bad id format %q", a)
	}
	if h.TesterID(netip.MustParseAddr("203.0.113.10")) == a {
		t.Fatal("different IPs share an id")
	}
}

func TestTesterIDRotatesAtISTMidnight(t *testing.T) {
	now := time.Date(2026, 12, 14, 18, 29, 59, 0, time.UTC)
	h := NewHasher(clock(&now))
	ip := netip.MustParseAddr("203.0.113.9")
	before := h.TesterID(ip)
	now = time.Date(2026, 12, 14, 18, 30, 0, 0, time.UTC)
	if after := h.TesterID(ip); after == before {
		t.Fatal("id did not rotate at IST midnight")
	}
}

func TestTesterIDIPv6SamePrefix(t *testing.T) {
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	h := NewHasher(clock(&now))
	a := h.TesterID(netip.MustParseAddr("2405:201:1::1"))
	b := h.TesterID(netip.MustParseAddr("2405:201:1::ffff:2"))
	c := h.TesterID(netip.MustParseAddr("2405:201:2::1"))
	if a != b {
		t.Error("same /64 should share an id")
	}
	if a == c {
		t.Error("different /64 should differ")
	}
}

func TestTesterIDMappedIPv4(t *testing.T) {
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	h := NewHasher(clock(&now))
	if h.TesterID(netip.MustParseAddr("::ffff:1.2.3.4")) != h.TesterID(netip.MustParseAddr("1.2.3.4")) {
		t.Error("mapped IPv4 should equal plain IPv4")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	l := NewLimiter(10, time.Hour, clock(&now))
	for i := 0; i < 10; i++ {
		if !l.Allow("k") {
			t.Fatalf("request %d denied", i+1)
		}
	}
	if l.Allow("k") {
		t.Fatal("11th request allowed")
	}
	if !l.Allow("other") {
		t.Fatal("other key should be independent")
	}
	now = now.Add(time.Hour)
	if !l.Allow("k") {
		t.Fatal("should be allowed after the window")
	}
}

func TestLimiterPrunesStaleKeys(t *testing.T) {
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	l := NewLimiter(1, time.Hour, clock(&now))
	for i := 0; i < 100; i++ {
		l.Allow(string(rune('a' + i)))
	}
	now = now.Add(3 * time.Hour)
	l.Allow("fresh")
	if n := l.size(); n != 1 {
		t.Fatalf("stale keys not pruned, %d remain", n)
	}
}

func TestLimiterRefund(t *testing.T) {
	now := time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)
	l := NewLimiter(2, time.Hour, clock(&now))
	l.Refund("nobody") // no-op on an unknown key
	l.Allow("k")
	l.Allow("k")
	l.Refund("k")
	if !l.Allow("k") {
		t.Fatal("refunded event still counted")
	}
	if l.Allow("k") {
		t.Fatal("limit not enforced after a refund")
	}
	l.Refund("k")
	l.Refund("k")
	l.Refund("k") // more refunds than events
	if n := l.size(); n != 0 {
		t.Fatalf("fully refunded key kept, %d keys", n)
	}
}
