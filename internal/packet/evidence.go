package packet

import (
	"math"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/risk"
)

// SessionEvidence records the conditions at capture, never authority to
// trade at a later time. Absent booleans fail closed on old packet files.
type SessionEvidence struct {
	Regular       bool      `json:"regular_session"`
	ChainComplete bool      `json:"chain_complete"`
	OpeningRange  bool      `json:"opening_range_available"`
	VWAP          bool      `json:"vwap_available"`
	UnderlyingAt  time.Time `json:"underlying_at"`
	Close         time.Time `json:"session_close"`
	Blockers      []string  `json:"blockers,omitempty"`
}

func (p Packet) sessionBlock(now time.Time) string {
	if now.IsZero() {
		return "MARKET_CLOCK_UNAVAILABLE"
	}
	e := p.Evidence
	if e == nil {
		return "MISSING_SESSION_EVIDENCE"
	}
	if len(e.Blockers) > 0 {
		if e.Blockers[0] == "" {
			return "CAPTURE_BLOCKED"
		}
		return e.Blockers[0]
	}
	if !e.ChainComplete {
		return "PARTIAL_OPTION_CHAIN"
	}
	if !e.Regular || !now.Before(e.Close) {
		return "WAIT_FOR_MARKET_OPEN"
	}
	t := now.In(optionsdata.ExchangeLocation())
	if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday || optionsdata.IsMarketHoliday(t) || t.Hour()*60+t.Minute() < 570 || !t.Before(optionsdata.SessionCloseTime(t)) {
		return "WAIT_FOR_MARKET_OPEN"
	}
	captured, err := ParseTimestamp(p.Timestamp)
	if err != nil || captured.After(now) || captured.In(t.Location()).Format(time.DateOnly) != t.Format(time.DateOnly) {
		return "INVALID_PACKET_TIME"
	}
	if e.UnderlyingAt.IsZero() || e.UnderlyingAt.After(captured) || now.Sub(e.UnderlyingAt) > 20*time.Minute {
		return "STALE_DATA"
	}
	if !e.OpeningRange {
		return "OPENING_RANGE_UNAVAILABLE"
	}
	if !e.VWAP {
		return "VWAP_UNAVAILABLE"
	}
	return ""
}

// QuoteEvidence applies the same time, size and liquidity-date checks to
// scanner pairs and reopened packets. Durations retain subsecond precision.
func QuoteEvidence(c OptionCandidate, at time.Time, f config.FilterConfig, strict bool) (codes []string, age, skew *float64) {
	if f.RequireQuoteSizes && min(c.LongBidSize, c.LongAskSize, c.ShortBidSize, c.ShortAskSize) <= 0 {
		codes = append(codes, "MISSING_QUOTE_SIZE")
	}
	l, _ := ParseTimestamp(c.LongQuoteTimestamp)
	s, _ := ParseTimestamp(c.ShortQuoteTimestamp)
	if l.After(at) || s.After(at) {
		codes = append(codes, "FUTURE_OPTION_QUOTE")
	}
	if l.IsZero() || s.IsZero() {
		if strict || f.MaxOptionQuoteAgeSec > 0 {
			codes = append(codes, "MISSING_OPTION_QUOTE_TIMESTAMP")
		}
	} else {
		a := math.Max(at.Sub(l).Seconds(), at.Sub(s).Seconds())
		d := math.Abs(l.Sub(s).Seconds())
		age, skew = &a, &d
		if f.MaxOptionQuoteAgeSec > 0 && a > float64(f.MaxOptionQuoteAgeSec) {
			codes = append(codes, "STALE_OPTION_QUOTE")
		}
		if f.MaxLegQuoteSkewSec > 0 && d > float64(f.MaxLegQuoteSkewSec) {
			codes = append(codes, "UNSYNCHRONIZED_LEG_QUOTES")
		}
	}
	if strict {
		long := optionsdata.Contract{VolumeDate: c.LongVolumeDate, OpenInterestDate: c.LongOpenInterestDate}
		short := optionsdata.Contract{VolumeDate: c.ShortVolumeDate, OpenInterestDate: c.ShortOpenInterestDate}
		if !long.ValidLiquidityDates(at) || !short.ValidLiquidityDates(at) {
			codes = append(codes, "INVALID_LIQUIDITY_DATE")
		}
	}
	return
}

func candidateBlock(c OptionCandidate, now time.Time, f config.FilterConfig) string {
	if c.Indicative || strings.EqualFold(c.RequestedFeed, "indicative") || strings.EqualFold(c.QuoteFeed, "indicative") {
		return "INDICATIVE_QUOTE"
	}
	if c.LongContractID == "" || c.ShortContractID == "" || c.LongContractID == c.ShortContractID {
		return "INVALID_CONTRACT_ID"
	}
	if c.StrategyHint != StrategyCallDebit && c.StrategyHint != StrategyPutDebit {
		return "STRATEGY_NOT_ALLOWED"
	}
	allowed := len(f.AllowedStrategies) == 0
	for _, s := range f.AllowedStrategies {
		if strings.EqualFold(strings.TrimSpace(s), string(c.StrategyHint)) {
			allowed = true
		}
	}
	if !allowed {
		return "STRATEGY_NOT_ALLOWED"
	}
	widths := f.AllowedWidths
	if len(widths) == 0 {
		widths = config.SmallAccountProfile().Filters.AllowedWidths
	}
	l, le := risk.StrikeMilli(c.LongLegStrike)
	s, se := risk.StrikeMilli(c.ShortLegStrike)
	matched := false
	for _, w := range widths {
		if m, err := risk.StrikeMilli(w); err == nil && m > 0 && (l-s == m || s-l == m) {
			matched = true
		}
	}
	if le != nil || se != nil || !matched {
		return "NO_ALLOWED_SPREAD_WIDTH"
	}
	if codes, _, _ := QuoteEvidence(c, now, f, true); len(codes) > 0 {
		return codes[0]
	}
	if c.LongVolumeDate == "" || c.ShortVolumeDate == "" || c.LongOpenInterestDate == "" || c.ShortOpenInterestDate == "" {
		return "INVALID_LIQUIDITY_DATE"
	}
	return ""
}
