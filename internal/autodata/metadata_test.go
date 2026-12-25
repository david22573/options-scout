package autodata

import (
	"context"
	"net/http"
	"net/http/httptest"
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
