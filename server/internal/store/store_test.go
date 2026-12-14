package store

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/arjun-nair1090/callout/server/internal/stats"
)

// These tests share one database and must not run in parallel.

func openTestStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("CALLOUT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("CALLOUT_TEST_DATABASE_URL not set")
	}
	s, err := Open(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if _, err := s.pool.Exec(context.Background(), `TRUNCATE tests, egress_monthly`); err != nil {
		t.Fatal(err)
	}
	return s
}

// insertAt stores a test with an explicit created_at (tests only).
func insertAt(t *testing.T, s *Store, tt Test, at time.Time) string {
	t.Helper()
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	args := append(insertArgs(id, &tt), at)
	if _, err := s.pool.Exec(context.Background(), insertSQL(`$26`), args...); err != nil {
		t.Fatal(err)
	}
	return id
}

func mk(tester string, loss float64) Test {
	return Test{ConnType: "wifi", Country: "IN", State: "Karnataka", City: "Bengaluru", ISP: "Jio",
		ASN: 55836, TesterID: tester, Summary: stats.Summary{Sent: 600, Received: 590, LossPct: loss, MedianMs: 20 + loss, P95Ms: 40, JitterMs: 2, Spikes: 1}}
}

func ago(d time.Duration) time.Time { return time.Now().Add(-d) }

func findCell(cells []Cell, state, isp string) (Cell, bool) {
	for _, c := range cells {
		if c.State == state && c.ISP == isp {
			return c, true
		}
	}
	return Cell{}, false
}

