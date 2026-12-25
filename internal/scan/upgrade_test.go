package scan

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"strings"
	"sync"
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

// symbolAliasProvider replays the PFE fixture under any requested ticker symbol (e.g., SPY and PFE).
type symbolAliasProvider struct {
	rp             *replay.ReplayProvider
	markIndicative bool
}

func (p symbolAliasProvider) Name() string { return "mock" }
func (p symbolAliasProvider) Quote(symbol string) (*marketdata.Quote, error) {
	q, err := p.rp.Quote("PFE")
	if err != nil || q == nil {
		return q, err
	}
	cp := *q
	cp.Symbol = symbol
	return &cp, nil
}
func (p symbolAliasProvider) DailyCandles(symbol string, n int) ([]marketdata.Candle, error) {
	return p.rp.DailyCandles("PFE", n)
}
func (p symbolAliasProvider) IntradayCandles(symbol, res string, n int) ([]marketdata.Candle, error) {
	return p.rp.IntradayCandles("PFE", res, n)
}
func (p symbolAliasProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	ch, err := p.rp.Chain("PFE")
	if err != nil || ch == nil {
		return ch, err
	}
	cp := *ch
	cp.Symbol = symbol
	cp.Contracts = make([]optionsdata.Contract, len(ch.Contracts))
	for i, c := range ch.Contracts {
		c.Symbol = symbol
		if p.markIndicative {
			c.Indicative = true
			c.QuoteFeed = "indicative"
			c.RequestedFeed = "indicative"
			c.QuoteFeedProvenance = "RETURNED"
		}
		cp.Contracts[i] = c
	}
	if p.markIndicative {
		cp.Feed = "indicative"
		cp.RequestedFeed = "indicative"
		cp.ReturnedFeed = "indicative"
		cp.FeedProvenance = "RETURNED"
	}
	return &cp, nil
}
func (p symbolAliasProvider) MarketClock() (*autodata.ClockInfo, error) {
	return p.rp.MarketClock()
}

type recordingEarningsProvider struct {
	mu    sync.Mutex
	calls []string
}

func (r *recordingEarningsProvider) EarningsCoverage(ctx context.Context, symbol string, asOf time.Time) (earnings.Coverage, error) {
	r.mu.Lock()
	r.calls = append(r.calls, symbol)
	r.mu.Unlock()
	return earnings.Unavailable(symbol, asOf, earnings.FinnhubSource, earnings.ReasonTokenMissing), nil
}

func TestScanETFEarningsExemptionSkipsProviderWhileNonExemptStillBlocks(t *testing.T) {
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

	ep := &recordingEarningsProvider{}
	rep, err := Run(context.Background(), Options{
		Symbols: []string{"SPY", "PFE"},
		SymbolMeta: map[string]config.WatchlistEntry{
			"SPY": {Symbol: "SPY", AssetClass: "etf", EarningsExempt: true},
			"PFE": {Symbol: "PFE", AssetClass: "equity"},
		},
		Provider:     symbolAliasProvider{rp: rp},
		Cfg:          cfg,
		ProfileMeta:  meta,
		AsOf:         asOf,
		Direction:    "both",
		Concurrency:  2,
		StrictQuotes: true,
		AccountState: acct,
		Earnings:     ep,
	})
	if err != nil {
		t.Fatal(err)
	}

	// SPY must never call the earnings provider; PFE must call it once.
	for _, called := range ep.calls {
		if called == "SPY" {
			t.Fatalf("earnings provider must not be called for exempt ETF SPY; calls=%v", ep.calls)
		}
	}
	if len(ep.calls) != 1 || ep.calls[0] != "PFE" {
		t.Fatalf("expected earnings provider called only for PFE, got %v", ep.calls)
	}

	// Check per-symbol coverage metadata.
	covBySym := map[string]SymbolCoverage{}
	for _, c := range rep.Coverage.PerSymbolStatus {
		covBySym[c.Symbol] = c
	}
	spyCov := covBySym["SPY"]
	if !spyCov.EarningsExempt || spyCov.EarningsExemptReason != "etf_asset_class" || spyCov.AssetClass != "etf" || !spyCov.EarningsKnown {
		t.Fatalf("unexpected SPY coverage: %+v", spyCov)
	}
	pfeCov := covBySym["PFE"]
	if pfeCov.EarningsExempt || pfeCov.AssetClass != "equity" || pfeCov.EarningsKnown {
		t.Fatalf("unexpected PFE coverage: %+v", pfeCov)
	}

	// No SPY candidate may have UNKNOWN_EARNINGS_COVERAGE; SPY has 1 research_only candidate.
	allCands := append(append([]ScanCandidate{}, rep.Qualified...), rep.ResearchOnly...)
	allCands = append(allCands, rep.Rejected...)
	pfeHasUnknown := false
	for _, c := range allCands {
		if c.Symbol == "SPY" && hasStr(c.ReasonCodes, "UNKNOWN_EARNINGS_COVERAGE") {
			t.Fatalf("exempt SPY candidate unexpectedly carried UNKNOWN_EARNINGS_COVERAGE: %+v", c)
		}
		if c.Symbol == "PFE" && hasStr(c.ReasonCodes, "UNKNOWN_EARNINGS_COVERAGE") {
			pfeHasUnknown = true
		}
	}
	if !pfeHasUnknown {
		t.Fatal("non-exempt PFE candidates must carry UNKNOWN_EARNINGS_COVERAGE")
	}
	if rep.Counts.ResearchOnly != 1 || rep.ResearchOnly[0].Symbol != "SPY" {
		t.Fatalf("expected SPY to reach research_only (1), got counts=%+v research=%+v", rep.Counts, rep.ResearchOnly)
	}
}

