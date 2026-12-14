package geo

import (
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCanonicalState(t *testing.T) {
	cases := map[string]string{
		"National Capital Territory of Delhi": "Delhi",
		"NCT of Delhi":                        "Delhi",
		"orissa":                              "Odisha",
		"Jammu & Kashmir":                     "Jammu and Kashmir",
		"Daman and Diu":                       "Dadra and Nagar Haveli and Daman and Diu",
		"Dadra and Nagar Haveli":              "Dadra and Nagar Haveli and Daman and Diu",
		"Pondicherry":                         "Puducherry",
		"Uttaranchal":                         "Uttarakhand",
		"KERALA":                              "Kerala",
		"Atlantis":                            "",
		"":                                    "",
	}
	for in, want := range cases {
		if got := CanonicalState(in); got != want {
			t.Errorf("CanonicalState(%q) = %q, want %q", in, got, want)
		}
	}
	if len(States) != 36 {
		t.Fatalf("len(States) = %d, want 36", len(States))
	}
	for _, s := range States {
		if CanonicalState(s) != s {
			t.Errorf("state %q does not map to itself", s)
		}
	}
}

func TestISPBrand(t *testing.T) {
	cases := map[string]string{
		"Reliance Jio Infocomm Limited":            "Jio",
		"Bharti Airtel Ltd., Telemedia Services":   "Airtel",
		"National Internet Backbone":               "BSNL",
		"Atria Convergence Technologies Pvt. Ltd.": "ACT",
		"Vodafone Idea Ltd":                        "Vi",
		"Mahanagar Telephone Nigam Limited":        "MTNL",
		"Tata Communications":                      "Tata",
		"Some ISP":                                 "Some ISP",
		"":                                         "Unknown ISP",
	}
	for in, want := range cases {
		if got := ISPBrand(in); got != want {
			t.Errorf("ISPBrand(%q) = %q, want %q", in, got, want)
		}
	}
}

func openTest(t *testing.T) *MaxMind {
	t.Helper()
	m, err := OpenMaxMind("testdata/GeoLite2-ASN-Test.mmdb", "testdata/GeoLite2-City-Test.mmdb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}

func TestMaxMindTestDB(t *testing.T) {
	m := openTest(t)
	loc := m.Lookup(netip.MustParseAddr("81.2.69.142"))
	if loc.Country != "GB" || loc.State != "" {
		t.Errorf("81.2.69.142 = %+v, want Country GB, empty State", loc)
	}
	if loc.City != "London" {
		t.Errorf("City = %q, want London", loc.City)
	}
	if loc := m.Lookup(netip.MustParseAddr("1.128.0.0")); loc.ASN != 1221 || loc.ISP == "" {
		t.Errorf("1.128.0.0 = %+v, want ASN 1221 with ISP", loc)
	}
	if loc := m.Lookup(netip.MustParseAddr("10.0.0.1")); loc != (Location{}) {
		t.Errorf("10.0.0.1 = %+v, want zero", loc)
	}
}

func TestFixed(t *testing.T) {
	f := Fixed{Country: "IN", State: "Kerala"}
	if got := f.Lookup(netip.MustParseAddr("1.2.3.4")); got.State != "Kerala" {
		t.Errorf("got %+v", got)
	}
}

func TestMaxMindReload(t *testing.T) {
	dir := t.TempDir()
	asn := filepath.Join(dir, "asn.mmdb")
	city := filepath.Join(dir, "city.mmdb")
	copyFile(t, "testdata/GeoLite2-ASN-Test.mmdb", asn)
	copyFile(t, "testdata/GeoLite2-City-Test.mmdb", city)
	m, err := OpenMaxMind(asn, city)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	now := time.Now()
	m.now = func() time.Time { return now }
	m.lastCheck.Store(now.UnixNano())

	// Touch the city file so its mtime changes; within a minute no reload.
	future := now.Add(time.Hour)
	if err := os.Chtimes(city, future, future); err != nil {
		t.Fatal(err)
	}
	oldCity := m.currentCity()
	m.Lookup(netip.MustParseAddr("81.2.69.142"))
	if m.currentCity() != oldCity {
		t.Fatal("reloaded before the check interval elapsed")
	}
	now = now.Add(2 * time.Minute)
	if loc := m.Lookup(netip.MustParseAddr("81.2.69.142")); loc.Country != "GB" {
		t.Errorf("lookup after reload = %+v", loc)
	}
	if m.currentCity() == oldCity {
		t.Fatal("city reader was not reloaded after mtime change")
	}

	// A corrupt replacement keeps the old reader.
	kept := m.currentCity()
	// (Windows cannot overwrite a mapped file, so repoint at a corrupt one.)
	bad := filepath.Join(dir, "bad.mmdb")
	if err := os.WriteFile(bad, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.cityPath = bad
	now = now.Add(2 * time.Minute)
	if loc := m.Lookup(netip.MustParseAddr("81.2.69.142")); loc.Country != "GB" {
		t.Errorf("lookup after failed reload = %+v", loc)
	}
	if m.currentCity() != kept {
		t.Fatal("failed reload replaced the reader")
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMaxMindConcurrentReload(t *testing.T) {
	dir := t.TempDir()
	asn := filepath.Join(dir, "asn.mmdb")
	city := filepath.Join(dir, "city.mmdb")
	copyFile(t, "testdata/GeoLite2-ASN-Test.mmdb", asn)
	copyFile(t, "testdata/GeoLite2-City-Test.mmdb", city)
	m, err := OpenMaxMind(asn, city)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now()
	var tick atomic.Int64
	m.now = func() time.Time { return base.Add(time.Duration(tick.Load()) * 30 * time.Second) }
	m.lastCheck.Store(base.UnixNano())

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if loc := m.Lookup(netip.MustParseAddr("81.2.69.142")); loc.Country != "GB" {
					t.Errorf("lookup = %+v", loc)
					return
				}
				if loc := m.Lookup(netip.MustParseAddr("1.128.0.0")); loc.ASN != 1221 {
					t.Errorf("lookup = %+v", loc)
					return
				}
			}
		}()
	}
	for i := 1; i <= 40; i++ {
		tick.Add(1)
		mt := base.Add(time.Duration(i) * time.Hour)
		os.Chtimes(city, mt, mt)
		os.Chtimes(asn, mt, mt)
		if i%10 == 0 {
			// swap the ASN file for a fresh copy (rename-over fails on Windows
			// while mapped, which is fine: the old reader is kept).
			tmp := filepath.Join(dir, "asn.new")
			copyFile(t, "testdata/GeoLite2-ASN-Test.mmdb", tmp)
			os.Rename(tmp, asn)
		}
		time.Sleep(time.Millisecond)
	}
	close(stop)
	wg.Wait()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	// After Close, lookups must not reload or panic on the closed readers' swap.
	tick.Add(10)
	m.maybeReload()
}
