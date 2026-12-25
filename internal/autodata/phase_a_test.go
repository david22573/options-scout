package autodata

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
)

func newProvenanceFixture(t *testing.T, quoteFeed string, extraSnap map[string]any) (*AlpacaProvider, *[]url.Values) {
	t.Helper()
	asOf := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	dataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		snap := map[string]any{
			"latestQuote": map[string]any{
				"t": "2026-07-06T14:29:50Z", "bp": 0.20, "bs": 20, "ap": 0.22, "as": 25,
			},
			"latestTrade":       map[string]any{"t": "2026-07-06T14:29:45Z", "p": 0.21, "s": 100},
			"dailyBar":          map[string]any{"t": "2026-07-06T04:00:00Z", "v": 150},
			"impliedVolatility": 0.37,
			"greeks":            map[string]any{"delta": -0.31, "gamma": 0.012, "theta": -0.021, "vega": 0.084, "rho": -0.003},
		}
		if quoteFeed != "" {
			snap["latestQuote"].(map[string]any)["feed"] = quoteFeed
		}
		if _, snakeOnly := extraSnap["implied_volatility"]; snakeOnly {
			delete(snap, "impliedVolatility")
		}
		for k, v := range extraSnap {
			snap[k] = v
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"snapshots": map[string]any{"PFE260717P00025000": snap},
		})
	}))
	t.Cleanup(dataSrv.Close)
	var mu sync.Mutex
	var queries []url.Values
	tradingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		queries = append(queries, r.URL.Query())
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"option_contracts": []map[string]any{{
				"symbol": "PFE260717P00025000", "status": "active", "tradable": true,
				"style": "american", "multiplier": "100", "size": "100",
				"open_interest": "1500", "open_interest_date": "2026-07-05",
				"deliverables": []map[string]any{{"type": "equity", "symbol": "PFE", "amount": "100", "allocation_percentage": "100"}},
			}},
		})
	}))
	t.Cleanup(tradingSrv.Close)
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "opra"}, AlpacaOptions{
		DataBaseURL: dataSrv.URL, TradingBaseURL: tradingSrv.URL, NowFn: func() time.Time { return asOf },
		RetryDelay: time.Millisecond,
	})
	return p, &queries
}

func TestImpliedVolatilityAndAllGreeksDecoded(t *testing.T) {
	p, _ := newProvenanceFixture(t, "opra", nil)
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	c := ch.Contracts[0]
	if c.IV != 0.37 {
		t.Fatalf("camelCase impliedVolatility not decoded: IV=%v", c.IV)
	}
	if c.Delta != -0.31 || c.Gamma != 0.012 || c.Theta != -0.021 || c.Vega != 0.084 || c.Rho != -0.003 {
		t.Fatalf("greeks not decoded: delta=%v gamma=%v theta=%v vega=%v rho=%v", c.Delta, c.Gamma, c.Theta, c.Vega, c.Rho)
	}
	if c.RequestedFeed != "opra" || c.QuoteFeed != "opra" || c.QuoteFeedProvenance != "RETURNED" {
		t.Fatalf("feed fields wrong: %+v", c)
	}
	if ch.RequestedFeed != "opra" || ch.ReturnedFeed != "opra" || ch.FeedProvenance != "RETURNED" || ch.Entitlement != "VERIFIED" {
		t.Fatalf("chain feed fields wrong: %+v", ch)
	}
	if !strings.EqualFold(c.Status, "active") || c.Multiplier != 100 || c.DeliverableShares != 100 || c.OpenInterest != 1500 || c.OpenInterestDate != "2026-07-05" {
		t.Fatalf("metadata not integrated: %+v", c)
	}
}

