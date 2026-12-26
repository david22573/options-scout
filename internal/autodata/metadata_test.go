package autodata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/davidmiguel22573/options-scout/internal/config"
)

func metaTestServers(t *testing.T, detail string, detailSymbol string, detailCalls *atomic.Int32) (*httptest.Server, *httptest.Server) {
	t.Helper()
	data := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1beta1/options/snapshots/PFE" {
			w.Write([]byte(`{"snapshots":{"PFE260717P00025000":{"latestQuote":{"t":"2026-07-06T14:29:50Z","bp":0.20,"bs":20,"ap":0.22,"as":25},"dailyBar":{"t":"2026-07-06T04:00:00Z","v":150}}}}`))
			return
		}
		http.NotFound(w, r)
	}))
	trading := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v2/options/contracts":
			w.Write([]byte(`{"option_contracts":[{"symbol":"PFE260717P00025000","status":"active","tradable":true,"size":"100","open_interest":"1500","open_interest_date":"2026-07-05"}]}`))
		case "/v2/options/contracts/" + detailSymbol:
			detailCalls.Add(1)
			w.Write([]byte(detail))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(data.Close)
	t.Cleanup(trading.Close)
	return data, trading
}

func TestIncompleteBulkMetadataTriggersDetailLookupAndMerge(t *testing.T) {
	var calls atomic.Int32
	data, trading := metaTestServers(t,
		`{"symbol":"PFE260717P00025000","status":"active","tradable":true,"multiplier":"100","open_interest":"1500","deliverables":[{"type":"equity","symbol":"PFE","amount":"100","allocation_percentage":"100"}]}`,
		"PFE260717P00025000", &calls)
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, AlpacaOptions{DataBaseURL: data.URL, TradingBaseURL: trading.URL})
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("detail lookup calls = %d, want 1", calls.Load())
	}
	if ch.Partial {
		t.Fatalf("chain unexpectedly partial: %s", ch.PartialReason)
	}
	c := ch.Contracts[0]
	if !c.DeliverableKnown || c.DeliverableType != "standard" || c.Multiplier != 100 || len(c.DeliverableDetails) != 1 || c.DeliverableDetails[0].Symbol != "PFE" {
		t.Fatalf("detail deliverables not merged: %+v", c)
	}
}

func TestExplicitZeroMultiplierCannotBeMaskedBySize(t *testing.T) {
	var calls atomic.Int32
	data, trading := metaTestServers(t,
		`{"symbol":"PFE260717P00025000","status":"active","tradable":true,"size":"100","multiplier":"0","deliverables":[{"type":"equity","symbol":"PFE","amount":"100","allocation_percentage":"100"}]}`,
		"PFE260717P00025000", &calls)
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, AlpacaOptions{DataBaseURL: data.URL, TradingBaseURL: trading.URL})
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	c := ch.Contracts[0]
	if c.Multiplier != 0 || c.DeliverableType != "non_standard" {
		t.Fatalf("explicit zero multiplier was masked: multiplier=%d type=%q", c.Multiplier, c.DeliverableType)
	}
}

func TestDetailIdentityMismatchMarksChainPartial(t *testing.T) {
	var calls atomic.Int32
	data, trading := metaTestServers(t,
		`{"symbol":"PFE260717P00024000","status":"active","tradable":true,"multiplier":"100","deliverables":[{"type":"equity","symbol":"PFE","amount":"100","allocation_percentage":"100"}]}`,
		"PFE260717P00025000", &calls)
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, AlpacaOptions{DataBaseURL: data.URL, TradingBaseURL: trading.URL})
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	if !ch.Partial || !strings.Contains(ch.PartialReason, "CONTRACT_IDENTITY_MISMATCH") {
		t.Fatalf("identity mismatch must mark chain partial: partial=%t reason=%q", ch.Partial, ch.PartialReason)
	}
	if c := ch.Contracts[0]; c.DeliverableKnown || c.DeliverableType != "unknown" {
		t.Fatalf("mismatched detail metadata must not be applied: %+v", c)
	}
}

