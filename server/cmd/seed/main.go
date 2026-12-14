// Command seed fills a development database with fake tests so the map,
// panels and heatmap have something to show. It refuses to run unless
// CALLOUT_DEV=1.
//
//	CALLOUT_DEV=1 go run ./cmd/seed -n 500
package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/arjun-nair1090/callout/server/internal/stats"
	"github.com/arjun-nair1090/callout/server/internal/store"
)

const devDatabaseURL = "postgres://callout:callout@localhost:5434/callout?sslmode=disable"

var ist = time.FixedZone("IST", 5*3600+30*60)

type state struct {
	name, city string
	weight     int
	baseMs     float64 // idle ping to Mumbai
}

var states = []state{
	{"Maharashtra", "Pune", 30, 8},
	{"Karnataka", "Bengaluru", 16, 18},
	{"Delhi", "New Delhi", 14, 28},
	{"Tamil Nadu", "Chennai", 8, 24},
	{"Telangana", "Hyderabad", 8, 16},
	{"Gujarat", "Ahmedabad", 7, 12},
	{"Uttar Pradesh", "Lucknow", 8, 34},
	{"West Bengal", "Kolkata", 5, 38},
	{"Kerala", "Kochi", 4, 26},
	{"Rajasthan", "Jaipur", 3, 24},
	{"Punjab", "Ludhiana", 3, 36},
	{"Bihar", "Patna", 2, 42},
	{"Goa", "Panaji", 2, 10},
}

type isp struct {
	name               string
	weight             int
	asn                uint32
	bloatMin, bloatMax float64 // added ping under load (ms)
	downMbps, upMbps   float64
}

var isps = []isp{
	{"Jio", 35, 55836, 30, 140, 120, 60},
	{"Airtel", 30, 24560, 20, 110, 150, 80},
	{"BSNL", 7, 9829, 180, 480, 40, 20},
	{"Vi", 6, 55410, 60, 220, 50, 15},
	{"ACT", 10, 24309, 2, 25, 250, 200},
	{"Hathway", 7, 17488, 150, 420, 80, 40},
	{"Excitel", 5, 133982, 10, 60, 200, 150},
}

type choice struct {
	name   string
	weight int
}

// lossy pairs lose packets in the IST evening peak (19:00-23:59).
var lossy = map[[2]string]bool{
	{"Maharashtra", "Jio"}:   true,
	{"Delhi", "Airtel"}:      true,
	{"Uttar Pradesh", "Jio"}: true,
	{"Karnataka", "Vi"}:      true,
}

func pick[T any](items []T, weight func(T) int) T {
	total := 0
	for _, it := range items {
		total += weight(it)
	}
	n := rand.IntN(total)
	for _, it := range items {
		if n -= weight(it); n < 0 {
			return it
		}
	}
	return items[len(items)-1]
}

func uniform(lo, hi float64) float64 { return lo + rand.Float64()*(hi-lo) }

func round1(x float64) float64 { return math.Round(x*10) / 10 }

func main() {
	n := flag.Int("n", 500, "number of tests to insert")
	flag.Parse()
	if os.Getenv("CALLOUT_DEV") != "1" {
		fmt.Fprintln(os.Stderr, "seed: refusing to run: it writes fake tests, so it needs CALLOUT_DEV=1")
		os.Exit(2)
	}
	if *n <= 0 {
		fmt.Fprintln(os.Stderr, "seed: -n must be positive")
		os.Exit(2)
	}
	url := os.Getenv("CALLOUT_DATABASE_URL")
	if url == "" {
		url = devDatabaseURL
	}
	if err := seed(context.Background(), url, *n); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func seed(ctx context.Context, url string, n int) error {
	st, err := store.Open(ctx, url)
	if err != nil {
		return err
	}
	defer st.Close()
	// store.InsertTest always stamps now(); this dev-only pool backdates rows.
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return err
	}
	defer pool.Close()

	// A pool of fake testers, so distinct-tester thresholds are reachable.
	testers := make([]string, max(n/4, 10))
	for i := range testers {
		var b [16]byte
		for j := range b {
			b[j] = byte(rand.IntN(256))
		}
		testers[i] = hex.EncodeToString(b[:])
	}

	now := time.Now()
	withLoad := 0
	for range n {
		at := when(now)
		t := fake(at, testers[rand.IntN(len(testers))])
		if t.Load != nil {
			withLoad++
		}
		if err := st.InsertTest(ctx, &t); err != nil {
			return err
		}
		if _, err := pool.Exec(ctx, `UPDATE tests SET created_at = $1 WHERE id = $2`, at, t.ID); err != nil {
			return fmt.Errorf("backdate: %w", err)
		}
	}
	fmt.Printf("seed: inserted %d tests (%d with busy-line) over the last 7 days\n", n, withLoad)
	return nil
}

