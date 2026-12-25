package scan

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/earnings"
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
