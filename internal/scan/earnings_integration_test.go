package scan

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/earnings"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/replay"
)

type nonReplayProvider struct{ rp *replay.ReplayProvider }

func (p nonReplayProvider) Name() string                              { return "mock" }
func (p nonReplayProvider) Quote(s string) (*marketdata.Quote, error) { return p.rp.Quote(s) }
func (p nonReplayProvider) DailyCandles(s string, n int) ([]marketdata.Candle, error) {
	return p.rp.DailyCandles(s, n)
}
func (p nonReplayProvider) IntradayCandles(s, res string, n int) ([]marketdata.Candle, error) {
	return p.rp.IntradayCandles(s, res, n)
}
func (p nonReplayProvider) Chain(s string) (*optionsdata.Chain, error) { return p.rp.Chain(s) }
func (p nonReplayProvider) MarketClock() (*autodata.ClockInfo, error)  { return p.rp.MarketClock() }

type fakeEarningsProvider struct{ cov earnings.Coverage }

func (f fakeEarningsProvider) EarningsCoverage(ctx context.Context, symbol string, asOf time.Time) (earnings.Coverage, error) {
	return f.cov, nil
}

func TestScanEarningsUnavailableBlocksAndIsDisclosed(t *testing.T) {
	fixtureDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	ny, _ := time.LoadLocation("America/New_York")
	asOf := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider(fixtureDir, asOf)
	acct, err := rp.AccountState()
	if err != nil || acct == nil {
		t.Fatalf("account state: %v", err)
	}
	cfg, meta, err := config.ResolveEffectiveConfig(config.Default(), "small-account", 0)
	if err != nil {
		t.Fatal(err)
	}
	cov := earnings.Unavailable("PFE", asOf, earnings.FinnhubSource, earnings.ReasonTokenMissing)
	rep, err := Run(context.Background(), Options{
		Symbols: []string{"PFE"}, Provider: nonReplayProvider{rp: rp}, Cfg: cfg, ProfileMeta: meta,
		AsOf: asOf, Direction: "both", Concurrency: 1, StrictQuotes: true, AccountState: acct,
		Earnings: fakeEarningsProvider{cov: cov},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Counts.Qualified != 0 {
		t.Fatalf("unknown earnings coverage must block qualified candidates: %+v", rep.Counts)
	}
	foundGap := false
	for _, g := range rep.DataGaps {
		if strings.Contains(g, "FINNHUB_API_KEY_MISSING") {
			foundGap = true
		}
	}
	if !foundGap {
		t.Fatalf("expected explicit earnings gap, got %v", rep.DataGaps)
	}
	if rep.Coverage.PerSymbolStatus[0].EarningsKnown {
		t.Fatalf("earnings must be reported unknown when provider unavailable")
	}
	blocked := false
	for _, c := range append(append(rep.ResearchOnly, rep.Rejected...), rep.Qualified...) {
		for _, r := range c.ReasonCodes {
			if r == "UNKNOWN_EARNINGS_COVERAGE" {
				blocked = true
			}
		}
	}
	if !blocked {
		t.Fatalf("expected UNKNOWN_EARNINGS_COVERAGE reason code")
	}

	// Known clear coverage allows research evaluation to proceed (still WAIT overall due forecast).
	known := earnings.Coverage{Symbol: "PFE", Source: earnings.FinnhubSource, Known: true, NextEarningsDate: "2026-08-04"}
	rep2, err := Run(context.Background(), Options{
		Symbols: []string{"PFE"}, Provider: nonReplayProvider{rp: rp}, Cfg: cfg, ProfileMeta: meta,
		AsOf: asOf, Direction: "both", Concurrency: 1, StrictQuotes: true, AccountState: acct,
		Earnings: fakeEarningsProvider{cov: known},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !rep2.Coverage.PerSymbolStatus[0].EarningsKnown {
		t.Fatalf("known earnings coverage not reflected in coverage")
	}
	for _, g := range rep2.DataGaps {
		if strings.Contains(g, "earnings coverage") {
			t.Fatalf("unexpected earnings gap for known coverage: %s", g)
		}
	}
}
