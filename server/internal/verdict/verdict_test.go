package verdict

import (
	"strings"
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
	check(t, got, "home", "Your packet loss is 8× worse than others on Airtel broadband in Maharashtra, so the problem is most likely your Wi-Fi or home line, not Airtel. Try a cable to confirm.")
}

func TestHomeCable(t *testing.T) {
	tt := test("cable", "Jio", "Karnataka", stats.Summary{LossPct: 1}, nil)
	// Peer loss 0 is floored at 0.1, so the ratio is 10.
	got := For(tt, store.Agg{Enough: true, LossPct: 0})
	check(t, got, "home", "Your packet loss is 10× worse than others on Jio broadband in Karnataka, so the problem is most likely your home line or router, not Jio.")
}

func TestHomeMobile(t *testing.T) {
	tt := test("mobile", "Airtel", "Delhi", stats.Summary{LossPct: 3.2}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 0.4})
	check(t, got, "home", "Your packet loss is 8× worse than others on Airtel mobile in Delhi, so the problem is most likely your phone's signal or location, not Airtel. Try again from another spot to confirm.")
}

func TestHomeUnknownState(t *testing.T) {
	tt := test("mobile", "Jio", "", stats.Summary{LossPct: 3.2}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 0.4})
	check(t, got, "home", "Your packet loss is 8× worse than others on Jio mobile in your area, so the problem is most likely your phone's signal or location, not Jio. Try again from another spot to confirm.")
}

func TestISP(t *testing.T) {
	tt := test("wifi", "BSNL", "Kerala", stats.Summary{LossPct: 2}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 1.5})
	check(t, got, "isp", "Others on BSNL broadband in Kerala are losing packets too. This looks like a problem on BSNL's network. Send them this page.")
}

func TestISPMobile(t *testing.T) {
	tt := test("mobile", "Vi", "Kerala", stats.Summary{LossPct: 2}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 1.5})
	check(t, got, "isp", "Others on Vi mobile in Kerala are losing packets too. This looks like a problem on Vi's network. Send them this page.")
}

func TestLossyNotEnoughPeers(t *testing.T) {
	tt := test("wifi", "Jio", "", stats.Summary{LossPct: 2.04}, nil)
	got := For(tt, store.Agg{Enough: false, LossPct: 0})
	check(t, got, "lossy", "You're losing 2.0% of packets on the way to Mumbai. There aren't enough tests on Jio broadband in your area yet to tell whether it's your line or Jio. Share Callout to find out.")
}

func TestLossyComparedWithPeers(t *testing.T) {
	// Enough peers with low loss, but only 2x worse: neither home nor isp.
	tt := test("wifi", "ACT", "Telangana", stats.Summary{LossPct: 1.5}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 0.8})
	check(t, got, "lossy", "You're losing 1.5% of packets on the way to Mumbai, a bit more than others on ACT broadband in Telangana (0.8%). It could be your Wi-Fi, your home line or a local ACT issue. Test again on a cable or at a different time to narrow it down.")
}

func TestLossyComparedWithPeersCable(t *testing.T) {
	tt := test("cable", "ACT", "Telangana", stats.Summary{LossPct: 1.5}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 0.8})
	check(t, got, "lossy", "You're losing 1.5% of packets on the way to Mumbai, a bit more than others on ACT broadband in Telangana (0.8%). It could be your home line, your router or a local ACT issue. Test again at a different time to narrow it down.")
}

func TestLossyComparedWithPeersMobile(t *testing.T) {
	tt := test("mobile", "Jio", "Bihar", stats.Summary{LossPct: 1.5}, nil)
	got := For(tt, store.Agg{Enough: true, LossPct: 0.8})
	check(t, got, "lossy", "You're losing 1.5% of packets on the way to Mumbai, a bit more than others on Jio mobile in Bihar (0.8%). It could be your phone's signal, your location or a local Jio issue. Test again from another spot or at a different time to narrow it down.")
}

func TestLossyUnknownISP(t *testing.T) {
	tt := test("wifi", store.UnknownISP, "Goa", stats.Summary{LossPct: 2}, nil)
	got := For(tt, store.Agg{})
	check(t, got, "lossy", "You're losing 2.0% of packets on the way to Mumbai. We couldn't tell which ISP you're on, so there's no one to compare you with.")
}