func TestScanShortlistModeIndicativeOnlyAndStrictlyNonExecutable(t *testing.T) {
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

	knownEarnings := fakeEarningsProvider{cov: earnings.Coverage{
		Symbol: "PFE", Source: earnings.FinnhubSource, Known: true, NextEarningsDate: "2026-08-04",
	}}

	// 1. Shortlist mode with indicative quotes:
	// PFE fixture has 1 spread (25P/24.50P at $0.12) that passes all gates except INDICATIVE_QUOTE,
	// and 3 spreads that fail MAX_RISK_EXCEEDED_GROSS in addition to INDICATIVE_QUOTE.
	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     symbolAliasProvider{rp: rp, markIndicative: true},
		Cfg:          cfg,
		ProfileMeta:  meta,
		AsOf:         asOf,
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
	if rep.Decision != strategies.DecisionWait || rep.Counts.Qualified != 0 || rep.Counts.ResearchOnly != 0 || rep.Counts.Rejected != 4 {
		t.Fatalf("existing gates/buckets must remain unchanged: decision=%s counts=%+v", rep.Decision, rep.Counts)
	}
	if !rep.ShortlistMode || rep.Stage != "STAGE1_SHORTLIST" || rep.Executable == nil || *rep.Executable || rep.LiveReady == nil || *rep.LiveReady || !rep.Stage2VerificationRequired {
		t.Fatalf("shortlist top-level metadata wrong: mode=%v stage=%q exec=%v live=%v s2=%v",
			rep.ShortlistMode, rep.Stage, rep.Executable, rep.LiveReady, rep.Stage2VerificationRequired)
	}
	if len(rep.Shortlist) != 1 {
		t.Fatalf("expected exactly 1 indicative-only shortlist candidate, got %d: %+v", len(rep.Shortlist), rep.Shortlist)
	}
	item := rep.Shortlist[0]
	if item.Rank != 1 || item.LongContractID != "PFE260717P00025000" || item.ShortContractID != "PFE260717P00024500" {
		t.Fatalf("unexpected shortlist item: %+v", item)
	}
	if item.Executable || item.LiveReady || item.Verdict != "STAGE1_SHORTLIST_ONLY" {
		t.Fatalf("shortlist item must be strictly non-executable: %+v", item)
	}
	if len(item.RemainingReasons) != 1 || item.RemainingReasons[0] != "INDICATIVE_QUOTE" {
		t.Fatalf("RemainingReasons = %v, want [INDICATIVE_QUOTE]", item.RemainingReasons)
	}
	if item.RequestedFeed != "indicative" || item.ReturnedFeed != "indicative" {
		t.Fatalf("unexpected feed metadata on shortlist item: %+v", item)
	}

	// Markdown includes Stage 1 Shortlist section and explicit non-executable statement.
	md := RenderMarkdown(rep)
	for _, want := range []string{
		"## Stage 1 Shortlist — Non-Executable (Stage 2 Verification Required)",
		"NOT executable",
		"STAGE1_SHORTLIST_ONLY",
		"executable=false",
		"INDICATIVE_QUOTE",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("shortlist markdown missing %q:\n%s", want, md)
		}
	}

	// 2. Candidate with another blocking reason (unknown earnings) is NOT shortlisted.
	repBlocked, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     symbolAliasProvider{rp: rp, markIndicative: true},
		Cfg:          cfg,
		ProfileMeta:  meta,
		AsOf:         asOf,
		Direction:    "both",
		Concurrency:  1,
		StrictQuotes: true,
		Shortlist:    true,
		AccountState: acct,
		Earnings:     fakeEarningsProvider{cov: earnings.Unavailable("PFE", asOf, earnings.FinnhubSource, earnings.ReasonTokenMissing)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(repBlocked.Shortlist) != 0 {
		t.Fatalf("candidate with UNKNOWN_EARNINGS_COVERAGE must not be shortlisted, got %+v", repBlocked.Shortlist)
	}

	// 3. Normal mode (Shortlist=false) omits all shortlist fields in JSON.
	repNormal, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     symbolAliasProvider{rp: rp, markIndicative: true},
		Cfg:          cfg,
		ProfileMeta:  meta,
		AsOf:         asOf,
		Direction:    "both",
		Concurrency:  1,
		StrictQuotes: true,
		Shortlist:    false,
		AccountState: acct,
		Earnings:     knownEarnings,
	})
	if err != nil {
		t.Fatal(err)
	}
	rawNormal, err := json.Marshal(repNormal)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{`"shortlist_mode"`, `"stage"`, `"executable"`, `"live_ready"`, `"stage2_verification_required"`, `"shortlist"`} {
		if strings.Contains(string(rawNormal), forbidden) {
			t.Fatalf("non-shortlist JSON unexpectedly contained %s: %s", forbidden, rawNormal)
		}
	}

	// 4. Verified OPRA quotes with --shortlist still keep decision WAIT, executable=false, and empty shortlist.
	repOPRA, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     symbolAliasProvider{rp: rp, markIndicative: false},
		Cfg:          cfg,
		ProfileMeta:  meta,
		AsOf:         asOf,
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
	if repOPRA.Decision != strategies.DecisionWait || *repOPRA.Executable || *repOPRA.LiveReady || len(repOPRA.Shortlist) != 0 {
		t.Fatalf("OPRA shortlist run must stay WAIT, non-executable, and empty shortlist: decision=%s len=%d", repOPRA.Decision, len(repOPRA.Shortlist))
	}
}

