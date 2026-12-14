// Package api serves Callout's HTTP API: test start (WebRTC signalling and
// the busy-line decision), the busy-line load endpoints, results, and the
// map and heatmap aggregates. Client IPs are used only for the geo lookup
// and the tester hash; they are never logged or stored.
package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/arjun-nair1090/callout/server/internal/geo"
	"github.com/arjun-nair1090/callout/server/internal/load"
	"github.com/arjun-nair1090/callout/server/internal/privacy"
	"github.com/arjun-nair1090/callout/server/internal/probe"
	"github.com/arjun-nair1090/callout/server/internal/rtc"
	"github.com/arjun-nair1090/callout/server/internal/stats"
	"github.com/arjun-nair1090/callout/server/internal/store"
	"github.com/arjun-nair1090/callout/server/internal/verdict"
)

// Starter starts a WebRTC probe session (implemented by *rtc.Server).
type Starter interface {
	Start(offer string, o rtc.StartOpts) (string, error)
}

// Store is the persistence the API needs (implemented by *store.Store).
type Store interface {
	InsertTest(context.Context, *store.Test) error
	GetTest(context.Context, string) (store.Test, error)
	MapCells(context.Context, store.Filter) ([]store.Cell, error)
	Peers(context.Context, store.Filter, string, string, string) (store.Agg, error)
	Heatmap(context.Context, store.Filter, string) ([]store.HourCell, error)
	AddEgress(context.Context, int64) error
	EgressThisMonth(context.Context) (int64, error)
}

// Deps are the API's collaborators and settings.
type Deps struct {
	RTC            Starter
	Store          Store
	Geo            geo.Lookup
	Hasher         *privacy.Hasher
	Limiter        *privacy.Limiter
	Loads          *load.Registry
	Slots          *load.Slots
	EgressCapBytes int64 // busy-line is skipped once this month's egress reaches it
	LoadDisabled   bool  // never run the busy-line phase
	TrustProxy     bool  // take the client IP from the first X-Forwarded-For value; the proxy must overwrite it
	AllowedOrigin  string
	Now            func() time.Time
}

const (
	maxStartBody = 64 << 10
	// bgTimeout bounds store writes made after the request has gone.
	bgTimeout = 10 * time.Second
	// peerWindow is how far back before a test its peers are taken from.
	peerWindow = 24 * time.Hour
	// storeCheckTimeout bounds the store check at test start.
	storeCheckTimeout = 3 * time.Second
	// egressBurstPercent is the share of the monthly egress cap the busy-line
	// may use ahead of the month's pace: at any moment the month's egress may
	// reach cap x (fraction of the UTC month gone) + 5% of cap. Without
	// pacing a burst of popularity could spend the month's budget in a day.
	egressBurstPercent = 5
)

// Client-facing error messages.
const (
	msgBadRequest  = "Invalid request"
	msgBadConnType = "Connection type must be wifi, cable or mobile"
	msgRateLimited = "Too many tests from your network. Try again in an hour."
	msgBusy        = "Callout is busy right now. Try again in a minute."
	msgStoreDown   = "Callout is having trouble saving results. Try again in a few minutes."
	msgBadOffer    = "Invalid connection offer"
	msgInternal    = "Something went wrong. Try again."
	msgNotFound    = "Test not found"
	msgBadWindow   = "Window must be 24h or 7d"
	msgBadState    = "Unknown state"
)

type handler struct {
	d       Deps
	mux     *http.ServeMux
	random  []byte        // incompressible download payload, repeated
	maxLoad time.Duration // per-request limit for load streams
}

// New returns the API handler.
func New(d Deps) http.Handler {
	if d.Now == nil {
		d.Now = time.Now
	}
	h := &handler{d: d, mux: http.NewServeMux(), random: randomBytes(randomSize), maxLoad: maxLoadDuration}
	h.mux.HandleFunc("POST /api/test/start", h.start)
	h.mux.HandleFunc("GET /api/load/down", h.down)
	h.mux.HandleFunc("POST /api/load/up", h.up)
	h.mux.HandleFunc("GET /api/tests/{id}", h.getTest)
	h.mux.HandleFunc("GET /api/map", h.mapCells)
	h.mux.HandleFunc("GET /api/heatmap", h.heatmap)
	h.mux.HandleFunc("OPTIONS /api/", h.preflight)
	h.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	return h
}

