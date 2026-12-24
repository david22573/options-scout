package expectedmove

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

// One absent SPY midpoint at session 850 (index 849) propagates through HV into
// regimes. The evaluation window then fails the 80% paired-coverage gate.
func TestGapPropagation(t *testing.T) {
	cases := []struct {
		name, exclusion string
		stock           bool
		first, last     int
		regimes         int
		forecasts       int
		paired          int
		nonOverlap      int
		status          string
	}{
		{"stock", "stock_missing", true, 851, 1123, 273, 230, 229, 22, "INCONCLUSIVE"},
		{"option", "call_missing", false, -1, -1, 0, 503, 503, 46, "NO_DEMONSTRATED_IMPROVEMENT"},
	}
	for _, tc := range cases {
		a := fixture(confirmStart)
		if tc.stock {
			a.Sessions[849].Stock = nil
		} else {
			a.Sessions[849].Options["C"] = nil
		}
		g, err := prepare(a, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		first, last, n := -1, -1, 0
		for i := 273; i < evalEnd; i++ {
			if g.points[i].regime == "" {
				if first < 0 {
					first = i
				}
				last, n = i, n+1
			}
		}
		gotFirst, gotLast := -1, -1
		if n > 0 {
			gotFirst, gotLast = first+1, last+1
		}
		if gotFirst != tc.first || gotLast != tc.last || n != tc.regimes {
			t.Fatalf("%s: missing regimes sessions %d..%d (%d), want %d..%d (%d)",
				tc.name, gotFirst, gotLast, n, tc.first, tc.last, tc.regimes)
		}
		if tc.stock {
			if g.points[849].regime == "" || g.points[850].regime != "" ||
				g.points[1122].regime != "" || g.points[1123].regime == "" {
				t.Fatal("stock gap regime boundary")
			}
		} else if g.points[849].gap != "" || g.points[850].gap != "" {
			t.Fatal("option gap affected stock state")
		}
		fs := make([]Signal, evalEnd-evalStart)
		ys := make([]Outcome, len(fs))
		for i := range fs {
			fs[i] = g.forecast(evalStart + i)
			ys[i] = g.label(fs[i], false)
		}
		c, m, status := score(fs, ys)
		want := map[string]int{"entry/" + tc.exclusion: 1}
		if tc.stock {
			want["entry/regime"] = 273
			want["outcome/stock_missing"] = 1
		}
		if c.Scheduled != 504 || c.Forecasts != tc.forecasts || c.Paired != tc.paired ||
			c.NonOverlapping != tc.nonOverlap || status != tc.status || m == nil {
			t.Fatalf("%s: scheduled=%d forecasts=%d paired=%d nonoverlap=%d status=%s",
				tc.name, c.Scheduled, c.Forecasts, c.Paired, c.NonOverlapping, status)
		}
		if c.Fraction == nil || *c.Fraction != float64(tc.paired)/504 {
			t.Fatalf("%s: fraction %v", tc.name, c.Fraction)
		}
		if len(c.Exclusions) != len(want) {
			t.Fatalf("%s: exclusions %v", tc.name, c.Exclusions)
		}
		for k, v := range want {
			if c.Exclusions[k] != v {
				t.Fatalf("%s: exclusions %v", tc.name, c.Exclusions)
			}
		}
		if tc.stock {
			if c.Paired*5 >= c.Scheduled*4 || c.NonOverlapping < 20 || m.Interval == nil {
				t.Fatal("stock gap gates")
			}
		} else if c.Paired*5 < c.Scheduled*4 || c.NonOverlapping < 20 || m.Interval == nil {
			t.Fatal("option gap gates")
		}
	}
}

// A minimal complete normalized archive of the full future grid stays well
// inside the import ceiling. Measured on synthetic fixtures only.
func TestSyntheticArchiveWithinLimit(t *testing.T) {
	a := fixture(confirmStart)
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("synthetic %d-session archive: %d bytes (%.2f per session, limit %d)",
		len(a.Sessions), len(b), float64(len(b))/float64(len(a.Sessions)), limit)
	if len(b) > limit {
		t.Fatalf("archive %d exceeds %d", len(b), limit)
	}
	if _, _, err = Import(bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
}
