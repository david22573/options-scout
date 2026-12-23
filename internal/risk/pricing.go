package risk

import (
	"fmt"
	"strings"

	"github.com/shopspring/decimal"
)

// CostSchedule defines explicit fees and slippage assumptions for a 2-leg vertical spread.
// When Known is false, costs are treated as unknown and disallowed for qualification in strict profiles.
type CostSchedule struct {
	Known               bool    `json:"known" yaml:"known"`
	CommissionPerLeg    float64 `json:"commission_per_leg" yaml:"commission_per_leg"`
	RegulatoryFeePerLeg float64 `json:"regulatory_fee_per_leg" yaml:"regulatory_fee_per_leg"`
	EntrySlippagePerLeg float64 `json:"entry_slippage_per_leg" yaml:"entry_slippage_per_leg"`
	ExitSlippagePerLeg  float64 `json:"exit_slippage_per_leg" yaml:"exit_slippage_per_leg"`
	SlippageAssumption  string  `json:"slippage_assumption,omitempty" yaml:"slippage_assumption,omitempty"`
}

// DebitPricingInput holds leg quotes, optional supplied estimate, and cost assumptions.
type DebitPricingInput struct {
	LongStrike    float64
	ShortStrike   float64
	IsCall        bool
	LongBid       float64
	LongAsk       float64
	ShortBid      float64
	ShortAsk      float64
	SuppliedDebit float64
	Costs         CostSchedule
}

// FeeBreakdown reports exact dollar fees and slippage for a 2-leg round-trip vertical spread.
type FeeBreakdown struct {
	Known              bool    `json:"known"`
	EntryFeesUSD       float64 `json:"entry_fees_usd"`
	ExitFeesUSD        float64 `json:"exit_fees_usd"`
	TotalFeesUSD       float64 `json:"total_fees_usd"`
	EntrySlippageUSD   float64 `json:"entry_slippage_usd"`
	ExitSlippageUSD    float64 `json:"exit_slippage_usd"`
	TotalSlippageUSD   float64 `json:"total_slippage_usd"`
	TotalCostsUSD      float64 `json:"total_costs_usd"`
	EntryFeesCents     int64   `json:"-"`
	ExitFeesCents      int64   `json:"-"`
	TotalFeesCents     int64   `json:"-"`
	EntrySlippageCents int64   `json:"-"`
	ExitSlippageCents  int64   `json:"-"`
	TotalSlippageCents int64   `json:"-"`
	TotalCostsCents    int64   `json:"-"`
	SlippageAssumption string  `json:"slippage_assumption,omitempty"`
}

// NetScenario describes a single deterministic payoff scenario (never a probability claim).
type NetScenario struct {
	Label           string  `json:"label"`
	UnderlyingPrice float64 `json:"underlying_price,omitempty"`
	GrossPnLUSD     float64 `json:"gross_pnl_usd"`
	CostsUSD        float64 `json:"costs_usd"`
	NetPnLUSD       float64 `json:"net_pnl_usd"`
	Note            string  `json:"note,omitempty"`
}

// DebitSpreadPricing contains conservative entry/exit estimates, midpoint (display-only),
// exact integer-cent risk metrics, spread friction, fees, and net payoff scenarios.
type DebitSpreadPricing struct {
	SpreadWidthUSD            float64       `json:"spread_width_usd"`
	ConservativeEntryDebit    float64       `json:"conservative_entry_debit"`
	MidpointDebit             float64       `json:"midpoint_debit"`
	SuppliedDebit             float64       `json:"supplied_debit,omitempty"`
	EffectiveEntryDebit       float64       `json:"effective_entry_debit"`
	OptimisticEstimateIgnored bool          `json:"optimistic_estimate_ignored,omitempty"`
	ConservativeExitCredit    float64       `json:"conservative_exit_credit"`
	UncloseableQuote          bool          `json:"uncloseable_quote"`
	UncloseableReason         string        `json:"uncloseable_reason,omitempty"`
	CombinedSpreadFrictionUSD float64       `json:"combined_spread_friction_usd"`
	CombinedSpreadFrictionPct float64       `json:"combined_spread_friction_pct"`
	GrossMaxRiskUSD           float64       `json:"gross_max_risk_usd"`
	GrossMaxProfitUSD         float64       `json:"gross_max_profit_usd"`
	ExpiryBreakeven           float64       `json:"expiry_breakeven"`
	AllInRiskUSD              float64       `json:"all_in_risk_usd"`
	MaxNetGainUSD             float64       `json:"max_net_gain_usd"`
	GrossRiskCents            int64         `json:"-"`
	MaxGrossProfitCents       int64         `json:"-"`
	AllInRiskCents            int64         `json:"-"`
	MaxNetGainCents           int64         `json:"-"`
	Fees                      FeeBreakdown  `json:"fees"`
	Math                      SpreadMath    `json:"-"`
	NetScenarios              []NetScenario `json:"net_scenarios"`
}

