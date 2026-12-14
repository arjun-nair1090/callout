package api

import (
	"net/http"
	"time"

	"github.com/arjun-nair1090/callout/server/internal/load"
)

const (
	randomSize      = 1 << 20  // the download payload, generated once
	chunkSize       = 64 << 10 // write/flush and read granularity
	maxLoadDuration = 12 * time.Second
)

// noStore keeps load responses out of caches and away from proxies that
// would compress or otherwise transform them.
const noStore = "no-store, no-transform"

const (
	msgBadToken      = "Invalid load token"
	msgPhaseInactive = "This load phase is not active"
)

// acquire finds the test for the request's token and reserves a stream in
// dir. On failure it has written the error response.
func (h *handler) acquire(w http.ResponseWriter, r *http.Request, dir string) (*load.Meter, func(), bool) {
	m, ok := h.d.Loads.Get(r.URL.Query().Get("token"))
	if !ok {
		writeError(w, http.StatusForbidden, msgBadToken)
		return nil, nil, false
	}
	release, ok := m.Acquire(dir)
	if !ok {
		writeError(w, http.StatusConflict, msgPhaseInactive)
		return nil, nil, false
	}
	return m, release, true
}

// down streams incompressible bytes while the test is in its download phase,
// for at most maxLoad.
func (h *handler) down(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		// A HEAD response would discard the body while the meter counted it.
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, msgBadRequest)
		return
	}
	m, release, ok := h.acquire(w, r, "download")
	if !ok {
		return
	}
	defer release()

	hd := w.Header()
	hd.Set("Content-Type", "application/octet-stream")
	hd.Set("Cache-Control", noStore)
	w.WriteHeader(http.StatusOK)

	deadline := time.Now().Add(h.maxLoad)
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(deadline) // a stalled client can't hold the stream longer
	ctx := r.Context()
	for off := 0; ctx.Err() == nil && time.Now().Before(deadline) && m.Phase() == "download"; off = (off + chunkSize) % len(h.random) {
		n, err := w.Write(h.random[off : off+chunkSize])
		m.Add("download", int64(n))
		if err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

// up reads and discards the request body while the test is in its upload
// phase, for at most maxLoad, and reports the bytes read.
func (h *handler) up(w http.ResponseWriter, r *http.Request) {
	m, release, ok := h.acquire(w, r, "upload")
	if !ok {
		return
	}
	defer release()

	deadline := time.Now().Add(h.maxLoad)
	_ = http.NewResponseController(w).SetReadDeadline(deadline)
	ctx := r.Context()
	buf := make([]byte, chunkSize)
	var total int64
	for ctx.Err() == nil && time.Now().Before(deadline) && m.Phase() == "upload" {
		n, err := r.Body.Read(buf)
		total += int64(n)
		m.Add("upload", int64(n))
		if err != nil {
			break
		}
	}
	w.Header().Set("Cache-Control", noStore)
	writeJSON(w, http.StatusOK, map[string]int64{"bytes": total})
}
