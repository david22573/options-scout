package feasibility

import (
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/replay"
)

func TestSyntheticOnly(t *testing.T) {
	pfe, err := replay.NewReplayProvider("../../examples/replay/pfe_small_account", time.Time{}).Chain("PFE")
	if err != nil {
		t.Fatal(err)
	}
	report, err := Calculate(pfe)
	if err != nil {
		t.Fatal(err)
	}
	if report.Decision != "WAIT" || report.ExpectedValue != nil || report.MarketFrequency != nil || len(report.Grid) != 6 {
		t.Fatal("unsupported inference or incomplete grid")
	}
	for i, c := range report.Grid {
		if c.Pairs != 2880 || len(c.ByDTE) != 15 || len(c.BySide) != 2 || len(c.ByWidth) != 3 || c.Capital[50] != float64(c.Cap*2) || c.Capital[500] != float64(c.Cap)/5 {
			t.Errorf("incomplete cell %d", i)
		}
		n := c.Mechanical
		for _, count := range c.Overlap {
			n += count
		}
		if n != c.Pairs || c.Mechanical > c.Affordable || c.Mechanical != []int{0, 60, 150, 0, 0, 90}[i] {
			t.Errorf("mechanical counts %d %v", i, c.Counts)
		}
	}
	if cell := report.Grid[2]; cell.WithinTenPercent[50] != 0 || cell.WithinTenPercent[100] != 60 || cell.WithinTenPercent[250] != 150 || cell.WithinTenPercent[500] != 150 {
		t.Fatal(cell.WithinTenPercent)
	}
	if report.Fixture[2].Mechanical != 1 || report.Fixture[5].Mechanical != 0 {
		t.Fatal("PFE stress mismatch")
	}
	for _, ev := range report.FixturePairs {
		if ev.Passed {
			t.Fatal("unknown event risk must block")
		}
		if ev.Pricing.AllInRiskCents <= 1500 && (ev.Pricing.AllInRiskCents != 1416 || ev.Pricing.ConservativeExitCredit != .09 || ev.Pricing.CombinedSpreadFrictionUSD != 3) {
			t.Fatal(ev.Pricing)
		}
	}
}