// An unknown ISP is never compared, even if handed a peer aggregate.
func TestUnknownISPNeverCompared(t *testing.T) {
	for _, loss := range []float64{3, 2, 1.5} {
		tt := test("cable", store.UnknownISP, "Goa", stats.Summary{LossPct: loss}, nil)
		got := For(tt, store.Agg{Enough: true, LossPct: 1.2})
		if got.Kind != "lossy" || strings.Contains(got.Text, store.UnknownISP) {
			t.Errorf("loss %v: %+v", loss, got)
		}
	}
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

func TestBloatMobile(t *testing.T) {
	tt := test("mobile", "Jio", "Goa", stats.Summary{MedianMs: 40}, &store.Load{BloatMs: 250, Grade: "D"})
	got := For(tt, store.Agg{})
	check(t, got, "bloat", "Your ping jumps from 40 ms to 290 ms when the line is busy (grade D). That's bufferbloat on the mobile network: games lag whenever your phone downloads, uploads or streams. Pause other downloads and streams on the phone while you play.")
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

func TestSpikyCable(t *testing.T) {
	tt := test("cable", "Jio", "Bihar", stats.Summary{MedianMs: 30, Spikes: 12}, nil)
	check(t, For(tt, store.Agg{}), "spiky", "No packet loss, but 12 lag spikes. Usually someone else is using the internet.")
}

func TestSpikyMobile(t *testing.T) {
	tt := test("mobile", "Jio", "Bihar", stats.Summary{MedianMs: 30, Spikes: 12}, nil)
	check(t, For(tt, store.Agg{}), "spiky", "No packet loss, but 12 lag spikes. On mobile data that's usually your phone's signal or location. Try again from another spot.")
}

// No verdict for a mobile test blames Wi-Fi or a home line.
func TestMobileNeverBlamesHomeLine(t *testing.T) {
	cases := []struct {
		s    stats.Summary
		peer store.Agg
	}{
		{stats.Summary{LossPct: 3}, store.Agg{Enough: true, LossPct: 0.2}},
		{stats.Summary{LossPct: 2}, store.Agg{Enough: true, LossPct: 1.5}},
		{stats.Summary{LossPct: 1.5}, store.Agg{Enough: true, LossPct: 0.8}},
		{stats.Summary{LossPct: 1.5}, store.Agg{}},
		{stats.Summary{Spikes: 20}, store.Agg{}},
		{stats.Summary{}, store.Agg{}},
	}
	for _, c := range cases {
		for _, l := range []*store.Load{nil, {BloatMs: 250, Grade: "D"}} {
			text := For(test("mobile", "Jio", "Goa", c.s, l), c.peer).Text
			for _, bad := range []string{"Wi-Fi", "home line", "router", "cable"} {
				if strings.Contains(text, bad) {
					t.Errorf("mobile verdict mentions %q: %q", bad, text)
				}
			}
		}
	}
}

// A cable test is never told to check its Wi-Fi.
func TestCableNeverBlamesWiFi(t *testing.T) {
	for _, s := range []stats.Summary{{LossPct: 3}, {LossPct: 1.5}, {Spikes: 20}} {
		for _, peer := range []store.Agg{{Enough: true, LossPct: 0.2}, {Enough: true, LossPct: 0.8}, {}} {
			text := For(test("cable", "Jio", "Goa", s, nil), peer).Text
			if strings.Contains(text, "Wi-Fi") {
				t.Errorf("cable verdict mentions Wi-Fi: %q", text)
			}
		}
	}
}

func TestCleanNoLoad(t *testing.T) {
	tt := test("mobile", "Vi", "Punjab", stats.Summary{LossPct: 0, MedianMs: 30, Spikes: 9}, nil)
	check(t, For(tt, store.Agg{}), "clean", "Your connection to Mumbai looks clean.")
}

func TestCleanWithLoad(t *testing.T) {
	tt := test("cable", "ACT", "Karnataka", stats.Summary{MedianMs: 12}, &store.Load{BloatMs: 3, Grade: "A+"})
	check(t, For(tt, store.Agg{}), "clean", "Your connection to Mumbai looks clean. It holds up under load too (grade A+).")
}
