package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/arjun-nair1090/callout/server/internal/geo"
	"github.com/arjun-nair1090/callout/server/internal/load"
	"github.com/arjun-nair1090/callout/server/internal/privacy"
	"github.com/arjun-nair1090/callout/server/internal/probe"
	"github.com/arjun-nair1090/callout/server/internal/rtc"
	"github.com/arjun-nair1090/callout/server/internal/stats"
	"github.com/arjun-nair1090/callout/server/internal/store"
)

// ---- fakes ----

// fakeStarter records each successful Start's options so tests can play the
// probe run: BeforePhase per phase, then Ended, then Done. Like the real
// one, it calls Ended synchronously before returning an error.
type fakeStarter struct {
	mu      sync.Mutex
	err     error
	onStart func() // called first in every Start
	offers  []string
	opts    []rtc.StartOpts
}

func (f *fakeStarter) Start(offer string, o rtc.StartOpts) (string, error) {
	f.mu.Lock()
	onStart := f.onStart
	f.mu.Unlock()
	if onStart != nil {
		onStart()
	}
	f.mu.Lock()
	err := f.err
	if err == nil {
		f.offers = append(f.offers, offer)
		f.opts = append(f.opts, o)
	}
	f.mu.Unlock()
	if err != nil {
		if o.Ended != nil {
			o.Ended()
		}
		return "", err
	}
	return "answer:" + offer, nil
}

func (f *fakeStarter) setErr(err error) {
	f.mu.Lock()
	f.err = err
	f.mu.Unlock()
}

func (f *fakeStarter) setOnStart(fn func()) {
	f.mu.Lock()
	f.onStart = fn
	f.mu.Unlock()
}

func (f *fakeStarter) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.opts)
}

func (f *fakeStarter) last(t *testing.T) rtc.StartOpts {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.opts) == 0 {
		t.Fatal("Start was not called")
	}
	return f.opts[len(f.opts)-1]
}

type fakeStore struct {
	mu        sync.Mutex
	tests     map[string]store.Test
	n         int
	egress    int64
	added     []int64
	insertErr error
	egressErr error
	addErr    error
	getPanic  any // GetTest panics with this when non-nil

	peer       store.Agg
	peerFilter store.Filter
	peerArgs   []string
	cells      []store.Cell
	mapFilter  store.Filter
	hours      []store.HourCell
	heatFilter store.Filter
	heatState  string
}

func newFakeStore() *fakeStore { return &fakeStore{tests: map[string]store.Test{}} }

func (s *fakeStore) InsertTest(_ context.Context, t *store.Test) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.insertErr != nil {
		return s.insertErr
	}
	s.n++
	t.ID = "T" + string(rune('a'+s.n))
	t.CreatedAt = time.Now().UTC()
	s.tests[t.ID] = *t
	return nil
}

func (s *fakeStore) GetTest(_ context.Context, id string) (store.Test, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getPanic != nil {
		panic(s.getPanic)
	}
	t, ok := s.tests[id]
	if !ok {
		return store.Test{}, store.ErrNotFound
	}
	return t, nil
}

func (s *fakeStore) MapCells(_ context.Context, f store.Filter) ([]store.Cell, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mapFilter = f
	return s.cells, nil
}

func (s *fakeStore) Peers(_ context.Context, f store.Filter, state, isp, exclude string) (store.Agg, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peerFilter = f
	s.peerArgs = []string{state, isp, exclude}
	return s.peer, nil
}

func (s *fakeStore) Heatmap(_ context.Context, f store.Filter, state string) ([]store.HourCell, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.heatFilter, s.heatState = f, state
	return s.hours, nil
}

func (s *fakeStore) AddEgress(_ context.Context, n int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.addErr != nil {
		return s.addErr
	}
	s.added = append(s.added, n)
	s.egress += n
	return nil
}

func (s *fakeStore) EgressThisMonth(context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.egress, s.egressErr
}

// only returns the single stored test.
func (s *fakeStore) only(t *testing.T) store.Test {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.tests) != 1 {
		t.Fatalf("stored %d tests, want 1", len(s.tests))
	}
	for _, tt := range s.tests {
		return tt
	}
	panic("unreachable")
}

// locked runs f with the store's lock held, for test setup and inspection.
func (s *fakeStore) locked(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

func (s *fakeStore) addedBytes() []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.added)
}

type fakeGeo struct {
	mu  sync.Mutex
	loc geo.Location
	ips []netip.Addr
}

func (g *fakeGeo) Lookup(ip netip.Addr) geo.Location {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ips = append(g.ips, ip)
	return g.loc
}

func (g *fakeGeo) lookedUp() []netip.Addr {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.ips)
}

// ---- harness ----

const origin = "https://callout.example"

type env struct {
	srv   *httptest.Server
	rtc   *fakeStarter
	store *fakeStore
	geo   *fakeGeo
	deps  Deps
}

func newEnv(t *testing.T, mod func(*Deps)) *env {
	t.Helper()
	e := &env{
		rtc:   &fakeStarter{},
		store: newFakeStore(),
		geo:   &fakeGeo{loc: geo.Location{Country: "IN", State: "Maharashtra", City: "Pune", ISP: "Airtel", ASN: 24560}},
	}
	e.deps = Deps{
		RTC:            e.rtc,
		Store:          e.store,
		Geo:            e.geo,
		Hasher:         privacy.NewHasher(time.Now),
		Limiter:        privacy.NewLimiter(10, time.Hour, time.Now),
		Loads:          load.NewRegistry(),
		Slots:          load.NewSlots(2),
		EgressCapBytes: 1 << 40,
		AllowedOrigin:  origin,
		Now:            time.Now,
	}
	if mod != nil {
		mod(&e.deps)
	}
	e.srv = httptest.NewServer(New(e.deps))
	t.Cleanup(e.srv.Close)
	return e
}

type startResp struct {
	SDP       string `json:"sdp"`
	LoadToken string `json:"loadToken"`
	LoadSkip  string `json:"loadSkip"`
	Error     string `json:"error"`
}