func TestInsertGetRoundTrip(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	plain := mk("t1", 1.5)
	plain.LoadSkip = "off"
	withLoad := mk("t2", 0.5)
	withLoad.Load = &Load{DownMedianMs: 50, UpMedianMs: 60, DownLossPct: 1, UpLossPct: 2, BloatMs: 35, DownMbps: 90.5, UpMbps: 20.25, Grade: "B"}

	for _, in := range []*Test{&plain, &withLoad} {
		if err := s.InsertTest(ctx, in); err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`^[0-9A-Za-z]{10}$`).MatchString(in.ID) {
			t.Fatalf("bad id %q", in.ID)
		}
		if in.CreatedAt.IsZero() || in.CreatedAt.Location() != time.UTC {
			t.Fatalf("CreatedAt not set to UTC: %v", in.CreatedAt)
		}
		got, err := s.GetTest(ctx, in.ID)
		if err != nil {
			t.Fatal(err)
		}
		if (got.Load == nil) != (in.Load == nil) {
			t.Fatalf("Load nil mismatch: %v vs %v", got.Load, in.Load)
		}
		if in.Load != nil && *got.Load != *in.Load {
			t.Fatalf("load: got %+v want %+v", *got.Load, *in.Load)
		}
		got.Load, in.Load = nil, nil
		if !got.CreatedAt.Equal(in.CreatedAt) {
			t.Fatalf("created_at: %v vs %v", got.CreatedAt, in.CreatedAt)
		}
		got.CreatedAt, in.CreatedAt = time.Time{}, time.Time{}
		if got != *in {
			t.Fatalf("got %+v want %+v", got, *in)
		}
	}
	if _, err := s.GetTest(ctx, "nope"); err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestThresholdNotEnough(t *testing.T) {
	s := openTestStore(t)
	for i := 0; i < 5; i++ {
		insertAt(t, s, mk(fmt.Sprintf("t%d", i%2), float64(i)), ago(time.Hour))
	}
	cells, err := s.MapCells(context.Background(), Filter{Since: ago(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := findCell(cells, "Karnataka", "Jio")
	if !ok {
		t.Fatal("cell missing")
	}
	if c.Tests != 5 || c.Testers != 2 || c.Enough || c.LossPct != 0 || c.MedianMs != 0 {
		t.Fatalf("got %+v", c)
	}
}

func TestThresholdEnough(t *testing.T) {
	s := openTestStore(t)
	for i := 0; i < 5; i++ {
		insertAt(t, s, mk(fmt.Sprintf("t%d", i%3), float64(i)), ago(time.Hour))
	}
	cells, err := s.MapCells(context.Background(), Filter{Since: ago(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	c, ok := findCell(cells, "Karnataka", "Jio")
	if !ok || !c.Enough || c.LossPct != 2 || c.Tests != 5 || c.Testers != 3 {
		t.Fatalf("got %+v ok=%v", c, ok)
	}
	if tot, ok := findCell(cells, "Karnataka", ""); !ok || !tot.Enough || tot.Tests != 5 {
		t.Fatalf("state total: %+v ok=%v", tot, ok)
	}
}

func TestBloatOnlyCountsLoadTests(t *testing.T) {
	s := openTestStore(t)
	f := Filter{Since: ago(24 * time.Hour)}
	// 3 load tests from testers t0,t1 only; 3 non-load tests from t2..t4.
	for i := 0; i < 6; i++ {
		tt := mk(fmt.Sprintf("t%d", i), 1)
		if i < 3 {
			tt.Load = &Load{BloatMs: float64(10 * (i + 1)), Grade: "A"}
			tt.TesterID = fmt.Sprintf("t%d", i%2)
		}
		insertAt(t, s, tt, ago(time.Hour))
	}
	c := cellOf(t, s, f)
	if !c.Enough || c.Tests != 6 || c.Testers != 5 || c.LoadTests != 3 || c.LoadTesters != 2 || c.BloatEnough || c.BloatMs != 0 {
		t.Fatalf("got %+v", c)
	}

	if _, err := s.pool.Exec(context.Background(), `TRUNCATE tests`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		tt := mk(fmt.Sprintf("t%d", i%3), 1)
		tt.Load = &Load{BloatMs: float64(10 * (i + 1)), Grade: "A"}
		insertAt(t, s, tt, ago(time.Hour))
	}
	c = cellOf(t, s, f)
	if !c.BloatEnough || c.BloatMs != 30 || c.LoadTests != 5 || c.LoadTesters != 3 {
		t.Fatalf("got %+v", c)
	}
}

func cellOf(t *testing.T, s *Store, f Filter) Cell {
	t.Helper()
	cells, err := s.MapCells(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	c, ok := findCell(cells, "Karnataka", "Jio")
	if !ok {
		t.Fatal("cell missing")
	}
	return c
}

func TestSameTesterDifferentDaysCountsTwice(t *testing.T) {
	s := openTestStore(t)
	insertAt(t, s, mk("same", 1), ago(time.Hour))
	insertAt(t, s, mk("same", 1), ago(time.Hour))
	insertAt(t, s, mk("same", 1), ago(49*time.Hour))
	c := cellOf(t, s, Filter{Since: ago(100 * time.Hour)})
	if c.Tests != 3 || c.Testers != 2 {
		t.Fatalf("got %+v", c)
	}
}

func TestMapCellsExcludesUnknownStateAndForeign(t *testing.T) {
	s := openTestStore(t)
	for i := 0; i < 6; i++ {
		a := mk(fmt.Sprintf("a%d", i), 1)
		a.State = ""
		b := mk(fmt.Sprintf("b%d", i), 1)
		b.Country = "US"
		insertAt(t, s, a, ago(time.Hour))
		insertAt(t, s, b, ago(time.Hour))
	}
	cells, err := s.MapCells(context.Background(), Filter{Since: ago(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(cells) != 0 {
		t.Fatalf("want no cells, got %+v", cells)
	}
}

func TestFilterConnTypeAndSince(t *testing.T) {
	s := openTestStore(t)
	insertAt(t, s, mk("a", 1), ago(time.Hour))
	m := mk("b", 1)
	m.ConnType = "mobile"
	insertAt(t, s, m, ago(time.Hour))
	insertAt(t, s, mk("c", 1), ago(72*time.Hour))

	if c := cellOf(t, s, Filter{Since: ago(24 * time.Hour)}); c.Tests != 2 {
		t.Fatalf("since: %+v", c)
	}
	if c := cellOf(t, s, Filter{Since: ago(24 * time.Hour), ConnType: "mobile"}); c.Tests != 1 {
		t.Fatalf("mobile: %+v", c)
	}
	if c := cellOf(t, s, Filter{Since: ago(100 * time.Hour), ConnType: "wifi"}); c.Tests != 2 {
		t.Fatalf("wifi: %+v", c)
	}
}

func TestPeersExcludesSelf(t *testing.T) {
	s := openTestStore(t)
	var first string
	for i := 0; i < 6; i++ {
		id := insertAt(t, s, mk(fmt.Sprintf("t%d", i), 1), ago(time.Hour))
		if i == 0 {
			first = id
		}
	}
	a, err := s.Peers(context.Background(), Filter{Since: ago(24 * time.Hour)}, "Karnataka", "Jio", first)
	if err != nil {
		t.Fatal(err)
	}
	if a.Tests != 5 || !a.Enough {
		t.Fatalf("got %+v", a)
	}
}

func TestHeatmapISTHour(t *testing.T) {
	s := openTestStore(t)
	// 18:45Z is 00:15 IST the next day: a +5:00 offset would give hour 23.
	at := time.Date(2026, 12, 10, 18, 45, 0, 0, time.UTC)
	insertAt(t, s, mk("a", 1), at)
	hs, err := s.Heatmap(context.Background(), Filter{Since: at.Add(-time.Hour)}, "Karnataka")
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) != 1 || hs[0].Hour != 0 || hs[0].ISP != "Jio" || hs[0].Tests != 1 {
		t.Fatalf("got %+v", hs)
	}
}

func TestEgressMonthly(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	if _, err := s.pool.Exec(ctx, `INSERT INTO egress_monthly (month, bytes)
		VALUES ((date_trunc('month', now() AT TIME ZONE 'UTC') - interval '1 month')::date, 999)`); err != nil {
		t.Fatal(err)
	}
	if n, err := s.EgressThisMonth(ctx); err != nil || n != 0 {
		t.Fatalf("want 0, got %d, %v", n, err)
	}
	for _, b := range []int64{100, 50} {
		if err := s.AddEgress(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.EgressThisMonth(ctx); err != nil || n != 150 {
		t.Fatalf("got %d, %v", n, err)
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	s := openTestStore(t)
	s2, err := Open(context.Background(), os.Getenv("CALLOUT_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	s2.Close()
	_ = s
}

func TestTooFewTestsNotEnough(t *testing.T) {
	s := openTestStore(t)
	for i := 0; i < 4; i++ {
		insertAt(t, s, mk(fmt.Sprintf("t%d", i), float64(i)), ago(time.Hour))
	}
	c := cellOf(t, s, Filter{Since: ago(24 * time.Hour)})
	if c.Tests != 4 || c.Testers != 4 || c.Enough || c.LossPct != 0 || c.MedianMs != 0 || c.JitterMs != 0 {
		t.Fatalf("got %+v", c)
	}
}

func TestBloatNeedsDistinctLoadTesters(t *testing.T) {
	s := openTestStore(t)
	// 5 load tests from only 2 testers, plus non-load tests from 3 other testers.
	for i := 0; i < 5; i++ {
		tt := mk(fmt.Sprintf("l%d", i%2), 1)
		tt.Load = &Load{BloatMs: 40, Grade: "B"}
		insertAt(t, s, tt, ago(time.Hour))
	}
	for i := 0; i < 3; i++ {
		insertAt(t, s, mk(fmt.Sprintf("n%d", i), 1), ago(time.Hour))
	}
	c := cellOf(t, s, Filter{Since: ago(24 * time.Hour)})
	if !c.Enough || c.Testers != 5 || c.LoadTests != 5 || c.LoadTesters != 2 || c.BloatEnough || c.BloatMs != 0 {
		t.Fatalf("got %+v", c)
	}
}

func TestTesterCountUsesISTDate(t *testing.T) {
	s := openTestStore(t)
	// Same UTC day, but 18:45Z is already the next IST date.
	day := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	insertAt(t, s, mk("same", 1), day.Add(18*time.Hour))
	insertAt(t, s, mk("same", 1), day.Add(18*time.Hour+45*time.Minute))
	c := cellOf(t, s, Filter{Since: day})
	if c.Tests != 2 || c.Testers != 2 {
		t.Fatalf("got %+v", c)
	}
}

func TestNoISPFeedsStateTotalOnly(t *testing.T) {
	s := openTestStore(t)
	for i := 0; i < 5; i++ {
		tt := mk(fmt.Sprintf("t%d", i%3), 1)
		tt.ISP = ""
		insertAt(t, s, tt, ago(time.Hour))
	}
	f := Filter{Since: ago(24 * time.Hour)}
	cells, err := s.MapCells(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(cells) != 1 || cells[0].State != "Karnataka" || cells[0].ISP != "" || cells[0].Tests != 5 || !cells[0].Enough {
		t.Fatalf("got %+v", cells)
	}
	a, err := s.Peers(context.Background(), f, "Karnataka", "", "x")
	if err != nil || a.Tests != 0 || a.Enough {
		t.Fatalf("peers: %+v %v", a, err)
	}
}

func TestHasLoadCheckConstraint(t *testing.T) {
	s := openTestStore(t)
	_, err := s.pool.Exec(context.Background(), `INSERT INTO tests (id, conn_type, country, state, city, isp, asn, tester_id,
		sent, received, loss_pct, median_ms, p95_ms, jitter_ms, spikes, has_load, load_bloat_ms)
		VALUES ('x','wifi','IN','S','C','I',1,'t',1,1,0,0,0,0,0,false,5)`)
	if err == nil {
		t.Fatal("expected check violation")
	}
}

func TestBloatNeedsEnoughLoadTests(t *testing.T) {
	s := openTestStore(t)
	// 4 load tests from 3 distinct testers, plus non-load tests so Enough holds.
	for i, id := range []string{"t0", "t1", "t2", "t0"} {
		tt := mk(id, 1)
		tt.Load = &Load{BloatMs: float64(10 * (i + 1)), Grade: "A"}
		insertAt(t, s, tt, ago(time.Hour))
	}
	for i := 0; i < 2; i++ {
		insertAt(t, s, mk(fmt.Sprintf("n%d", i), 1), ago(time.Hour))
	}
	c := cellOf(t, s, Filter{Since: ago(24 * time.Hour)})
	if !c.Enough || c.LoadTests != 4 || c.LoadTesters != 3 || c.BloatEnough || c.BloatMs != 0 {
		t.Fatalf("got %+v", c)
	}
}

func TestHasLoadRequiresAllLoadColumns(t *testing.T) {
	s := openTestStore(t)
	_, err := s.pool.Exec(context.Background(), `INSERT INTO tests (id, conn_type, country, state, city, isp, asn, tester_id,
		sent, received, loss_pct, median_ms, p95_ms, jitter_ms, spikes, has_load, load_bloat_ms)
		VALUES ('y','wifi','IN','S','C','I',1,'t',1,1,0,0,0,0,0,true,5)`)
	if err == nil {
		t.Fatal("expected check violation")
	}
}

func TestFilterConnClassFixed(t *testing.T) {
	s := openTestStore(t)
	for _, c := range []string{"wifi", "cable", "mobile"} {
		tt := mk("t-"+c, 1)
		tt.ConnType = c
		insertAt(t, s, tt, ago(time.Hour))
	}
	if c := cellOf(t, s, Filter{Since: ago(24 * time.Hour), ConnType: ConnFixed}); c.Tests != 2 {
		t.Fatalf("fixed: %+v", c)
	}
	if c := cellOf(t, s, Filter{Since: ago(24 * time.Hour), ConnType: "mobile"}); c.Tests != 1 {
		t.Fatalf("mobile: %+v", c)
	}
}

func TestConnClass(t *testing.T) {
	for in, want := range map[string]string{"wifi": ConnFixed, "cable": ConnFixed, "mobile": "mobile"} {
		if got := ConnClass(in); got != want {
			t.Errorf("ConnClass(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPeersWithinConnClass(t *testing.T) {
	s := openTestStore(t)
	// Five mobile tests with heavy loss, five fixed-line tests (Wi-Fi and
	// cable) without: each class only sees its own.
	for i := 0; i < 5; i++ {
		m := mk(fmt.Sprintf("m%d", i), 4)
		m.ConnType = "mobile"
		insertAt(t, s, m, ago(time.Hour))
		f := mk(fmt.Sprintf("f%d", i), 0)
		if i%2 == 1 {
			f.ConnType = "cable"
		}
		insertAt(t, s, f, ago(time.Hour))
	}
	since := ago(24 * time.Hour)
	mob, err := s.Peers(context.Background(), Filter{Since: since, ConnType: ConnClass("mobile")}, "Karnataka", "Jio", "x")
	if err != nil || mob.Tests != 5 || mob.LossPct != 4 {
		t.Fatalf("mobile peers: %+v %v", mob, err)
	}
	fixed, err := s.Peers(context.Background(), Filter{Since: since, ConnType: ConnClass("wifi")}, "Karnataka", "Jio", "x")
	if err != nil || fixed.Tests != 5 || fixed.LossPct != 0 {
		t.Fatalf("fixed peers: %+v %v", fixed, err)
	}
}

func TestPeersUntil(t *testing.T) {
	s := openTestStore(t)
	at := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		insertAt(t, s, mk(fmt.Sprintf("b%d", i), 1), at.Add(-time.Duration(i+1)*time.Hour))
	}
	insertAt(t, s, mk("edge", 1), at)                   // counted: Until is inclusive
	insertAt(t, s, mk("later", 1), at.Add(time.Minute)) // after the test: never counted
	insertAt(t, s, mk("old", 1), at.Add(-25*time.Hour)) // before the window
	a, err := s.Peers(context.Background(), Filter{Since: at.Add(-24 * time.Hour), Until: at}, "Karnataka", "Jio", "x")
	if err != nil || a.Tests != 6 {
		t.Fatalf("got %+v %v, want 6 tests", a, err)
	}
}

func TestUnknownISPHasNoPeerGroupOrISPCell(t *testing.T) {
	s := openTestStore(t)
	for i := 0; i < 5; i++ {
		tt := mk(fmt.Sprintf("t%d", i%3), 1)
		tt.ISP = UnknownISP
		insertAt(t, s, tt, ago(time.Hour))
	}
	f := Filter{Since: ago(24 * time.Hour)}
	cells, err := s.MapCells(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	if len(cells) != 1 || cells[0].ISP != "" || cells[0].Tests != 5 || !cells[0].Enough {
		t.Fatalf("want only the state total, got %+v", cells)
	}
	hs, err := s.Heatmap(context.Background(), f, "Karnataka")
	if err != nil || len(hs) != 0 {
		t.Fatalf("heatmap: %+v %v", hs, err)
	}
	a, err := s.Peers(context.Background(), f, "Karnataka", UnknownISP, "x")
	if err != nil || a.Tests != 0 || a.Enough {
		t.Fatalf("peers: %+v %v", a, err)
	}
	if HasPeerGroup(UnknownISP) || HasPeerGroup("") || !HasPeerGroup("Jio") {
		t.Error("HasPeerGroup")
	}
}
