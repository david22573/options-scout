package autodata

import (
	"strings"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/packet"
)

// skewProvider simulates a live scan where the option chain fetch takes 90 seconds:
// the provider clock advances from t0 (quote fetch) to t0+90s (chain complete), and
// option quote timestamps are stamped during the chain fetch at t0+85s.
type skewProvider struct {
	base    mockProvider
	t0      time.Time
	chained bool
}

func (p *skewProvider) Name() string { return "alpaca" }
func (p *skewProvider) Quote(symbol string) (*marketdata.Quote, error) {
	return p.base.Quote(symbol)
}
func (p *skewProvider) DailyCandles(symbol string, count int) ([]marketdata.Candle, error) {
	return p.base.DailyCandles(symbol, count)
}
func (p *skewProvider) IntradayCandles(symbol, resolution string, count int) ([]marketdata.Candle, error) {
	return p.base.IntradayCandles(symbol, resolution, count)
}
func (p *skewProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	p.chained = true
	for i := range p.base.chain.Contracts {
		p.base.chain.Contracts[i].QuoteTimestamp = p.t0.Add(85 * time.Second)
	}
	return p.base.chain, nil
}
func (p *skewProvider) MarketClock() (*ClockInfo, error) {
	ts := p.t0
	if p.chained {
		ts = p.t0.Add(90 * time.Second)
	}
	return &ClockInfo{
		Timestamp: ts,
		IsOpen:    true,
		NextClose: ts.Add(2 * time.Hour),
		NextOpen:  ts.Add(18 * time.Hour),
	}, nil
}

func newSkewProvider(t *testing.T) (*skewProvider, time.Time) {
	t.Helper()
	base := goodMockProvider()
	// Normalize fixture timestamps to a fixed regular-session Tuesday so the advancing
	// clock (and previous-completed-session benchmark logic) is deterministic.
	ny := optionsdata.ExchangeLocation()
	t0 := time.Date(2026, 7, 7, 10, 30, 0, 0, ny)
	q := base.quotes["QQQ"]
	q.Timestamp = t0
	base.quotes["QQQ"] = q
	spy := base.quotes["SPY"]
	spy.Timestamp = t0
	base.quotes["SPY"] = spy
	expiration := time.Date(t0.Year(), t0.Month(), t0.Day()+2, 0, 0, 0, 0, ny)
	for i := range base.chain.Contracts {
		base.chain.Contracts[i].Expiration = expiration
	}
	for _, sym := range []string{"QQQ", "SPY"} {
		base.daily[sym] = []marketdata.Candle{
			{Time: t0.AddDate(0, 0, -2), Open: 495, High: 499, Low: 492, Close: 498, Volume: 1000000},
			{Time: t0.AddDate(0, 0, -1), Open: 498, High: 501, Low: 497, Close: 499, Volume: 1100000},
			{Time: t0, Open: 499, High: 501, Low: 498, Close: 500, Volume: 1200000},
		}
	}
	base.intraday["QQQ"] = []marketdata.Candle{
		{Time: t0.Add(-60 * time.Minute), Open: 499.0, High: 499.3, Low: 498.8, Close: 499.2, Volume: 10000},
		{Time: t0.Add(-59 * time.Minute), Open: 499.2, High: 499.6, Low: 499.1, Close: 499.5, Volume: 11000},
		{Time: t0.Add(-58 * time.Minute), Open: 499.5, High: 500.4, Low: 499.4, Close: 500.2, Volume: 12000},
		{Time: t0.Add(-57 * time.Minute), Open: 500.2, High: 500.5, Low: 500.0, Close: 500.3, Volume: 11000},
	}
	return &skewProvider{base: base, t0: t0}, t0
}

func TestLiveAutoPacketUsesPostChainClockForOptionQuoteFreshness(t *testing.T) {
	p, _ := newSkewProvider(t)
	res, err := BuildAutoPacket(p, config.Default(), BuildInput{Symbol: "QQQ", MaxRisk: 50, DTEMin: 1, DTEMax: 7})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evaluations) == 0 {
		t.Fatalf("expected evaluations, got reasons %v", res.ReasonCodes)
	}
	for _, ev := range res.Evaluations {
		if hasReason(ev.Reasons, "FUTURE_OPTION_QUOTE") {
			t.Fatalf("fresh option quotes fetched during chain pagination must not be FUTURE_OPTION_QUOTE: %v", ev.Reasons)
		}
	}
	if res.Readiness.Clock.DataFreshness == FreshnessIncomplete {
		t.Fatalf("underlying quote fetched at live clock must not be INCOMPLETE: %+v", res.Readiness.Clock)
	}
}

