package scan

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/earnings"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

// advancingClockProvider simulates a live scan without --as-of where the option
// chain fetch takes ~2 minutes: the provider clock is t0 at scan start and
// advances to t0+120s once the chain has been fetched, while option quotes are
// stamped at t0+100s (during the chain fetch, after the pinned scan-start time).
// It deliberately wraps (not returns) *replay.ReplayProvider so scan.Run treats
// the provider as live/non-replay.
type advancingClockProvider struct {
	rp      *replay.ReplayProvider
	t0      time.Time
	chained atomic.Bool
}

func (p *advancingClockProvider) Name() string { return "alpaca" }

func (p *advancingClockProvider) Quote(symbol string) (*marketdata.Quote, error) {
	q, err := p.rp.Quote(symbol)
	if err != nil || q == nil {
		return q, err
	}
	cp := *q
	cp.Timestamp = p.t0.Add(-10 * time.Second)
	return &cp, nil
}

func (p *advancingClockProvider) DailyCandles(symbol string, count int) ([]marketdata.Candle, error) {
	return p.rp.DailyCandles(symbol, count)
}

func (p *advancingClockProvider) IntradayCandles(symbol, resolution string, count int) ([]marketdata.Candle, error) {
	return p.rp.IntradayCandles(symbol, resolution, count)
}

func (p *advancingClockProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	ch, err := p.rp.Chain(symbol)
	if err != nil || ch == nil {
		return ch, err
	}
	cp := *ch
	cp.Contracts = make([]optionsdata.Contract, len(ch.Contracts))
	copy(cp.Contracts, ch.Contracts)
	quoteTS := p.t0.Add(100 * time.Second)
	for i := range cp.Contracts {
		cp.Contracts[i].QuoteTimestamp = quoteTS
		cp.Contracts[i].Indicative = true
		cp.Contracts[i].QuoteFeed = "indicative"
		cp.Contracts[i].RequestedFeed = "indicative"
		cp.Contracts[i].QuoteFeedProvenance = "RETURNED"
	}
	cp.Feed = "indicative"
	cp.RequestedFeed = "indicative"
	cp.ReturnedFeed = "indicative"
	cp.FeedProvenance = "RETURNED"
	p.chained.Store(true)
	return &cp, nil
}

func (p *advancingClockProvider) MarketClock() (*autodata.ClockInfo, error) {
	clk, err := p.rp.MarketClock()
	if err != nil || clk == nil {
		return clk, err
	}
	cp := *clk
	cp.Timestamp = p.t0
	if p.chained.Load() {
		cp.Timestamp = p.t0.Add(120 * time.Second)
	}
	return &cp, nil
}

func TestLiveScanWithoutAsOfUsesPostChainClockForShortlist(t *testing.T) {
	fixtureDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider(fixtureDir, t0)
	acct, err := rp.AccountState()
	if err != nil || acct == nil {
		t.Fatalf("account state: %v", err)
	}
	cfg, meta, err := config.ResolveEffectiveConfig(config.Default(), "small-account", 0)
	if err != nil {
		t.Fatal(err)
	}
	knownEarnings := fakeEarningsProvider{cov: earnings.Coverage{
		Symbol: "PFE", Source: earnings.FinnhubSource, Known: true, NextEarningsDate: "2026-08-04",
	}}

	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     &advancingClockProvider{rp: rp, t0: t0},
		Cfg:          cfg,
		ProfileMeta:  meta,
		Direction:    "both",
		Concurrency:  1,
		StrictQuotes: true,
		Shortlist:    true,
		AccountState: acct,
		Earnings:     knownEarnings,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shortlist) != 1 {
		t.Fatalf("expected 1 Stage 1 shortlist candidate on live path without --as-of, got %d (counts=%+v rejected=%+v)", len(rep.Shortlist), rep.Counts, rep.Rejected)
	}
	if rep.Decision != strategies.DecisionWait || rep.Counts.Qualified != 0 {
		t.Fatalf("decision/qualified must stay WAIT/0: %s %+v", rep.Decision, rep.Counts)
	}
	for _, c := range rep.Rejected {
		for _, r := range c.ReasonCodes {
			if r == "FUTURE_OPTION_QUOTE" {
				t.Fatalf("live scan without --as-of must not flag FUTURE_OPTION_QUOTE: %+v", c)
			}
		}
	}
}

func TestLiveExposureExpiresDuringChain(t *testing.T) {
	start := time.Date(2026, 7, 6, 10, 30, 0, 0, optionsdata.ExchangeLocation())
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", start)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	acct.UpdatedAt = start.Add(-24*time.Hour + time.Minute)
	r, err := Run(context.Background(), Options{Symbols: []string{"PFE"}, Provider: &advancingClockProvider{rp: rp, t0: start}, Cfg: config.SmallAccountProfile(), StrictQuotes: true, Shortlist: true, AccountState: acct, Earnings: fakeEarningsProvider{cov: earnings.Coverage{Known: true}}})
	if err != nil {
		t.Fatal(err)
	}
	if r.Exposure.ReasonCode != "ACCOUNT_STATE_STALE" || len(r.Shortlist) != 0 || r.Decision != strategies.DecisionWait {
		t.Fatalf("exposure=%+v shortlist=%d", r.Exposure, len(r.Shortlist))
	}
}

