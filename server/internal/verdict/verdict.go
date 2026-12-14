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
// in the same state and connection class (see store.ConnClass). The first
// matching rule wins. Local causes are named for the connection type: a
// phone's signal on mobile data, the home line or router on cable, and Wi-Fi
// too on Wi-Fi.
func For(t store.Test, peer store.Agg) Verdict {
	isp := t.ISP
	group := groupName(t)
	state := t.State
	if state == "" {
		state = "your area"
	}
	loss := t.LossPct
	ratio := math.Round(loss / math.Max(peer.LossPct, 0.1))
	// An unknown ISP has no peer group, whatever peer holds.
	compared := peer.Enough && store.HasPeerGroup(isp)

	switch {
	case compared && loss >= 1 && ratio >= 3:
		text := fmt.Sprintf("Your packet loss is %.0f× worse than others on %s in %s, so the problem is most likely %s, not %s.",
			ratio, group, state, homeCause[t.ConnType], isp)
		switch t.ConnType {
		case "wifi":
			text += " Try a cable to confirm."
		case "mobile":
			text += " Try again from another spot to confirm."
		}
		return Verdict{"home", text}

	case compared && loss >= 1 && peer.LossPct >= 1:
		return Verdict{"isp", fmt.Sprintf("Others on %s in %s are losing packets too. This looks like a problem on %s's network. Send them this page.",
			group, state, isp)}

	case compared && loss >= 1:
		return Verdict{"lossy", fmt.Sprintf("You're losing %.1f%% of packets on the way to Mumbai, a bit more than others on %s in %s (%.1f%%). It could be %s or a local %s issue. %s",
			loss, group, state, peer.LossPct, lossyCauses[t.ConnType], isp, lossyNextStep[t.ConnType])}

	case loss >= 1 && !store.HasPeerGroup(isp):
		return Verdict{"lossy", fmt.Sprintf("You're losing %.1f%% of packets on the way to Mumbai. We couldn't tell which ISP you're on, so there's no one to compare you with.",
			loss)}

	case loss >= 1:
		return Verdict{"lossy", fmt.Sprintf("You're losing %.1f%% of packets on the way to Mumbai. There aren't enough tests on %s in %s yet to tell whether it's your line or %s. Share Callout to find out.",
			loss, group, state, isp)}

	case t.Load != nil && isBadGrade(t.Load.Grade):
		return Verdict{"bloat", fmt.Sprintf("Your ping jumps from %.0f ms to %.0f ms when the line is busy (grade %s). %s",
			math.Round(t.MedianMs), math.Round(t.MedianMs+t.Load.BloatMs), t.Load.Grade, bloatAdvice[t.ConnType == "mobile"])}

	case t.Spikes >= 10:
		text := fmt.Sprintf("No packet loss, but %d lag spikes.", t.Spikes)
		if loss != 0 {
			text = fmt.Sprintf("Packet loss is low (%.1f%%), but you had %d lag spikes.", loss, t.Spikes)
		}
		return Verdict{"spiky", text + " " + spikeCause[t.ConnType]}
	}

	text := "Your connection to Mumbai looks clean."
	if t.Load != nil {
		text += fmt.Sprintf(" It holds up under load too (grade %s).", t.Load.Grade)
	}
	return Verdict{"clean", text}
}

// groupName names the peer group, e.g. "Jio mobile" or "Jio broadband".
func groupName(t store.Test) string {
	if store.ConnClass(t.ConnType) == "mobile" {
		return t.ISP + " mobile"
	}
	return t.ISP + " broadband"
}

// Local causes and next steps, by connection type.
var (
	homeCause = map[string]string{
		"wifi":   "your Wi-Fi or home line",
		"cable":  "your home line or router",
		"mobile": "your phone's signal or location",
	}
	lossyCauses = map[string]string{
		"wifi":   "your Wi-Fi, your home line",
		"cable":  "your home line, your router",
		"mobile": "your phone's signal, your location",
	}
	lossyNextStep = map[string]string{
		"wifi":   "Test again on a cable or at a different time to narrow it down.",
		"cable":  "Test again at a different time to narrow it down.",
		"mobile": "Test again from another spot or at a different time to narrow it down.",
	}
	// bloatAdvice is keyed by whether the test was on mobile data, where
	// there is no router to configure.
	bloatAdvice = map[bool]string{
		false: "That's bufferbloat: games lag whenever someone downloads, uploads or streams. Turning on SQM or Smart QoS in your router usually fixes it.",
		true:  "That's bufferbloat on the mobile network: games lag whenever your phone downloads, uploads or streams. Pause other downloads and streams on the phone while you play.",
	}
	spikeCause = map[string]string{
		"wifi":   "Usually someone else is using the internet, or it's Wi-Fi interference.",
		"cable":  "Usually someone else is using the internet.",
		"mobile": "On mobile data that's usually your phone's signal or location. Try again from another spot.",
	}
)

func isBadGrade(g string) bool {
	return g == "C" || g == "D" || g == "F"
}
