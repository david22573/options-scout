package scan

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/earnings"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/risk"
)

// publicationAgingProvider keeps worker clocks at the fixture open (10:30 ET) so
// both symbols can be evaluated initially, then advances the publication MarketClock
// by 6m10s on the final call so previously fresh quotes age past the hard 300s cap.
type publicationAgingProvider struct {
	symbolAliasProvider
	base  time.Time
	calls atomic.Int32
	after int32
}

func (p *publicationAgingProvider) MarketClock() (*autodata.ClockInfo, error) {
	ts := p.base
	if p.calls.Add(1) > p.after {
		ts = p.base.Add(370 * time.Second)
	}
	ny := optionsdata.ExchangeLocation()
	closeAt := time.Date(ts.In(ny).Year(), ts.In(ny).Month(), ts.In(ny).Day(), 16, 0, 0, 0, ny)
	return &autodata.ClockInfo{Timestamp: ts, IsOpen: true, NextClose: closeAt, NextOpen: closeAt.Add(17 * time.Hour)}, nil
}

func TestPublicationCutoffAgingRejectsEarlierShortlist(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	base := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", base)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	p := &publicationAgingProvider{
		symbolAliasProvider: symbolAliasProvider{rp: rp, markIndicative: true},
		base:                base,
		after:               5, // initial scan call + 2 calls per symbol; call 6 is publication
	}
	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE", "ZZZ"},
		Provider:     p,
		Cfg:          config.SmallAccountProfile(),
		StrictQuotes: true,
		Shortlist:    true,
		Concurrency:  2,
		AccountState: acct,
		Earnings:     fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shortlist) != 0 {
		t.Fatalf("quotes aged past 300s at publication cutoff must not stay shortlisted: %+v", rep.Shortlist)
	}
	for _, c := range rep.Rejected {
		if !hasStr(c.ReasonCodes, "STALE_OPTION_QUOTE") {
			t.Fatalf("expected STALE_OPTION_QUOTE on %s candidate, got %v", c.Symbol, c.ReasonCodes)
		}
	}
}

// finalClockFailProvider returns a valid advancing clock during symbol builds but
// fails the publication MarketClock call after the last worker completes.
type finalClockFailProvider struct {
	*advancingClockProvider
	postChainCalls atomic.Int32
}

func (p *finalClockFailProvider) MarketClock() (*autodata.ClockInfo, error) {
	if p.chained.Load() {
		n := p.postChainCalls.Add(1)
		// One post-chain clock call per symbol build, then the final publication
		// call is the second post-chain call for a single-symbol scan.
		if n > 1 {
			return nil, os.ErrDeadlineExceeded
		}
	}
	return p.advancingClockProvider.MarketClock()
}

func TestFinalClockFailureFailsClosed(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", t0)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	base := &advancingClockProvider{rp: rp, t0: t0}
	p := &finalClockFailProvider{advancingClockProvider: base}
	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     p,
		Cfg:          config.SmallAccountProfile(),
		StrictQuotes: true,
		Shortlist:    true,
		AccountState: acct,
		Earnings:     fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shortlist) != 0 {
		t.Fatalf("failed publication clock must drop shortlist: %+v", rep.Shortlist)
	}
	if !hasStr(rep.Coverage.PerSymbolStatus[0].ReasonCodes, "MARKET_CLOCK_UNAVAILABLE") {
		t.Fatalf("coverage must disclose MARKET_CLOCK_UNAVAILABLE: %+v", rep.Coverage.PerSymbolStatus[0])
	}
	if rep.Exposure.StateValid && len(rep.Shortlist) == 0 && rep.Decision != "WAIT" {
		t.Fatal("decision must stay WAIT")
	}
}

// ledgerHookProvider appends one ledger line during the first chain fetch.
type ledgerHookProvider struct {
	*advancingClockProvider
	once sync.Once
	path string
	line string
}

func (p *ledgerHookProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	p.once.Do(func() {
		f, err := os.OpenFile(p.path, os.O_APPEND|os.O_WRONLY, 0600)
		if err == nil {
			_, _ = f.WriteString(p.line + "\n")
			_ = f.Close()
		}
	})
	return p.advancingClockProvider.Chain(symbol)
}