func TestMultiplierOnlyMetadataStaysUnknownAndPartial(t *testing.T) {
	var calls atomic.Int32
	row := `{"symbol":"PFE260717P00025000","status":"active","tradable":true,"multiplier":"100"}`
	data, trading := metaTestServers(t, row, "PFE260717P00025000", &calls)
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, AlpacaOptions{DataBaseURL: data.URL, TradingBaseURL: trading.URL})
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	if !ch.Partial || !strings.Contains(ch.PartialReason, "CONTRACT_METADATA_INCOMPLETE") {
		t.Fatalf("still-incomplete detail metadata must keep chain partial: partial=%t reason=%q", ch.Partial, ch.PartialReason)
	}
	c := ch.Contracts[0]
	if c.Multiplier != 100 || c.DeliverableType != "unknown" || c.Adjusted != nil {
		t.Fatalf("multiplier=100 without deliverables must be unknown, not adjusted: %+v", c)
	}
}

func TestMetadataDetailLookupBudgetExceeded(t *testing.T) {
	const n = maxDetailLookups + 1
	var calls atomic.Int32
	data := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1beta1/options/snapshots/PFE" {
			snaps := make(map[string]any, n)
			for i := 0; i < n; i++ {
				snaps[metaTestStrike(i)] = map[string]any{
					"latestQuote": map[string]any{"t": "2026-07-06T14:29:50Z", "bp": 0.20, "bs": 20, "ap": 0.22, "as": 25},
					"dailyBar":    map[string]any{"t": "2026-07-06T04:00:00Z", "v": 150},
				}
			}
			json.NewEncoder(w).Encode(map[string]any{"snapshots": snaps})
			return
		}
		http.NotFound(w, r)
	}))
	trading := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v2/options/contracts" {
			w.Write([]byte(`{"option_contracts":[]}`))
			return
		}
		sym := strings.TrimPrefix(r.URL.Path, "/v2/options/contracts/")
		if sym != r.URL.Path {
			calls.Add(1)
			w.Write([]byte(`{"symbol":"` + sym + `","status":"active","tradable":true,"multiplier":"100","deliverables":[{"type":"equity","symbol":"PFE","amount":"100","allocation_percentage":"100"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer data.Close()
	defer trading.Close()
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, AlpacaOptions{DataBaseURL: data.URL, TradingBaseURL: trading.URL})
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != maxDetailLookups {
		t.Fatalf("detail lookups = %d, want budget %d", calls.Load(), maxDetailLookups)
	}
	if !ch.Partial || !strings.Contains(ch.PartialReason, "METADATA_LOOKUP_BUDGET_EXCEEDED") {
		t.Fatalf("budget exhaustion must be disclosed: partial=%t reason=%q", ch.Partial, ch.PartialReason)
	}
}

func metaTestStrike(i int) string {
	return fmt.Sprintf("PFE260717P%08d", 25000+i*500)
}

func TestDecimalDeliverableAndMultiplierAreParsed(t *testing.T) {
	var calls atomic.Int32
	data, trading := metaTestServers(t,
		`{"symbol":"PFE260717P00025000","status":"active","tradable":true,"multiplier":"100.0","deliverables":[{"type":"equity","symbol":"PFE","amount":"100.0","allocation_percentage":"100"}]}`,
		"PFE260717P00025000", &calls)
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, AlpacaOptions{DataBaseURL: data.URL, TradingBaseURL: trading.URL})
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	c := ch.Contracts[0]
	if c.DeliverableShares != 100 || c.Multiplier != 100 || c.DeliverableType != "standard" {
		t.Fatalf("decimal amounts/multiplier not parsed: shares=%d multiplier=%d type=%q", c.DeliverableShares, c.Multiplier, c.DeliverableType)
	}
	if ch.Partial {
		t.Fatalf("complete decimal metadata must not mark chain partial: %s", ch.PartialReason)
	}
}
