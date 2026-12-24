package research

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/risk"
)

// FixedExitRule specifies the pre-registered exit rule recorded before evaluating outcomes.
type FixedExitRule struct {
	Name                 string `json:"name"`
	SessionsBeforeExpiry int    `json:"sessions_before_expiry"`
	ExchangeLocalTime    string `json:"exchange_local_time"` // e.g. "15:30"
	Timezone             string `json:"timezone"`            // "America/New_York"
}

// DefaultFixedExitRule returns the standard pre-expiry exit rule (1 trading session before expiration at 15:30 ET).
func DefaultFixedExitRule() FixedExitRule {
	return FixedExitRule{
		Name:                 "1_session_before_expiry_1530_ET",
		SessionsBeforeExpiry: 1,
		ExchangeLocalTime:    "15:30",
		Timezone:             "America/New_York",
	}
}

// TargetExitTimestamp computes the exchange-local target exit timestamp respecting weekends and early closes.
func TargetExitTimestamp(expiration time.Time, rule FixedExitRule) time.Time {
	ny := optionsdata.ExchangeLocation()
	d := time.Date(expiration.Year(), expiration.Month(), expiration.Day(), 0, 0, 0, 0, ny)
	steps := rule.SessionsBeforeExpiry
	if steps < 0 {
		steps = 0
	}
	for steps > 0 {
		d = d.AddDate(0, 0, -1)
		if d.Weekday() == time.Saturday || d.Weekday() == time.Sunday {
			continue
		}
		if optionsdata.IsMarketHoliday(d) {
			continue
		}
		steps--
	}
	hh, mm := 15, 30
	_, _ = fmt.Sscanf(rule.ExchangeLocalTime, "%d:%d", &hh, &mm)
	target := time.Date(d.Year(), d.Month(), d.Day(), hh, mm, 0, 0, ny)
	if earlyClose, ok := optionsdata.EarlyCloseTime(d); ok {
		halfHourBefore := earlyClose.Add(-30 * time.Minute)
		if target.After(halfHourBefore) {
			target = halfHourBefore
		}
	}
	return target
}

// SlippageStress models worse fills and/or fee multipliers for sensitivity analysis.
type SlippageStress struct {
	Label               string  `json:"label"`
	ExtraSlippagePerLeg float64 `json:"extra_slippage_per_leg"` // per share
	FeeMultiplier       float64 `json:"fee_multiplier"`
}

// TradeObservation is a single historical spread record used for replay and walk-forward research.
type TradeObservation struct {
	ObservationID      string                    `json:"observation_id"`
	Symbol             string                    `json:"symbol"`
	EntryDate          string                    `json:"entry_date"` // exchange-local YYYY-MM-DD
	ExitDate           string                    `json:"exit_date"`  // exchange-local YYYY-MM-DD
	Expiration         string                    `json:"expiration"`
	LongContractID     string                    `json:"long_contract_id"`
	ShortContractID    string                    `json:"short_contract_id"`
	LongStrike         float64                   `json:"long_strike"`
	ShortStrike        float64                   `json:"short_strike"`
	IsCall             bool                      `json:"is_call"`
	ConservativeEntry  float64                   `json:"conservative_entry_debit"`
	EntryFeesUSD       float64                   `json:"entry_fees_usd"`
	ExitFeesUSD        float64                   `json:"exit_fees_usd"`
	UnderlyingAtExpiry *float64                  `json:"underlying_at_expiry,omitempty"`
	ExitQuotes         *replay.ExitQuoteSnapshot `json:"exit_quotes,omitempty"`
	Synthetic          bool                      `json:"synthetic"`
	Features           PointInTimeFeatures       `json:"features"`
	News               []replay.NewsAnnotation   `json:"news,omitempty"`
}

// EvaluatedOutcome captures the exit-quote outcome separately from any expiration payoff scenario.
type EvaluatedOutcome struct {
	ObservationID           string   `json:"observation_id"`
	HasActualExitQuote      bool     `json:"has_actual_exit_quote"`
	ExitStatus              string   `json:"exit_status"`
	ExitRule                string   `json:"exit_rule"`
	ConservativeExitCredit  *float64 `json:"conservative_exit_credit"`
	NetPnLUSD               *float64 `json:"net_pnl_usd"`
	AllInRiskUSD            float64  `json:"all_in_risk_usd"`
	NetReturnOnRisk         *float64 `json:"net_return_on_risk"`
	PositiveNetPnL          *bool    `json:"positive_net_pnl"`
	ExpirationScenarioLabel string   `json:"expiration_scenario_label,omitempty"`
	ExpirationScenarioGross *float64 `json:"expiration_scenario_gross_usd,omitempty"`
}

