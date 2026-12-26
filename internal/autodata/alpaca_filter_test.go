package autodata

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

func TestChainFilterForDTEDateMathAndBoundaries(t *testing.T) {
	ny := optionsdata.ExchangeLocation()

	// Friday afternoon ET: weekend boundary (1..7 calendar days).
	fri := time.Date(2026, 7, 3, 15, 0, 0, 0, ny)
	f := ChainFilterForDTE(fri, 1, 7)
	if f.ExpirationDateGTE != "2026-07-04" || f.ExpirationDateLTE != "2026-07-10" {
		t.Fatalf("Friday filter = %+v, want 2026-07-04..2026-07-10", f)
	}
	// Verify zero off-by-one against CalendarDTE.
	expMin, _ := time.Parse("2006-01-02", f.ExpirationDateGTE)
	expMax, _ := time.Parse("2006-01-02", f.ExpirationDateLTE)
	if got := optionsdata.CalendarDTE(fri, expMin); got != 1 {
		t.Fatalf("CalendarDTE(min) = %d, want 1", got)
	}
	if got := optionsdata.CalendarDTE(fri, expMax); got != 7 {
		t.Fatalf("CalendarDTE(max) = %d, want 7", got)
	}

	// Late UTC timestamp (2026-07-04 02:00 UTC == 2026-07-03 22:00 EDT) must use ET date 2026-07-03.
	lateUTC := time.Date(2026, 7, 4, 2, 0, 0, 0, time.UTC)
	fUTC := ChainFilterForDTE(lateUTC, 7, 21)
	if fUTC.ExpirationDateGTE != "2026-07-10" || fUTC.ExpirationDateLTE != "2026-07-24" {
		t.Fatalf("late UTC filter = %+v, want 2026-07-10..2026-07-24", fUTC)
	}

	// Non-positive dteMax leaves LTE empty; negative dteMin clamps to 0.
	fOpen := ChainFilterForDTE(fri, -3, 0)
	if fOpen.ExpirationDateGTE != "2026-07-03" || fOpen.ExpirationDateLTE != "" {
		t.Fatalf("open-ended filter = %+v, want GTE=2026-07-03 LTE=\"\"", fOpen)
	}

	// Zero asOf returns empty filter.
	if fZero := ChainFilterForDTE(time.Time{}, 7, 21); fZero != (ChainFilter{}) {
		t.Fatalf("zero asOf filter = %+v, want empty", fZero)
	}
}

func TestAlpacaChainFilteredPaginatedRequestsCarryFilterOnEveryPage(t *testing.T) {
	asOf := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)

	var (
		mu       sync.Mutex
		reqPages []map[string]string
	)
	dataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		reqPages = append(reqPages, map[string]string{
			"page_token":          q.Get("page_token"),
			"expiration_date_gte": q.Get("expiration_date_gte"),
			"expiration_date_lte": q.Get("expiration_date_lte"),
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if q.Get("page_token") == "" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"snapshots": map[string]any{
					"PFE260717P00025000": map[string]any{
						"latestQuote": map[string]any{"t": "2026-07-06T14:29:50Z", "bp": 0.20, "bs": 30, "ap": 0.22, "as": 30},
						"dailyBar":    map[string]any{"t": "2026-07-06T04:00:00Z", "v": 150},
					},
				},
				"next_page_token": "PAGE2",
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"snapshots": map[string]any{
				"PFE260717P00025000": map[string]any{
					"latestQuote": map[string]any{"t": "2026-07-06T14:29:52Z", "bp": 0.20, "bs": 30, "ap": 0.22, "as": 30},
					"dailyBar":    map[string]any{"t": "2026-07-06T04:00:00Z", "v": 150},
				},
				"PFE260717P00024500": map[string]any{
					"latestQuote": map[string]any{"t": "2026-07-06T14:29:52Z", "bp": 0.10, "bs": 40, "ap": 0.11, "as": 40},
					"dailyBar":    map[string]any{"t": "2026-07-06T04:00:00Z", "v": 190},
				},
			},
		})
	}))
	defer dataSrv.Close()

	tradingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"option_contracts": []map[string]any{}})
	}))
	defer tradingSrv.Close()

	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, AlpacaOptions{
		DataBaseURL:    dataSrv.URL,
		TradingBaseURL: tradingSrv.URL,
		NowFn:          func() time.Time { return asOf },
	})

	// Invalid filter rejected cleanly.
	if _, err := p.ChainWithContextFiltered(context.Background(), "PFE", ChainFilter{ExpirationDateGTE: "2026-07-13&evil=1"}); err == nil {
		t.Fatal("expected error for invalid filter date")
	}

	filter := ChainFilterForDTE(asOf, 7, 21)
	chain, err := p.ChainWithContextFiltered(context.Background(), "PFE", filter)
	if err != nil {
		t.Fatal(err)
	}
	if chain.PagesFetched != 2 || len(chain.Contracts) != 2 {
		t.Fatalf("filtered chain pages=%d contracts=%d, want 2 and 2", chain.PagesFetched, len(chain.Contracts))
	}
	if len(reqPages) != 2 {
		t.Fatalf("recorded %d requests, want 2", len(reqPages))
	}
	for i, rp := range reqPages {
		if rp["expiration_date_gte"] != "2026-07-13" || rp["expiration_date_lte"] != "2026-07-27" {
			t.Fatalf("page %d missing filter params: %+v", i+1, rp)
		}
	}

	// Direct ChainWithContext still sends NO expiration filter params.
	reqPages = nil
	if _, err := p.ChainWithContext(context.Background(), "PFE"); err != nil {
		t.Fatal(err)
	}
	for i, rp := range reqPages {
		if rp["expiration_date_gte"] != "" || rp["expiration_date_lte"] != "" {
			t.Fatalf("unfiltered Chain page %d unexpectedly sent filter params: %+v", i+1, rp)
		}
	}
}