func TestExplicitAsOfStillRejectsFutureOptionQuotes(t *testing.T) {
	p, t0 := newSkewProvider(t)
	res, err := BuildAutoPacket(p, config.Default(), BuildInput{Symbol: "QQQ", AsOf: t0, MaxRisk: 50, DTEMin: 1, DTEMax: 7})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, ev := range res.Evaluations {
		for _, r := range ev.Reasons {
			if strings.EqualFold(r, "FUTURE_OPTION_QUOTE") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("pinned as-of must still flag FUTURE_OPTION_QUOTE for option quotes stamped after it")
	}
}

func TestLivePacketAgesUnderlyingDuringChain(t *testing.T) {
	p, start := newSkewProvider(t)
	p.base.quotes["QQQ"].Timestamp = start.Add(-19 * time.Minute)
	for _, pinned := range []bool{false, true} {
		in := BuildInput{Symbol: "QQQ", DTEMin: 1, DTEMax: 7}
		want := start.Add(90 * time.Second)
		if pinned {
			in.AsOf = start
			want = start
		}
		b, err := BuildAutoPacket(p, config.Default(), in)
		if err != nil {
			t.Fatal(err)
		}
		if !b.Readiness.Clock.Now.Equal(want) || b.Packet.Timestamp != want.Format(time.RFC3339) || b.Readiness.HasFreshData != pinned || hasReason(b.ReasonCodes, "STALE_DATA") == pinned {
			t.Fatalf("pinned=%v packet=%s readiness=%+v", pinned, b.Packet.Timestamp, b.Readiness)
		}
	}
}

func TestBenchmarkUsesEvaluationClock(t *testing.T) {
	for _, tc := range []struct {
		offset time.Duration
		want   string
	}{
		{time.Second, "UP"}, {91 * time.Second, "UNKNOWN"}, {-19 * time.Minute, "UNKNOWN"},
	} {
		p, start := newSkewProvider(t)
		p.base.quotes["SPY"].Timestamp = start.Add(tc.offset)
		p.base.daily["SPY"] = []marketdata.Candle{{Time: start.AddDate(0, 0, -1), Close: 1}, {Time: start, Close: 2}}
		got, err := BuildAutoPacket(p, config.Default(), BuildInput{Symbol: "QQQ", DTEMin: 1, DTEMax: 7})
		if err != nil {
			t.Fatal(err)
		}
		if got.Packet.Underlying.SPYDirection != tc.want {
			t.Errorf("offset=%v direction=%q want=%q", tc.offset, got.Packet.Underlying.SPYDirection, tc.want)
		}
	}
}

type closingProvider struct {
	*skewProvider
	post *ClockInfo
}

func (p closingProvider) MarketClock() (*ClockInfo, error) {
	if p.chained {
		return p.post, nil
	}
	return &ClockInfo{Timestamp: p.t0, IsOpen: true, NextClose: optionsdata.SessionCloseTime(p.t0)}, nil
}

func TestPostChainCloseAndClockLoss(t *testing.T) {
	ny := optionsdata.ExchangeLocation()
	for _, closeAt := range []time.Time{time.Date(2026, 12, 24, 13, 0, 0, 0, ny), time.Date(2026, 7, 6, 16, 0, 0, 0, ny)} {
		start := closeAt.Add(-time.Minute)
		nextClose := time.Date(2026, 12, 28, 16, 0, 0, 0, ny)
		if closeAt.Month() == time.July {
			nextClose = closeAt.AddDate(0, 0, 1)
		}
		for _, tc := range []struct {
			post    *ClockInfo
			session MarketSession
			reason  string
		}{
			{&ClockInfo{Timestamp: closeAt, NextClose: nextClose}, SessionAfterHours, "WAIT_FOR_MARKET_OPEN"},
			{nil, SessionUnknown, "MARKET_CLOCK_UNAVAILABLE"},
			{&ClockInfo{IsOpen: true}, SessionUnknown, "MARKET_CLOCK_UNAVAILABLE"},
			{&ClockInfo{Timestamp: start.Add(-time.Minute), IsOpen: true}, SessionUnknown, "MARKET_CLOCK_UNAVAILABLE"},
		} {
			base := goodMockProvider()
			base.quotes["QQQ"].Timestamp = start
			for i := range base.chain.Contracts {
				base.chain.Contracts[i].Expiration = closeAt
			}
			p := closingProvider{&skewProvider{base: base, t0: start}, tc.post}
			b, err := BuildAutoPacket(p, config.Default(), BuildInput{Symbol: "QQQ", DTEMax: 1})
			if err != nil {
				t.Fatal(err)
			}
			policy := EvaluateSessionPolicy(BuildWaitRecommendation(b, "", ""), b, false)
			if b.Readiness.Clock.Session != tc.session || b.Readiness.RecommendationAllowed || !hasReason(policy.ReasonCodes, tc.reason) {
				t.Fatalf("expected %s at %v, got %+v %v", tc.reason, closeAt, b.Readiness, policy.ReasonCodes)
			}
			if tc.session == SessionAfterHours && (b.Readiness.Clock.NextCloseTime == nil || !b.Readiness.Clock.NextCloseTime.Equal(nextClose) || !hasReason(b.ReasonCodes, "NO_EXPIRATION_IN_DTE_RANGE")) {
				t.Fatalf("wrong close or 0DTE result %+v %v", b.Readiness, b.ReasonCodes)
			}
		}
	}
}

func TestAutoPacketPersistsPartialChainBlock(t *testing.T) {
	p, _ := newSkewProvider(t)
	p.base.chain.Partial = true
	built, err := BuildAutoPacket(p, config.Default(), BuildInput{Symbol: "QQQ", MaxRisk: 50, DTEMin: 1, DTEMax: 7})
	if err != nil {
		t.Fatal(err)
	}
	path := t.TempDir() + "/saved.json"
	if err := packet.Write(path, built.Packet); err != nil {
		t.Fatal(err)
	}
	got, _, err := packet.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Evidence == nil || got.Evidence.ChainComplete || !hasReason(got.Evidence.Blockers, "PARTIAL_OPTION_CHAIN") {
		t.Fatalf("lost evidence %+v", got.Evidence)
	}
}
