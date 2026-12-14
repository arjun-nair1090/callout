package verdict

import (
	"testing"

	"github.com/arjun-nair1090/callout/server/internal/stats"
	"github.com/arjun-nair1090/callout/server/internal/store"
)

func test(conn, isp, state string, s stats.Summary, l *store.Load) store.Test {
	return store.Test{ConnType: conn, ISP: isp, State: state, Country: "IN", Summary: s, Load: l}
}

func check(t *testing.T, got Verdict, kind, text string) {
	t.Helper()
	if got.Kind != kind {
		t.Errorf("kind = %q, want %q", got.Kind, kind)
	}
	if got.Text != text {
		t.Errorf("text =\n%q\nwant\n%q", got.Text, text)
	}
}

func TestHomeWifi(t *testing.T) {
	tt := test("wifi", "Airtel", "Maharashtra", stats.Summary{LossPct: 3.2, MedianMs: 24}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 0.4})
	check(t, got, "home", "Your packet loss is 8× worse than others on Airtel in Maharashtra, so the problem is most likely your Wi-Fi or home line, not Airtel. Try a cable to confirm.")
}

func TestHomeCableNoSuffix(t *testing.T) {
	tt := test("cable", "Jio", "Karnataka", stats.Summary{LossPct: 1}, nil)
	// Peer loss 0 is floored at 0.1, so the ratio is 10.
	got := For(tt, store.Agg{Enough: true, LossPct: 0})
	check(t, got, "home", "Your packet loss is 10× worse than others on Jio in Karnataka, so the problem is most likely your Wi-Fi or home line, not Jio.")
}

func TestHomeUnknownState(t *testing.T) {
	tt := test("mobile", "Jio", "", stats.Summary{LossPct: 3.2}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 0.4})
	check(t, got, "home", "Your packet loss is 8× worse than others on Jio in your area, so the problem is most likely your Wi-Fi or home line, not Jio.")
}

func TestISP(t *testing.T) {
	tt := test("wifi", "BSNL", "Kerala", stats.Summary{LossPct: 2}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 1.5})
	check(t, got, "isp", "Others on BSNL in Kerala are losing packets too. This looks like a problem on BSNL's network. Send them this page.")
}

func TestLossyNotEnoughPeers(t *testing.T) {
	tt := test("wifi", "Jio", "", stats.Summary{LossPct: 2.04}, nil)
	got := For(tt, store.Agg{Enough: false, LossPct: 0})
	check(t, got, "lossy", "You're losing 2.0% of packets on the way to Mumbai. There aren't enough tests on Jio in your area yet to tell whether it's your line or Jio. Share Callout to find out.")
}

func TestLossyComparedWithPeers(t *testing.T) {
	// Enough peers with low loss, but only 2x worse: neither home nor isp.
	tt := test("wifi", "ACT", "Telangana", stats.Summary{LossPct: 1.5}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 0.8})
	check(t, got, "lossy", "You're losing 1.5% of packets on the way to Mumbai, a bit more than others on ACT in Telangana (0.8%). It could be your Wi-Fi, your home line or a local ACT issue. Test again on a cable or at a different time to narrow it down.")
}

func TestLossBeatsBloat(t *testing.T) {
	tt := test("wifi", "Jio", "Delhi", stats.Summary{LossPct: 1, MedianMs: 20}, &store.Load{BloatMs: 250, Grade: "D"})
	if got := For(tt, store.Agg{}); got.Kind != "lossy" {
		t.Fatalf("kind = %q, want lossy", got.Kind)
	}
}

func TestBloat(t *testing.T) {
	tt := test("wifi", "Airtel", "Maharashtra", stats.Summary{LossPct: 0.2, MedianMs: 20, Spikes: 30}, &store.Load{BloatMs: 250, Grade: "D"})
	got := For(tt, store.Agg{Enough: true, LossPct: 0.1})
	check(t, got, "bloat", "Your ping jumps from 20 ms to 270 ms when the line is busy (grade D). That's bufferbloat: games lag whenever someone downloads, uploads or streams. Turning on SQM or Smart QoS in your router usually fixes it.")
}

func TestBloatRoundsMs(t *testing.T) {
	tt := test("cable", "Jio", "Goa", stats.Summary{MedianMs: 19.6}, &store.Load{BloatMs: 60.3, Grade: "C"})
	got := For(tt, store.Agg{})
	check(t, got, "bloat", "Your ping jumps from 20 ms to 80 ms when the line is busy (grade C). That's bufferbloat: games lag whenever someone downloads, uploads or streams. Turning on SQM or Smart QoS in your router usually fixes it.")
}

func TestSpikyNoLoss(t *testing.T) {
	tt := test("wifi", "Jio", "Bihar", stats.Summary{LossPct: 0, MedianMs: 30, Spikes: 12}, &store.Load{BloatMs: 40, Grade: "B"})
	got := For(tt, store.Agg{})
	check(t, got, "spiky", "No packet loss, but 12 lag spikes. Usually someone else is using the internet, or it's Wi-Fi interference.")
}

func TestSpikyLowLoss(t *testing.T) {
	tt := test("wifi", "Jio", "Bihar", stats.Summary{LossPct: 0.5, MedianMs: 30, Spikes: 12}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 0.2})
	check(t, got, "spiky", "Packet loss is low (0.5%), but you had 12 lag spikes. Usually someone else is using the internet, or it's Wi-Fi interference.")
}

func TestCleanNoLoad(t *testing.T) {
	tt := test("mobile", "Vi", "Punjab", stats.Summary{LossPct: 0, MedianMs: 30, Spikes: 9}, nil)
	check(t, For(tt, store.Agg{}), "clean", "Your connection to Mumbai looks clean.")
}

func TestCleanWithLoad(t *testing.T) {
	tt := test("cable", "ACT", "Karnataka", stats.Summary{MedianMs: 12}, &store.Load{BloatMs: 3, Grade: "A+"})
	check(t, For(tt, store.Agg{}), "clean", "Your connection to Mumbai looks clean. It holds up under load too (grade A+).")
}
