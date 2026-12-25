package packet

import (
	"math"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

func TestTemplateContainsRequiredFields(t *testing.T) {
	p := Template("QQQ")
	if p.Symbol != "QQQ" {
		t.Fatalf("symbol = %q", p.Symbol)
	}
	if len(p.OptionCandidates) != 1 {
		t.Fatalf("expected one blank candidate, got %d", len(p.OptionCandidates))
	}
	if p.Underlying.AboveVWAP == nil {
		t.Fatal("expected above_vwap pointer")
	}
}

func TestIncompletePacketValidation(t *testing.T) {
	p := Template("QQQ")
	v := Validate(p)
	if v.Valid {
		t.Fatal("expected invalid template packet")
	}
	if len(v.MissingFields) == 0 {
		t.Fatal("expected missing fields")
	}
}

func TestRecommendGoodCallDebitPacket(t *testing.T) {
	p := goodBasePacket()
	p.Bias = BiasBullish
	p.Setup.SetupType = SetupBreakout
	// Conservative entry: 2.49 - 2.01 = 0.48 ($48.00 <= $50.00); exit: 2.45 - 2.05 = 0.40 (> 0).
	p.OptionCandidates = []OptionCandidate{{
		StrategyHint:         StrategyCallDebit,
		Expiration:           "2026-06-26",
		LongContractID:       "QQQ260626C00500000",
		LongLegType:          OptionTypeCall,
		LongLegStrike:        500,
		LongLegBid:           2.45,
		LongLegAsk:           2.49,
		LongLegVolume:        250,
		LongLegOpenInterest:  1500,
		ShortContractID:      "QQQ260626C00501000",
		ShortLegType:         OptionTypeCall,
		ShortLegStrike:       501,
		ShortLegBid:          2.01,
		ShortLegAsk:          2.05,
		ShortLegVolume:       200,
		ShortLegOpenInterest: 1200,
		EstimatedDebit:       0.48,
		Notes:                "tight market",
	}}

	r := currentTestRecommendation(p)
	if r.Decision != strategies.DecisionCallDebitSpread {
		t.Fatalf("decision = %s (reasons=%v wait=%q)", r.Decision, r.ReasonCodes, r.WaitReason)
	}
	if r.LongContractID != "QQQ260626C00500000" || r.ShortContractID != "QQQ260626C00501000" {
		t.Fatalf("contract IDs lost: long=%q short=%q", r.LongContractID, r.ShortContractID)
	}
}

func TestRecommendGoodPutDebitPacket(t *testing.T) {
	p := goodBasePacket()
	p.Bias = BiasBearish
	p.Setup.SetupType = SetupBreakdown
	// Conservative entry: 2.34 - 1.89 = 0.45 ($45.00 <= $50.00); exit: 2.30 - 1.93 = 0.37 (> 0).
	p.OptionCandidates = []OptionCandidate{{
		StrategyHint:         StrategyPutDebit,
		Expiration:           "2026-06-26",
		LongContractID:       "QQQ260626P00499000",
		LongLegType:          OptionTypePut,
		LongLegStrike:        499,
		LongLegBid:           2.30,
		LongLegAsk:           2.34,
		LongLegVolume:        250,
		LongLegOpenInterest:  1500,
		ShortContractID:      "QQQ260626P00498000",
		ShortLegType:         OptionTypePut,
		ShortLegStrike:       498,
		ShortLegBid:          1.89,
		ShortLegAsk:          1.93,
		ShortLegVolume:       200,
		ShortLegOpenInterest: 1200,
		EstimatedDebit:       0.45,
		Notes:                "tight market",
	}}

	r := currentTestRecommendation(p)
	if r.Decision != strategies.DecisionPutDebitSpread {
		t.Fatalf("decision = %s (reasons=%v wait=%q)", r.Decision, r.ReasonCodes, r.WaitReason)
	}
}

func TestOptimisticEstimatedDebitCannotBypassRiskCheck(t *testing.T) {
	p := goodBasePacket()
	// Conservative entry: 2.55 - 2.00 = 0.55 ($55.00 > $50.00), while EstimatedDebit is 0.48 ($48.00).
	p.OptionCandidates = []OptionCandidate{{
		StrategyHint:         StrategyCallDebit,
		Expiration:           "2026-06-26",
		LongLegType:          OptionTypeCall,
		LongLegStrike:        500,
		LongLegBid:           2.45,
		LongLegAsk:           2.55,
		LongLegVolume:        250,
		LongLegOpenInterest:  1500,
		ShortLegType:         OptionTypeCall,
		ShortLegStrike:       501,
		ShortLegBid:          2.00,
		ShortLegAsk:          2.08,
		ShortLegVolume:       200,
		ShortLegOpenInterest: 1200,
		EstimatedDebit:       0.48,
	}}
	r := currentTestRecommendation(p)
	if r.Decision != strategies.DecisionWait {
		t.Fatalf("expected WAIT when conservative debit $55 exceeds $50 cap, got %s", r.Decision)
	}
}

func TestUncloseableExitQuoteRejected(t *testing.T) {
	p := goodBasePacket()
	// Long bid 0.30 - short ask 0.35 = -0.05 (uncloseable exit quote).
	p.OptionCandidates = []OptionCandidate{{
		StrategyHint:         StrategyCallDebit,
		Expiration:           "2026-06-26",
		LongLegType:          OptionTypeCall,
		LongLegStrike:        25.25,
		LongLegBid:           0.30,
		LongLegAsk:           0.34,
		LongLegVolume:        250,
		LongLegOpenInterest:  1500,
		ShortLegType:         OptionTypeCall,
		ShortLegStrike:       25.75,
		ShortLegBid:          0.31,
		ShortLegAsk:          0.35,
		ShortLegVolume:       200,
		ShortLegOpenInterest: 1200,
		EstimatedDebit:       0.03,
	}}
	r := currentTestRecommendation(p)
	if r.Decision != strategies.DecisionWait {
		t.Fatalf("expected WAIT for uncloseable exit quote, got %s", r.Decision)
	}
}

func TestFractionalStrikePrecisionPreserved(t *testing.T) {
	gotPut := formatSpread(OptionCandidate{
		LongLegType:    OptionTypePut,
		LongLegStrike:  25.50,
		ShortLegStrike: 25.00,
	}, time.Date(2026, 7, 17, 0, 0, 0, 0, time.UTC))
	if gotPut != "25.50P/25P 2026-07-17" {
		t.Fatalf("put spread label = %q, want %q", gotPut, "25.50P/25P 2026-07-17")
	}

	gotCall := formatSpread(OptionCandidate{
		LongLegType:    OptionTypeCall,
		LongLegStrike:  25.25,
		ShortLegStrike: 25.75,
	}, time.Date(2026, 7, 17, 0, 0, 0, 0, time.UTC))
	if gotCall != "25.25C/25.75C 2026-07-17" {
		t.Fatalf("call spread label = %q, want %q", gotCall, "25.25C/25.75C 2026-07-17")
	}
}

func TestCrossedAndNaNQuotesRejected(t *testing.T) {
	p := goodBasePacket()
	p.OptionCandidates = []OptionCandidate{{
		StrategyHint:         StrategyCallDebit,
		Expiration:           "2026-06-26",
		LongLegType:          OptionTypeCall,
		LongLegStrike:        500,
		LongLegBid:           2.60,
		LongLegAsk:           2.50,
		LongLegVolume:        250,
		LongLegOpenInterest:  1500,
		ShortLegType:         OptionTypeCall,
		ShortLegStrike:       501,
		ShortLegBid:          2.00,
		ShortLegAsk:          2.05,
		ShortLegVolume:       200,
		ShortLegOpenInterest: 1200,
		EstimatedDebit:       0.45,
	}}
	if r := currentTestRecommendation(p); r.Decision != strategies.DecisionWait {
		t.Fatalf("expected WAIT for crossed quote, got %s", r.Decision)
	}
	p.OptionCandidates[0].LongLegBid = math.NaN()
	if r := currentTestRecommendation(p); r.Decision != strategies.DecisionWait {
		t.Fatalf("expected WAIT for NaN quote, got %s", r.Decision)
	}
}

func TestBadLiquidityForcesWait(t *testing.T) {
	p := goodBasePacket()
	p.OptionCandidates = []OptionCandidate{{
		StrategyHint:         StrategyCallDebit,
		Expiration:           "2026-06-26",
		LongLegType:          OptionTypeCall,
		LongLegStrike:        500,
		LongLegBid:           2.00,
		LongLegAsk:           3.00,
		LongLegVolume:        250,
		LongLegOpenInterest:  1500,
		ShortLegType:         OptionTypeCall,
		ShortLegStrike:       501,
		ShortLegBid:          1.40,
		ShortLegAsk:          2.30,
		ShortLegVolume:       200,
		ShortLegOpenInterest: 1200,
		EstimatedDebit:       0.65,
	}}
	r := currentTestRecommendation(p)
	if r.Decision != strategies.DecisionWait {
		t.Fatalf("decision = %s", r.Decision)
	}
}

func TestOverMaxRiskForcesWait(t *testing.T) {
	p := goodBasePacket()
	p.OptionCandidates = []OptionCandidate{{
		StrategyHint:         StrategyCallDebit,
		Expiration:           "2026-06-26",
		LongLegType:          OptionTypeCall,
		LongLegStrike:        500,
		LongLegBid:           2.45,
		LongLegAsk:           2.55,
		LongLegVolume:        250,
		LongLegOpenInterest:  1500,
		ShortLegType:         OptionTypeCall,
		ShortLegStrike:       501,
		ShortLegBid:          2.00,
		ShortLegAsk:          2.08,
		ShortLegVolume:       200,
		ShortLegOpenInterest: 1200,
		EstimatedDebit:       0.75,
	}}
	r := currentTestRecommendation(p)
	if r.Decision != strategies.DecisionWait {
		t.Fatalf("decision = %s", r.Decision)
	}
}

func TestNoTriggerInvalidationForcesWait(t *testing.T) {
	p := goodBasePacket()
	p.Setup.TriggerLevel = 0
	p.Setup.InvalidationLevel = 0
	r := currentTestRecommendation(p)
	if r.Decision != strategies.DecisionWait {
		t.Fatalf("decision = %s", r.Decision)
	}
}

func goodBasePacket() Packet {
	aboveVWAP := true
	return Packet{
		Symbol:         "QQQ",
		Timestamp:      "2026-06-25T09:45:00Z",
		AccountMaxRisk: 50,
		TradeWindow:    TradeWindowDTE13,
		Bias:           BiasBullish,
		Goal:           GoalDayTrade,
		Underlying: Underlying{
			CurrentPrice:       499.2,
			PremarketDirection: "UP",
			DayHigh:            500.1,
			DayLow:             497.8,
			VWAP:               498.7,
			AboveVWAP:          &aboveVWAP,
			OpeningRangeHigh:   499.5,
			OpeningRangeLow:    498.3,
			MajorSupport:       497.5,
			MajorResistance:    500.0,
			RelativeVolume:     1.8,
			SPYDirection:       "UP",
			QQQDirection:       "UP",
			Notes:              "clean trend",
		},
		Setup: Setup{
			SetupType:         SetupBreakout,
			TriggerLevel:      499.6,
			InvalidationLevel: 498.5,
			ConfirmationNotes: "opening range break with tape support",
			EarningsSoon:      false,
			MajorNews:         "",
		},
	}
}

func TestReopenWithoutTrustedClockOrEvidenceWaits(t *testing.T) {
	p := goodBasePacket()
	p.OptionCandidates = []OptionCandidate{{
		StrategyHint: StrategyCallDebit, Expiration: "2026-06-26", LongLegType: OptionTypeCall, ShortLegType: OptionTypeCall,
		LongLegStrike: 500, LongLegBid: 2.45, LongLegAsk: 2.49, LongLegVolume: 250, LongLegOpenInterest: 1500,
		ShortLegStrike: 501, ShortLegBid: 2.01, ShortLegAsk: 2.05, ShortLegVolume: 200, ShortLegOpenInterest: 1200, EstimatedDebit: 0.48,
	}}
	if got := Recommend(p, "", "", 50, config.Default()); got.Decision != "WAIT" {
		t.Error("reopened historical packet produced a direction")
	}
	at, _ := ParseTimestamp(p.Timestamp)
	p.OptionCandidates[0].RequestedFeed = "indicative"
	if got := RecommendWithClock(p, "", "", 50, config.Default(), at); got.Decision != "WAIT" {
		t.Error("indicative request with no session evidence passed")
	}
	if _, err := ParseTimestamp("2026-06-25 10:00:00"); err == nil {
		t.Error("accepted timezone-free time")
	}
}

// Supply the real evidence fields required by the current recommendation path
// to the pre-existing scoring and pricing cases.
func currentTestPacket(p Packet) (Packet, time.Time) {
	at := time.Date(2026, 6, 25, 14, 30, 0, 0, time.UTC)
	p.Timestamp = at.Format(time.RFC3339)
	p.Evidence = &SessionEvidence{Regular: true, ChainComplete: true, OpeningRange: true, VWAP: true, UnderlyingAt: at, Close: at.Add(5 * time.Hour)}
	for i := range p.OptionCandidates {
		c := &p.OptionCandidates[i]
		if c.LongContractID == "" {
			c.LongContractID = "long"
			c.ShortContractID = "short"
		}
		c.LongQuoteTimestamp, c.ShortQuoteTimestamp = p.Timestamp, p.Timestamp
		c.LongBidSize, c.LongAskSize, c.ShortBidSize, c.ShortAskSize = 5, 5, 5, 5
		c.LongVolumeDate, c.ShortVolumeDate = "2026-06-25", "2026-06-25"
		c.LongOpenInterestDate, c.ShortOpenInterestDate = "2026-06-24", "2026-06-24"
		c.LongDeliverableShares, c.ShortDeliverableShares = 100, 100
		c.QuoteFeed, c.RequestedFeed, c.QuoteFeedProvenance = "opra", "opra", "RETURNED"
	}
	return p, at
}

func currentTestRecommendation(p Packet) RecommendationResult {
	p, at := currentTestPacket(p)
	cfg := config.Default()
	cfg.Fees.Known = true
	return RecommendWithClock(p, "x.json", "sha", 50, cfg, at)
}

func TestReopenRechecksSessionAndLegEvidence(t *testing.T) {
	p := goodBasePacket()
	p.OptionCandidates = []OptionCandidate{{
		StrategyHint: StrategyCallDebit, Expiration: "2026-06-26", LongLegType: OptionTypeCall, ShortLegType: OptionTypeCall,
		LongContractID: "QQQ260626C00500000", ShortContractID: "QQQ260626C00501000",
		LongLegStrike: 500, LongLegBid: 2.45, LongLegAsk: 2.49, LongLegVolume: 250, LongLegOpenInterest: 1500,
		ShortLegStrike: 501, ShortLegBid: 2.01, ShortLegAsk: 2.05, ShortLegVolume: 200, ShortLegOpenInterest: 1200, EstimatedDebit: 0.48,
	}}
	for reason, mutate := range map[string]func(*SessionEvidence, *OptionCandidate, *config.Config){
		"":                     func(*SessionEvidence, *OptionCandidate, *config.Config) {},
		"PARTIAL_OPTION_CHAIN": func(e *SessionEvidence, _ *OptionCandidate, _ *config.Config) { e.ChainComplete = false },
		"WAIT_FOR_MARKET_OPEN": func(e *SessionEvidence, _ *OptionCandidate, _ *config.Config) { e.Regular = false },
		"STALE_DATA": func(e *SessionEvidence, _ *OptionCandidate, _ *config.Config) {
			e.UnderlyingAt = e.UnderlyingAt.Add(-21 * time.Minute)
		},
		"OPENING_RANGE_UNAVAILABLE":      func(e *SessionEvidence, _ *OptionCandidate, _ *config.Config) { e.OpeningRange = false },
		"VWAP_UNAVAILABLE":               func(e *SessionEvidence, _ *OptionCandidate, _ *config.Config) { e.VWAP = false },
		"MISSING_QUOTE_SIZE":             func(_ *SessionEvidence, c *OptionCandidate, _ *config.Config) { c.LongAskSize = 0 },
		"INDICATIVE_QUOTE":               func(_ *SessionEvidence, c *OptionCandidate, _ *config.Config) { c.RequestedFeed = "indicative" },
		"MISSING_OPTION_QUOTE_TIMESTAMP": func(_ *SessionEvidence, c *OptionCandidate, _ *config.Config) { c.ShortQuoteTimestamp = "" },
		"INVALID_LIQUIDITY_DATE":         func(_ *SessionEvidence, c *OptionCandidate, _ *config.Config) { c.ShortVolumeDate = "2026-06-24" },
		"STRATEGY_NOT_ALLOWED": func(_ *SessionEvidence, _ *OptionCandidate, cfg *config.Config) {
			cfg.Filters.AllowedStrategies = []string{"PUT_DEBIT_SPREAD"}
		},
		"NO_ALLOWED_SPREAD_WIDTH": func(_ *SessionEvidence, _ *OptionCandidate, cfg *config.Config) {
			cfg.Filters.AllowedWidths = []float64{2}
		},
	} {
		q, at := currentTestPacket(p)
		cfg := config.Default()
		cfg.Fees.Known = true
		mutate(q.Evidence, &q.OptionCandidates[0], cfg)
		r := RecommendWithClock(q, "", "", 50, cfg, at)
		if reason == "" {
			if r.Decision != strategies.DecisionCallDebitSpread {
				t.Fatal(r.ReasonCodes)
			}
			for _, later := range []time.Time{at.Add(6 * time.Minute), at.Add(5 * time.Hour), at.AddDate(0, 0, 4)} {
				if got := RecommendWithClock(q, "", "", 50, cfg, later); got.Decision != "WAIT" {
					t.Fatal(later)
				}
			}
		} else if r.Decision != "WAIT" || !containsString(r.ReasonCodes, reason) {
			t.Errorf("want %s got %v", reason, r.ReasonCodes)
		}
	}
}