func TestCollectUsesCompletionClockForReplay(t *testing.T) {
	start := time.Date(2026, 7, 6, 10, 30, 0, 0, optionsdata.ExchangeLocation())
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", start)
	dir := t.TempDir()
	want := start.Add(2 * time.Minute)
	if _, err := replay.CollectSnapshot(context.Background(), &advancingClockProvider{rp: rp, t0: start}, []string{"PFE"}, dir, time.Time{}); err != nil {
		t.Fatal(err)
	}
	captured := replay.NewReplayProvider(dir, time.Time{})
	clock, err := captured.MarketClock()
	if err != nil {
		t.Fatal(err)
	}
	m, err := captured.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if !clock.Timestamp.Equal(want) || !m.AsOf.Equal(want) {
		t.Fatalf("clock=%v manifest=%v want=%v", clock.Timestamp, m.AsOf, want)
	}
	ch, err := captured.Chain("PFE")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Contracts[0].QuoteTimestamp.After(clock.Timestamp) {
		t.Fatal("future quote on replay")
	}
}

func TestCollectRejectsPinnedCutoffThatDisagreesWithCompletionClock(t *testing.T) {
	start := time.Date(2026, 7, 6, 10, 30, 0, 0, optionsdata.ExchangeLocation())
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", start)
	dir := t.TempDir()
	_, err := replay.CollectSnapshot(context.Background(), &advancingClockProvider{rp: rp, t0: start}, []string{"PFE"}, dir, start)
	if err == nil {
		t.Fatal("pinned as-of must not publish an archive whose evidence is stamped after the cutoff")
	}
	if _, statErr := os.Stat(filepath.Join(dir, "manifest.json")); !os.IsNotExist(statErr) {
		t.Fatalf("failed capture must not publish manifest: %v", statErr)
	}
}

// The standard live fixture has fresh quotes even as the market closes.
type closingScanProvider struct{ *advancingClockProvider }

func (p closingScanProvider) MarketClock() (*autodata.ClockInfo, error) {
	c, err := p.advancingClockProvider.MarketClock()
	if err == nil && p.chained.Load() {
		c.IsOpen = false
		c.NextClose = c.NextClose.AddDate(0, 0, 1)
	}
	return c, err
}

func TestScanCrossingCloseRejectsIndicativeShortlist(t *testing.T) {
	start := time.Date(2026, 7, 6, 15, 58, 0, 0, optionsdata.ExchangeLocation())
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", start)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	p := closingScanProvider{&advancingClockProvider{rp: rp, t0: start}}
	r, err := Run(context.Background(), Options{
		Symbols: []string{"PFE"}, Provider: p, Cfg: config.SmallAccountProfile(), StrictQuotes: true,
		Shortlist: true, AccountState: acct, Earnings: fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cov := r.Coverage.PerSymbolStatus[0]
	if cov.Session != "AFTER_HOURS" || !hasStr(cov.ReasonCodes, "WAIT_FOR_MARKET_OPEN") || len(r.Shortlist) != 0 || len(r.Rejected) == 0 || r.Decision != strategies.DecisionWait {
		t.Fatalf("coverage=%+v shortlist=%v", cov, r.Shortlist)
	}
	for _, c := range r.Rejected {
		if !hasStr(c.ReasonCodes, "WAIT_FOR_MARKET_OPEN") {
			t.Fatal(c.ReasonCodes)
		}
	}
}

type staggeredProvider struct {
	symbolAliasProvider
	chains atomic.Int32
}

func (p *staggeredProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	ch, err := p.symbolAliasProvider.Chain(symbol)
	p.chains.Add(1)
	return ch, err
}

func (p *staggeredProvider) MarketClock() (*autodata.ClockInfo, error) {
	c, err := p.rp.MarketClock()
	if err == nil && p.chains.Load() == 2 {
		c.Timestamp = c.Timestamp.Add(time.Minute)
		c.IsOpen = false
	}
	return c, err
}

func TestLaterSymbolCloseBlocksEarlierShortlist(t *testing.T) {
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", time.Time{})
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	p := &staggeredProvider{symbolAliasProvider: symbolAliasProvider{rp: rp, markIndicative: true}}
	r, err := Run(context.Background(), Options{
		Symbols: []string{"PFE", "ZZZ"}, Provider: p, Cfg: config.SmallAccountProfile(), StrictQuotes: true, Concurrency: 1,
		Shortlist: true, AccountState: acct, Earnings: fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Shortlist) != 0 {
		t.Fatalf("shortlist must be empty after close: %+v", r.Shortlist)
	}
	for _, st := range r.Coverage.PerSymbolStatus {
		if st.Session != "CLOSED" || !hasStr(st.ReasonCodes, "WAIT_FOR_MARKET_OPEN") {
			t.Fatalf("symbol %s not blocked at final close: %+v", st.Symbol, st)
		}
	}
}