func (e *env) start(t *testing.T, body string, hdr map[string]string) (int, startResp, map[string]any) {
	t.Helper()
	req, err := http.NewRequest("POST", e.srv.URL+"/api/test/start", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := e.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var sr startResp
	var m map[string]any
	if err := json.Unmarshal(raw, &sr); err != nil {
		t.Fatalf("decode %q: %v", raw, err)
	}
	_ = json.Unmarshal(raw, &m)
	return res.StatusCode, sr, m
}

func (e *env) startOK(t *testing.T, conn string, withLoad bool) startResp {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"sdp": "offer", "connType": conn, "load": withLoad})
	code, sr, _ := e.start(t, string(body), nil)
	if code != 200 {
		t.Fatalf("start: status %d (%s)", code, sr.Error)
	}
	return sr
}

func (e *env) get(t *testing.T, path string) (*http.Response, []byte) {
	t.Helper()
	res, err := e.srv.Client().Get(e.srv.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, raw
}

// phases calls BeforePhase for each name in order and reports the results.
func phases(o rtc.StartOpts, names ...string) []bool {
	var out []bool
	for _, n := range names {
		out = append(out, o.BeforePhase(n))
	}
	return out
}

// finish ends the run the way rtc does on completion: Ended, then Done.
func finish(t *testing.T, o rtc.StartOpts, res probe.Result) string {
	t.Helper()
	o.Ended()
	id, err := o.Done(res)
	if err != nil {
		t.Fatalf("Done: %v", err)
	}
	return id
}

var idle = stats.Summary{Sent: 600, Received: 597, LossPct: 0.5, MedianMs: 20, P95Ms: 31, JitterMs: 2.5, Spikes: 1}

// stream opens a download and reads it to the end in the background,
// counting bytes. ended receives the time the body hit EOF.
type stream struct {
	n     atomic.Int64
	ended chan time.Time
	first []byte
}

func (e *env) download(t *testing.T, token string) *stream {
	t.Helper()
	res, err := e.srv.Client().Get(e.srv.URL + "/api/load/down?token=" + token)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		res.Body.Close()
		t.Fatalf("download: status %d", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-store, no-transform" {
		t.Errorf("Cache-Control = %q", cc)
	}
	s := &stream{ended: make(chan time.Time, 1)}
	var first bytes.Buffer
	go func() {
		defer res.Body.Close()
		buf := make([]byte, 64<<10)
		for {
			n, err := res.Body.Read(buf)
			if first.Len() < 1<<20 {
				first.Write(buf[:min(n, 1<<20-first.Len())])
				if first.Len() == 1<<20 {
					s.first = first.Bytes()
				}
			}
			s.n.Add(int64(n))
			if err != nil {
				s.ended <- time.Now()
				return
			}
		}
	}()
	return s
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (s *stream) waitEnd(t *testing.T, within time.Duration) time.Time {
	t.Helper()
	select {
	case at := <-s.ended:
		return at
	case <-time.After(within):
		t.Fatalf("download did not end within %v", within)
		return time.Time{}
	}
}

// ---- POST /api/test/start ----

func TestStartOK(t *testing.T) {
	e := newEnv(t, nil)
	sr := e.startOK(t, "wifi", false)
	if sr.SDP != "answer:offer" {
		t.Errorf("sdp = %q", sr.SDP)
	}
	o := e.rtc.last(t)
	if got := phases(o, "idle"); !got[0] {
		t.Fatal("BeforePhase(idle) = false")
	}
	id := finish(t, o, probe.Result{Idle: idle})

	got := e.store.only(t)
	if got.ID != id {
		t.Errorf("Done returned %q, stored %q", id, got.ID)
	}
	wantTester := e.deps.Hasher.TesterID(netip.MustParseAddr("127.0.0.1"))
	if got.TesterID != wantTester || len(got.TesterID) != 32 {
		t.Errorf("tester = %q, want %q", got.TesterID, wantTester)
	}
	if got.ConnType != "wifi" || got.Country != "IN" || got.State != "Maharashtra" || got.City != "Pune" ||
		got.ISP != "Airtel" || got.ASN != 24560 {
		t.Errorf("stored geo = %+v", got)
	}
	if got.Summary != idle {
		t.Errorf("summary = %+v, want %+v", got.Summary, idle)
	}
	if ips := e.geo.lookedUp(); len(ips) != 1 || ips[0] != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("geo lookups = %v", ips)
	}
}

func TestStartUnknownISPNeverEmpty(t *testing.T) {
	e := newEnv(t, nil)
	e.geo.mu.Lock()
	e.geo.loc = geo.Location{}
	e.geo.mu.Unlock()
	e.startOK(t, "cable", false)
	o := e.rtc.last(t)
	phases(o, "idle")
	finish(t, o, probe.Result{Idle: idle})
	if got := e.store.only(t); got.ISP != "Unknown ISP" {
		t.Errorf("ISP = %q, want Unknown ISP", got.ISP)
	}
}

func TestStartBadConnType(t *testing.T) {
	e := newEnv(t, nil)
	for _, body := range []string{
		`{"sdp":"offer","connType":"dialup","load":false}`,
		`{"sdp":"offer","connType":"","load":false}`,
		`{"sdp":"offer","connType":"wifi"`,
		`not json`,
		`{"sdp":"","connType":"wifi","load":false}`,
		`{"sdp":"` + strings.Repeat("a", 70<<10) + `","connType":"wifi","load":false}`,
	} {
		code, sr, _ := e.start(t, body, nil)
		if code != 400 || sr.Error == "" {
			t.Errorf("body %.40q: status %d error %q, want 400 with error", body, code, sr.Error)
		}
	}
	if n := e.rtc.calls(); n != 0 {
		t.Errorf("Start called %d times", n)
	}
}

func TestStartRateLimited(t *testing.T) {
	e := newEnv(t, nil)
	for i := range 10 {
		body := `{"sdp":"offer","connType":"wifi","load":false}`
		if code, sr, _ := e.start(t, body, nil); code != 200 {
			t.Fatalf("start %d: status %d (%s)", i+1, code, sr.Error)
		}
	}
	code, sr, _ := e.start(t, `{"sdp":"offer","connType":"wifi","load":false}`, nil)
	if code != 429 || sr.Error != "Too many tests from your network. Try again in an hour." {
		t.Fatalf("11th: status %d error %q", code, sr.Error)
	}
	if n := e.rtc.calls(); n != 10 {
		t.Errorf("Start called %d times, want 10", n)
	}
}

func TestFailedStartsDontUseQuota(t *testing.T) {
	e := newEnv(t, nil)
	e.rtc.setErr(rtc.ErrBusy)
	body := `{"sdp":"offer","connType":"wifi","load":false}`
	for i := range 11 {
		if code, _, _ := e.start(t, body, nil); code != 503 {
			t.Fatalf("busy start %d: status %d, want 503", i+1, code)
		}
	}
	e.rtc.setErr(nil)
	if code, sr, _ := e.start(t, body, nil); code != 200 {
		t.Fatalf("start after 11 busy responses: status %d (%s)", code, sr.Error)
	}
}

// Only a busy server refunds the tester's quota; bad offers and server
// errors count as tests, so they can't be repeated without limit.
func TestOnlyBusyRefundsQuota(t *testing.T) {
	for _, err := range []error{rtc.ErrBadOffer, errors.New("pion failure")} {
		e := newEnv(t, nil)
		e.rtc.setErr(err)
		body := `{"sdp":"offer","connType":"wifi","load":false}`
		for i := range 10 {
			if code, _, _ := e.start(t, body, nil); code == 429 || code == 200 {
				t.Fatalf("%v: start %d: status %d", err, i+1, code)
			}
		}
		e.rtc.setErr(nil)
		if code, _, _ := e.start(t, body, nil); code != 429 {
			t.Errorf("%v: 11th start status %d, want 429", err, code)
		}
	}
}

// With the database unreachable a test could never be saved, so the start
// fails at once instead of after a full test.
func TestStartFailsFastWhenStoreDown(t *testing.T) {
	e := newEnv(t, nil)
	e.store.locked(func() { e.store.egressErr = errors.New("db down") })
	for _, withLoad := range []bool{false, true} {
		body, _ := json.Marshal(map[string]any{"sdp": "offer", "connType": "wifi", "load": withLoad})
		code, sr, m := e.start(t, string(body), nil)
		if code != 503 || sr.Error != "Callout is having trouble saving results. Try again in a few minutes." || len(m) != 1 {
			t.Errorf("load %v: status %d body %v", withLoad, code, m)
		}
	}
	if n := e.rtc.calls(); n != 0 {
		t.Errorf("Start called %d times", n)
	}
	if n := e.deps.Loads.Len(); n != 0 {
		t.Errorf("%d load tokens issued", n)
	}
	// The failed starts used none of the quota.
	e.store.locked(func() { e.store.egressErr = nil })
	for i := range 10 {
		if code, sr, _ := e.start(t, `{"sdp":"offer","connType":"wifi","load":false}`, nil); code != 200 {
			t.Fatalf("start %d after recovery: status %d (%s)", i+1, code, sr.Error)
		}
	}
}

func TestStartBusy(t *testing.T) {
	e := newEnv(t, nil)
	e.rtc.setErr(rtc.ErrBusy)
	code, sr, _ := e.start(t, `{"sdp":"offer","connType":"wifi","load":true}`, nil)
	if code != 503 || sr.Error != "Callout is busy right now. Try again in a minute." {
		t.Fatalf("status %d error %q", code, sr.Error)
	}
	if sr.LoadToken != "" || sr.SDP != "" {
		t.Errorf("busy response leaked %+v", sr)
	}
}

func TestStartErrors(t *testing.T) {
	cases := []struct {
		err  error
		code int
		msg  string
	}{
		{rtc.ErrBusy, 503, "Callout is busy right now. Try again in a minute."},
		{rtc.ErrBadOffer, 400, "Invalid connection offer"},
		{errors.New("pion: something about 192.0.2.44:5000"), 500, "Something went wrong. Try again."},
	}
	for _, c := range cases {
		e := newEnv(t, nil)
		e.rtc.setErr(c.err)
		tokensDuringStart := -1
		e.rtc.setOnStart(func() { tokensDuringStart = e.deps.Loads.Len() })
		code, sr, m := e.start(t, `{"sdp":"offer","connType":"wifi","load":true}`, nil)
		if code != c.code || sr.Error != c.msg {
			t.Errorf("%v: status %d error %q", c.err, code, sr.Error)
		}
		if len(m) != 1 {
			t.Errorf("%v: response %v, want only error", c.err, m)
		}
		if tokensDuringStart != 1 {
			t.Errorf("%v: %d load tokens during Start, want 1", c.err, tokensDuringStart)
		}
		if n := e.deps.Loads.Len(); n != 0 {
			t.Errorf("%v: %d load tokens left after a failed start, want 0", c.err, n)
		}
	}
}

// ---- load decision ----

func TestLoadOff(t *testing.T) {
	e := newEnv(t, nil)
	sr := e.startOK(t, "mobile", false)
	if sr.LoadToken != "" || sr.LoadSkip != "off" {
		t.Fatalf("response %+v, want no token and loadSkip off", sr)
	}
	o := e.rtc.last(t)
	if o.Load {
		t.Error("StartOpts.Load = true")
	}
	phases(o, "idle")
	finish(t, o, probe.Result{Idle: idle})
	if got := e.store.only(t); got.LoadSkip != "off" || got.Load != nil {
		t.Errorf("stored LoadSkip %q Load %+v", got.LoadSkip, got.Load)
	}
}

func TestLoadBudget(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.EgressCapBytes = 1000 })
	e.store.locked(func() { e.store.egress = 1000 })
	sr := e.startOK(t, "wifi", true)
	if sr.LoadToken != "" || sr.LoadSkip != "budget" {
		t.Fatalf("response %+v, want loadSkip budget", sr)
	}
	o := e.rtc.last(t)
	if o.Load {
		t.Error("StartOpts.Load = true")
	}
	phases(o, "idle")
	finish(t, o, probe.Result{Idle: idle})
	if got := e.store.only(t); got.LoadSkip != "budget" || got.Load != nil {
		t.Errorf("stored LoadSkip %q", got.LoadSkip)
	}
}