func TestFeedProvenanceNeverSilentlyUpgradesIndicativeToOpra(t *testing.T) {
	// Requested opra, payload omits feed marker: returned provenance must stay UNVERIFIED,
	// never silently label the quote as opra.
	p, _ := newProvenanceFixture(t, "", map[string]any{"implied_volatility": 0.22})
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	c := ch.Contracts[0]
	if c.QuoteFeed != "" || c.QuoteFeedProvenance != "UNVERIFIED" || c.RequestedFeed != "opra" {
		t.Fatalf("missing feed marker was upgraded/labeled: %+v", c)
	}
	if ch.ReturnedFeed != "" || ch.FeedProvenance != "UNVERIFIED" || ch.Entitlement != "UNVERIFIED" {
		t.Fatalf("chain provenance wrong: %+v", ch)
	}
	if c.IV != 0.22 {
		t.Fatalf("snake_case implied_volatility fallback failed: IV=%v", c.IV)
	}

	// Requested indicative, payload omits marker: still marked indicative, never opra.
	asOf := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	dataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"snapshots": map[string]any{
			"PFE260717P00025000": map[string]any{
				"latestQuote": map[string]any{"t": "2026-07-06T14:29:50Z", "bp": 0.20, "bs": 20, "ap": 0.22, "as": 25},
				"dailyBar":    map[string]any{"t": "2026-07-06T04:00:00Z", "v": 150},
			},
		}})
	}))
	defer dataSrv.Close()
	tradingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"option_contracts": []map[string]any{{"symbol": "PFE260717P00025000", "size": "100", "multiplier": "100"}}})
	}))
	defer tradingSrv.Close()
	pInd := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, AlpacaOptions{
		DataBaseURL: dataSrv.URL, TradingBaseURL: tradingSrv.URL, NowFn: func() time.Time { return asOf },
	})
	chInd, err := pInd.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	ci := chInd.Contracts[0]
	if !ci.Indicative || ci.QuoteFeed != "" || ci.RequestedFeed != "indicative" || ci.QuoteFeedProvenance != "UNVERIFIED" {
		t.Fatalf("indicative request mislabeled: %+v", ci)
	}
	if strings.EqualFold(ci.QuoteFeed, "opra") {
		t.Fatalf("indicative data silently upgraded to OPRA")
	}

	// Requested opra, payload explicitly returns indicative: mismatch must be disclosed.
	pMismatch, _ := newProvenanceFixture(t, "indicative", nil)
	chReqOpra, err := pMismatch.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	cm := chReqOpra.Contracts[0]
	if cm.QuoteFeed != "indicative" || !cm.Indicative || chReqOpra.ReturnedFeed != "indicative" || chReqOpra.Entitlement != "MISMATCH" {
		t.Fatalf("feed mismatch not disclosed: contract=%+v chain=%+v", cm, chReqOpra)
	}
}

