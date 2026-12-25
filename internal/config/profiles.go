package config

import (
	"fmt"
	"math"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// ProfileDisclaimer clearly states that small-account simulation parameters are not proven trading rules.
const ProfileDisclaimer = "Proposed simulation settings — not proven trading rules."

// ProfileMeta describes an active opt-in profile overlay.
type ProfileMeta struct {
	Name       string `json:"name"`
	Disclaimer string `json:"disclaimer"`
	Source     string `json:"source"`
}

// SmallAccountProfile returns the built-in opt-in $50 small-account debit-spread simulation profile.
func SmallAccountProfile() *Config {
	return &Config{
		Profile: "small-account",
		Account: AccountConfig{
			CapitalUSD:            50.00,
			PreferredRiskPerTrade: 10.00,
			MaxRiskPerTrade:       15.00,
			MaxRiskPerDay:         15.00,
			MaxOpenOptionRisk:     15.00,
			MaxOpenPositions:      1,
			MaxSameDirection:      1,
		},
		Scoring: ScoringConfig{
			MinScoreTrade: 70,
			MinScoreWatch: 60,
		},
		Filters: FilterConfig{
			MaxBidAskSpreadPct:         0.10,
			MinOpenInterest:            100,
			MinVolume:                  10,
			MinDTEDebit:                7,
			MaxDTEDebit:                21,
			MinDTECredit:               14,
			MaxDTECredit:               45,
			AllowedStrategies:          []string{"CALL_DEBIT_SPREAD", "PUT_DEBIT_SPREAD"},
			AllowedWidths:              []float64{0.50, 1.00, 2.00},
			RequireStandardDeliverable: true,
			DisallowUnknownCosts:       true,
			RejectUnmodeledEarnings:    true,
			RequireQuoteSizes:          true,
			MaxOptionQuoteAgeSec:       300,
			MaxLegQuoteSkewSec:         60,
		},
		Exit: ExitConfig{
			TakeProfitMinPct: 0.30,
			TakeProfitMaxPct: 0.70,
			StopLossMinPct:   0.25,
			StopLossMaxPct:   0.40,
		},
		Fees: FeeConfig{
			Known:               true,
			CommissionPerLeg:    0.50,
			RegulatoryFeePerLeg: 0.04,
			EntrySlippagePerLeg: 0.00,
			ExitSlippagePerLeg:  0.00,
			SlippageAssumption:  "Conservative entry uses long ask minus short bid; exit uses long bid minus short ask; extra stress slippage tested separately in research evaluation.",
		},
	}
}

// ResolveEffectiveConfig merges a base config with an optional opt-in profile (built-in name or YAML path)
// and an optional CLI max-risk flag, enforcing the strictest applicable limits.
// A CLI flag may tighten limits but must NEVER raise an active profile cap.
func ResolveEffectiveConfig(base *Config, profileNameOrPath string, flagMaxRisk float64) (*Config, *ProfileMeta, error) {
	if base == nil {
		base = Default()
	}
	eff := cloneConfig(base)
	if len(eff.Filters.AllowedWidths) == 0 {
		eff.Filters.AllowedWidths = []float64{0.50, 1.00, 2.00}
	}

	var meta *ProfileMeta
	profileKey := strings.TrimSpace(profileNameOrPath)
	if profileKey != "" {
		prof, src, err := loadProfile(profileKey)
		if err != nil {
			return nil, nil, err
		}
		meta = &ProfileMeta{
			Name:       prof.Profile,
			Disclaimer: ProfileDisclaimer,
			Source:     src,
		}
		if flagMaxRisk > 0 && flagMaxRisk > prof.Account.MaxRiskPerTrade {
			return nil, nil, fmt.Errorf(
				"flag --max-risk $%.2f cannot raise active profile %q cap of $%.2f",
				flagMaxRisk, prof.Profile, prof.Account.MaxRiskPerTrade,
			)
		}
		applyStrictestProfile(eff, prof)
	}

	if flagMaxRisk > 0 {
		if math.IsNaN(flagMaxRisk) || math.IsInf(flagMaxRisk, 0) {
			return nil, nil, fmt.Errorf("flag --max-risk must be a finite positive number")
		}
		if flagMaxRisk < eff.Account.MaxRiskPerTrade {
			eff.Account.MaxRiskPerTrade = flagMaxRisk
		}
	}

	if err := validate(eff); err != nil {
		return nil, nil, err
	}
	return eff, meta, nil
}

func loadProfile(nameOrPath string) (*Config, string, error) {
	switch strings.ToLower(strings.TrimSpace(nameOrPath)) {
	case "small-account", "small_account", "small_account_50":
		return SmallAccountProfile(), "builtin:small-account", nil
	}
	data, err := os.ReadFile(nameOrPath)
	if err != nil {
		return nil, "", fmt.Errorf("profile: read %s: %w", nameOrPath, err)
	}
	var prof Config
	if err := yaml.Unmarshal(data, &prof); err != nil {
		return nil, "", fmt.Errorf("profile: parse %s: %w", nameOrPath, err)
	}
	if prof.Profile == "" {
		prof.Profile = nameOrPath
	}
	if err := validate(&prof); err != nil {
		return nil, "", fmt.Errorf("profile %s invalid: %w", nameOrPath, err)
	}
	return &prof, nameOrPath, nil
}

func applyStrictestProfile(dst, prof *Config) {
	dst.Profile = prof.Profile
	if prof.Account.CapitalUSD > 0 && (dst.Account.CapitalUSD == 0 || prof.Account.CapitalUSD < dst.Account.CapitalUSD) {
		dst.Account.CapitalUSD = prof.Account.CapitalUSD
	}
	if prof.Account.PreferredRiskPerTrade > 0 {
		if dst.Account.PreferredRiskPerTrade == 0 || prof.Account.PreferredRiskPerTrade < dst.Account.PreferredRiskPerTrade {
			dst.Account.PreferredRiskPerTrade = prof.Account.PreferredRiskPerTrade
		}
	}
	dst.Account.MaxRiskPerTrade = minPositive(dst.Account.MaxRiskPerTrade, prof.Account.MaxRiskPerTrade)
	dst.Account.MaxRiskPerDay = minPositive(dst.Account.MaxRiskPerDay, prof.Account.MaxRiskPerDay)
	dst.Account.MaxOpenOptionRisk = minPositive(dst.Account.MaxOpenOptionRisk, prof.Account.MaxOpenOptionRisk)
	dst.Account.MaxOpenPositions = minPositiveInt(dst.Account.MaxOpenPositions, prof.Account.MaxOpenPositions)
	dst.Account.MaxSameDirection = minPositiveInt(dst.Account.MaxSameDirection, prof.Account.MaxSameDirection)

	dst.Filters.MaxBidAskSpreadPct = minPositive(dst.Filters.MaxBidAskSpreadPct, prof.Filters.MaxBidAskSpreadPct)
	dst.Filters.MinOpenInterest = maxInt(dst.Filters.MinOpenInterest, prof.Filters.MinOpenInterest)
	dst.Filters.MinVolume = maxInt(dst.Filters.MinVolume, prof.Filters.MinVolume)
	if prof.Filters.MinDTEDebit > 0 {
		dst.Filters.MinDTEDebit = prof.Filters.MinDTEDebit
	}
	if prof.Filters.MaxDTEDebit > 0 {
		dst.Filters.MaxDTEDebit = prof.Filters.MaxDTEDebit
	}
	if len(prof.Filters.AllowedStrategies) > 0 {
		dst.Filters.AllowedStrategies = append([]string(nil), prof.Filters.AllowedStrategies...)
	}
	if len(prof.Filters.AllowedWidths) > 0 {
		dst.Filters.AllowedWidths = append([]float64(nil), prof.Filters.AllowedWidths...)
	}
	if prof.Filters.RequireStandardDeliverable {
		dst.Filters.RequireStandardDeliverable = true
	}
	if prof.Filters.DisallowUnknownCosts {
		dst.Filters.DisallowUnknownCosts = true
	}
	if prof.Filters.RejectUnmodeledEarnings {
		dst.Filters.RejectUnmodeledEarnings = true
	}
	if prof.Filters.RequireQuoteSizes {
		dst.Filters.RequireQuoteSizes = true
	}
	if prof.Filters.MaxOptionQuoteAgeSec > 0 {
		dst.Filters.MaxOptionQuoteAgeSec = minPositiveInt(dst.Filters.MaxOptionQuoteAgeSec, prof.Filters.MaxOptionQuoteAgeSec)
	}
	if prof.Filters.MaxLegQuoteSkewSec > 0 {
		dst.Filters.MaxLegQuoteSkewSec = minPositiveInt(dst.Filters.MaxLegQuoteSkewSec, prof.Filters.MaxLegQuoteSkewSec)
	}
	if prof.Fees.Known {
		dst.Fees = prof.Fees
	}
	if prof.Scoring.MinScoreTrade > dst.Scoring.MinScoreTrade {
		dst.Scoring.MinScoreTrade = prof.Scoring.MinScoreTrade
	}
}

func cloneConfig(src *Config) *Config {
	out := *src
	if src.Filters.AllowedStrategies != nil {
		out.Filters.AllowedStrategies = append([]string(nil), src.Filters.AllowedStrategies...)
	}
	if src.Filters.AllowedWidths != nil {
		out.Filters.AllowedWidths = append([]float64(nil), src.Filters.AllowedWidths...)
	}
	return &out
}

func minPositive(a, b float64) float64 {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	if b < a {
		return b
	}
	return a
}

func minPositiveInt(a, b int) int {
	if a <= 0 {
		return b
	}
	if b <= 0 {
		return a
	}
	if b < a {
		return b
	}
	return a
}

func maxInt(a, b int) int {
	if b > a {
		return b
	}
	return a
}

// RequireQuoteEvidence tightens data requirements without changing account
// limits, allowed structures or the supplied cost schedule.
func RequireQuoteEvidence(f FilterConfig) FilterConfig {
	floor := SmallAccountProfile().Filters
	f.RequireQuoteSizes = true
	f.RequireStandardDeliverable = true
	f.DisallowUnknownCosts = true
	f.MaxOptionQuoteAgeSec = minPositiveInt(f.MaxOptionQuoteAgeSec, floor.MaxOptionQuoteAgeSec)
	f.MaxLegQuoteSkewSec = minPositiveInt(f.MaxLegQuoteSkewSec, floor.MaxLegQuoteSkewSec)
	return f
}