func TestLoadBelowBudgetRuns(t *testing.T) {
	// The last second of the month: the whole cap is available.
	end := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	e := newEnv(t, func(d *Deps) {
		d.EgressCapBytes = 1000
		d.Now = func() time.Time { return end }
	})
	e.store.locked(func() { e.store.egress = 999 })
	sr := e.startOK(t, "wifi", true)
	if sr.LoadToken == "" || sr.LoadSkip != "" {
		t.Fatalf("response %+v, want a token", sr)
	}
	if !e.rtc.last(t).Load {
		t.Error("StartOpts.Load = false")
	}
}

// The busy-line budget is paced over the UTC month: the share used may not
// run ahead of the share of the month gone, plus a 5% burst.
func TestLoadPacedOverMonth(t *testing.T) {
	const capBytes = 1_000_000
	cases := []struct {
		name string
		now  time.Time
		used int64
		want string
	}{
		{"start of month, inside the burst", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), 49_999, ""},
		{"start of month, burst used", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), 50_000, "budget"},
		{"mid-month, inside the paced share", time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), 549_999, ""},
		{"mid-month, paced share used", time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC), 550_000, "budget"},
		{"30-day month, mid-month", time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC), 549_999, ""},
		{"30-day month, mid-month used", time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC), 550_000, "budget"},
		{"end of month, below the cap", time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC), 999_999, ""},
		{"end of month, cap reached", time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC), 1_000_000, "budget"},
		{"IST evening of the 1st is still the UTC 1st", time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC), 50_000, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t, func(d *Deps) {
				d.EgressCapBytes = capBytes
				d.Now = func() time.Time { return c.now }
			})
			e.store.locked(func() { e.store.egress = c.used })
			sr := e.startOK(t, "wifi", true)
			if sr.LoadSkip != c.want || (sr.LoadToken != "") != (c.want == "") {
				t.Errorf("used %d at %v: loadSkip %q token %q, want loadSkip %q", c.used, c.now, sr.LoadSkip, sr.LoadToken, c.want)
			}
		})
	}
}

