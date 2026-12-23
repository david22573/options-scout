package risk

import (
	"math"
	"testing"
	"time"
)

func TestStrikeAndSpreadLabelPrecision(t *testing.T) {
	exp := time.Date(2026, 7, 17, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		long, short float64
		optType     string
		want        string
	}{
		{25.50, 25.00, "put", "25.50P/25P 2026-07-17"},
		{25.25, 25.75, "call", "25.25C/25.75C 2026-07-17"},
		{100.125, 101.625, "call", "100.125C/101.625C 2026-07-17"},
		{500, 501, "C", "500C/501C 2026-07-17"},
	}
	for _, tc := range cases {
		got := FormatSpreadLabel(tc.long, tc.short, tc.optType, exp)
		if got != tc.want {
			t.Fatalf("FormatSpreadLabel(%v,%v,%s) = %q, want %q", tc.long, tc.short, tc.optType, got, tc.want)
		}
	}
}

func TestPFEPutVerticalExactMath(t *testing.T) {
	// PFE $25.50/$25 put vertical at $0.16 debit
	sm, err := CalcDebitSpread(25.50, 25.00, 0.16, false)
	if err != nil {
		t.Fatal(err)
	}
	if sm.MaxRisk != 16.00 {
		t.Fatalf("MaxRisk = %.2f, want 16.00", sm.MaxRisk)
	}
	if sm.MaxProfit != 34.00 {
		t.Fatalf("MaxProfit = %.2f, want 34.00", sm.MaxProfit)
	}
	if sm.Breakeven != 25.34 {
		t.Fatalf("Breakeven = %.2f, want 25.34", sm.Breakeven)
	}
	pnl, intrinsic, err := ExpiryPayoff(25.50, 25.00, 0.16, 25.25, false)
	if err != nil {
		t.Fatal(err)
	}
	if intrinsic != 0.25 {
		t.Fatalf("intrinsic = %.4f, want 0.25", intrinsic)
	}
	if pnl != 9.00 {
		t.Fatalf("gross PnL at 25.25 = %.2f, want 9.00", pnl)
	}
}

func TestEvaluateDebitSpreadRejectsOptimisticAndFlagsUncloseable(t *testing.T) {
	p, err := EvaluateDebitSpread(DebitPricingInput{
		LongStrike:    25.50,
		ShortStrike:   25.00,
		IsCall:        false,
		LongBid:       0.34,
		LongAsk:       0.36,
		ShortBid:      0.20,
		ShortAsk:      0.22,
		SuppliedDebit: 0.10, // optimistic below conservative 0.16
		Costs: CostSchedule{
			Known:               true,
			CommissionPerLeg:    0.50,
			RegulatoryFeePerLeg: 0.04,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !p.OptimisticEstimateIgnored {
		t.Fatal("expected OptimisticEstimateIgnored = true")
	}
	if p.EffectiveEntryDebit != 0.16 {
		t.Fatalf("EffectiveEntryDebit = %.4f, want 0.16", p.EffectiveEntryDebit)
	}
	if p.ConservativeExitCredit != 0.12 {
		t.Fatalf("ConservativeExitCredit = %.4f, want 0.12", p.ConservativeExitCredit)
	}
	if p.Fees.TotalFeesCents != 216 {
		t.Fatalf("TotalFeesCents = %d, want 216 ($2.16)", p.Fees.TotalFeesCents)
	}
	if p.AllInRiskCents != 1816 {
		t.Fatalf("AllInRiskCents = %d, want 1816 ($18.16)", p.AllInRiskCents)
	}

	// Uncloseable quote: longBid 0.15 - shortAsk 0.20 = -0.05
	u, err := EvaluateDebitSpread(DebitPricingInput{
		LongStrike:  25.50,
		ShortStrike: 25.00,
		IsCall:      false,
		LongBid:     0.15,
		LongAsk:     0.25,
		ShortBid:    0.10,
		ShortAsk:    0.20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !u.UncloseableQuote {
		t.Fatal("expected UncloseableQuote = true")
	}

	// NaN rejected
	if _, err := EvaluateDebitSpread(DebitPricingInput{
		LongStrike:  math.NaN(),
		ShortStrike: 25.00,
		IsCall:      false,
		LongBid:     0.34,
		LongAsk:     0.36,
		ShortBid:    0.20,
		ShortAsk:    0.22,
	}); err == nil {
		t.Fatal("expected error for NaN strike")
	}
}
