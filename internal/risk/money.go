package risk

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

var (
	thousand = decimal.NewFromInt(1000)
	hundred  = decimal.NewFromInt(100)
)

// ValidateFinitePositive verifies that v is finite and strictly greater than zero.
func ValidateFinitePositive(v float64, name string) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%s must be a finite number", name)
	}
	if v <= 0 {
		return fmt.Errorf("%s must be > 0", name)
	}
	return nil
}

// ValidateFiniteNonNegative verifies that v is finite and >= 0.
func ValidateFiniteNonNegative(v float64, name string) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("%s must be a finite number", name)
	}
	if v < 0 {
		return fmt.Errorf("%s must be >= 0", name)
	}
	return nil
}

// StrikeMilli converts a positive finite option strike price to exact integer thousandths of a dollar.
func StrikeMilli(v float64) (int64, error) {
	if err := ValidateFinitePositive(v, "strike"); err != nil {
		return 0, err
	}
	d := decimal.NewFromFloat(v).Mul(thousand).Round(0)
	if !d.IsInteger() {
		return 0, fmt.Errorf("strike %v cannot be represented in milli-dollars", v)
	}
	return d.IntPart(), nil
}

// MoneyCents converts a finite dollar amount to exact integer cents (rounded half-up).
func MoneyCents(v float64) (int64, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("amount must be a finite number")
	}
	d := decimal.NewFromFloat(v).Mul(hundred).Round(0)
	return d.IntPart(), nil
}

// MoneyCentsPositive converts a finite strictly positive dollar amount to integer cents.
func MoneyCentsPositive(v float64, name string) (int64, error) {
	if err := ValidateFinitePositive(v, name); err != nil {
		return 0, err
	}
	return MoneyCents(v)
}

// MoneyCentsNonNegative converts a finite non-negative dollar amount to integer cents.
func MoneyCentsNonNegative(v float64, name string) (int64, error) {
	if err := ValidateFiniteNonNegative(v, name); err != nil {
		return 0, err
	}
	return MoneyCents(v)
}

// CentsToDollars converts integer cents to exact float64 dollars.
func CentsToDollars(c int64) float64 {
	return float64(c) / 100.0
}

// FormatStrike formats an option strike preserving exact fractional precision.
// Examples: 25 -> "25", 25.5 -> "25.50", 25.25 -> "25.25", 25.125 -> "25.125".
func FormatStrike(strike float64) string {
	if math.IsNaN(strike) || math.IsInf(strike, 0) {
		return fmt.Sprintf("%v", strike)
	}
	milli := decimal.NewFromFloat(strike).Mul(thousand).Round(0).IntPart()
	switch {
	case milli%1000 == 0:
		return fmt.Sprintf("%d", milli/1000)
	case milli%10 == 0:
		return fmt.Sprintf("%.2f", float64(milli)/1000.0)
	default:
		return fmt.Sprintf("%.3f", float64(milli)/1000.0)
	}
}

// FormatSpreadLabel formats a vertical spread label preserving exact strike precision and leg order (long first, short second).
// Example: 25.50P/25P 2026-07-17 or 25.25C/26.75C 2026-07-17.
func FormatSpreadLabel(longStrike, shortStrike float64, optType string, exp time.Time) string {
	suffix := "C"
	t := strings.ToUpper(strings.TrimSpace(optType))
	if t == "P" || t == "PUT" {
		suffix = "P"
	}
	return fmt.Sprintf("%s%s/%s%s %s", FormatStrike(longStrike), suffix, FormatStrike(shortStrike), suffix, exp.Format("2006-01-02"))
}
