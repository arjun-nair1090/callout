package stats

import (
	"math"
	"testing"
)

const eps = 1e-9

func near(a, b float64) bool { return math.Abs(a-b) < eps }

func TestSummarizeBasic(t *testing.T) {
	s := Summarize(5, []float64{10, 20, 30, 40})
	if s.Sent != 5 || s.Received != 4 {
		t.Fatalf("sent/received = %d/%d", s.Sent, s.Received)
	}
	if !near(s.LossPct, 20) || !near(s.MedianMs, 25) || !near(s.P95Ms, 40) || !near(s.JitterMs, 10) || s.Spikes != 0 {
		t.Fatalf("unexpected summary: %+v", s)
	}
}

func TestSummarizeSpike(t *testing.T) {
	s := Summarize(4, []float64{20, 20, 20, 100})
	if !near(s.MedianMs, 20) || s.Spikes != 1 || !near(s.JitterMs, 80.0/3) {
		t.Fatalf("unexpected summary: %+v", s)
	}
}

func TestSummarizeAllLost(t *testing.T) {
	s := Summarize(600, nil)
	if s.Sent != 600 || s.Received != 0 || !near(s.LossPct, 100) {
		t.Fatalf("unexpected summary: %+v", s)
	}
	if s.MedianMs != 0 || s.P95Ms != 0 || s.JitterMs != 0 || s.Spikes != 0 {
		t.Fatalf("ms fields should be 0: %+v", s)
	}
}

func TestSummarizeP95NearestRank(t *testing.T) {
	r := make([]float64, 20)
	for i := range r {
		r[i] = float64(i + 1)
	}
	if got := Summarize(20, r).P95Ms; !near(got, 19) {
		t.Fatalf("P95 = %v, want 19", got)
	}
}

func TestSummarizeDoesNotReorder(t *testing.T) {
	in := []float64{30, 10, 20}
	Summarize(3, in)
	want := []float64{30, 10, 20}
	for i := range in {
		if in[i] != want[i] {
			t.Fatalf("input reordered: %v", in)
		}
	}
}

func TestSummarizeZeroSent(t *testing.T) {
	if s := Summarize(0, nil); s.LossPct != 0 {
		t.Fatalf("LossPct = %v", s.LossPct)
	}
}

func TestBloatGrade(t *testing.T) {
	cases := []struct {
		in   float64
		want string
	}{
		{4.9, "A+"}, {5, "A"}, {29.9, "A"}, {30, "B"}, {60, "C"}, {199, "C"}, {200, "D"}, {400, "F"},
	}
	for _, c := range cases {
		if got := BloatGrade(c.in); got != c.want {
			t.Errorf("BloatGrade(%v) = %s, want %s", c.in, got, c.want)
		}
	}
}

func TestSummarizeOddCountMedian(t *testing.T) {
	s := Summarize(5, []float64{50, 10, 40, 20, 30})
	if !near(s.MedianMs, 30) {
		t.Fatalf("median = %v, want 30", s.MedianMs)
	}
}

func TestSummarizeSpikeThresholdIsExclusive(t *testing.T) {
	// Median 20: 70 ms is exactly median + 50, not a spike; 70.1 is one.
	s := Summarize(5, []float64{20, 20, 20, 70, 70.1})
	if !near(s.MedianMs, 20) || s.Spikes != 1 {
		t.Fatalf("median %v spikes %d, want 20 and 1", s.MedianMs, s.Spikes)
	}
}