// EvaluateDebitSpread performs strict input validation, conservative debit/exit modeling,
// exact monetary math, and net payoff scenarios. Never assumes midpoint fills.
func EvaluateDebitSpread(in DebitPricingInput) (DebitSpreadPricing, error) {
	if err := ValidateFinitePositive(in.LongStrike, "long_strike"); err != nil {
		return DebitSpreadPricing{}, err
	}
	if err := ValidateFinitePositive(in.ShortStrike, "short_strike"); err != nil {
		return DebitSpreadPricing{}, err
	}
	if err := ValidateFinitePositive(in.LongBid, "long_bid"); err != nil {
		return DebitSpreadPricing{}, err
	}
	if err := ValidateFinitePositive(in.LongAsk, "long_ask"); err != nil {
		return DebitSpreadPricing{}, err
	}
	if err := ValidateFinitePositive(in.ShortBid, "short_bid"); err != nil {
		return DebitSpreadPricing{}, err
	}
	if err := ValidateFinitePositive(in.ShortAsk, "short_ask"); err != nil {
		return DebitSpreadPricing{}, err
	}
	if in.LongBid > in.LongAsk {
		return DebitSpreadPricing{}, fmt.Errorf("CROSSED_QUOTE: long leg bid %.4f > ask %.4f", in.LongBid, in.LongAsk)
	}
	if in.ShortBid > in.ShortAsk {
		return DebitSpreadPricing{}, fmt.Errorf("CROSSED_QUOTE: short leg bid %.4f > ask %.4f", in.ShortBid, in.ShortAsk)
	}
	if err := ValidateFiniteNonNegative(in.SuppliedDebit, "supplied_debit"); err != nil {
		return DebitSpreadPricing{}, err
	}
	if in.Costs.Known {
		if err := ValidateFiniteNonNegative(in.Costs.CommissionPerLeg, "commission_per_leg"); err != nil {
			return DebitSpreadPricing{}, err
		}
		if err := ValidateFiniteNonNegative(in.Costs.RegulatoryFeePerLeg, "regulatory_fee_per_leg"); err != nil {
			return DebitSpreadPricing{}, err
		}
		if err := ValidateFiniteNonNegative(in.Costs.EntrySlippagePerLeg, "entry_slippage_per_leg"); err != nil {
			return DebitSpreadPricing{}, err
		}
		if err := ValidateFiniteNonNegative(in.Costs.ExitSlippagePerLeg, "exit_slippage_per_leg"); err != nil {
			return DebitSpreadPricing{}, err
		}
	}

	dLongBid := decimal.NewFromFloat(in.LongBid)
	dLongAsk := decimal.NewFromFloat(in.LongAsk)
	dShortBid := decimal.NewFromFloat(in.ShortBid)
	dShortAsk := decimal.NewFromFloat(in.ShortAsk)

	// Conservative entry: buy long at ask, sell short at bid.
	dConservativeEntry := dLongAsk.Sub(dShortBid)
	if !dConservativeEntry.IsPositive() {
		return DebitSpreadPricing{}, fmt.Errorf("NON_POSITIVE_DEBIT: conservative entry debit %.4f <= 0", dConservativeEntry.InexactFloat64())
	}

	// Midpoint debit (informational only — never used for risk cap qualification).
	two := decimal.NewFromInt(2)
	dLongMid := dLongBid.Add(dLongAsk).Div(two)
	dShortMid := dShortBid.Add(dShortAsk).Div(two)
	dMidEntry := dLongMid.Sub(dShortMid)

	// Never allow an optimistic supplied estimate below conservative entry to bypass risk checks.
	dEffectiveEntry := dConservativeEntry
	optimisticIgnored := false
	if in.SuppliedDebit > 0 {
		dSupplied := decimal.NewFromFloat(in.SuppliedDebit)
		if dSupplied.GreaterThan(dConservativeEntry) {
			dEffectiveEntry = dSupplied
		} else if dSupplied.LessThan(dConservativeEntry) {
			optimisticIgnored = true
		}
	}

	// Conservative exit: sell long at bid, buy short back at ask.
	dConservativeExit := dLongBid.Sub(dShortAsk)
	uncloseable := !dConservativeExit.IsPositive()
	uncloseableReason := ""
	if uncloseable {
		uncloseableReason = "ZERO_OR_NEGATIVE_EXIT_QUOTE"
	}

	// Combined spread friction (sum of bid-ask widths in dollars, plus round-trip % of conservative debit).
	dFrictionUSD := dLongAsk.Sub(dLongBid).Add(dShortAsk.Sub(dShortBid)).Mul(hundred)
	dFrictionPct := dConservativeEntry.Sub(dConservativeExit).Div(dConservativeEntry)

	sm, err := CalcDebitSpread(in.LongStrike, in.ShortStrike, dEffectiveEntry.InexactFloat64(), in.IsCall)
	if err != nil {
		return DebitSpreadPricing{}, err
	}

	grossRiskCents := dEffectiveEntry.Mul(hundred).Mul(hundred).Round(0).IntPart()
	maxGrossProfitCents := decimal.NewFromFloat(sm.SpreadWidth).Sub(dEffectiveEntry).Mul(hundred).Mul(hundred).Round(0).IntPart()

	fees := FeeBreakdown{
		Known:              in.Costs.Known,
		SlippageAssumption: strings.TrimSpace(in.Costs.SlippageAssumption),
	}
	if in.Costs.Known {
		dPerLegFee := decimal.NewFromFloat(in.Costs.CommissionPerLeg).Add(decimal.NewFromFloat(in.Costs.RegulatoryFeePerLeg))
		entryFeesCents := dPerLegFee.Mul(two).Mul(hundred).Round(0).IntPart()
		exitFeesCents := entryFeesCents
		entrySlipCents := decimal.NewFromFloat(in.Costs.EntrySlippagePerLeg).Mul(two).Mul(hundred).Mul(hundred).Round(0).IntPart()
		exitSlipCents := decimal.NewFromFloat(in.Costs.ExitSlippagePerLeg).Mul(two).Mul(hundred).Mul(hundred).Round(0).IntPart()

		fees.EntryFeesCents = entryFeesCents
		fees.ExitFeesCents = exitFeesCents
		fees.TotalFeesCents = entryFeesCents + exitFeesCents
		fees.EntrySlippageCents = entrySlipCents
		fees.ExitSlippageCents = exitSlipCents
		fees.TotalSlippageCents = entrySlipCents + exitSlipCents
		fees.TotalCostsCents = fees.TotalFeesCents + fees.TotalSlippageCents

		fees.EntryFeesUSD = CentsToDollars(entryFeesCents)
		fees.ExitFeesUSD = CentsToDollars(exitFeesCents)
		fees.TotalFeesUSD = CentsToDollars(fees.TotalFeesCents)
		fees.EntrySlippageUSD = CentsToDollars(entrySlipCents)
		fees.ExitSlippageUSD = CentsToDollars(exitSlipCents)
		fees.TotalSlippageUSD = CentsToDollars(fees.TotalSlippageCents)
		fees.TotalCostsUSD = CentsToDollars(fees.TotalCostsCents)
	}

	// All-in worst-case planned-close risk includes entry debit + round-trip fees + entry/exit slippage.
	allInRiskCents := grossRiskCents + fees.TotalCostsCents
	maxNetGainCents := maxGrossProfitCents - fees.TotalCostsCents

	// Deterministic payoff scenarios (clearly separated from probabilities).
	midStrike := (in.LongStrike + in.ShortStrike) / 2.0
	midGrossPnL, _, _ := ExpiryPayoff(in.LongStrike, in.ShortStrike, dEffectiveEntry.InexactFloat64(), midStrike, in.IsCall)
	immediateGrossCents := dConservativeExit.Sub(dEffectiveEntry).Mul(hundred).Mul(hundred).Round(0).IntPart()

	scenarios := []NetScenario{
		{
			Label:       "IMMEDIATE_EXIT_AT_CONSERVATIVE_QUOTES",
			GrossPnLUSD: CentsToDollars(immediateGrossCents),
			CostsUSD:    fees.TotalCostsUSD,
			NetPnLUSD:   CentsToDollars(immediateGrossCents - fees.TotalCostsCents),
			Note:        "Entry at long ask minus short bid; exit at long bid minus short ask",
		},
		{
			Label:           "EXPIRY_MAX_LOSS",
			UnderlyingPrice: in.LongStrike,
			GrossPnLUSD:     -CentsToDollars(grossRiskCents),
			CostsUSD:        fees.TotalCostsUSD,
			NetPnLUSD:       -CentsToDollars(allInRiskCents),
			Note:            "Full debit lost plus fees and slippage (expiration scenario only; plan exits before expiry)",
		},
		{
			Label:           "EXPIRY_MID_STRIKE",
			UnderlyingPrice: midStrike,
			GrossPnLUSD:     midGrossPnL,
			CostsUSD:        fees.TotalCostsUSD,
			NetPnLUSD:       CentsToDollars(mustCents(midGrossPnL) - fees.TotalCostsCents),
			Note:            fmt.Sprintf("At underlying $%.2f at expiry (expiration scenario only)", midStrike),
		},
		{
			Label:           "EXPIRY_MAX_GAIN",
			UnderlyingPrice: in.ShortStrike,
			GrossPnLUSD:     CentsToDollars(maxGrossProfitCents),
			CostsUSD:        fees.TotalCostsUSD,
			NetPnLUSD:       CentsToDollars(maxNetGainCents),
			Note:            "Full spread width achieved at expiry (expiration scenario only)",
		},
	}

	return DebitSpreadPricing{
		SpreadWidthUSD:            sm.SpreadWidth,
		ConservativeEntryDebit:    dConservativeEntry.Round(4).InexactFloat64(),
		MidpointDebit:             dMidEntry.Round(4).InexactFloat64(),
		SuppliedDebit:             in.SuppliedDebit,
		EffectiveEntryDebit:       dEffectiveEntry.Round(4).InexactFloat64(),
		OptimisticEstimateIgnored: optimisticIgnored,
		ConservativeExitCredit:    dConservativeExit.Round(4).InexactFloat64(),
		UncloseableQuote:          uncloseable,
		UncloseableReason:         uncloseableReason,
		CombinedSpreadFrictionUSD: dFrictionUSD.Round(2).InexactFloat64(),
		CombinedSpreadFrictionPct: dFrictionPct.Round(4).InexactFloat64(),
		GrossMaxRiskUSD:           CentsToDollars(grossRiskCents),
		GrossMaxProfitUSD:         CentsToDollars(maxGrossProfitCents),
		ExpiryBreakeven:           sm.Breakeven,
		AllInRiskUSD:              CentsToDollars(allInRiskCents),
		MaxNetGainUSD:             CentsToDollars(maxNetGainCents),
		GrossRiskCents:            grossRiskCents,
		MaxGrossProfitCents:       maxGrossProfitCents,
		AllInRiskCents:            allInRiskCents,
		MaxNetGainCents:           maxNetGainCents,
		Fees:                      fees,
		Math:                      sm,
		NetScenarios:              scenarios,
	}, nil
}

func mustCents(v float64) int64 {
	c, err := MoneyCents(v)
	if err != nil {
		return 0
	}
	return c
}