func TestContractMetadataDeliverablesAndExpiredLookup(t *testing.T) {
	asOf := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	dataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"snapshots": map[string]any{
			"PFE260717P00025000": map[string]any{
				"latestQuote": map[string]any{"t": "2026-07-06T14:29:50Z", "bp": 0.20, "bs": 20, "ap": 0.22, "as": 25, "feed": "indicative"},
				"dailyBar":    map[string]any{"t": "2026-07-06T04:00:00Z", "v": 150},
			},
			// Expired contract no longer in active list must resolve via per-symbol lookup.
			"PFE240105C00016000": map[string]any{
				"latestQuote": map[string]any{"t": "2026-07-06T14:29:50Z", "bp": 0.01, "bs": 5, "ap": 0.02, "as": 5, "feed": "indicative"},
				"dailyBar":    map[string]any{"t": "2026-07-06T04:00:00Z", "v": 10},
			},
		}})
	}))
	defer dataSrv.Close()
	var mu sync.Mutex
	var listStatuses []string
	var pathLookups []string
	tradingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/v2/options/contracts/") {
			sym := strings.TrimPrefix(r.URL.Path, "/v2/options/contracts/")
			mu.Lock()
			pathLookups = append(pathLookups, sym)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "expired-id", "symbol": sym, "status": "inactive", "tradable": false,
				"style": "american", "multiplier": "100", "size": "100",
				"open_interest": "321", "open_interest_date": "2024-01-04",
				"deliverables": []map[string]any{{
					"type": "equity", "symbol": "PFE", "amount": "100", "allocation_percentage": "100",
					"settlement_type": "T+1", "settlement_method": "CCC",
				}},
			})
			return
		}
		if r.URL.Path == "/v2/options/contracts" {
			st := r.URL.Query().Get("status")
			mu.Lock()
			listStatuses = append(listStatuses, st)
			mu.Unlock()
			if st == "expired" {
				t.Errorf("must not use status=expired for discovery")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"option_contracts": []map[string]any{{
				"symbol": "PFE260717P00025000", "status": "active", "tradable": true,
				"style": "american", "multiplier": "100", "size": "100",
				"open_interest": "1500", "open_interest_date": "2026-07-05",
				"deliverables": []map[string]any{{
					"type": "equity", "symbol": "PFE", "amount": "100", "allocation_percentage": "100",
				}},
			}}})
			return
		}
		http.NotFound(w, r)
	}))
	defer tradingSrv.Close()

	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "opra"}, AlpacaOptions{
		DataBaseURL: dataSrv.URL, TradingBaseURL: tradingSrv.URL, NowFn: func() time.Time { return asOf },
	})
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Contracts) != 2 {
		t.Fatalf("want 2 contracts, got %d", len(ch.Contracts))
	}
	var expired, active int
	for _, c := range ch.Contracts {
		switch c.ContractID {
		case "PFE240105C00016000":
			expired++
			if c.Status != "inactive" || c.Tradable == nil || *c.Tradable || c.Multiplier != 100 || c.DeliverableShares != 100 || c.DeliverableType != "standard" {
				t.Fatalf("expired metadata incomplete: %+v", c)
			}
			if !c.DeliverableKnown || len(c.DeliverableDetails) != 1 || c.DeliverableDetails[0].Amount != "100" || c.DeliverableDetails[0].Symbol != "PFE" {
				t.Fatalf("expired deliverables not integrated: %+v", c)
			}
			if !c.OpenInterestKnown || c.OpenInterest != 321 || c.OpenInterestDate != "2024-01-04" {
				t.Fatalf("dated OI not integrated: %+v", c)
			}
		case "PFE260717P00025000":
			active++
			if c.Status != "active" || !c.DeliverableKnown || c.DeliverableType != "standard" {
				t.Fatalf("active metadata/deliverables wrong: %+v", c)
			}
		}
	}
	if expired != 1 || active != 1 {
		t.Fatalf("missing expected contracts: expired=%d active=%d", expired, active)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(listStatuses) == 0 || listStatuses[0] != "active" {
		t.Fatalf("list query did not request active status: %v", listStatuses)
	}
	foundLookup := false
	for _, s := range pathLookups {
		if s == "PFE240105C00016000" {
			foundLookup = true
		}
	}
	if !foundLookup {
		t.Fatalf("expired contract was not resolved via per-symbol lookup: %v", pathLookups)
	}
}

func TestNonStandardDeliverableMarkedAdjustedAndRejected(t *testing.T) {
	asOf := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	dataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"snapshots": map[string]any{
			"PFE260717P00025000": map[string]any{
				"latestQuote": map[string]any{"t": "2026-07-06T14:29:50Z", "bp": 0.20, "bs": 20, "ap": 0.22, "as": 25, "feed": "opra"},
				"dailyBar":    map[string]any{"t": "2026-07-06T04:00:00Z", "v": 150},
			},
		}})
	}))
	defer dataSrv.Close()
	tradingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"option_contracts": []map[string]any{{
			"symbol": "PFE260717P00025000", "status": "active", "tradable": true,
			"multiplier": "100", "size": "100", "open_interest": "10", "open_interest_date": "2026-07-05",
			"deliverables": []map[string]any{{"type": "equity", "symbol": "PFE", "amount": "50", "allocation_percentage": "100"}},
		}}})
	}))
	defer tradingSrv.Close()
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "opra"}, AlpacaOptions{
		DataBaseURL: dataSrv.URL, TradingBaseURL: tradingSrv.URL, NowFn: func() time.Time { return asOf },
	})
	ch, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	c := ch.Contracts[0]
	if c.DeliverableType != "non_standard" || c.Adjusted == nil || !*c.Adjusted {
		t.Fatalf("non-standard deliverable not flagged: %+v", c)
	}
}