// EvaluateExit evaluates a TradeObservation strictly against actual historical exit quotes.
// Missing historical option quotes NEVER fall back to expiration payoff as realized performance.
func EvaluateExit(obs TradeObservation, rule FixedExitRule, stress SlippageStress) EvaluatedOutcome {
	feeMult := stress.FeeMultiplier
	if feeMult <= 0 {
		feeMult = 1.0
	}
	totalFees := (obs.EntryFeesUSD + obs.ExitFeesUSD) * feeMult
	slipUSD := stress.ExtraSlippagePerLeg * 4 * 100 // 2 legs entry + 2 legs exit, 100 shares/contract
	allInRisk := obs.ConservativeEntry*100 + totalFees + slipUSD

	out := EvaluatedOutcome{
		ObservationID: obs.ObservationID,
		ExitRule:      rule.Name,
		AllInRiskUSD:  round2(allInRisk),
	}

	// Expiration payoff scenario is strictly labeled separately and never used as realized performance.
	if obs.UnderlyingAtExpiry != nil {
		gross, _, err := risk.ExpiryPayoff(obs.LongStrike, obs.ShortStrike, obs.ConservativeEntry, *obs.UnderlyingAtExpiry, obs.IsCall)
		if err == nil {
			g := round2(gross)
			out.ExpirationScenarioLabel = "EXPIRATION_PAYOFF_SCENARIO_ONLY"
			out.ExpirationScenarioGross = &g
		}
	}

	if obs.ExitQuotes == nil || len(obs.ExitQuotes.Quotes) == 0 {
		out.HasActualExitQuote = false
		out.ExitStatus = "MISSING_HISTORICAL_EXIT_QUOTE"
		return out
	}
	lq, lok := obs.ExitQuotes.Quotes[obs.LongContractID]
	sq, sok := obs.ExitQuotes.Quotes[obs.ShortContractID]
	if !lok || !sok || lq.Bid <= 0 || sq.Ask <= 0 {
		out.HasActualExitQuote = false
		out.ExitStatus = "MISSING_HISTORICAL_EXIT_QUOTE"
		return out
	}
	if lq.Indicative || sq.Indicative || strings.EqualFold(lq.QuoteFeed, "indicative") || strings.EqualFold(sq.QuoteFeed, "indicative") {
		out.HasActualExitQuote = false
		out.ExitStatus = "INDICATIVE_EXIT_QUOTE"
		return out
	}

	if !validFixedExit(obs, rule, lq, sq) {
		out.ExitStatus = "INVALID_HISTORICAL_EXIT_QUOTE"
		return out
	}
	exitCredit := lq.Bid - sq.Ask
	netPnL := (exitCredit-obs.ConservativeEntry)*100 - totalFees - slipUSD
	ror := 0.0
	if allInRisk > 0 {
		ror = netPnL / allInRisk
	}
	pos := netPnL > 0

	ec := round4(exitCredit)
	np := round2(netPnL)
	rr := round4(ror)
	out.HasActualExitQuote = true
	out.ExitStatus = "EVALUATED_EXIT_QUOTE"
	out.ConservativeExitCredit = &ec
	out.NetPnLUSD = &np
	out.NetReturnOnRisk = &rr
	out.PositiveNetPnL = &pos
	return out
}

func validFixedExit(obs TradeObservation, rule FixedExitRule, long, short replay.ExitContractQuote) bool {
	exp, err := time.Parse(time.DateOnly, obs.Expiration)
	if err != nil {
		return false
	}
	target := TargetExitTimestamp(exp, rule)
	snap := obs.ExitQuotes
	if _, err := time.Parse(time.DateOnly, obs.EntryDate); err != nil || obs.EntryDate > obs.ExitDate ||
		obs.ExitDate != target.Format(time.DateOnly) || !snap.CapturedAt.Equal(target) ||
		snap.Symbol != obs.Symbol || snap.ExitRule != rule.Name || obs.LongContractID == obs.ShortContractID {
		return false
	}
	filters := config.SmallAccountProfile().Filters
	valid := func(q replay.ExitContractQuote, id string) bool {
		age := target.Sub(q.QuoteTimestamp)
		return id != "" && q.ContractID == id && strings.EqualFold(q.QuoteFeed, "opra") &&
			q.Bid > 0 && q.Ask >= q.Bid && !math.IsInf(q.Ask, 0) && age >= 0 && age <= time.Duration(filters.MaxOptionQuoteAgeSec)*time.Second
	}
	return valid(long, obs.LongContractID) && valid(short, obs.ShortContractID) &&
		long.QuoteTimestamp.Sub(short.QuoteTimestamp).Abs() <= time.Duration(filters.MaxLegQuoteSkewSec)*time.Second
}

