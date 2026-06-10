package api

import "testing"

func TestPercentileRank(t *testing.T) {
	t.Parallel()

	// n<=1 is a degenerate cohort: everything is at the top by definition.
	if got := percentileRank(0, 0); got != 100 {
		t.Fatalf("percentileRank(0,0)=%d, want 100", got)
	}
	if got := percentileRank(0, 1); got != 100 {
		t.Fatalf("percentileRank(0,1)=%d, want 100", got)
	}

	// For n=2, endpoints should map to 0 and 100.
	if got := percentileRank(0, 2); got != 0 {
		t.Fatalf("percentileRank(0,2)=%d, want 0", got)
	}
	if got := percentileRank(1, 2); got != 100 {
		t.Fatalf("percentileRank(1,2)=%d, want 100", got)
	}

	// For n=5, indices should map approximately evenly.
	// 0 -> 0, 1 -> 25, 2 -> 50, 3 -> 75, 4 -> 100.
	want := []int{0, 25, 50, 75, 100}
	for i, w := range want {
		if got := percentileRank(i, 5); got != w {
			t.Fatalf("percentileRank(%d,5)=%d, want %d", i, got, w)
		}
	}

	// Index clamps.
	if got := percentileRank(-10, 5); got != 0 {
		t.Fatalf("percentileRank(-10,5)=%d, want 0", got)
	}
	if got := percentileRank(999, 5); got != 100 {
		t.Fatalf("percentileRank(999,5)=%d, want 100", got)
	}
}

func TestRobustZ(t *testing.T) {
	t.Parallel()

	// With non-zero MAD, robust z should behave reasonably.
	if z := robustZ(10, 0, 2, 0); z <= 0 {
		t.Fatalf("robustZ with MAD: got %v, want > 0", z)
	}
	if z := robustZ(-10, 0, 2, 0); z >= 0 {
		t.Fatalf("robustZ with MAD: got %v, want < 0", z)
	}

	// With zero MAD, fall back to mean absolute deviation.
	if z := robustZ(10, 0, 0, 1); z <= 0 {
		t.Fatalf("robustZ with meanAbsDev: got %v, want > 0", z)
	}
	if z := robustZ(10, 0, 0, 0); z != 0 {
		t.Fatalf("robustZ with zero spread: got %v, want 0", z)
	}
}

func TestTopMetricDiffs(t *testing.T) {
	t.Parallel()

	a := map[string]float64{"CSA": 0.9, "DD": 0.1, "DB": 0.0, "CV": 0.0, "FE": 0.0, "CDR": 0.0}
	b := map[string]float64{"CSA": 0.2, "DD": 0.8, "DB": 0.0, "CV": 0.0, "FE": 0.0, "CDR": 0.0}

	d := topMetricDiffs(a, b)
	if len(d) == 0 || len(d) > 2 {
		t.Fatalf("topMetricDiffs len=%d, want 1..2", len(d))
	}

	// The largest absolute deltas are CSA (+0.7) and DD (-0.7).
	seenCSA := false
	seenDD := false
	for _, x := range d {
		switch x.Metric {
		case "CSA":
			seenCSA = true
			if x.Delta < 0.69 || x.Delta > 0.71 {
				t.Fatalf("CSA delta=%v, want ~0.7", x.Delta)
			}
		case "DD":
			seenDD = true
			if x.Delta > -0.69 || x.Delta < -0.71 {
				t.Fatalf("DD delta=%v, want ~-0.7", x.Delta)
			}
		}
	}
	if !seenCSA || !seenDD {
		t.Fatalf("expected CSA and DD diffs, got %+v", d)
	}
}