func TestLiveScanReloadsLedgerAtPublicationCutoff(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	cases := []struct {
		name        string
		initial     string
		appended    string
		wantShortls int
		wantOpen    int
	}{
		{
			name:        "cancel during scan frees position and enables shortlist",
			initial:     `{"event_id":"p1","timestamp":"2026-07-06T10:29:30-04:00","type":"PENDING_OPEN","position_id":"pos1","symbol":"PFE","direction":"PUT","risk_cents":100,"fees_cents":0}`,
			appended:    `{"event_id":"c1","timestamp":"2026-07-06T10:31:40-04:00","type":"PENDING_CANCEL","position_id":"pos1","symbol":"PFE","direction":"PUT","risk_cents":0,"fees_cents":0}`,
			wantShortls: 1,
			wantOpen:    0,
		},
		{
			name:        "fill during scan blocks previously eligible shortlist",
			initial:     "",
			appended:    `{"event_id":"f1","timestamp":"2026-07-06T10:31:40-04:00","type":"FILL","position_id":"pos1","symbol":"PFE","direction":"PUT","risk_cents":1416,"fees_cents":0}`,
			wantShortls: 0,
			wantOpen:    1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", t0)
			acct, err := rp.AccountState()
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			ledger := filepath.Join(dir, "ledger.jsonl")
			content := ""
			if tc.initial != "" {
				content = tc.initial + "\n"
			}
			if err := os.WriteFile(ledger, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			var events []risk.ExposureEvent
			if tc.initial != "" {
				events, err = risk.LoadExposureEvents(ledger)
				if err != nil {
					t.Fatal(err)
				}
			}
			base := &advancingClockProvider{rp: rp, t0: t0}
			p := &ledgerHookProvider{advancingClockProvider: base, path: ledger, line: tc.appended}
			// Mark chain contracts as indicative on the embedded provider via wrapper.
			ip := &indicativeLedgerProvider{ledgerHookProvider: p}
			rep, err := Run(context.Background(), Options{
				Symbols:        []string{"PFE"},
				Provider:       ip,
				Cfg:            config.SmallAccountProfile(),
				StrictQuotes:   true,
				Shortlist:      true,
				AccountState:   acct,
				ExposureEvents: events,
				LedgerPath:     ledger,
				Earnings:       fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.Shortlist) != tc.wantShortls {
				t.Fatalf("shortlist=%d want %d (%+v)", len(rep.Shortlist), tc.wantShortls, rep.Shortlist)
			}
			if rep.Exposure.CurrentOpenPositions != tc.wantOpen {
				t.Fatalf("final open positions=%d want %d", rep.Exposure.CurrentOpenPositions, tc.wantOpen)
			}
		})
	}
}

type indicativeLedgerProvider struct{ *ledgerHookProvider }

func (p *indicativeLedgerProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	ch, err := p.ledgerHookProvider.Chain(symbol)
	if err != nil || ch == nil {
		return ch, err
	}
	cp := *ch
	cp.Contracts = make([]optionsdata.Contract, len(ch.Contracts))
	for i, c := range ch.Contracts {
		c.Indicative = true
		c.QuoteFeed = "indicative"
		c.RequestedFeed = "indicative"
		c.QuoteFeedProvenance = "RETURNED"
		cp.Contracts[i] = c
	}
	cp.Feed = "indicative"
	cp.RequestedFeed = "indicative"
	cp.ReturnedFeed = "indicative"
	cp.FeedProvenance = "RETURNED"
	return &cp, nil
}

// workerClockLossProvider fails the worker's own post-chain clock read so the
// build aborts on clock loss, while the publication clock read still succeeds.
type workerClockLossProvider struct {
	*advancingClockProvider
	postChainCalls atomic.Int32
}

func (p *workerClockLossProvider) MarketClock() (*autodata.ClockInfo, error) {
	if p.chained.Load() && p.postChainCalls.Add(1) == 1 {
		return nil, os.ErrDeadlineExceeded
	}
	return p.advancingClockProvider.MarketClock()
}

func TestWorkerClockLossAbortIsNotCompleteOrShortlisted(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", t0)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	p := &workerClockLossProvider{advancingClockProvider: &advancingClockProvider{rp: rp, t0: t0}}
	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     p,
		Cfg:          config.SmallAccountProfile(),
		StrictQuotes: true,
		Shortlist:    true,
		AccountState: acct,
		Earnings:     fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shortlist) != 0 {
		t.Fatalf("worker clock-loss abort must not shortlist: %+v", rep.Shortlist)
	}
	cov := rep.Coverage.PerSymbolStatus[0]
	if cov.Complete || cov.Session != string(autodata.SessionUnknown) {
		t.Fatalf("aborted worker must not be Complete/REGULAR: %+v", cov)
	}
	if !hasStr(cov.ReasonCodes, "MARKET_CLOCK_UNAVAILABLE") || !hasStr(cov.ReasonCodes, "COMPUTATION_SKIPPED_CLOCK_UNAVAILABLE") {
		t.Fatalf("aborted worker coverage must disclose clock skip: %v", cov.ReasonCodes)
	}
	if rep.Coverage.Complete {
		t.Fatal("scan coverage must not be complete when a worker aborted")
	}
	for _, c := range append(append([]ScanCandidate{}, rep.Rejected...), rep.ResearchOnly...) {
		if c.Bucket != "REJECTED" {
			t.Fatalf("aborted worker candidates must be rejected: %+v", c)
		}
	}
}