// when picks a test time: 40% in the last 24 h so the 24 h map has data, the
// rest over 7 days, and half of them in the 20:00-22:59 IST gaming peak so
// the heatmap's evening cells pass the threshold.
func when(now time.Time) time.Time {
	span := 7 * 24 * time.Hour
	if rand.Float64() < 0.4 {
		span = 24 * time.Hour
	}
	at := now.Add(-time.Duration(rand.Int64N(int64(span))))
	if rand.Float64() < 0.5 {
		l := at.In(ist)
		at = time.Date(l.Year(), l.Month(), l.Day(), 20+rand.IntN(3), rand.IntN(60), rand.IntN(60), 0, ist)
		if at.After(now) {
			at = at.Add(-24 * time.Hour)
		}
	}
	return at
}

// fake builds one plausible test taken at the given time.
func fake(at time.Time, tester string) store.Test {
	s := pick(states, func(s state) int { return s.weight })
	prov := pick(isps, func(i isp) int { return i.weight })
	conn := pick([]choice{{"wifi", 55}, {"cable", 25}, {"mobile", 20}}, func(c choice) int { return c.weight }).name

	median := s.baseMs + uniform(0, 6)
	jitter := uniform(0.5, 3)
	loss := uniform(0, 0.4)
	if conn == "mobile" {
		median += uniform(10, 25)
		jitter += uniform(2, 8)
		loss += uniform(0, 0.6)
	}
	if conn == "wifi" && rand.Float64() < 0.1 {
		loss += uniform(1, 4) // a bad home Wi-Fi
	}
	if h := at.In(ist).Hour(); h >= 19 && lossy[[2]string{s.name, prov.name}] {
		loss += uniform(2, 8)
		median += uniform(5, 20)
		jitter += uniform(3, 10)
	}
	loss = round1(loss)
	spikes := int(loss*3) + rand.IntN(4)
	if rand.Float64() < 0.08 {
		spikes += 10 + rand.IntN(20)
	}
	received := 600 - int(math.Round(loss*6))

	t := store.Test{
		ConnType: conn, Country: "IN", State: s.name, City: s.city, ISP: prov.name, ASN: prov.asn, TesterID: tester,
		Summary: stats.Summary{
			Sent: 600, Received: received, LossPct: loss,
			MedianMs: round1(median), P95Ms: round1(median + jitter*4 + uniform(2, 10)),
			JitterMs: round1(jitter), Spikes: spikes,
		},
	}

	// About 70% run the busy-line; mobile users mostly leave it off.
	loadChance := 0.8
	if conn == "mobile" {
		loadChance = 0.35
	}
	if rand.Float64() >= loadChance {
		t.LoadSkip = pick([]choice{{"off", 8}, {"busy", 1}}, func(c choice) int { return c.weight }).name
		return t
	}
	bloat := round1(uniform(prov.bloatMin, prov.bloatMax))
	downMedian := t.MedianMs + bloat
	upMedian := t.MedianMs + bloat*uniform(0.3, 1)
	if rand.Float64() < 0.4 { // upload is the worse direction
		downMedian, upMedian = upMedian, downMedian
	}
	t.Load = &store.Load{
		DownMedianMs: round1(downMedian), UpMedianMs: round1(upMedian),
		DownLossPct: round1(loss + uniform(0, 1)), UpLossPct: round1(loss + uniform(0, 1)),
		BloatMs: bloat, Grade: stats.BloatGrade(bloat),
		DownMbps: round1(prov.downMbps * uniform(0.4, 1.1)), UpMbps: round1(prov.upMbps * uniform(0.4, 1.1)),
	}
	return t
}
