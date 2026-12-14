// Package store persists test results in Postgres and serves the thresholded
// aggregates shown on the public map.
package store

import (
	"context"
	"crypto/rand"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arjun-nair1090/callout/server/internal/stats"
)

// A map cell is published only with at least MinTests tests from at least
// MinTesters distinct testers.
const MinTests, MinTesters = 5, 3

var ErrNotFound = errors.New("store: not found")

//go:embed migrations/*.sql
var migrationFS embed.FS

type Load struct {
	DownMedianMs, UpMedianMs, DownLossPct, UpLossPct, BloatMs, DownMbps, UpMbps float64
	Grade                                                                       string
}

type Test struct {
	ID, ConnType, Country, State, City, ISP, TesterID string
	ASN                                               uint32
	CreatedAt                                         time.Time
	stats.Summary                                            // idle phase
	Load                                              *Load  // nil when the busy-line phase didn't run
	LoadSkip                                          string // "" (ran) | "off" | "busy" | "budget" | "disabled"
}

// UnknownISP is the ISP name stored when the ASN lookup finds nothing. Such
// tests count towards state totals but form no ISP cell or peer group.
const UnknownISP = "Unknown ISP"

// HasPeerGroup reports whether tests on isp can be compared with each other.
func HasPeerGroup(isp string) bool { return isp != "" && isp != UnknownISP }

// ConnFixed is the Filter.ConnType that matches fixed lines: Wi-Fi and cable.
const ConnFixed = "fixed"

// ConnClass is the connection class a test is compared within: "mobile",
// or ConnFixed for Wi-Fi and cable. Mobile data and home broadband on the
// same ISP (Jio 4G and JioFiber share an ASN) behave too differently to
// compare.
func ConnClass(connType string) string {
	if connType == "mobile" {
		return "mobile"
	}
	return ConnFixed
}

type Filter struct {
	Since    time.Time
	Until    time.Time // inclusive; zero = no upper bound
	ConnType string    // "" = all, "wifi" | "cable" | "mobile", or ConnFixed
}

// args are the values for aggWhere's $1-$3.
func (f Filter) args(extra ...any) []any {
	var until any
	if !f.Until.IsZero() {
		until = f.Until
	}
	return append([]any{f.Since, until, f.ConnType}, extra...)
}

type Agg struct {
	Tests, Testers              int
	Enough                      bool
	LossPct, MedianMs, JitterMs float64
	LoadTests, LoadTesters      int
	BloatEnough                 bool
	BloatMs                     float64
}

type Cell struct {
	State, ISP string // ISP "" = whole-state total
	Agg
}

type HourCell struct {
	ISP  string
	Hour int // 0-23, IST
	Agg
}

type Store struct {
	pool *pgxpool.Pool
}