// ServeHTTP adds CORS headers to /api/ routes and recovers panics without
// net/http's default panic log, which includes the client address.
func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		if v == http.ErrAbortHandler {
			panic(v)
		}
		attrs := []any{"path", r.URL.Path}
		if re, ok := v.(runtime.Error); ok {
			attrs = append(attrs, "err", re.Error())
		}
		slog.Error("api: handler panic", attrs...)
		writeError(w, http.StatusInternalServerError, msgInternal)
	}()
	if strings.HasPrefix(r.URL.Path, "/api/") && h.d.AllowedOrigin != "" {
		w.Header().Set("Access-Control-Allow-Origin", h.d.AllowedOrigin)
	}
	h.mux.ServeHTTP(w, r)
}

func (h *handler) preflight(w http.ResponseWriter, _ *http.Request) {
	hd := w.Header()
	hd.Set("Access-Control-Allow-Methods", "GET, POST")
	hd.Set("Access-Control-Allow-Headers", "Content-Type")
	hd.Set("Access-Control-Max-Age", "86400")
	w.WriteHeader(http.StatusNoContent)
}

// ---- POST /api/test/start ----

type startRequest struct {
	SDP      string `json:"sdp"`
	ConnType string `json:"connType"`
	Load     bool   `json:"load"`
}

type startResponse struct {
	SDP       string `json:"sdp"`
	LoadToken string `json:"loadToken,omitempty"`
	LoadSkip  string `json:"loadSkip"`
}

func validConn(c string) bool { return c == "wifi" || c == "cable" || c == "mobile" }

func (h *handler) start(w http.ResponseWriter, r *http.Request) {
	var req startRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxStartBody)).Decode(&req); err != nil || req.SDP == "" {
		writeError(w, http.StatusBadRequest, msgBadRequest)
		return
	}
	if !validConn(req.ConnType) {
		writeError(w, http.StatusBadRequest, msgBadConnType)
		return
	}
	ip, ok := h.clientIP(r)
	if !ok {
		writeError(w, http.StatusBadRequest, msgBadRequest)
		return
	}
	// Reading this month's egress doubles as the store check: if the store
	// is down the result could never be saved, so fail now rather than
	// after a full test.
	checkCtx, cancel := context.WithTimeout(r.Context(), storeCheckTimeout)
	used, err := h.d.Store.EgressThisMonth(checkCtx)
	cancel()
	if err != nil {
		slog.Error("api: store check failed", "err", err)
		writeError(w, http.StatusServiceUnavailable, msgStoreDown)
		return
	}
	tester := h.d.Hasher.TesterID(ip)
	if !h.d.Limiter.Allow(tester) {
		writeError(w, http.StatusTooManyRequests, msgRateLimited)
		return
	}
	loc := h.d.Geo.Lookup(ip)
	if loc.ISP == "" {
		loc.ISP = store.UnknownISP
	}

	run := &testRun{h: h, connType: req.ConnType, loc: loc, tester: tester}
	skip := h.loadSkip(req.Load, used)
	if skip == "" {
		run.token, run.meter = h.d.Loads.New()
	}
	run.skip = skip

	answer, err := h.d.RTC.Start(req.SDP, rtc.StartOpts{
		Load:        run.meter != nil,
		BeforePhase: run.beforePhase,
		Ended:       run.ended,
		Done:        run.done,
	})
	if errors.Is(err, rtc.ErrBusy) {
		// Turned away because the server is full: that doesn't use the
		// tester's quota. Other failures do, so they can't be repeated
		// without limit.
		h.d.Limiter.Refund(tester)
	}
	// Start's error text is never logged or returned: it may carry client
	// candidate addresses.
	switch {
	case errors.Is(err, rtc.ErrBusy):
		writeError(w, http.StatusServiceUnavailable, msgBusy)
		return
	case errors.Is(err, rtc.ErrBadOffer):
		writeError(w, http.StatusBadRequest, msgBadOffer)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, msgInternal)
		return
	}
	writeJSON(w, http.StatusOK, startResponse{SDP: answer, LoadToken: run.token, LoadSkip: skip})
}

