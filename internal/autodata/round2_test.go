package autodata

import (
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

func TestContradictoryOpenFlagIsUnknown(t *testing.T) {
	ny := optionsdata.ExchangeLocation()
	at := time.Date(2026, 7, 6, 16, 1, 0, 0, ny)
	s := classifySession(at, &ClockInfo{Timestamp: at, IsOpen: true})
	if s != SessionUnknown {
		t.Fatalf("open flag after regular close must be inconsistent/UNKNOWN, got %s", s)
	}
	holiday := time.Date(2026, 7, 3, 11, 0, 0, 0, ny) // observed Independence Day
	if s := classifySession(holiday, &ClockInfo{Timestamp: holiday, IsOpen: true}); s != SessionUnknown {
		t.Fatalf("open flag on observed holiday must be UNKNOWN, got %s", s)
	}
}

func TestBenchmarkDirectionUsesPreviousCompletedSession(t *testing.T) {
	ny := optionsdata.ExchangeLocation()
	mon := time.Date(2026, 7, 13, 10, 31, 0, 0, ny)
	q := &marketdata.Quote{Symbol: "SPY", Last: 105, Timestamp: mon.Add(-10 * time.Second)}
	thu := marketdata.Candle{Time: time.Date(2026, 7, 9, 0, 0, 0, 0, ny), Close: 100}
	fri := marketdata.Candle{Time: time.Date(2026, 7, 10, 0, 0, 0, 0, ny), Close: 110}
	b := benchmark{quote: q, daily: []marketdata.Candle{thu, fri}}
	if got := b.direction(mon); got != "DOWN" {
		t.Fatalf("105 vs previous completed Friday 110 must be DOWN, got %s", got)
	}
	missing := benchmark{quote: q, daily: []marketdata.Candle{thu}}
	if got := missing.direction(mon); got != "UNKNOWN" {
		t.Fatalf("missing previous-session bar must be UNKNOWN, got %s", got)
	}
}

func TestOpenFlagWithExpiredNextCloseIsUnknown(t *testing.T) {
	ny := optionsdata.ExchangeLocation()
	at := time.Date(2026, 7, 6, 11, 0, 0, 0, ny)
	if s := classifySession(at, &ClockInfo{Timestamp: at, IsOpen: true, NextClose: at.Add(-time.Minute)}); s != SessionUnknown {
		t.Fatalf("open flag with an already-passed next close must be UNKNOWN, got %s", s)
	}
	if s := classifySession(at, &ClockInfo{Timestamp: at, IsOpen: true, NextClose: at.Add(time.Hour)}); s != SessionRegular {
		t.Fatalf("consistent open flag must stay REGULAR, got %s", s)
	}
}

func fixedClockMockProvider(t *testing.T) (mockProvider, time.Time) {
	t.Helper()
	base := goodMockProvider()
	ny := optionsdata.ExchangeLocation()
	t0 := time.Date(2026, 7, 7, 10, 30, 0, 0, ny)
	for _, sym := range []string{"QQQ", "SPY"} {
		q := base.quotes[sym]
		q.Timestamp = t0
		base.quotes[sym] = q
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
		{Time: t0.Add(-57 * time.Minute), Open: 500.2, High: 500.5, Low: 500.0, Close: 500.3, Volume: 11500},
	}
	expiration := time.Date(t0.Year(), t0.Month(), t0.Day()+2, 0, 0, 0, 0, ny)
	for i := range base.chain.Contracts {
		base.chain.Contracts[i].Expiration = expiration
		base.chain.Contracts[i].QuoteTimestamp = t0
	}
	return base, t0
}

func TestReevaluateAtAgesQuotesAndExpiration(t *testing.T) {
	prov, t0 := fixedClockMockProvider(t)
	cfg := config.Default()
	cfg.Filters.MaxOptionQuoteAgeSec = 300
	in := BuildInput{Symbol: "QQQ", AsOf: t0, MaxRisk: 50, DTEMin: 1, DTEMax: 7}
	res, err := BuildAutoPacket(prov, cfg, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Evaluations) == 0 {
		t.Fatalf("expected evaluations at t0, reasons=%v", res.ReasonCodes)
	}
	ev := res.Evaluations[0]
	if !ev.Passed {
		t.Fatalf("fixture evaluation should pass at t0: %v", ev.Reasons)
	}
	aged := ReevaluateAt(ev, in, cfg, t0.Add(370*time.Second), nil)
	if aged.Passed || !hasReason(aged.Reasons, "STALE_OPTION_QUOTE") {
		t.Fatalf("quotes aged past the 300s cap must fail STALE_OPTION_QUOTE: %v", aged.Reasons)
	}
	tooLate := ReevaluateAt(ev, in, cfg, t0.AddDate(0, 0, 4), nil)
	if tooLate.Passed || !hasReason(tooLate.Reasons, "EXPIRATION_OUT_OF_RANGE") {
		t.Fatalf("expiration outside the DTE window must fail EXPIRATION_OUT_OF_RANGE: %v", tooLate.Reasons)
	}
}

// rollCloseProvider reports a same-session early close before the chain fetch and
// rolls NextClose to the following session afterwards.
type rollCloseProvider struct {
	mockProvider
	day     time.Time
	close1  time.Time
	close2  time.Time
	chained bool
}

func (p *rollCloseProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	p.chained = true
	return p.mockProvider.Chain(symbol)
}
func (p *rollCloseProvider) MarketClock() (*ClockInfo, error) {
	closeAt := p.close1
	if p.chained {
		closeAt = p.close2
	}
	return &ClockInfo{Timestamp: p.day, IsOpen: true, NextClose: closeAt, NextOpen: closeAt.Add(17 * time.Hour)}, nil
}

func TestEarlyCloseRetainedWhenProviderRollsNextClose(t *testing.T) {
	base, t0 := fixedClockMockProvider(t)
	ny := optionsdata.ExchangeLocation()
	earlyClose := time.Date(t0.Year(), t0.Month(), t0.Day(), 13, 0, 0, 0, ny)
	nextClose := time.Date(t0.Year(), t0.Month(), t0.Day()+1, 16, 0, 0, 0, ny)
	p := &rollCloseProvider{mockProvider: base, day: t0, close1: earlyClose, close2: nextClose}
	res, err := BuildAutoPacket(p, config.Default(), BuildInput{Symbol: "QQQ", MaxRisk: 50, DTEMin: 1, DTEMax: 7})
	if err != nil {
		t.Fatal(err)
	}
	if res.TrustedClose == nil || !res.TrustedClose.Equal(earlyClose) {
		t.Fatalf("same-session early close must be retained, got %v", res.TrustedClose)
	}
	if res.Packet.Evidence == nil || !res.Packet.Evidence.Close.Equal(earlyClose) {
		t.Fatalf("packet evidence close lost the trusted early close: %+v", res.Packet.Evidence)
	}
	if hasReason(res.ReasonCodes, "EXCHANGE_DATE_CHANGED") {
		t.Fatalf("same-day rollover must not be treated as a date change: %v", res.ReasonCodes)
	}
}

func TestLaterSameDayCloseNeverWidensEarlierEarlyClose(t *testing.T) {
	base, t0 := fixedClockMockProvider(t)
	ny := optionsdata.ExchangeLocation()
	earlyClose := time.Date(t0.Year(), t0.Month(), t0.Day(), 13, 0, 0, 0, ny)
	wideClose := time.Date(t0.Year(), t0.Month(), t0.Day(), 16, 0, 0, 0, ny)
	p := &rollCloseProvider{mockProvider: base, day: t0, close1: earlyClose, close2: wideClose}
	res, err := BuildAutoPacket(p, config.Default(), BuildInput{Symbol: "QQQ", MaxRisk: 50, DTEMin: 1, DTEMax: 7})
	if err != nil {
		t.Fatal(err)
	}
	if res.TrustedClose == nil || !res.TrustedClose.Equal(earlyClose) {
		t.Fatalf("earlier same-day early close must be retained, got %v", res.TrustedClose)
	}
}
