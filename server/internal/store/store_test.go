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
	for i := 0; i < 6; i++ {
		tt := mk(fmt.Sprintf("t%d", i%3), 1)
		if i < 3 {
			tt.Load = &Load{BloatMs: float64(10 * (i + 1)), Grade: "A"}
		}
		insertAt(t, s, tt, ago(time.Hour))
	}
	c := cellOf(t, s, f)
	if !c.Enough || c.LoadTests != 3 || c.BloatEnough || c.BloatMs != 0 {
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
	at := time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)
	insertAt(t, s, mk("a", 1), at)
	hs, err := s.Heatmap(context.Background(), Filter{Since: at.Add(-time.Hour)}, "Karnataka")
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) != 1 || hs[0].Hour != 20 || hs[0].ISP != "Jio" || hs[0].Tests != 1 {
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
	if n, _ := s.EgressThisMonth(ctx); n != 0 {
		t.Fatalf("want 0, got %d", n)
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