// loadSkip decides up front whether the busy-line phase may run, given
// this month's egress so far: "" if it may, otherwise the reason it is
// skipped.
func (h *handler) loadSkip(want bool, used int64) string {
	switch {
	case !want:
		return "off"
	case h.d.LoadDisabled:
		return "disabled"
	case used >= egressAllowance(h.d.EgressCapBytes, h.d.Now()):
		return "budget"
	}
	return ""
}

// egressAllowance is how much of capBytes this UTC month may have used by
// now: the cap paced over the month plus a burst of egressBurstPercent,
// never more than the cap.
func egressAllowance(capBytes int64, now time.Time) int64 {
	now = now.UTC()
	start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	frac := float64(now.Sub(start)) / float64(start.AddDate(0, 1, 0).Sub(start))
	paced := int64(float64(capBytes)*frac) + capBytes*egressBurstPercent/100
	return min(paced, capBytes)
}

// clientIP is the TCP peer, or behind a trusted proxy the first
// X-Forwarded-For value. Behind the proxy a missing or unparsable value is
// rejected: falling back to the proxy's own address would lump every such
// client into one tester.
func (h *handler) clientIP(r *http.Request) (netip.Addr, bool) {
	if h.d.TrustProxy {
		first, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ",")
		ip, err := netip.ParseAddr(strings.TrimSpace(first))
		if err != nil {
			return netip.Addr{}, false
		}
		return ip.Unmap(), true
	}
	if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return ap.Addr().Unmap(), true
	}
	if ip, err := netip.ParseAddr(r.RemoteAddr); err == nil {
		return ip.Unmap(), true
	}
	return netip.Addr{}, false
}

// testRun carries one test from start to storage. Its callbacks run on the
// probe session's goroutine; Ended may also run from rtc's teardown.
type testRun struct {
	h        *handler
	connType string
	loc      geo.Location
	tester   string
	token    string      // "" when the busy-line was skipped up front
	meter    *load.Meter // nil when the busy-line was skipped up front

	mu   sync.Mutex
	skip string
	slot bool // holds a load slot
	over bool // ended has run
}

func (t *testRun) beforePhase(name string) bool {
	if t.meter == nil {
		return true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.over {
		return false
	}
	if name == "download" && !t.slot {
		if !t.h.d.Slots.TryAcquire() {
			t.skip = "busy"
			return false
		}
		t.slot = true
	}
	t.meter.SetPhase(name)
	return true
}

// ended stops the load endpoints for this test, frees its slot and records
// the download bytes against the monthly egress budget.
func (t *testRun) ended() {
	if t.meter == nil {
		return
	}
	t.mu.Lock()
	if t.over {
		t.mu.Unlock()
		return
	}
	t.over = true
	t.meter.SetPhase("")
	slot := t.slot
	t.slot = false
	t.mu.Unlock()

	if slot {
		t.h.d.Slots.Release()
	}
	t.h.d.Loads.Remove(t.token)
	if n := t.meter.Bytes("download"); n > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), bgTimeout)
		defer cancel()
		if err := t.h.d.Store.AddEgress(ctx, n); err != nil {
			slog.Error("api: recording egress failed", "err", err)
		}
	}
}

// done stores the completed test and returns its ID.
func (t *testRun) done(res probe.Result) (string, error) {
	rec := store.Test{
		ConnType: t.connType,
		Country:  t.loc.Country,
		State:    t.loc.State,
		City:     t.loc.City,
		ISP:      t.loc.ISP,
		ASN:      t.loc.ASN,
		TesterID: t.tester,
		Summary:  res.Idle,
	}
	t.mu.Lock()
	skip := t.skip
	t.mu.Unlock()
	if t.meter != nil && res.Download != nil && res.Upload != nil {
		rec.Load = buildLoad(res.Idle, *res.Download, *res.Upload, t.meter)
	} else {
		if skip == "" {
			// The busy-line was allowed but didn't fully run.
			skip = "busy"
		}
		rec.LoadSkip = skip
	}

	ctx, cancel := context.WithTimeout(context.Background(), bgTimeout)
	defer cancel()
	if err := t.h.d.Store.InsertTest(ctx, &rec); err != nil {
		slog.Error("api: storing test failed", "err", err)
		return "", err
	}
	return rec.ID, nil
}

