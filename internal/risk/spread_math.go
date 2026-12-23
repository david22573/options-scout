// Package risk — spread math for defined-risk options positions.
package risk

import (
	"fmt"

	"github.com/shopspring/decimal"
)

// SpreadMath holds calculated risk/reward metrics for a vertical spread.
type SpreadMath struct {
	SpreadWidth  float64 // distance between strikes in dollars
	Debit        float64 // net debit paid (debit spread) or credit received
	MaxRisk      float64 // maximum dollar loss per 1-lot
	MaxProfit    float64 // maximum dollar gain per 1-lot
	Breakeven    float64 // underlying price at breakeven
	RiskReward   float64 // max profit / max risk
	CreditSpread bool    // true if this is a credit spread
}

// CalcDebitSpread calculates exact risk/reward for a standard 100-share debit spread.
func CalcDebitSpread(longStrike, shortStrike, debit float64, isCall bool) (SpreadMath, error) {
	if err := ValidateFinitePositive(longStrike, "long_strike"); err != nil {
		return SpreadMath{}, fmt.Errorf("spread math: %w", err)
	}
	if err := ValidateFinitePositive(shortStrike, "short_strike"); err != nil {
		return SpreadMath{}, fmt.Errorf("spread math: %w", err)
	}
	if err := ValidateFinitePositive(debit, "debit"); err != nil {
		return SpreadMath{}, fmt.Errorf("spread math: %w", err)
	}

	dLong := decimal.NewFromFloat(longStrike)
	dShort := decimal.NewFromFloat(shortStrike)
	dDebit := decimal.NewFromFloat(debit)

	dWidth := dShort.Sub(dLong)
	if isCall && !dWidth.IsPositive() {
		return SpreadMath{}, fmt.Errorf("spread math: call spread requires short > long strike")
	}
	if !isCall {
		dWidth = dLong.Sub(dShort)
		if !dWidth.IsPositive() {
			return SpreadMath{}, fmt.Errorf("spread math: put spread requires long > short strike")
		}
	}

	dMaxRisk := dDebit.Mul(hundred)
	dMaxProfit := dWidth.Sub(dDebit).Mul(hundred)
	if !dMaxProfit.IsPositive() {
		return SpreadMath{}, fmt.Errorf("spread math: debit %.2f >= spread width %.2f — no profit possible", debit, dWidth.InexactFloat64())
	}

	var dBreakeven decimal.Decimal
	if isCall {
		dBreakeven = dLong.Add(dDebit)
	} else {
		dBreakeven = dLong.Sub(dDebit)
	}

	rr := dMaxProfit.Div(dMaxRisk).InexactFloat64()
	return SpreadMath{
		SpreadWidth:  dWidth.Round(4).InexactFloat64(),
		Debit:        dDebit.Round(4).InexactFloat64(),
		MaxRisk:      dMaxRisk.Round(2).InexactFloat64(),
		MaxProfit:    dMaxProfit.Round(2).InexactFloat64(),
		Breakeven:    dBreakeven.Round(4).InexactFloat64(),
		RiskReward:   rr,
		CreditSpread: false,
	}, nil
}

// ExpiryPayoff computes the exact expiration intrinsic value and gross P&L (before fees)
// for a standard 100-share vertical debit spread at the given underlying price at expiration.
func ExpiryPayoff(longStrike, shortStrike, debit, underlyingAtExpiry float64, isCall bool) (grossPnL float64, intrinsic float64, err error) {
	sm, err := CalcDebitSpread(longStrike, shortStrike, debit, isCall)
	if err != nil {
		return 0, 0, err
	}
	if err := ValidateFiniteNonNegative(underlyingAtExpiry, "underlying_at_expiry"); err != nil {
		return 0, 0, fmt.Errorf("expiry payoff: %w", err)
	}

	dLong := decimal.NewFromFloat(longStrike)
	dShort := decimal.NewFromFloat(shortStrike)
	dSpot := decimal.NewFromFloat(underlyingAtExpiry)
	dDebit := decimal.NewFromFloat(debit)
	dWidth := decimal.NewFromFloat(sm.SpreadWidth)

	var dIntrinsic decimal.Decimal
	if isCall {
		longVal := dSpot.Sub(dLong)
		if longVal.IsNegative() {
			longVal = decimal.Zero
		}
		shortVal := dSpot.Sub(dShort)
		if shortVal.IsNegative() {
			shortVal = decimal.Zero
		}
		dIntrinsic = longVal.Sub(shortVal)
	} else {
		longVal := dLong.Sub(dSpot)
		if longVal.IsNegative() {
			longVal = decimal.Zero
		}
		shortVal := dShort.Sub(dSpot)
		if shortVal.IsNegative() {
			shortVal = decimal.Zero
		}
		dIntrinsic = longVal.Sub(shortVal)
	}

	if dIntrinsic.IsNegative() {
		dIntrinsic = decimal.Zero
	}
	if dIntrinsic.GreaterThan(dWidth) {
		dIntrinsic = dWidth
	}
	dGrossPnL := dIntrinsic.Sub(dDebit).Mul(hundred)
	return dGrossPnL.Round(2).InexactFloat64(), dIntrinsic.Round(4).InexactFloat64(), nil
}

// CalcCreditSpread calculates exact risk/reward for a standard 100-share credit spread.
func CalcCreditSpread(shortStrike, longStrike, credit float64, isCall bool) (SpreadMath, error) {
	if err := ValidateFinitePositive(shortStrike, "short_strike"); err != nil {
		return SpreadMath{}, fmt.Errorf("spread math: %w", err)
	}
	if err := ValidateFinitePositive(longStrike, "long_strike"); err != nil {
		return SpreadMath{}, fmt.Errorf("spread math: %w", err)
	}
	if err := ValidateFinitePositive(credit, "credit"); err != nil {
		return SpreadMath{}, fmt.Errorf("spread math: %w", err)
	}

	dShort := decimal.NewFromFloat(shortStrike)
	dLong := decimal.NewFromFloat(longStrike)
	dCredit := decimal.NewFromFloat(credit)

	dWidth := dLong.Sub(dShort)
	if isCall && !dWidth.IsPositive() {
		return SpreadMath{}, fmt.Errorf("spread math: call credit requires long > short strike")
	}
	if !isCall {
		dWidth = dShort.Sub(dLong)
		if !dWidth.IsPositive() {
			return SpreadMath{}, fmt.Errorf("spread math: put credit requires short > long strike")
		}
	}

	dMaxProfit := dCredit.Mul(hundred)
	dMaxRisk := dWidth.Sub(dCredit).Mul(hundred)
	if !dMaxRisk.IsPositive() {
		return SpreadMath{}, fmt.Errorf("spread math: credit %.2f >= spread width %.2f — undefined risk", credit, dWidth.InexactFloat64())
	}

	var dBreakeven decimal.Decimal
	if isCall {
		dBreakeven = dShort.Add(dCredit)
	} else {
		dBreakeven = dShort.Sub(dCredit)
	}

	rr := dMaxProfit.Div(dMaxRisk).InexactFloat64()
	return SpreadMath{
		SpreadWidth:  dWidth.Round(4).InexactFloat64(),
		Debit:        dCredit.Round(4).InexactFloat64(),
		MaxRisk:      dMaxRisk.Round(2).InexactFloat64(),
		MaxProfit:    dMaxProfit.Round(2).InexactFloat64(),
		Breakeven:    dBreakeven.Round(4).InexactFloat64(),
		RiskReward:   rr,
		CreditSpread: true,
	}, nil
}
