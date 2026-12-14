// Package verdict turns a test result and its peers' aggregate into a short
// plain-language diagnosis.
package verdict

import (
	"fmt"
	"math"

	"github.com/arjun-nair1090/callout/server/internal/store"
)

// Verdict is the diagnosis shown on the result page.
type Verdict struct {
	Kind string `json:"kind"` // home | isp | lossy | bloat | spiky | clean
	Text string `json:"text"`
}

// For diagnoses t against peer, the aggregate of other tests on the same ISP
// in the same state. The first matching rule wins.
func For(t store.Test, peer store.Agg) Verdict {
	isp := t.ISP
	state := t.State
	if state == "" {
		state = "your area"
	}
	loss := t.LossPct
	ratio := math.Round(loss / math.Max(peer.LossPct, 0.1))

	switch {
	case peer.Enough && loss >= 1 && ratio >= 3:
		text := fmt.Sprintf("Your packet loss is %.0f× worse than others on %s in %s, so the problem is most likely your Wi-Fi or home line, not %s.",
			ratio, isp, state, isp)
		if t.ConnType == "wifi" {
			text += " Try a cable to confirm."
		}
		return Verdict{"home", text}

	case peer.Enough && loss >= 1 && peer.LossPct >= 1:
		return Verdict{"isp", fmt.Sprintf("Others on %s in %s are losing packets too. This looks like a problem on %s's network. Send them this page.",
			isp, state, isp)}

	case peer.Enough && loss >= 1:
		return Verdict{"lossy", fmt.Sprintf("You're losing %.1f%% of packets on the way to Mumbai, a bit more than others on %s in %s (%.1f%%). It could be your Wi-Fi, your home line or a local %s issue. Test again on a cable or at a different time to narrow it down.",
			loss, isp, state, peer.LossPct, isp)}

	case loss >= 1:
		return Verdict{"lossy", fmt.Sprintf("You're losing %.1f%% of packets on the way to Mumbai. There aren't enough tests on %s in %s yet to tell whether it's your line or %s. Share Callout to find out.",
			loss, isp, state, isp)}

	case t.Load != nil && isBadGrade(t.Load.Grade):
		return Verdict{"bloat", fmt.Sprintf("Your ping jumps from %.0f ms to %.0f ms when the line is busy (grade %s). That's bufferbloat: games lag whenever someone downloads, uploads or streams. Turning on SQM or Smart QoS in your router usually fixes it.",
			math.Round(t.MedianMs), math.Round(t.MedianMs+t.Load.BloatMs), t.Load.Grade)}

	case t.Spikes >= 10:
		text := fmt.Sprintf("No packet loss, but %d lag spikes.", t.Spikes)
		if loss != 0 {
			text = fmt.Sprintf("Packet loss is low (%.1f%%), but you had %d lag spikes.", loss, t.Spikes)
		}
		return Verdict{"spiky", text + " Usually someone else is using the internet, or it's Wi-Fi interference."}
	}

	text := "Your connection to Mumbai looks clean."
	if t.Load != nil {
		text += fmt.Sprintf(" It holds up under load too (grade %s).", t.Load.Grade)
	}
	return Verdict{"clean", text}
}

func isBadGrade(g string) bool {
	return g == "C" || g == "D" || g == "F"
}