func TestTopJSONCountsAndOmissions(t *testing.T) {
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", time.Time{})
	acct, err := rp.AccountState()
	if err != nil {
		t.Fatal(err)
	}
	for _, indicative := range []bool{false, true} {
		opts := Options{
			Symbols: []string{"PFE", "XYZ"}, Provider: symbolAliasProvider{rp: rp, markIndicative: indicative},
			Cfg: config.SmallAccountProfile(), StrictQuotes: true, Shortlist: true, AccountState: acct,
			Earnings: fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
		}
		full, err := Run(context.Background(), opts)
		if err != nil {
			t.Fatal(err)
		}
		if full.Truncation != nil || full.Counts.CandidatesEvaluated != 8 {
			t.Fatalf("unlimited %+v", full.Counts)
		}
		for _, limit := range []int{1, 8} {
			opts.TopN = limit
			got, err := Run(context.Background(), opts)
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			var r ScanReport
			if err := json.Unmarshal(data, &r); err != nil {
				t.Fatal(err)
			}
			if r.Counts != full.Counts || r.Counts.CandidatesEvaluated != r.Counts.Qualified+r.Counts.ResearchOnly+r.Counts.Rejected {
				t.Fatalf("counts changed %+v", r.Counts)
			}
			if limit == 8 {
				if r.Truncation != nil || strings.Contains(string(data), `"truncation"`) {
					t.Fatal("spurious truncation")
				}
				continue
			}
			if r.Truncation == nil || r.Truncation.Top != 1 || len(r.Rejected) != 1 || len(r.ResearchOnly)+len(r.Shortlist) != 1 {
				t.Fatalf("bad limit %+v", r.Truncation)
			}
			want := map[string]int{"rejected": 5, "research_only": 1}
			if indicative {
				want = map[string]int{"rejected": 7, "shortlist": 1}
			}
			if !maps.Equal(r.Truncation.Omitted, want) || !strings.Contains(RenderMarkdown(r), "--top 1") {
				t.Fatalf("bad disclosure %+v", r.Truncation)
			}
		}
	}
}