func TestLoadDisabled(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.LoadDisabled = true })
	sr := e.startOK(t, "cable", true)
	if sr.LoadToken != "" || sr.LoadSkip != "disabled" {
		t.Fatalf("response %+v, want loadSkip disabled", sr)
	}
	o := e.rtc.last(t)
	phases(o, "idle")
	finish(t, o, probe.Result{Idle: idle})
	if got := e.store.only(t); got.LoadSkip != "disabled" {
		t.Errorf("stored LoadSkip %q", got.LoadSkip)
	}
}

func TestLoadSlotsFullSkips(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.Slots = load.NewSlots(1) })
	if !e.deps.Slots.TryAcquire() {
		t.Fatal("setup: no slot")
	}
	sr := e.startOK(t, "wifi", true)
	if sr.LoadToken == "" || sr.LoadSkip != "" {
		t.Fatalf("response %+v, want a token", sr)
	}
	o := e.rtc.last(t)
	if got := phases(o, "idle", "download"); !slices.Equal(got, []bool{true, false}) {
		t.Fatalf("BeforePhase = %v, want [true false]", got)
	}
	finish(t, o, probe.Result{Idle: idle})
	if got := e.store.only(t); got.LoadSkip != "busy" || got.Load != nil {
		t.Errorf("stored LoadSkip %q Load %+v", got.LoadSkip, got.Load)
	}
	if _, ok := e.deps.Loads.Get(sr.LoadToken); ok {
		t.Error("token still registered after Ended")
	}
	// The slot held elsewhere is still held: Ended didn't release what it never took.
	if e.deps.Slots.TryAcquire() {
		t.Error("Ended released a slot it did not hold")
	}
}

func TestLoadStoresGradeAndMbps(t *testing.T) {
	e := newEnv(t, nil)
	sr := e.startOK(t, "wifi", true)
	o := e.rtc.last(t)
	meter, ok := e.deps.Loads.Get(sr.LoadToken)
	if !ok {
		t.Fatal("token not registered")
	}

	phases(o, "idle", "download")
	s := e.download(t, sr.LoadToken)
	time.Sleep(1300 * time.Millisecond)
	phases(o, "upload")
	s.waitEnd(t, time.Second)

	stop := make(chan struct{})
	upDone := make(chan int, 1)
	go func() {
		res, err := e.srv.Client().Post(e.srv.URL+"/api/load/up?token="+sr.LoadToken,
			"application/octet-stream", &untilClosed{stop: stop})
		if err != nil {
			upDone <- -1
			return
		}
		res.Body.Close()
		upDone <- res.StatusCode
	}()
	time.Sleep(1300 * time.Millisecond)
	close(stop)
	if code := <-upDone; code != 200 {
		t.Fatalf("upload status %d", code)
	}

	down := stats.Summary{Sent: 180, Received: 178, LossPct: 1.1, MedianMs: 100}
	up := stats.Summary{Sent: 180, Received: 180, LossPct: 0, MedianMs: 60}
	finish(t, o, probe.Result{Idle: idle, Download: &down, Upload: &up})

	got := e.store.only(t)
	if got.LoadSkip != "" || got.Load == nil {
		t.Fatalf("stored LoadSkip %q Load %+v", got.LoadSkip, got.Load)
	}
	l := *got.Load
	if l.DownMedianMs != 100 || l.UpMedianMs != 60 || l.DownLossPct != 1.1 || l.UpLossPct != 0 {
		t.Errorf("load phases = %+v", l)
	}
	if l.BloatMs != 80 || l.Grade != "C" {
		t.Errorf("bloat %v grade %q, want 80 C", l.BloatMs, l.Grade)
	}
	if l.DownMbps <= 0 || l.UpMbps <= 0 {
		t.Errorf("Mbps down %v up %v, want > 0", l.DownMbps, l.UpMbps)
	}
	if l.DownMbps != meter.Mbps("download") || l.UpMbps != meter.Mbps("upload") {
		t.Errorf("Mbps %v/%v differ from meter %v/%v", l.DownMbps, l.UpMbps, meter.Mbps("download"), meter.Mbps("upload"))
	}
}