func buildLoad(idle, down, up stats.Summary, m *load.Meter) *store.Load {
	bloat := max(max(down.MedianMs, up.MedianMs)-idle.MedianMs, 0)
	return &store.Load{
		DownMedianMs: down.MedianMs,
		UpMedianMs:   up.MedianMs,
		DownLossPct:  down.LossPct,
		UpLossPct:    up.LossPct,
		BloatMs:      bloat,
		Grade:        stats.BloatGrade(bloat),
		DownMbps:     m.Mbps("download"),
		UpMbps:       m.Mbps("upload"),
	}
}

// ---- GET /api/tests/{id} ----

type loadJSON struct {
	DownMedianMs float64 `json:"downMedianMs"`
	UpMedianMs   float64 `json:"upMedianMs"`
	DownLossPct  float64 `json:"downLossPct"`
	UpLossPct    float64 `json:"upLossPct"`
	BloatMs      float64 `json:"bloatMs"`
	Grade        string  `json:"grade"`
	DownMbps     float64 `json:"downMbps"`
	UpMbps       float64 `json:"upMbps"`
}

type peerJSON struct {
	Enough   bool    `json:"enough"`
	Tests    int     `json:"tests"`
	LossPct  float64 `json:"lossPct"`
	MedianMs float64 `json:"medianMs"`
	JitterMs float64 `json:"jitterMs"`
}

type testJSON struct {
	ID        string          `json:"id"`
	CreatedAt time.Time       `json:"createdAt"`
	ConnType  string          `json:"connType"`
	ISP       string          `json:"isp"`
	State     string          `json:"state"`
	City      string          `json:"city"`
	Country   string          `json:"country"`
	OnMap     bool            `json:"onMap"`
	LossPct   float64         `json:"lossPct"`
	MedianMs  float64         `json:"medianMs"`
	P95Ms     float64         `json:"p95Ms"`
	JitterMs  float64         `json:"jitterMs"`
	Spikes    int             `json:"spikes"`
	Sent      int             `json:"sent"`
	Received  int             `json:"received"`
	Load      *loadJSON       `json:"load"`
	LoadSkip  string          `json:"loadSkip"`
	Peer      peerJSON        `json:"peer"`
	Verdict   verdict.Verdict `json:"verdict"`
}

