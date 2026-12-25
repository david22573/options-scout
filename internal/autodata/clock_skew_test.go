package autodata

import (
	"strings"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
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
	// Normalize fixture timestamps to a fixed t0 so the advancing clock is deterministic.
	t0 := time.Now().Truncate(time.Second)
	q := base.quotes["QQQ"]
	q.Timestamp = t0
	base.quotes["QQQ"] = q
	spy := base.quotes["SPY"]
	spy.Timestamp = t0
	base.quotes["SPY"] = spy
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