// PointInTimeFeatures captures strictly causal features available at or before decision time.
type PointInTimeFeatures struct {
	PriceVsSMA20      float64 `json:"price_vs_sma20"`
	PriceVsSMA50      float64 `json:"price_vs_sma50"`
	RelStrengthSPY5D  float64 `json:"rs_spy_5d"`
	RelStrengthSPY20D float64 `json:"rs_spy_20d"`
	RelStrengthSec20D float64 `json:"rs_sector_20d"`
	ATR14Pct          float64 `json:"atr14_pct"`
	ATMIV             float64 `json:"atm_iv"`
}

func (f PointInTimeFeatures) vector() []float64 {
	return []float64{
		f.PriceVsSMA20,
		f.PriceVsSMA50,
		f.RelStrengthSPY5D,
		f.RelStrengthSPY20D,
		f.RelStrengthSec20D,
		f.ATR14Pct,
		f.ATMIV,
	}
}

// ExtractPointInTimeFeatures computes causal trend, RS vs SPY/sector, and volatility features
// using strictly bars with Time <= asOf.
func ExtractPointInTimeFeatures(symDaily, spyDaily, sectorDaily []marketdata.Candle, asOf time.Time, atmIV float64) PointInTimeFeatures {
	sBars := causalBars(symDaily, asOf)
	mBars := causalBars(spyDaily, asOf)
	secBars := causalBars(sectorDaily, asOf)

	var f PointInTimeFeatures
	f.ATMIV = atmIV
	if len(sBars) >= 20 {
		last := sBars[len(sBars)-1].Close
		sma20 := meanClose(sBars[len(sBars)-20:])
		if sma20 > 0 {
			f.PriceVsSMA20 = (last - sma20) / sma20
		}
		if len(sBars) >= 50 {
			sma50 := meanClose(sBars[len(sBars)-50:])
			if sma50 > 0 {
				f.PriceVsSMA50 = (last - sma50) / sma50
			}
		}
	}
	f.RelStrengthSPY5D = relRet(sBars, mBars, 5)
	f.RelStrengthSPY20D = relRet(sBars, mBars, 20)
	f.RelStrengthSec20D = relRet(sBars, secBars, 20)
	if len(sBars) >= 15 {
		last := sBars[len(sBars)-1].Close
		if last > 0 {
			sumTR := 0.0
			for i := len(sBars) - 14; i < len(sBars); i++ {
				prev := sBars[i-1].Close
				tr := math.Max(sBars[i].High-sBars[i].Low, math.Max(math.Abs(sBars[i].High-prev), math.Abs(sBars[i].Low-prev)))
				sumTR += tr
			}
			f.ATR14Pct = (sumTR / 14.0) / last
		}
	}
	return f
}

func causalBars(bars []marketdata.Candle, asOf time.Time) []marketdata.Candle {
	var out []marketdata.Candle
	for _, b := range bars {
		if asOf.IsZero() || !b.Time.After(asOf) {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time.Before(out[j].Time) })
	return out
}

func meanClose(bars []marketdata.Candle) float64 {
	if len(bars) == 0 {
		return 0
	}
	sum := 0.0
	for _, b := range bars {
		sum += b.Close
	}
	return sum / float64(len(bars))
}

func relRet(sym, bench []marketdata.Candle, n int) float64 {
	if len(sym) < n+1 || len(bench) < n+1 {
		return 0
	}
	s0, s1 := sym[len(sym)-n-1].Close, sym[len(sym)-1].Close
	b0, b1 := bench[len(bench)-n-1].Close, bench[len(bench)-1].Close
	if s0 <= 0 || b0 <= 0 {
		return 0
	}
	return (s1-s0)/s0 - (b1-b0)/b0
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