// finalClockOverrideProvider keeps worker clocks valid but replaces the
// publication (post-chain) clock call with a scripted clock or error.
type finalClockOverrideProvider struct {
	*advancingClockProvider
	after    int32
	calls    atomic.Int32
	final    *autodata.ClockInfo
	finalErr error
}

func (p *finalClockOverrideProvider) MarketClock() (*autodata.ClockInfo, error) {
	if p.chained.Load() && p.calls.Add(1) > p.after {
		if p.finalErr != nil {
			return nil, p.finalErr
		}
		return p.final, nil
	}
	return p.advancingClockProvider.MarketClock()
}

func TestPublicationClockZeroOrRollbackFailsClosed(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	closeAt := time.Date(2026, 7, 6, 16, 0, 0, 0, ny)
	cases := []struct {
		name  string
		final *autodata.ClockInfo
	}{
		{name: "zero timestamp", final: &autodata.ClockInfo{}},
		{name: "rollback before trusted worker clock", final: &autodata.ClockInfo{Timestamp: t0.Add(60 * time.Second), IsOpen: true, NextClose: closeAt}},
		{name: "contradictory open flag after close", final: &autodata.ClockInfo{Timestamp: time.Date(2026, 7, 6, 16, 1, 0, 0, ny), IsOpen: true, NextClose: closeAt}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", t0)
			acct, err := rp.AccountState()
			if err != nil {
				t.Fatal(err)
			}
			p := &finalClockOverrideProvider{advancingClockProvider: &advancingClockProvider{rp: rp, t0: t0}, after: 1, final: tc.final}
			rep, err := Run(context.Background(), Options{
				Symbols:      []string{"PFE"},
				Provider:     p,
				Cfg:          config.SmallAccountProfile(),
				StrictQuotes: true,
				Shortlist:    true,
				AccountState: acct,
				Earnings:     fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(rep.Shortlist) != 0 {
				t.Fatalf("untrusted publication clock must drop shortlist: %+v", rep.Shortlist)
			}
			cov := rep.Coverage.PerSymbolStatus[0]
			if cov.Session != string(autodata.SessionUnknown) || cov.Complete {
				t.Fatalf("coverage must be UNKNOWN/incomplete: %+v", cov)
			}
			if !hasStr(cov.ReasonCodes, "MARKET_CLOCK_UNAVAILABLE") {
				t.Fatalf("coverage must disclose MARKET_CLOCK_UNAVAILABLE: %v", cov.ReasonCodes)
			}
			if !strings.Contains(rep.WaitReason, "clock") {
				t.Fatalf("wait reason must be clock-specific, got %q", rep.WaitReason)
			}
		})
	}
}

// sequenceClockProvider returns scripted provider clocks per call so the
// scan-start provider clock participates in rollback detection.
type sequenceClockProvider struct {
	*advancingClockProvider
	mu  sync.Mutex
	seq []time.Time
	i   int
}

func (p *sequenceClockProvider) MarketClock() (*autodata.ClockInfo, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	ts := p.seq[len(p.seq)-1]
	if p.i < len(p.seq) {
		ts = p.seq[p.i]
	}
	p.i++
	ny := optionsdata.ExchangeLocation()
	tt := ts.In(ny)
	closeAt := time.Date(tt.Year(), tt.Month(), tt.Day(), 16, 0, 0, 0, ny)
	return &autodata.ClockInfo{Timestamp: ts, IsOpen: true, NextClose: closeAt, NextOpen: closeAt.Add(17 * time.Hour)}, nil
}

func TestPublicationRollbackAgainstScanStartFailsClosed(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", t0)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	// scan-start clock, worker pre-chain clock, worker post-chain clock, publication clock.
	p := &sequenceClockProvider{
		advancingClockProvider: &advancingClockProvider{rp: rp, t0: t0},
		seq:                    []time.Time{t0, t0.Add(-60 * time.Second), t0.Add(-60 * time.Second), t0.Add(-50 * time.Second)},
	}
	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     p,
		Cfg:          config.SmallAccountProfile(),
		StrictQuotes: true,
		Shortlist:    true,
		AccountState: acct,
		Earnings:     fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shortlist) != 0 {
		t.Fatalf("clock rolling back below the scan-start provider clock must fail closed: %+v", rep.Shortlist)
	}
	cov := rep.Coverage.PerSymbolStatus[0]
	if cov.Session != string(autodata.SessionUnknown) || cov.Complete {
		t.Fatalf("coverage must be UNKNOWN/incomplete: %+v", cov)
	}
	if !hasStr(cov.ReasonCodes, "MARKET_CLOCK_UNAVAILABLE") {
		t.Fatalf("coverage must disclose MARKET_CLOCK_UNAVAILABLE: %v", cov.ReasonCodes)
	}
}

