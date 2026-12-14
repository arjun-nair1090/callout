// Package geo resolves client IPs to coarse location and ISP using offline
// MaxMind GeoLite2 databases. IPs are never stored or logged here.
package geo

import (
	"net/netip"
	"os"
	"sync"
	"time"

	"github.com/oschwald/geoip2-golang/v2"
)

// Location is the result of a lookup. Unknown fields are empty.
type Location struct {
	Country, State, City, ISP string // Country is ISO e.g. "IN"; State is canonical or ""
	ASN                       uint32
}

// Lookup resolves an IP. It never errors; unknown IPs give empty fields.
type Lookup interface {
	Lookup(ip netip.Addr) Location
}

// Fixed always returns the same Location (dev use).
type Fixed Location

func (f Fixed) Lookup(netip.Addr) Location { return Location(f) }

const reloadCheckInterval = time.Minute

// MaxMind looks up IPs in GeoLite2 ASN and City databases, re-opening a file
// when its mtime changes (checked at most once per minute).
type MaxMind struct {
	asnPath, cityPath string
	now               func() time.Time

	mu        sync.RWMutex
	asn, city *geoip2.Reader
	asnMod    time.Time
	cityMod   time.Time
	lastCheck time.Time
	checking  sync.Mutex // serialises reload checks
}

// OpenMaxMind opens both databases.
func OpenMaxMind(asnPath, cityPath string) (*MaxMind, error) {
	m := &MaxMind{asnPath: asnPath, cityPath: cityPath, now: time.Now}
	var err error
	if m.asn, m.asnMod, err = openDB(asnPath); err != nil {
		return nil, err
	}
	if m.city, m.cityMod, err = openDB(cityPath); err != nil {
		m.asn.Close()
		return nil, err
	}
	m.lastCheck = m.now()
	return m, nil
}

func openDB(path string) (*geoip2.Reader, time.Time, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	r, err := geoip2.Open(path)
	if err != nil {
		return nil, time.Time{}, err
	}
	return r, fi.ModTime(), nil
}

// Close closes both databases.
func (m *MaxMind) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e1 := m.asn.Close()
	e2 := m.city.Close()
	if e1 != nil {
		return e1
	}
	return e2
}

func (m *MaxMind) currentCity() *geoip2.Reader {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.city
}

// maybeReload re-opens changed files, at most once per interval. A failed
// reload keeps the existing reader.
func (m *MaxMind) maybeReload() {
	m.checking.Lock()
	defer m.checking.Unlock()
	now := m.now()
	if now.Sub(m.lastCheck) < reloadCheckInterval {
		return
	}
	m.lastCheck = now

	m.mu.RLock()
	asnMod, cityMod := m.asnMod, m.cityMod
	m.mu.RUnlock()

	var newASN, newCity *geoip2.Reader
	var newASNMod, newCityMod time.Time
	if fi, err := os.Stat(m.asnPath); err == nil && !fi.ModTime().Equal(asnMod) {
		if r, mod, err := openDB(m.asnPath); err == nil {
			newASN, newASNMod = r, mod
		}
	}
	if fi, err := os.Stat(m.cityPath); err == nil && !fi.ModTime().Equal(cityMod) {
		if r, mod, err := openDB(m.cityPath); err == nil {
			newCity, newCityMod = r, mod
		}
	}
	if newASN == nil && newCity == nil {
		return
	}
	m.mu.Lock()
	oldASN, oldCity := m.asn, m.city
	if newASN != nil {
		m.asn, m.asnMod = newASN, newASNMod
	} else {
		oldASN = nil
	}
	if newCity != nil {
		m.city, m.cityMod = newCity, newCityMod
	} else {
		oldCity = nil
	}
	m.mu.Unlock() // Lock waited for in-flight lookups; new ones use the new readers
	if oldASN != nil {
		oldASN.Close()
	}
	if oldCity != nil {
		oldCity.Close()
	}
}

// Lookup implements Lookup.
func (m *MaxMind) Lookup(ip netip.Addr) Location {
	m.maybeReload()
	ip = ip.Unmap()

	m.mu.RLock()
	defer m.mu.RUnlock()
	var loc Location
	if rec, err := m.city.City(ip); err == nil && rec != nil {
		loc.Country = rec.Country.ISOCode
		loc.City = rec.City.Names.English
		if loc.Country == "IN" && len(rec.Subdivisions) > 0 {
			loc.State = CanonicalState(rec.Subdivisions[0].Names.English)
		}
	}
	if rec, err := m.asn.ASN(ip); err == nil && rec != nil &&
		(rec.AutonomousSystemNumber != 0 || rec.AutonomousSystemOrganization != "") {
		loc.ASN = uint32(rec.AutonomousSystemNumber)
		loc.ISP = ISPBrand(rec.AutonomousSystemOrganization)
	}
	return loc
}