func TestLoadBloatFloorsAtZero(t *testing.T) {
	e := newEnv(t, nil)
	e.startOK(t, "cable", true)
	o := e.rtc.last(t)
	phases(o, "idle", "download", "upload")
	down := stats.Summary{MedianMs: 15}
	up := stats.Summary{MedianMs: 18}
	finish(t, o, probe.Result{Idle: idle, Download: &down, Upload: &up})
	l := e.store.only(t).Load
	if l == nil || l.BloatMs != 0 || l.Grade != "A+" {
		t.Errorf("load %+v, want bloat 0 grade A+", l)
	}
}

// untilClosed yields bytes until stop is closed, then EOF.
type untilClosed struct{ stop chan struct{} }

func (u *untilClosed) Read(p []byte) (int, error) {
	select {
	case <-u.stop:
		return 0, io.EOF
	default:
	}
	n := min(len(p), 32<<10)
	for i := range n {
		p[i] = byte(i)
	}
	return n, nil
}

// ---- load endpoints ----

func TestDownRejectsWrongPhaseAndToken(t *testing.T) {
	e := newEnv(t, nil)
	if res, _ := e.get(t, "/api/load/down?token=nope"); res.StatusCode != 403 {
		t.Errorf("unknown token: status %d, want 403", res.StatusCode)
	}
	res, err := e.srv.Client().Post(e.srv.URL+"/api/load/up?token=nope", "application/octet-stream", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("up unknown token: status %d, want 403", res.StatusCode)
	}

	sr := e.startOK(t, "wifi", true)
	phases(e.rtc.last(t), "idle")
	if res, _ := e.get(t, "/api/load/down?token="+sr.LoadToken); res.StatusCode != 409 {
		t.Errorf("idle phase: status %d, want 409", res.StatusCode)
	}
	res, err = e.srv.Client().Post(e.srv.URL+"/api/load/up?token="+sr.LoadToken, "application/octet-stream", strings.NewReader("x"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 409 {
		t.Errorf("up in idle phase: status %d, want 409", res.StatusCode)
	}
}

func TestDownRejectsHead(t *testing.T) {
	e := newEnv(t, nil)
	sr := e.startOK(t, "wifi", true)
	meter, _ := e.deps.Loads.Get(sr.LoadToken)
	phases(e.rtc.last(t), "idle", "download")
	res, err := e.srv.Client().Head(e.srv.URL + "/api/load/down?token=" + sr.LoadToken)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 405 || res.Header.Get("Allow") != "GET" {
		t.Errorf("HEAD: status %d Allow %q, want 405 with Allow: GET", res.StatusCode, res.Header.Get("Allow"))
	}
	if n := meter.Bytes("download"); n != 0 {
		t.Errorf("meter counted %d bytes for a HEAD request", n)
	}
}

func TestDownStreamsAndStopsOnPhaseChange(t *testing.T) {
	e := newEnv(t, nil)
	sr := e.startOK(t, "wifi", true)
	o := e.rtc.last(t)
	meter, _ := e.deps.Loads.Get(sr.LoadToken)
	phases(o, "idle", "download")

	s := e.download(t, sr.LoadToken)
	waitFor(t, "2 MB downloaded", func() bool { return s.n.Load() > 2<<20 })
	phases(o, "upload")
	changed := time.Now()
	ended := s.waitEnd(t, 2*time.Second)
	if d := ended.Sub(changed); d > 200*time.Millisecond {
		t.Errorf("download ended %v after the phase change, want < 200ms", d)
	}

	counted := meter.Bytes("download")
	if counted <= 0 || counted > s.n.Load() {
		t.Errorf("meter counted %d bytes, client read %d", counted, s.n.Load())
	}

	// The bytes must not compress (they are random).
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	zw.Write(s.first)
	zw.Close()
	if len(s.first) != 1<<20 || z.Len() < len(s.first)*99/100 {
		t.Errorf("1 MB of download compressed to %d bytes", z.Len())
	}
}

func TestDownStopsAfterLimit(t *testing.T) {
	e := newEnv(t, nil)
	h := New(e.deps).(*handler)
	h.maxLoad = 100 * time.Millisecond
	srv := httptest.NewServer(h)
	defer srv.Close()
	e.srv = srv

	sr := e.startOK(t, "wifi", true)
	phases(e.rtc.last(t), "idle", "download")
	s := e.download(t, sr.LoadToken)
	s.waitEnd(t, 2*time.Second)
}

func TestUpCountsBytes(t *testing.T) {
	e := newEnv(t, nil)
	sr := e.startOK(t, "wifi", true)
	o := e.rtc.last(t)
	meter, _ := e.deps.Loads.Get(sr.LoadToken)
	phases(o, "idle", "download", "upload")

	res, err := e.srv.Client().Post(e.srv.URL+"/api/load/up?token="+sr.LoadToken, "application/octet-stream",
		bytes.NewReader(make([]byte, 300_000)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var body map[string]int64
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || body["bytes"] != 300_000 {
		t.Errorf("status %d body %v, want 200 {bytes:300000}", res.StatusCode, body)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-store, no-transform" {
		t.Errorf("Cache-Control = %q", cc)
	}
	if n := meter.Bytes("upload"); n != 300_000 {
		t.Errorf("meter upload bytes = %d", n)
	}
}

func TestLeaveDuringLoadReleasesSlot(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.Slots = load.NewSlots(1) })
	sr := e.startOK(t, "wifi", true)
	o := e.rtc.last(t)
	meter, _ := e.deps.Loads.Get(sr.LoadToken)
	phases(o, "idle", "download")
	if e.deps.Slots.TryAcquire() {
		t.Fatal("download phase did not take the slot")
	}

	s := e.download(t, sr.LoadToken)
	waitFor(t, "1 MB downloaded", func() bool { return s.n.Load() > 1<<20 })
	o.Ended() // the client left mid-download
	s.waitEnd(t, time.Second)

	if !e.deps.Slots.TryAcquire() {
		t.Error("slot not released")
	}
	if _, ok := e.deps.Loads.Get(sr.LoadToken); ok {
		t.Error("token still registered")
	}
	added := e.store.addedBytes()
	if len(added) != 1 || added[0] <= 0 || added[0] != meter.Bytes("download") {
		t.Errorf("egress added %v, meter download bytes %d", added, meter.Bytes("download"))
	}
	if res, _ := e.get(t, "/api/load/down?token="+sr.LoadToken); res.StatusCode != 403 {
		t.Errorf("download after leaving: status %d, want 403", res.StatusCode)
	}
}

// ---- GET /api/tests/{id} ----

func TestGetTest404(t *testing.T) {
	e := newEnv(t, nil)
	res, raw := e.get(t, "/api/tests/nope")
	if res.StatusCode != 404 || strings.TrimSpace(string(raw)) != `{"error":"Test not found"}` {
		t.Errorf("status %d body %s", res.StatusCode, raw)
	}
}

func keys(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

func sorted(ks ...string) []string { slices.Sort(ks); return ks }

func TestGetTestShape(t *testing.T) {
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	e := newEnv(t, func(d *Deps) { d.Now = func() time.Time { return now } })
	created := time.Date(2026, 12, 14, 15, 40, 0, 0, time.UTC)
	e.store.locked(func() {
		e.store.tests["noState"] = store.Test{ID: "noState", CreatedAt: created, ConnType: "wifi", Country: "IN", State: "",
			City: "", ISP: "Jio", Summary: idle, LoadSkip: "busy"}
		e.store.tests["withLoad"] = store.Test{ID: "withLoad", CreatedAt: created, ConnType: "cable", Country: "IN",
			State: "Maharashtra", City: "Pune", ISP: "Airtel", Summary: idle,
			Load: &store.Load{DownMedianMs: 100, UpMedianMs: 60, DownLossPct: 1, BloatMs: 80, Grade: "C", DownMbps: 95.5, UpMbps: 40}}
		e.store.peer = store.Agg{Tests: 62, Testers: 20, Enough: true, LossPct: 0.4, MedianMs: 19, JitterMs: 2}
	})

	topKeys := sorted("id", "createdAt", "connType", "isp", "state", "city", "country", "onMap", "lossPct",
		"medianMs", "p95Ms", "jitterMs", "spikes", "sent", "received", "load", "loadSkip", "peer", "verdict")

	res, raw := e.get(t, "/api/tests/noState")
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if got := keys(m); !slices.Equal(got, topKeys) {
		t.Errorf("keys = %v\nwant %v", got, topKeys)
	}
	if m["load"] != nil || m["loadSkip"] != "busy" || m["onMap"] != false {
		t.Errorf("load %v loadSkip %v onMap %v", m["load"], m["loadSkip"], m["onMap"])
	}
	if m["createdAt"] != "2026-12-14T15:40:00Z" || m["sent"] != float64(600) || m["lossPct"] != 0.5 {
		t.Errorf("createdAt %v sent %v lossPct %v", m["createdAt"], m["sent"], m["lossPct"])
	}
	peer, _ := m["peer"].(map[string]any)
	if got, want := keys(peer), sorted("enough", "tests", "lossPct", "medianMs", "jitterMs"); !slices.Equal(got, want) {
		t.Errorf("peer keys = %v", got)
	}
	if peer["tests"] != float64(62) || peer["enough"] != true {
		t.Errorf("peer = %v", peer)
	}
	v, _ := m["verdict"].(map[string]any)
	if got := keys(v); !slices.Equal(got, sorted("kind", "text")) || v["kind"] != "clean" {
		t.Errorf("verdict = %v", v)
	}
	e.store.locked(func() {
		if e.store.peerFilter != (store.Filter{Since: created.Add(-24 * time.Hour), Until: created, ConnType: store.ConnFixed}) {
			t.Errorf("peer filter = %+v", e.store.peerFilter)
		}
		if !slices.Equal(e.store.peerArgs, []string{"", "Jio", "noState"}) {
			t.Errorf("peer args = %v", e.store.peerArgs)
		}
	})

	_, raw = e.get(t, "/api/tests/withLoad")
	m = nil
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["onMap"] != true || m["loadSkip"] != "" {
		t.Errorf("onMap %v loadSkip %v", m["onMap"], m["loadSkip"])
	}
	l, _ := m["load"].(map[string]any)
	wantLoad := sorted("downMedianMs", "upMedianMs", "downLossPct", "upLossPct", "bloatMs", "grade", "downMbps", "upMbps")
	if got := keys(l); !slices.Equal(got, wantLoad) {
		t.Errorf("load keys = %v", got)
	}
	if l["grade"] != "C" || l["downMbps"] != 95.5 {
		t.Errorf("load = %v", l)
	}
	if v, _ := m["verdict"].(map[string]any); v["kind"] != "bloat" {
		t.Errorf("verdict = %v", v)
	}
}

// Peers are anchored to the test's own time and compared within its
// connection class, so a shared link shows the same comparison whenever it
// is opened.
func TestGetTestPeersAnchoredToTest(t *testing.T) {
	created := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	var now atomic.Value
	now.Store(created.Add(time.Minute))
	e := newEnv(t, func(d *Deps) { d.Now = func() time.Time { return now.Load().(time.Time) } })
	e.store.locked(func() {
		e.store.tests["mob"] = store.Test{ID: "mob", CreatedAt: created, ConnType: "mobile", Country: "IN",
			State: "Delhi", ISP: "Airtel", Summary: idle}
	})
	want := store.Filter{Since: created.Add(-24 * time.Hour), Until: created, ConnType: "mobile"}
	for _, viewed := range []time.Time{created.Add(time.Minute), created.Add(30 * 24 * time.Hour)} {
		now.Store(viewed)
		if res, _ := e.get(t, "/api/tests/mob"); res.StatusCode != 200 {
			t.Fatalf("status %d", res.StatusCode)
		}
		e.store.locked(func() {
			if e.store.peerFilter != want {
				t.Errorf("viewed at %v: peer filter = %+v, want %+v", viewed, e.store.peerFilter, want)
			}
		})
	}
}

func TestOnMapNeedsIndia(t *testing.T) {
	e := newEnv(t, nil)
	e.store.locked(func() {
		e.store.tests["abroad"] = store.Test{ID: "abroad", Country: "AE", State: "Maharashtra", ISP: "du", ConnType: "wifi"}
	})
	_, raw := e.get(t, "/api/tests/abroad")
	var m map[string]any
	json.Unmarshal(raw, &m)
	if m["onMap"] != false {
		t.Errorf("onMap = %v", m["onMap"])
	}
}

// ---- map and heatmap ----

func TestMapBadWindow(t *testing.T) {
	e := newEnv(t, nil)
	for _, q := range []string{"?window=30d", "?window=1h", "?window=24h&conn=dialup"} {
		res, raw := e.get(t, "/api/map"+q)
		if res.StatusCode != 400 || !strings.Contains(string(raw), `"error"`) {
			t.Errorf("%s: status %d body %s", q, res.StatusCode, raw)
		}
	}
}

func TestMapShape(t *testing.T) {
	now := time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)
	e := newEnv(t, func(d *Deps) { d.Now = func() time.Time { return now } })

	res, raw := e.get(t, "/api/map?window=24h")
	if res.StatusCode != 200 || !strings.Contains(string(raw), `"cells":[]`) {
		t.Errorf("empty map: status %d body %s", res.StatusCode, raw)
	}

	e.store.locked(func() {
		e.store.cells = []store.Cell{{State: "Maharashtra", ISP: "Airtel", Agg: store.Agg{Tests: 9, Testers: 4, Enough: true, LossPct: 0.3,
			MedianMs: 22, JitterMs: 1.5, LoadTests: 6, LoadTesters: 3, BloatEnough: true, BloatMs: 70}}}
	})
	res, raw = e.get(t, "/api/map?window=7d&conn=wifi")
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	e.store.locked(func() {
		if e.store.mapFilter != (store.Filter{Since: now.Add(-7 * 24 * time.Hour), ConnType: "wifi"}) {
			t.Errorf("filter = %+v", e.store.mapFilter)
		}
	})
	var m map[string]any
	json.Unmarshal(raw, &m)
	if m["window"] != "7d" || m["generatedAt"] != "2026-12-14T16:00:00Z" {
		t.Errorf("window %v generatedAt %v", m["window"], m["generatedAt"])
	}
	cells, _ := m["cells"].([]any)
	if len(cells) != 1 {
		t.Fatalf("cells = %v", m["cells"])
	}
	c := cells[0].(map[string]any)
	want := sorted("state", "isp", "tests", "testers", "enough", "lossPct", "medianMs", "jitterMs", "loadTests", "bloatEnough", "bloatMs")
	if got := keys(c); !slices.Equal(got, want) {
		t.Errorf("cell keys = %v", got)
	}
	if c["bloatMs"] != float64(70) || c["testers"] != float64(4) {
		t.Errorf("cell = %v", c)
	}
}

func TestHeatmap(t *testing.T) {
	e := newEnv(t, nil)
	for _, q := range []string{"?state=maharashtra", "?state=Atlantis", "?state=", "?state=Delhi&window=30d"} {
		if res, _ := e.get(t, "/api/heatmap"+q); res.StatusCode != 400 {
			t.Errorf("%s: status %d, want 400", q, res.StatusCode)
		}
	}
	e.store.locked(func() {
		e.store.hours = []store.HourCell{{ISP: "Jio", Hour: 21, Agg: store.Agg{Tests: 7, Testers: 3, Enough: true, LossPct: 2.5}}}
	})
	res, raw := e.get(t, "/api/heatmap?state=Tamil+Nadu&window=24h&conn=mobile")
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	e.store.locked(func() {
		if e.store.heatState != "Tamil Nadu" || e.store.heatFilter.ConnType != "mobile" {
			t.Errorf("heatmap called with %q %+v", e.store.heatState, e.store.heatFilter)
		}
	})
	var m map[string]any
	json.Unmarshal(raw, &m)
	rows, _ := m["rows"].([]any)
	if m["state"] != "Tamil Nadu" || len(rows) != 1 {
		t.Fatalf("body = %s", raw)
	}
	want := sorted("isp", "hour", "tests", "enough", "lossPct", "medianMs", "loadTests", "bloatEnough", "bloatMs")
	if got := keys(rows[0].(map[string]any)); !slices.Equal(got, want) {
		t.Errorf("row keys = %v", got)
	}
}

// ---- CORS, health, client IP, logs ----

func TestCORSPreflight(t *testing.T) {
	e := newEnv(t, nil)
	req, _ := http.NewRequest("OPTIONS", e.srv.URL+"/api/test/start", nil)
	req.Header.Set("Origin", origin)
	req.Header.Set("Access-Control-Request-Method", "POST")
	req.Header.Set("Access-Control-Request-Headers", "content-type")
	res, err := e.srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 204 {
		t.Errorf("status %d, want 204", res.StatusCode)
	}
	if got := res.Header.Get("Access-Control-Allow-Origin"); got != origin {
		t.Errorf("Allow-Origin = %q", got)
	}
	if got := res.Header.Get("Access-Control-Allow-Methods"); !strings.Contains(got, "POST") {
		t.Errorf("Allow-Methods = %q", got)
	}
	if got := res.Header.Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Content-Type") {
		t.Errorf("Allow-Headers = %q", got)
	}

	for _, p := range []string{"/api/map?window=24h", "/api/tests/nope", "/api/load/down?token=x"} {
		if res, _ := e.get(t, p); res.Header.Get("Access-Control-Allow-Origin") != origin {
			t.Errorf("%s: Allow-Origin = %q", p, res.Header.Get("Access-Control-Allow-Origin"))
		}
	}
	// Error responses carry it too, so the browser can read the message.
	code, _, _ := e.start(t, `{"sdp":"offer","connType":"dialup"}`, nil)
	req, _ = http.NewRequest("POST", e.srv.URL+"/api/test/start", strings.NewReader(`{"sdp":"offer","connType":"dialup"}`))
	if res, err = e.srv.Client().Do(req); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if code != 400 || res.StatusCode != 400 || res.Header.Get("Access-Control-Allow-Origin") != origin {
		t.Errorf("POST 400: status %d Allow-Origin %q", res.StatusCode, res.Header.Get("Access-Control-Allow-Origin"))
	}
	if res, _ := e.get(t, "/api/test/start"); res.StatusCode != 405 || res.Header.Get("Access-Control-Allow-Origin") != origin {
		t.Errorf("mux 405: status %d Allow-Origin %q", res.StatusCode, res.Header.Get("Access-Control-Allow-Origin"))
	}
	res, raw := e.get(t, "/healthz")
	if res.StatusCode != 200 || string(raw) != "ok" {
		t.Errorf("healthz: %d %q", res.StatusCode, raw)
	}
}

func TestTrustProxy(t *testing.T) {
	hdr := map[string]string{"X-Forwarded-For": "203.0.113.9, 10.0.0.1"}
	body := `{"sdp":"offer","connType":"wifi","load":false}`

	e := newEnv(t, func(d *Deps) { d.TrustProxy = true })
	if code, _, _ := e.start(t, body, hdr); code != 200 {
		t.Fatalf("status %d", code)
	}
	if ips := e.geo.lookedUp(); len(ips) != 1 || ips[0] != netip.MustParseAddr("203.0.113.9") {
		t.Errorf("trusted: geo looked up %v", ips)
	}
	o := e.rtc.last(t)
	phases(o, "idle")
	finish(t, o, probe.Result{Idle: idle})
	if got, want := e.store.only(t).TesterID, e.deps.Hasher.TesterID(netip.MustParseAddr("203.0.113.9")); got != want {
		t.Errorf("tester = %q, want hash of forwarded IP", got)
	}

	e = newEnv(t, nil)
	if code, _, _ := e.start(t, body, hdr); code != 200 {
		t.Fatalf("status %d", code)
	}
	if ips := e.geo.lookedUp(); len(ips) != 1 || ips[0] != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("untrusted: geo looked up %v", ips)
	}
}