func TestAccountStateReloadFailureFailsClosed(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", t0)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "account_state.json")
	if err := os.WriteFile(bad, []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	rep, err := Run(context.Background(), Options{
		Symbols:          []string{"PFE"},
		Provider:         &advancingClockProvider{rp: rp, t0: t0},
		Cfg:              config.SmallAccountProfile(),
		StrictQuotes:     true,
		Shortlist:        true,
		AccountState:     acct,
		AccountStatePath: bad,
		Earnings:         fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shortlist) != 0 {
		t.Fatalf("unreadable account state at publication must fail closed: %+v", rep.Shortlist)
	}
	if rep.Exposure.StateValid || rep.Exposure.ReasonCode != "ACCOUNT_STATE_RELOAD_FAILED" {
		t.Fatalf("exposure must disclose reload failure: %+v", rep.Exposure)
	}
	for _, c := range rep.Rejected {
		if !hasStr(c.ReasonCodes, "ACCOUNT_STATE_RELOAD_FAILED") {
			t.Fatalf("candidate must carry ACCOUNT_STATE_RELOAD_FAILED: %+v", c.ReasonCodes)
		}
	}
}

func TestRenderMarkdownPerSymbolCoverageDisclosesDetail(t *testing.T) {
	rep := ScanReport{
		Decision: "WAIT",
		Coverage: CoverageSummary{PerSymbolStatus: []SymbolCoverage{
			{
				Symbol: "PFE", Complete: false, Session: "UNKNOWN", DataFreshness: "STALE",
				ChainCoverage: "PARTIAL", ChainPartialReason: "CONTRACT_METADATA_INCOMPLETE", Error: "boom",
				ReasonCodes: []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J"},
			},
			{Symbol: "SPY", Complete: true, Session: "REGULAR", DataFreshness: "FRESH", ChainCoverage: "COMPLETE"},
		}},
	}
	md := RenderMarkdown(rep)
	for _, want := range []string{
		"chain_partial_reason: CONTRACT_METADATA_INCOMPLETE",
		"error: boom",
		"reasons=`A`, `B`, `C`, `D`, `E`, `F`, `G`, `H` (+2 more)",
		"reasons=`none`",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown missing %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "`I`") || strings.Contains(md, "`J`") {
		t.Fatalf("truncated reasons must only be disclosed as a count:\n%s", md)
	}
}

func TestPublicationCrossDayWorkerRolloverFailsClosed(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	next := time.Date(2026, 7, 7, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", t0)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	// scan-start, worker pre-chain, worker post-chain, publication (next exchange date).
	p := &sequenceClockProvider{
		advancingClockProvider: &advancingClockProvider{rp: rp, t0: t0},
		seq:                    []time.Time{t0, t0, t0, next},
	}
	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     p,
		Cfg:          config.SmallAccountProfile(),
		StrictQuotes: true,
		Shortlist:    true,
		AccountState: acct,
		Earnings:     fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shortlist) != 0 {
		t.Fatalf("cross-day worker rollover must drop shortlist: %+v", rep.Shortlist)
	}
	cov := rep.Coverage.PerSymbolStatus[0]
	if cov.Complete || cov.Session != string(autodata.SessionUnknown) {
		t.Fatalf("cross-day rollover coverage must be UNKNOWN/incomplete: %+v", cov)
	}
	if !hasStr(cov.ReasonCodes, "EXCHANGE_DATE_CHANGED") || !hasStr(cov.ReasonCodes, "MARKET_CLOCK_UNAVAILABLE") {
		t.Fatalf("cross-day rollover must disclose EXCHANGE_DATE_CHANGED: %v", cov.ReasonCodes)
	}
	if !strings.Contains(rep.WaitReason, "clock") {
		t.Fatalf("wait reason must be clock-specific, got %q", rep.WaitReason)
	}
}

// noClockProvider never provides a market clock (initial and publication calls fail).
type noClockProvider struct{ *advancingClockProvider }

func (p *noClockProvider) MarketClock() (*autodata.ClockInfo, error) {
	return nil, os.ErrDeadlineExceeded
}

func TestTotalClockLossClearsAsOfAndTradeDate(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", t0)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	p := &noClockProvider{advancingClockProvider: &advancingClockProvider{rp: rp, t0: t0}}
	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     p,
		Cfg:          config.SmallAccountProfile(),
		StrictQuotes: true,
		Shortlist:    true,
		AccountState: acct,
		Earnings:     fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.AsOf != "" {
		t.Fatalf("total clock loss must not leak host time into report.AsOf, got %q", rep.AsOf)
	}
	if rep.Exposure.TradeDate != "" || rep.Exposure.StateValid {
		t.Fatalf("total clock loss must clear TradeDate and invalidate exposure: %+v", rep.Exposure)
	}
	if len(rep.Shortlist) != 0 {
		t.Fatalf("total clock loss must drop shortlist: %+v", rep.Shortlist)
	}
	cov := rep.Coverage.PerSymbolStatus[0]
	if cov.Complete || cov.Session != string(autodata.SessionUnknown) {
		t.Fatalf("total clock loss coverage must be UNKNOWN/incomplete: %+v", cov)
	}
}

// zeroLastQuoteProvider returns a fresh quote timestamp but a non-positive price.
type zeroLastQuoteProvider struct{ *advancingClockProvider }

func (p *zeroLastQuoteProvider) Quote(symbol string) (*marketdata.Quote, error) {
	q, err := p.advancingClockProvider.Quote(symbol)
	if err != nil || q == nil {
		return q, err
	}
	cp := *q
	cp.Last = 0
	return &cp, nil
}

func TestZeroPriceFreshQuoteKeepsIncompleteCoverage(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	t0 := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", t0)
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	p := &zeroLastQuoteProvider{advancingClockProvider: &advancingClockProvider{rp: rp, t0: t0}}
	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     p,
		Cfg:          config.SmallAccountProfile(),
		StrictQuotes: true,
		Shortlist:    true,
		AccountState: acct,
		Earnings:     fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Shortlist) != 0 {
		t.Fatalf("zero-price quote must not shortlist: %+v", rep.Shortlist)
	}
	cov := rep.Coverage.PerSymbolStatus[0]
	if cov.Complete || cov.DataFreshness != string(autodata.FreshnessIncomplete) {
		t.Fatalf("zero-price fresh quote must stay INCOMPLETE: %+v", cov)
	}
	if !hasStr(cov.ReasonCodes, "UNDERLYING_SNAPSHOT_INCOMPLETE") {
		t.Fatalf("coverage must disclose UNDERLYING_SNAPSHOT_INCOMPLETE: %v", cov.ReasonCodes)
	}
}