func (h *handler) getTest(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := h.d.Store.GetTest(ctx, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, msgNotFound)
		return
	}
	if err != nil {
		slog.Error("api: reading test failed", "err", err)
		writeError(w, http.StatusInternalServerError, msgInternal)
		return
	}
	// Peers are the 24 h before the test, within its connection class, so a
	// shared result keeps the same comparison whenever it is opened.
	pf := store.Filter{Since: t.CreatedAt.Add(-peerWindow), Until: t.CreatedAt, ConnType: store.ConnClass(t.ConnType)}
	peer, err := h.d.Store.Peers(ctx, pf, t.State, t.ISP, t.ID)
	if err != nil {
		slog.Error("api: reading peers failed", "err", err)
		writeError(w, http.StatusInternalServerError, msgInternal)
		return
	}

	out := testJSON{
		ID: t.ID, CreatedAt: t.CreatedAt, ConnType: t.ConnType,
		ISP: t.ISP, State: t.State, City: t.City, Country: t.Country,
		OnMap:   t.Country == "IN" && t.State != "",
		LossPct: t.LossPct, MedianMs: t.MedianMs, P95Ms: t.P95Ms, JitterMs: t.JitterMs,
		Spikes: t.Spikes, Sent: t.Sent, Received: t.Received,
		LoadSkip: t.LoadSkip,
		Peer:     peerJSON{Enough: peer.Enough, Tests: peer.Tests, LossPct: peer.LossPct, MedianMs: peer.MedianMs, JitterMs: peer.JitterMs},
		Verdict:  verdict.For(t, peer),
	}
	if l := t.Load; l != nil {
		out.Load = &loadJSON{DownMedianMs: l.DownMedianMs, UpMedianMs: l.UpMedianMs, DownLossPct: l.DownLossPct,
			UpLossPct: l.UpLossPct, BloatMs: l.BloatMs, Grade: l.Grade, DownMbps: l.DownMbps, UpMbps: l.UpMbps}
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- GET /api/map and /api/heatmap ----

// filter parses window (24h | 7d, default 24h) and conn ("" | wifi | cable | mobile).
func (h *handler) filter(r *http.Request) (store.Filter, string, string) {
	q := r.URL.Query()
	window := q.Get("window")
	var span time.Duration
	switch window {
	case "", "24h":
		window, span = "24h", 24*time.Hour
	case "7d":
		span = 7 * 24 * time.Hour
	default:
		return store.Filter{}, "", msgBadWindow
	}
	conn := q.Get("conn")
	if conn != "" && !validConn(conn) {
		return store.Filter{}, "", msgBadConnType
	}
	return store.Filter{Since: h.d.Now().Add(-span), ConnType: conn}, window, ""
}

type cellJSON struct {
	State       string  `json:"state"`
	ISP         string  `json:"isp"`
	Tests       int     `json:"tests"`
	Testers     int     `json:"testers"`
	Enough      bool    `json:"enough"`
	LossPct     float64 `json:"lossPct"`
	MedianMs    float64 `json:"medianMs"`
	JitterMs    float64 `json:"jitterMs"`
	LoadTests   int     `json:"loadTests"`
	BloatEnough bool    `json:"bloatEnough"`
	BloatMs     float64 `json:"bloatMs"`
}

type mapJSON struct {
	Window      string     `json:"window"`
	GeneratedAt time.Time  `json:"generatedAt"`
	Cells       []cellJSON `json:"cells"`
}

func (h *handler) mapCells(w http.ResponseWriter, r *http.Request) {
	f, window, msg := h.filter(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	cells, err := h.d.Store.MapCells(r.Context(), f)
	if err != nil {
		slog.Error("api: reading map failed", "err", err)
		writeError(w, http.StatusInternalServerError, msgInternal)
		return
	}
	out := mapJSON{Window: window, GeneratedAt: h.d.Now().UTC(), Cells: make([]cellJSON, 0, len(cells))}
	for _, c := range cells {
		out.Cells = append(out.Cells, cellJSON{State: c.State, ISP: c.ISP, Tests: c.Tests, Testers: c.Testers,
			Enough: c.Enough, LossPct: c.LossPct, MedianMs: c.MedianMs, JitterMs: c.JitterMs,
			LoadTests: c.LoadTests, BloatEnough: c.BloatEnough, BloatMs: c.BloatMs})
	}
	writeJSON(w, http.StatusOK, out)
}

type hourJSON struct {
	ISP         string  `json:"isp"`
	Hour        int     `json:"hour"`
	Tests       int     `json:"tests"`
	Enough      bool    `json:"enough"`
	LossPct     float64 `json:"lossPct"`
	MedianMs    float64 `json:"medianMs"`
	LoadTests   int     `json:"loadTests"`
	BloatEnough bool    `json:"bloatEnough"`
	BloatMs     float64 `json:"bloatMs"`
}

type heatmapJSON struct {
	State string     `json:"state"`
	Rows  []hourJSON `json:"rows"`
}

func (h *handler) heatmap(w http.ResponseWriter, r *http.Request) {
	state := r.URL.Query().Get("state")
	if state == "" || geo.CanonicalState(state) != state {
		writeError(w, http.StatusBadRequest, msgBadState)
		return
	}
	f, _, msg := h.filter(r)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	hours, err := h.d.Store.Heatmap(r.Context(), f, state)
	if err != nil {
		slog.Error("api: reading heatmap failed", "err", err)
		writeError(w, http.StatusInternalServerError, msgInternal)
		return
	}
	out := heatmapJSON{State: state, Rows: make([]hourJSON, 0, len(hours))}
	for _, c := range hours {
		out.Rows = append(out.Rows, hourJSON{ISP: c.ISP, Hour: c.Hour, Tests: c.Tests, Enough: c.Enough,
			LossPct: c.LossPct, MedianMs: c.MedianMs, LoadTests: c.LoadTests, BloatEnough: c.BloatEnough, BloatMs: c.BloatMs})
	}
	writeJSON(w, http.StatusOK, out)
}

// ---- helpers ----

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func randomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("api: crypto/rand failed: " + err.Error())
	}
	return b
}
