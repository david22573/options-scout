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
