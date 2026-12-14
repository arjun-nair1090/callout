// Package stats computes RTT summary statistics and the bufferbloat grade.
package stats

import (
	"math"
	"sort"
)

// Summary describes one probe phase.
type Summary struct {
	Sent, Received                     int
	LossPct, MedianMs, P95Ms, JitterMs float64
	Spikes                             int
}

// Summarize computes a Summary. rtts holds the received probes' RTTs in ms,
// in sequence order; the slice is not modified.
func Summarize(sent int, rtts []float64) Summary {
	n := len(rtts)
	s := Summary{Sent: sent, Received: n}
	if sent > 0 {
		s.LossPct = float64(sent-n) / float64(sent) * 100
	}
	if n == 0 {
		return s
	}

	sorted := make([]float64, n)
	copy(sorted, rtts)
	sort.Float64s(sorted)

	if n%2 == 1 {
		s.MedianMs = sorted[n/2]
	} else {
		s.MedianMs = (sorted[n/2-1] + sorted[n/2]) / 2
	}
	s.P95Ms = sorted[int(math.Ceil(0.95*float64(n)))-1]

	if n > 1 {
		var sum float64
		for i := 1; i < n; i++ {
			sum += math.Abs(rtts[i] - rtts[i-1])
		}
		s.JitterMs = sum / float64(n-1)
	}
	for _, r := range rtts {
		if r > s.MedianMs+50 {
			s.Spikes++
		}
	}
	return s
}

// BloatGrade maps a latency increase under load (ms) to a letter grade.
func BloatGrade(increaseMs float64) string {
	switch {
	case increaseMs < 5:
		return "A+"
	case increaseMs < 30:
		return "A"
	case increaseMs < 60:
		return "B"
	case increaseMs < 200:
		return "C"
	case increaseMs < 400:
		return "D"
	default:
		return "F"
	}
}