type filterCaptureProvider struct {
	mockProvider
	gotFilter *ChainFilter
}

func (f *filterCaptureProvider) ChainFiltered(symbol string, filter ChainFilter) (*optionsdata.Chain, error) {
	cp := filter
	f.gotFilter = &cp
	return f.mockProvider.Chain(symbol)
}

func TestBuildAutoPacketUsesChainFilterProvider(t *testing.T) {
	asOf := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	base := goodMockProvider()
	fp := &filterCaptureProvider{mockProvider: base}

	res, err := BuildAutoPacket(fp, config.Default(), BuildInput{
		Symbol:  "QQQ",
		MaxRisk: 50,
		DTEMin:  7,
		DTEMax:  21,
		AsOf:    asOf,
	})
	if err != nil {
		t.Fatal(err)
	}
	if fp.gotFilter == nil || res.ChainFilter == nil {
		t.Fatalf("expected BuildAutoPacket to invoke ChainFiltered: gotFilter=%v res.ChainFilter=%v", fp.gotFilter, res.ChainFilter)
	}
	if fp.gotFilter.ExpirationDateGTE != "2026-07-13" || fp.gotFilter.ExpirationDateLTE != "2026-07-27" {
		t.Fatalf("unexpected filter passed to ChainFiltered: %+v", fp.gotFilter)
	}
}

func TestMetadataCoversSnapshotExpirationsAndRequestsDeliverables(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/v1beta1/options/snapshots/PFE":
			w.Write([]byte(`{"snapshots":{"PFE261231C00025000":{"latestQuote":{"bp":0.20,"ap":0.21,"bs":0,"as":2},"dailyBar":{"t":"2026-12-24T05:00:00Z","v":157}},"PFE270115P00025000":{"latestTrade":{"s":900}}}}`))
		case "/v2/options/contracts":
			if q.Get("expiration_date_gte") != "2026-12-31" || q.Get("expiration_date_lte") != "2027-01-15" || q.Get("show_deliverables") != "true" {
				t.Errorf("wrong metadata query %v", q)
			}
			if q.Get("page_token") == "" {
				w.Write([]byte(`{"option_contracts":[{"symbol":"PFE261231C00025000","size":"100","multiplier":"100","status":"active","tradable":true,"open_interest":"134","open_interest_date":"2026-12-23","deliverables":[{"type":"equity","symbol":"PFE","amount":"100","allocation_percentage":"100"}]}],"next_page_token":"second"}`))
			} else {
				// Incomplete bulk row (no multiplier/deliverables/status): the provider must
				// attempt the per-symbol detail lookup rather than treat presence as complete.
				w.Write([]byte(`{"option_contracts":[{"symbol":"PFE270115P00025000","open_interest":null,"open_interest_date":null}]}`))
			}
		case "/v2/options/contracts/PFE270115P00025000":
			w.Write([]byte(`{"symbol":"PFE270115P00025000","open_interest":null,"open_interest_date":null}`))
		default:
			t.Errorf("unexpected fallback %q", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, AlpacaOptions{DataBaseURL: srv.URL, TradingBaseURL: srv.URL})
	ch, err := p.Chain("PFE")
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Contracts) != 2 {
		t.Fatal(len(ch.Contracts))
	}
	a, b := ch.Contracts[0], ch.Contracts[1]
	if !a.DeliverableKnown || a.DeliverableType != "standard" || !a.OpenInterestKnown || a.OpenInterest != 134 || a.OpenInterestDate != "2026-12-23" || a.Volume != 157 || a.VolumeDate != "2026-12-24" || a.BidSize != 0 || a.AskSize != 2 {
		t.Fatalf("bad mapping %+v", a)
	}
	if b.VolumeKnown || b.OpenInterestKnown || b.DeliverableType != "unknown" {
		t.Fatalf("invented metadata %+v", b)
	}
}