func TestTrustProxyRequiresForwardedFor(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.TrustProxy = true })
	body := `{"sdp":"offer","connType":"wifi","load":false}`
	for _, hdr := range []map[string]string{nil, {"X-Forwarded-For": "not-an-ip"}, {"X-Forwarded-For": " , 203.0.113.9"}} {
		code, sr, _ := e.start(t, body, hdr)
		if code != 400 || sr.Error == "" {
			t.Errorf("XFF %v: status %d error %q, want 400", hdr, code, sr.Error)
		}
	}
	if n := e.rtc.calls(); n != 0 {
		t.Errorf("Start called %d times", n)
	}
	if ips := e.geo.lookedUp(); len(ips) != 0 {
		t.Errorf("geo looked up %v; the proxy address must not be used", ips)
	}
}

func TestRateLimitIsPerTester(t *testing.T) {
	e := newEnv(t, func(d *Deps) { d.TrustProxy = true })
	body := `{"sdp":"offer","connType":"wifi","load":false}`
	for range 10 {
		e.start(t, body, map[string]string{"X-Forwarded-For": "203.0.113.9"})
	}
	if code, _, _ := e.start(t, body, map[string]string{"X-Forwarded-For": "203.0.113.10"}); code != 200 {
		t.Errorf("another tester: status %d, want 200", code)
	}
}

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestNoIPInLogs(t *testing.T) {
	var buf syncBuf
	prevSlog, prevOut, prevFlags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	log.SetOutput(&buf)
	t.Cleanup(func() {
		slog.SetDefault(prevSlog)
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})

	const ip = "198.51.100.23"
	hdr := map[string]string{"X-Forwarded-For": ip}
	e := newEnv(t, func(d *Deps) { d.TrustProxy = true })

	// The store check fails: logged, and the start is refused.
	e.store.locked(func() { e.store.egressErr = errors.New("db down") })
	code, sr, _ := e.start(t, `{"sdp":"offer","connType":"wifi","load":true}`, hdr)
	if code != 503 {
		t.Errorf("store down: status %d (%s)", code, sr.Error)
	}

	// A full run where storing the egress and the test both fail.
	e.store.locked(func() {
		e.store.egressErr = nil
		e.store.addErr = errors.New("db down")
		e.store.insertErr = errors.New("db down")
	})
	code, sr, _ = e.start(t, `{"sdp":"offer","connType":"wifi","load":true}`, hdr)
	if code != 200 {
		t.Fatalf("status %d", code)
	}
	o := e.rtc.last(t)
	phases(o, "idle", "download")
	s := e.download(t, sr.LoadToken)
	waitFor(t, "bytes downloaded", func() bool { return s.n.Load() > 0 })
	o.Ended()
	s.waitEnd(t, time.Second)
	if _, err := o.Done(probe.Result{Idle: idle}); err == nil {
		t.Error("Done succeeded although the insert failed")
	}

	// Start fails with an error whose text contains the IP.
	e.rtc.setErr(errors.New("candidate " + ip + ":5000 unreachable"))
	if code, sr, _ := e.start(t, `{"sdp":"offer","connType":"wifi","load":false}`, hdr); code != 500 || strings.Contains(sr.Error, ip) {
		t.Errorf("start error: status %d error %q", code, sr.Error)
	}

	// A handler panic goes through the recovery path, not net/http's panic
	// log (which prints the client address); its value is not logged.
	e.store.locked(func() { e.store.getPanic = "lookup failed for " + ip })
	res, raw := e.get(t, "/api/tests/boom")
	if res.StatusCode != 500 || !strings.Contains(string(raw), "Something went wrong") {
		t.Errorf("panic: status %d body %s", res.StatusCode, raw)
	}

	out := buf.String()
	if !strings.Contains(out, "api: handler panic") {
		t.Errorf("panic was not logged by the recovery path:\n%s", out)
	}
	for _, addr := range []string{ip, "127.0.0.1"} {
		if strings.Contains(out, addr) {
			t.Errorf("client address %s appears in logs:\n%s", addr, out)
		}
	}
}
