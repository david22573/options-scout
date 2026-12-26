package replay

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

func TestCapturePreservesFutureNanosecondAndContractEvidence(t *testing.T) {
	at := time.Date(2026, 7, 6, 14, 30, 0, 500, time.UTC)
	ch := &optionsdata.Chain{
		Symbol: "PFE", Feed: "indicative", RequestedFeed: "indicative", FeedProvenance: "UNVERIFIED",
		Contracts: []optionsdata.Contract{{
			ContractID: "PFE260717P00025000", Expiration: at.AddDate(0, 0, 11), Strike: 25, OptionType: "put",
			QuoteTimestamp: at.Add(time.Nanosecond), RequestedFeed: "indicative", QuoteFeedProvenance: "UNVERIFIED", Indicative: true,
			Multiplier: 100, DeliverableKnown: true, DeliverableDetails: []optionsdata.Deliverable{{Symbol: "OTHER", Type: "equity", Amount: "100"}},
		}},
	}
	data, err := json.Marshal(serializeChain(ch, at))
	if err != nil {
		t.Fatal(err)
	}
	got, err := optionsdata.ParseChainJSON(data, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	c := got.Contracts[0]
	if !got.AsOf.Equal(at) || !c.QuoteTimestamp.Equal(at.Add(time.Nanosecond)) || !c.QuoteTimestamp.After(got.AsOf) {
		t.Fatalf("lost precision %v vs %v", got.AsOf, c.QuoteTimestamp)
	}
	if c.QuoteFeed != "" || c.QuoteFeedProvenance != "UNVERIFIED" || c.RequestedFeed != "indicative" || got.FeedProvenance != "UNVERIFIED" {
		t.Fatalf("changed provenance %+v", c)
	}
	if ok, reason := optionsdata.IsStandard100ShareContract(c, true); ok || reason != "NON_STANDARD_DELIVERABLE" {
		t.Fatalf("lost deliverable evidence %+v", c)
	}
}

func TestCaptureRoundTripsContractEvidenceFields(t *testing.T) {
	at := time.Date(2026, 7, 6, 14, 30, 0, 500, time.UTC)
	f := false
	ch := &optionsdata.Chain{Symbol: "PFE", Contracts: []optionsdata.Contract{{ContractID: "PFE260717P00025000", Expiration: at.AddDate(0, 0, 11), Strike: 25, OptionType: "put", Gamma: 0.01, Vega: 0.08, Rho: -0.003, Status: "active", Tradable: &f, Style: "american"}}}
	data, err := json.Marshal(serializeChain(ch, at))
	if err != nil {
		t.Fatal(err)
	}
	got, err := optionsdata.ParseChainJSON(data, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	c := got.Contracts[0]
	if c.Gamma != 0.01 || c.Vega != 0.08 || c.Rho != -0.003 || c.Status != "active" || c.Style != "american" || c.Tradable == nil || *c.Tradable {
		t.Fatalf("contract evidence not round-tripped: %+v", c)
	}
}

func TestCollectRejectsZeroClockWithoutPublishing(t *testing.T) {
	var calls atomic.Int32
	p := &stubCaptureProvider{calls: &calls, zeroClock: true}
	dir := t.TempDir()
	res, err := CollectSnapshot(context.Background(), p, []string{"PFE"}, dir, time.Time{})
	if err == nil {
		t.Fatal("zero provider clock must fail the capture")
	}
	if len(res.Captured) != 0 {
		t.Fatalf("failed capture reported captured symbols: %v", res.Captured)
	}
}

func TestCollectCancellationLeavesPriorArchiveIntact(t *testing.T) {
	rp := NewReplayProvider("../../examples/replay/pfe_small_account", time.Time{})
	dir := t.TempDir()
	if _, err := CollectSnapshot(context.Background(), rp, []string{"PFE"}, dir, time.Time{}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cp := &cancelingCaptureProvider{ReplayProvider: rp, cancel: cancel}
	res, err := CollectSnapshot(ctx, cp, []string{"PFE"}, dir, time.Time{})
	if err == nil {
		t.Fatal("cancelled capture must return an error")
	}
	if len(res.Captured) != 0 {
		t.Fatalf("cancelled capture reported captured symbols: %v", res.Captured)
	}
	after, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil || string(before) != string(after) {
		t.Fatalf("prior archive was modified by failed capture (err=%v)", err)
	}
}

type stubCaptureProvider struct {
	calls     *atomic.Int32
	zeroClock bool
}

func (p *stubCaptureProvider) Name() string { return "stub" }
func (p *stubCaptureProvider) Quote(symbol string) (*marketdata.Quote, error) {
	return &marketdata.Quote{Symbol: symbol, Last: 25, Timestamp: time.Date(2026, 7, 6, 10, 29, 0, 0, time.UTC)}, nil
}
func (p *stubCaptureProvider) DailyCandles(string, int) ([]marketdata.Candle, error) { return nil, nil }
func (p *stubCaptureProvider) IntradayCandles(string, string, int) ([]marketdata.Candle, error) {
	return nil, nil
}
func (p *stubCaptureProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	exp := time.Date(2026, 7, 17, 0, 0, 0, 0, time.UTC)
	return &optionsdata.Chain{Symbol: symbol, Contracts: []optionsdata.Contract{{ContractID: "PFE260717P00025000", Expiration: exp, Strike: 25, OptionType: "put", Bid: 0.2, Ask: 0.22, QuoteTimestamp: time.Date(2026, 7, 6, 10, 29, 0, 0, time.UTC)}}}, nil
}
func (p *stubCaptureProvider) MarketClock() (*autodata.ClockInfo, error) {
	if p.zeroClock {
		return &autodata.ClockInfo{}, nil
	}
	return &autodata.ClockInfo{Timestamp: time.Date(2026, 7, 6, 10, 30, 0, 0, time.UTC), IsOpen: true}, nil
}

type cancelingCaptureProvider struct {
	*ReplayProvider
	cancel context.CancelFunc
	once   atomic.Int32
}

func (p *cancelingCaptureProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	if p.once.Add(1) == 1 {
		p.cancel()
	}
	return p.ReplayProvider.Chain(symbol)
}

// capProvider is a scriptable capture provider for collector validation tests.
type capProvider struct {
	clock    *autodata.ClockInfo
	quoteTS  time.Time
	chainTS  time.Time
	daily    []marketdata.Candle
	intra    []marketdata.Candle
	chainErr map[string]error
	quoteErr map[string]error
}

func (p *capProvider) Name() string { return "stub" }
func (p *capProvider) Quote(symbol string) (*marketdata.Quote, error) {
	if err := p.quoteErr[symbol]; err != nil {
		return nil, err
	}
	return &marketdata.Quote{Symbol: symbol, Last: 25, Timestamp: p.quoteTS}, nil
}
func (p *capProvider) DailyCandles(string, int) ([]marketdata.Candle, error) { return p.daily, nil }
func (p *capProvider) IntradayCandles(string, string, int) ([]marketdata.Candle, error) {
	return p.intra, nil
}
func (p *capProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	if err := p.chainErr[symbol]; err != nil {
		return nil, err
	}
	exp := time.Date(2026, 7, 17, 0, 0, 0, 0, time.UTC)
	return &optionsdata.Chain{Symbol: symbol, Contracts: []optionsdata.Contract{{
		ContractID: "PFE260717P00025000", Expiration: exp, Strike: 25, OptionType: "put",
		Bid: 0.2, Ask: 0.22, QuoteTimestamp: p.chainTS,
	}}}, nil
}
func (p *capProvider) MarketClock() (*autodata.ClockInfo, error) { return p.clock, nil }

func newCapProvider() *capProvider {
	ny, _ := time.LoadLocation("America/New_York")
	ts := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	closeAt := time.Date(2026, 7, 6, 16, 0, 0, 0, ny)
	return &capProvider{
		clock:   &autodata.ClockInfo{Timestamp: ts, IsOpen: true, NextClose: closeAt, NextOpen: closeAt.Add(17 * time.Hour)},
		quoteTS: ts.Add(-time.Minute),
		chainTS: ts.Add(-time.Minute),
		daily:   []marketdata.Candle{{Time: ts.AddDate(0, 0, -1), Open: 24, High: 25, Low: 24, Close: 24.5, Volume: 1000}},
	}
}

func TestCollectPublishesWithTrailingSlashOutDir(t *testing.T) {
	p := newCapProvider()
	base := filepath.Join(t.TempDir(), "cap")
	res, err := CollectSnapshot(context.Background(), p, []string{"PFE"}, base+"/", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if res.OutDir != base || len(res.Captured) != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(base, "manifest.json")); err != nil {
		t.Fatalf("manifest missing at cleaned target: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, filepath.Base(base))); !os.IsNotExist(err) {
		t.Fatalf("generation nested inside target: %v", err)
	}
}

func TestCollectRefusesEmptyCapture(t *testing.T) {
	p := newCapProvider()
	p.quoteErr = map[string]error{"PFE": os.ErrDeadlineExceeded}
	dir := filepath.Join(t.TempDir(), "cap")
	res, err := CollectSnapshot(context.Background(), p, []string{"PFE"}, dir, time.Time{})
	if err == nil || len(res.Captured) != 0 {
		t.Fatalf("zero captures must fail: err=%v captured=%v", err, res.Captured)
	}
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatalf("failed empty capture must not publish: %v", statErr)
	}
}

func TestCollectRejectsPostCutoffBar(t *testing.T) {
	p := newCapProvider()
	p.daily = append(p.daily, marketdata.Candle{Time: p.clock.Timestamp.Add(2 * time.Minute), Open: 24, High: 25, Low: 24, Close: 24.5, Volume: 1000})
	dir := filepath.Join(t.TempDir(), "cap")
	if _, err := CollectSnapshot(context.Background(), p, []string{"PFE"}, dir, time.Time{}); err == nil {
		t.Fatal("bar after capture cutoff must fail the capture")
	}
	if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
		t.Fatalf("rejected capture must not publish: %v", statErr)
	}
}

func TestCollectRejectsContradictoryClock(t *testing.T) {
	p := newCapProvider()
	sat := time.Date(2026, 7, 4, 11, 0, 0, 0, p.clock.Timestamp.Location())
	p.clock = &autodata.ClockInfo{Timestamp: sat, IsOpen: true, NextClose: sat.Add(2 * time.Hour)}
	p.quoteTS = sat.Add(-time.Minute)
	p.chainTS = sat.Add(-time.Minute)
	p.daily = nil
	dir := filepath.Join(t.TempDir(), "cap")
	if _, err := CollectSnapshot(context.Background(), p, []string{"PFE"}, dir, time.Time{}); err == nil {
		t.Fatal("open flag on a weekend must fail the capture")
	}
}

func TestCollectFailedChainLeavesNoUnderlyingOrphan(t *testing.T) {
	p := newCapProvider()
	p.chainErr = map[string]error{"SPY": os.ErrInvalid}
	dir := filepath.Join(t.TempDir(), "cap")
	res, err := CollectSnapshot(context.Background(), p, []string{"PFE", "SPY"}, dir, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Captured) != 1 || res.Captured[0] != "PFE" {
		t.Fatalf("expected only PFE captured: %+v", res.Captured)
	}
	if _, err := os.Stat(filepath.Join(dir, "underlying", "SPY.json")); !os.IsNotExist(err) {
		t.Fatalf("failed symbol left an underlying orphan: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "underlying", "PFE.json")); err != nil {
		t.Fatalf("captured symbol underlying missing: %v", err)
	}
	var m Manifest
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Symbols) != 1 || m.Symbols[0] != "PFE" {
		t.Fatalf("manifest must list only captured symbols: %v", m.Symbols)
	}
}

func TestCollectRejectsSymlinkOutDir(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "cap-link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := CollectSnapshot(context.Background(), newCapProvider(), []string{"PFE"}, link, time.Time{}); err == nil {
		t.Fatal("symlink output directory must be rejected")
	}
}

func TestCollectRejectsParentRelativeOutDir(t *testing.T) {
	for _, dir := range []string{"../..", "..", "."} {
		if _, err := CollectSnapshot(context.Background(), newCapProvider(), []string{"PFE"}, dir, time.Time{}); err == nil {
			t.Fatalf("outDir %q must be rejected", dir)
		}
	}
}

func TestCollectRejectsPostCutoffIntradayBar(t *testing.T) {
	p := newCapProvider()
	p.intra = []marketdata.Candle{{Time: p.clock.Timestamp.Add(90 * time.Second), Open: 24, High: 25, Low: 24, Close: 24.5, Volume: 1000}}
	dir := filepath.Join(t.TempDir(), "cap")
	if _, err := CollectSnapshot(context.Background(), p, []string{"PFE"}, dir, time.Time{}); err == nil {
		t.Fatal("intraday bar after capture cutoff must fail the capture")
	}
}