// Open connects and applies any pending migrations.
func Open(ctx context.Context, url string) (*Store, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("store: connect: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("store: ping: %w", err)
	}
	s := &Store{pool: pool}
	if err := s.migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) migrate(ctx context.Context) error {
	entries, err := fs.ReadDir(migrationFS, "migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	defer tx.Rollback(ctx)

	// The lock serialises concurrent starts; it is released at commit.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('callout_schema_migrations'))`); err != nil {
		return fmt.Errorf("store: migrate lock: %w", err)
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY)`); err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	for _, name := range names {
		var done bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, name).Scan(&done); err != nil {
			return fmt.Errorf("store: migrate: %w", err)
		}
		if done {
			continue
		}
		sqlText, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sqlText)); err != nil {
			return fmt.Errorf("store: migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, name); err != nil {
			return fmt.Errorf("store: migrate: %w", err)
		}
	}
	return tx.Commit(ctx)
}

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func newID() (string, error) {
	const n = 10
	out := make([]byte, n)
	max := big.NewInt(int64(len(base62)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = base62[v.Int64()]
	}
	return string(out), nil
}

// InsertTest stores t, setting t.ID and t.CreatedAt.
func (s *Store) InsertTest(ctx context.Context, t *Test) error {
	id, err := newID()
	if err != nil {
		return fmt.Errorf("store: id: %w", err)
	}
	var created time.Time
	err = s.pool.QueryRow(ctx, insertSQL(`now()`), insertArgs(id, t)...).Scan(&created)
	if err != nil {
		return fmt.Errorf("store: insert: %w", err)
	}
	t.ID = id
	t.CreatedAt = created.UTC()
	return nil
}

// insertSQL builds the INSERT; createdExpr is a SQL expression for created_at.
func insertSQL(createdExpr string) string {
	return `INSERT INTO tests (id, conn_type, country, state, city, isp, asn, tester_id,
		sent, received, loss_pct, median_ms, p95_ms, jitter_ms, spikes,
		has_load, load_down_median_ms, load_up_median_ms, load_down_loss_pct, load_up_loss_pct,
		load_bloat_ms, load_down_mbps, load_up_mbps, load_grade, load_skip, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,` +
		createdExpr + `) RETURNING created_at`
}

func insertArgs(id string, t *Test) []any {
	var ld, lu, dl, ul, bl, dm, um *float64
	var grade *string
	if l := t.Load; l != nil {
		ld, lu, dl, ul, bl, dm, um = &l.DownMedianMs, &l.UpMedianMs, &l.DownLossPct, &l.UpLossPct, &l.BloatMs, &l.DownMbps, &l.UpMbps
		grade = &l.Grade
	}
	return []any{id, t.ConnType, t.Country, t.State, t.City, t.ISP, int64(t.ASN), t.TesterID,
		t.Sent, t.Received, t.LossPct, t.MedianMs, t.P95Ms, t.JitterMs, t.Spikes,
		t.Load != nil, ld, lu, dl, ul, bl, dm, um, grade, t.LoadSkip}
}

// GetTest returns the stored test, or ErrNotFound.
func (s *Store) GetTest(ctx context.Context, id string) (Test, error) {
	var t Test
	var asn int64
	var hasLoad bool
	var ld, lu, dl, ul, bl, dm, um *float64
	var grade *string
	err := s.pool.QueryRow(ctx, `SELECT id, created_at, conn_type, country, state, city, isp, asn, tester_id,
		sent, received, loss_pct, median_ms, p95_ms, jitter_ms, spikes,
		has_load, load_down_median_ms, load_up_median_ms, load_down_loss_pct, load_up_loss_pct,
		load_bloat_ms, load_down_mbps, load_up_mbps, load_grade, load_skip
		FROM tests WHERE id = $1`, id).Scan(
		&t.ID, &t.CreatedAt, &t.ConnType, &t.Country, &t.State, &t.City, &t.ISP, &asn, &t.TesterID,
		&t.Sent, &t.Received, &t.LossPct, &t.MedianMs, &t.P95Ms, &t.JitterMs, &t.Spikes,
		&hasLoad, &ld, &lu, &dl, &ul, &bl, &dm, &um, &grade, &t.LoadSkip)
	if errors.Is(err, pgx.ErrNoRows) {
		return Test{}, ErrNotFound
	}
	if err != nil {
		return Test{}, fmt.Errorf("store: get: %w", err)
	}
	t.ASN = uint32(asn)
	t.CreatedAt = t.CreatedAt.UTC()
	if hasLoad {
		t.Load = &Load{DownMedianMs: deref(ld), UpMedianMs: deref(lu), DownLossPct: deref(dl), UpLossPct: deref(ul),
			BloatMs: deref(bl), DownMbps: deref(dm), UpMbps: deref(um)}
		if grade != nil {
			t.Load.Grade = *grade
		}
	}
	return t, nil
}

func deref(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// aggColumns are the aggregate select-list columns shared by every query;
// they scan into aggScan. Testers are distinct (IST date, tester_id) pairs.
const aggColumns = `count(*),
	count(DISTINCT ((created_at AT TIME ZONE 'Asia/Kolkata')::date, tester_id)),
	coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY loss_pct), 0),
	coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY median_ms), 0),
	coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY jitter_ms), 0),
	count(*) FILTER (WHERE has_load),
	count(DISTINCT ((created_at AT TIME ZONE 'Asia/Kolkata')::date, tester_id)) FILTER (WHERE has_load),
	coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY load_bloat_ms) FILTER (WHERE has_load), 0)`

// aggWhere is the common predicate; $1 = since, $2 = until (NULL = no upper
// bound), $3 = conn type or class ("" = all). Further parameters start at $4.
const aggWhere = `country = 'IN' AND state <> '' AND created_at >= $1
	AND ($2::timestamptz IS NULL OR created_at <= $2)
	AND ($3 = '' OR conn_type = $3 OR ($3 = '` + ConnFixed + `' AND conn_type IN ('wifi', 'cable')))`

func scanAgg(row pgx.Row, dest ...any) (Agg, error) {
	var a Agg
	all := append(dest, &a.Tests, &a.Testers, &a.LossPct, &a.MedianMs, &a.JitterMs,
		&a.LoadTests, &a.LoadTesters, &a.BloatMs)
	if err := row.Scan(all...); err != nil {
		return Agg{}, err
	}
	a.finish()
	return a, nil
}

// finish applies the publication thresholds and zeroes medians that fall short.
func (a *Agg) finish() {
	a.Enough = a.Tests >= MinTests && a.Testers >= MinTesters
	a.BloatEnough = a.LoadTests >= MinTests && a.LoadTesters >= MinTesters
	if !a.Enough {
		a.LossPct, a.MedianMs, a.JitterMs = 0, 0, 0
	}
	if !a.BloatEnough {
		a.BloatMs = 0
	}
}

// MapCells returns per state x ISP aggregates plus a per-state total (ISP "").
// Tests without a known ISP count only towards the state total.
func (s *Store) MapCells(ctx context.Context, f Filter) ([]Cell, error) {
	rows, err := s.pool.Query(ctx, `SELECT state, isp, GROUPING(isp) AS total, `+aggColumns+`
		FROM tests WHERE `+aggWhere+`
		GROUP BY GROUPING SETS ((state, isp), (state))
		HAVING GROUPING(isp) = 1 OR (isp <> '' AND isp <> $4)
		ORDER BY state, GROUPING(isp) DESC, isp`, f.args(UnknownISP)...)
	if err != nil {
		return nil, fmt.Errorf("store: map cells: %w", err)
	}
	defer rows.Close()
	var out []Cell
	for rows.Next() {
		var c Cell
		var isp *string
		var total int
		a, err := scanAgg(rows, &c.State, &isp, &total)
		if err != nil {
			return nil, fmt.Errorf("store: map cells: %w", err)
		}
		c.Agg = a
		if total == 0 && isp != nil {
			c.ISP = *isp
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// Peers aggregates the other tests from the same state and ISP that match f.
// An unknown ISP has no peer group: the result is the zero Agg.
func (s *Store) Peers(ctx context.Context, f Filter, state, isp, excludeID string) (Agg, error) {
	if !HasPeerGroup(isp) {
		return Agg{}, nil
	}
	a, err := scanAgg(s.pool.QueryRow(ctx, `SELECT `+aggColumns+`
		FROM tests WHERE `+aggWhere+` AND state = $4 AND isp = $5 AND id <> $6`,
		f.args(state, isp, excludeID)...))
	if err != nil {
		return Agg{}, fmt.Errorf("store: peers: %w", err)
	}
	return a, nil
}

// Heatmap aggregates a state by ISP and IST hour of day, leaving out tests
// without a known ISP.
func (s *Store) Heatmap(ctx context.Context, f Filter, state string) ([]HourCell, error) {
	rows, err := s.pool.Query(ctx, `SELECT isp, extract(hour FROM created_at AT TIME ZONE 'Asia/Kolkata')::int, `+aggColumns+`
		FROM tests WHERE `+aggWhere+` AND state = $4 AND isp <> '' AND isp <> $5
		GROUP BY isp, 2 ORDER BY isp, 2`, f.args(state, UnknownISP)...)
	if err != nil {
		return nil, fmt.Errorf("store: heatmap: %w", err)
	}
	defer rows.Close()
	var out []HourCell
	for rows.Next() {
		var h HourCell
		a, err := scanAgg(rows, &h.ISP, &h.Hour)
		if err != nil {
			return nil, fmt.Errorf("store: heatmap: %w", err)
		}
		h.Agg = a
		out = append(out, h)
	}
	return out, rows.Err()
}

// AddEgress adds bytes to the current UTC month's counter.
func (s *Store) AddEgress(ctx context.Context, bytes int64) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO egress_monthly (month, bytes)
		VALUES (date_trunc('month', now() AT TIME ZONE 'UTC')::date, $1)
		ON CONFLICT (month) DO UPDATE SET bytes = egress_monthly.bytes + EXCLUDED.bytes`, bytes)
	if err != nil {
		return fmt.Errorf("store: add egress: %w", err)
	}
	return nil
}

// EgressThisMonth returns bytes recorded for the current UTC month.
func (s *Store) EgressThisMonth(ctx context.Context) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `SELECT coalesce(sum(bytes), 0)::bigint FROM egress_monthly
		WHERE month = date_trunc('month', now() AT TIME ZONE 'UTC')::date`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: egress: %w", err)
	}
	return n, nil
}
