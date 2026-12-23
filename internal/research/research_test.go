package research

import (
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

func TestMissingExitQuoteNeverUsesExpirationPayoff(t *testing.T) {
	spotAtExp := 24.00
	obs := TradeObservation{
		ObservationID:      "obs1",
		Symbol:             "PFE",
		EntryDate:          "2026-07-06",
		ExitDate:           "2026-07-16",
		Expiration:         "2026-07-17",
		LongContractID:     "PFE260717P00025000",
		ShortContractID:    "PFE260717P00024500",
		LongStrike:         25.00,
		ShortStrike:        24.50,
		IsCall:             false,
		ConservativeEntry:  0.12,
		EntryFeesUSD:       1.08,
		ExitFeesUSD:        1.08,
		UnderlyingAtExpiry: &spotAtExp,
		ExitQuotes:         nil, // missing historical exit quotes!
	}
	out := EvaluateExit(obs, DefaultFixedExitRule(), SlippageStress{FeeMultiplier: 1.0})
	if out.HasActualExitQuote {
		t.Fatal("expected HasActualExitQuote = false")
	}
	if out.ExitStatus != "MISSING_HISTORICAL_EXIT_QUOTE" {
		t.Fatalf("ExitStatus = %q, want MISSING_HISTORICAL_EXIT_QUOTE", out.ExitStatus)
	}
	if out.NetPnLUSD != nil || out.PositiveNetPnL != nil {
		t.Fatalf("realized net P&L must be nil when exit quote is missing: %+v", out)
	}
	if out.ExpirationScenarioLabel != "EXPIRATION_PAYOFF_SCENARIO_ONLY" || out.ExpirationScenarioGross == nil || *out.ExpirationScenarioGross != 38.00 {
		t.Fatalf("expiration scenario must be labeled separately: %+v", out)
	}
}

func TestTargetExitTimestampRespectsWeekendsAndEarlyClose(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	cases := []struct {
		name string
		exp  time.Time
		want string
	}{
		// Mon July 6, 2026 -> skips Sat/Sun and Fri July 3 (observed July 4 holiday) -> Thu July 2 15:30 ET.
		{"july_4_observed", time.Date(2026, 7, 6, 0, 0, 0, 0, time.UTC), "2026-07-02 15:30"},
		// Mon Nov 30, 2026 -> skips Sat/Sun -> Fri Nov 27 (day after Thanksgiving 13:00 ET early close) -> 12:30 ET.
		{"day_after_thanksgiving", time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC), "2026-11-27 12:30"},
		// Fri Dec 25, 2026 (Christmas) -> Thu Dec 24 (13:00 ET early close) -> 12:30 ET.
		{"christmas_eve_from_holiday", time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), "2026-12-24 12:30"},
		// Mon Dec 28, 2026 -> skips Sat/Sun and Fri Dec 25 holiday -> Thu Dec 24 (13:00 ET early close) -> 12:30 ET.
		{"christmas_eve_from_monday", time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC), "2026-12-24 12:30"},
	}
	for _, tc := range cases {
		got := TargetExitTimestamp(tc.exp, DefaultFixedExitRule()).In(ny).Format("2006-01-02 15:04")
		if got != tc.want {
			t.Fatalf("%s: target exit = %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestPurgedWalkForwardExcludesOverlappingLabelsAndBlocksSynthetic(t *testing.T) {
	obs := make([]TradeObservation, 0, 40)
	base := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 40; i++ {
		entry := base.AddDate(0, 0, i*2)
		// Deliberately long holding window (10 days) so overlapping labels MUST be purged at fold boundaries.
		exit := entry.AddDate(0, 0, 10)
		exitCredit := 0.16
		if i%4 == 0 {
			exitCredit = 0.08 // partial loss
		}
		if i%5 == 0 {
			exitCredit = 0.22 // bigger partial win
		}
		obs = append(obs, TradeObservation{
			ObservationID:     time.Duration(i).String(),
			Symbol:            "PFE",
			EntryDate:         entry.Format("2006-01-02"),
			ExitDate:          exit.Format("2006-01-02"),
			Expiration:        exit.AddDate(0, 0, 1).Format("2006-01-02"),
			LongContractID:    "L",
			ShortContractID:   "S",
			LongStrike:        25.00,
			ShortStrike:       24.50,
			IsCall:            false,
			ConservativeEntry: 0.12,
			EntryFeesUSD:      1.08,
			ExitFeesUSD:       1.08,
			Synthetic:         true, // Synthetic must NEVER qualify!
			Features: PointInTimeFeatures{
				PriceVsSMA20:      float64(i%3-1) * 0.02,
				RelStrengthSPY20D: float64(i%2) * 0.03,
				ATR14Pct:          0.02,
			},
			ExitQuotes: &replay.ExitQuoteSnapshot{
				Symbol:   "PFE",
				ExitRule: DefaultFixedExitRule().Name,
				Quotes: map[string]replay.ExitContractQuote{
					"L": {ContractID: "L", Bid: exitCredit + 0.10, Ask: exitCredit + 0.12},
					"S": {ContractID: "S", Bid: 0.08, Ask: 0.10},
				},
			},
		})
	}

	rep := RunPurgedWalkForward(obs, DefaultEvalConfig())
	if rep.PurgedObservations == 0 {
		t.Fatal("expected overlapping observations to be purged across walk-forward boundaries")
	}
	if rep.Qualified || rep.Decision != strategies.DecisionWait {
		t.Fatalf("synthetic archive must NOT qualify: qualified=%v decision=%s", rep.Qualified, rep.Decision)
	}
	if rep.HoldoutSampleSize == 0 || rep.HoldoutMetrics == nil {
		t.Fatalf("expected untouched chronological holdout sample and HoldoutMetrics, size=%d metrics=%v", rep.HoldoutSampleSize, rep.HoldoutMetrics)
	}
	if rep.Metrics.BrierScoreBaseline == nil || rep.Metrics.BrierScoreConditional == nil {
		t.Fatal("expected computed Brier scores on evaluated archive")
	}
	if len(rep.StressSensitivity) == 0 {
		t.Fatal("expected stress sensitivity scenarios")
	}
}

func TestPointInTimeFeaturesStrictlyCausal(t *testing.T) {
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	var bars []marketdata.Candle
	for i := 0; i < 60; i++ {
		c := 100.0 + float64(i)
		if i == 59 {
			c = 9999.0 // future spike MUST NOT leak when asOf is day 30!
		}
		bars = append(bars, marketdata.Candle{Time: base.AddDate(0, 0, i), Open: c, High: c + 1, Low: c - 1, Close: c, Volume: 1000})
	}
	asOf := base.AddDate(0, 0, 30)
	f := ExtractPointInTimeFeatures(bars, bars, bars, asOf, 0.25)
	if f.PriceVsSMA20 > 1.0 {
		t.Fatalf("future bar leaked into causal features: %+v", f)
	}
}

func TestEmptyArchiveReturnsWaitWithNullMetrics(t *testing.T) {
	rep := RunPurgedWalkForward(nil, DefaultEvalConfig())
	if rep.Decision != strategies.DecisionWait || rep.Qualified || !rep.UnverifiedMetricsNull {
		t.Fatalf("empty archive must return WAIT with null metrics: %+v", rep)
	}
	if rep.Metrics.ProbPositiveNetPnL != nil || rep.Metrics.ExpectedNetPnLUSD != nil || rep.Metrics.BrierScoreConditional != nil {
		t.Fatalf("metrics must be null for empty archive: %+v", rep.Metrics)
	}
}

func TestStressSensitivityDisqualifiesMarginalStrategy(t *testing.T) {
	// Non-synthetic observations that are marginally positive at baseline (+$1.84 net),
	// but flip negative under extra slippage ($0.02/leg = $8.00 round-trip).
	obs := make([]TradeObservation, 0, 40)
	base := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 40; i++ {
		entry := base.AddDate(0, 0, i*3)
		exit := entry.AddDate(0, 0, 2)
		obs = append(obs, TradeObservation{
			ObservationID:     time.Duration(i).String(),
			Symbol:            "PFE",
			EntryDate:         entry.Format("2006-01-02"),
			ExitDate:          exit.Format("2006-01-02"),
			Expiration:        exit.AddDate(0, 0, 1).Format("2006-01-02"),
			LongContractID:    "L",
			ShortContractID:   "S",
			LongStrike:        25.00,
			ShortStrike:       24.50,
			IsCall:            false,
			ConservativeEntry: 0.12,
			EntryFeesUSD:      1.08,
			ExitFeesUSD:       1.08,
			Synthetic:         false,
			Features:          PointInTimeFeatures{PriceVsSMA20: float64(i%3) * 0.01},
			ExitQuotes: &replay.ExitQuoteSnapshot{
				Symbol:   "PFE",
				ExitRule: DefaultFixedExitRule().Name,
				Quotes: map[string]replay.ExitContractQuote{
					// Exit credit = 0.26 - 0.10 = 0.16; gross = +$4.00; net = +$1.84 (> 0 baseline, < 0 with +$0.02/leg slip!).
					"L": {ContractID: "L", Bid: 0.26, Ask: 0.28},
					"S": {ContractID: "S", Bid: 0.08, Ask: 0.10},
				},
			},
		})
	}
	rep := RunPurgedWalkForward(obs, DefaultEvalConfig())
	if rep.Qualified || rep.Decision != strategies.DecisionWait {
		t.Fatalf("marginal strategy failing stress must NOT qualify: qualified=%v decision=%s", rep.Qualified, rep.Decision)
	}
	sawNegativeStress := false
	for _, s := range rep.StressSensitivity {
		if s.Label == "extra_slip_0.02_per_leg" && !s.PositiveExpectancy {
			sawNegativeStress = true
		}
	}
	if !sawNegativeStress {
		t.Fatalf("expected extra_slip_0.02_per_leg stress scenario to turn negative: %+v", rep.StressSensitivity)
	}
}

func TestNewsAnnotationsCannotOverrideHardGates(t *testing.T) {
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC))
	ef, err := rp.EventCoverage("PFE")
	if err != nil || ef == nil || len(ef.News) == 0 {
		t.Fatalf("expected PFE event news fixture, err=%v ef=%+v", err, ef)
	}
	for _, n := range ef.News {
		if !n.CannotOverrideHardGates {
			t.Fatalf("news annotation must set CannotOverrideHardGates=true: %+v", n)
		}
	}
	// Even with strongly bullish news attached, a missing exit quote must still return MISSING_HISTORICAL_EXIT_QUOTE.
	obs := TradeObservation{
		ObservationID:     "news_test",
		Symbol:            "PFE",
		EntryDate:         "2026-07-06",
		ExitDate:          "2026-07-16",
		Expiration:        "2026-07-17",
		LongContractID:    "PFE260717P00025500",
		ShortContractID:   "PFE260717P00025000",
		LongStrike:        25.50,
		ShortStrike:       25.00,
		IsCall:            false,
		ConservativeEntry: 0.16,
		EntryFeesUSD:      1.08,
		ExitFeesUSD:       1.08,
		News: []replay.NewsAnnotation{{
			Timestamp:               time.Date(2026, 7, 6, 12, 0, 0, 0, time.UTC),
			Source:                  "test_wire",
			Headline:                "Bullish headline",
			Sentiment:               "bullish",
			CannotOverrideHardGates: true,
		}},
	}
	out := EvaluateExit(obs, DefaultFixedExitRule(), SlippageStress{FeeMultiplier: 1.0})
	if out.HasActualExitQuote || out.ExitStatus != "MISSING_HISTORICAL_EXIT_QUOTE" {
		t.Fatalf("bullish news must never override missing exit quote: %+v", out)
	}
}
