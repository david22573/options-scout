package autodata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/risk"
)

func TestAlpacaChainPaginationSplitPairAndNoLastSizeSubstitution(t *testing.T) {
	asOf := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	var dataCalls atomic.Int32

	dataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := dataCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		token := r.URL.Query().Get("page_token")
		if token == "" {
			// Inject one transient 500 on the first attempt to prove bounded retry works.
			if n == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				_ = json.NewEncoder(w).Encode(map[string]any{"message": "transient error"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"snapshots": map[string]any{
					"PFE260717P00025500": map[string]any{
						"latestQuote": map[string]any{
							"t": "2026-07-06T14:29:50Z", "bp": 0.34, "bs": 20, "ap": 0.36, "as": 25,
						},
						"latestTrade": map[string]any{"t": "2026-07-06T14:29:45Z", "p": 0.35, "s": 500},
						// Missing dailyBar/day volume intentionally: must NOT substitute latestTrade.s = 500!
					},
					// Long leg of qualifying $0.12 debit spread lives on Page 1.
					"PFE260717P00025000": map[string]any{
						"latestQuote": map[string]any{
							"t": "2026-07-06T14:29:50Z", "bp": 0.20, "bs": 30, "ap": 0.22, "as": 30,
						},
						"dailyBar": map[string]any{
							"t": "2026-07-06T04:00:00Z", "v": 150,
						},
					},
				},
				"next_page_token": "PAGE2",
			})
			return
		}
		if token == "PAGE2" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"snapshots": map[string]any{
					// Duplicate contract across pages: must deduplicate cleanly.
					"PFE260717P00025000": map[string]any{
						"latestQuote": map[string]any{
							"t": "2026-07-06T14:29:52Z", "bp": 0.20, "bs": 30, "ap": 0.22, "as": 30,
						},
						"dailyBar": map[string]any{
							"t": "2026-07-06T04:00:00Z", "v": 150,
						},
					},
					// Short leg of qualifying $0.12 debit spread lives on Page 2.
					"PFE260717P00024500": map[string]any{
						"latestQuote": map[string]any{
							"t": "2026-07-06T14:29:52Z", "bp": 0.10, "bs": 40, "ap": 0.11, "as": 40,
						},
						"dailyBar": map[string]any{
							"t": "2026-07-06T04:00:00Z", "v": 190,
						},
					},
				},
			})
			return
		}
		http.Error(w, "unexpected token", http.StatusBadRequest)
	}))
	defer dataSrv.Close()

	tradingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"option_contracts": []map[string]any{
				{"symbol": "PFE260717P00025500", "root_symbol": "PFE", "status": "active", "multiplier": "100", "size": "100", "open_interest": "1200", "open_interest_date": "2026-07-05", "tradable": true, "deliverables": []map[string]any{{"type": "equity", "symbol": "PFE", "amount": "100", "allocation_percentage": "100"}}},
				{"symbol": "PFE260717P00025000", "root_symbol": "PFE", "status": "active", "multiplier": "100", "size": "100", "open_interest": "1500", "open_interest_date": "2026-07-05", "tradable": true, "deliverables": []map[string]any{{"type": "equity", "symbol": "PFE", "amount": "100", "allocation_percentage": "100"}}},
				{"symbol": "PFE260717P00024500", "root_symbol": "PFE", "status": "active", "multiplier": "100", "size": "100", "open_interest": "1800", "open_interest_date": "2026-07-05", "tradable": true, "deliverables": []map[string]any{{"type": "equity", "symbol": "PFE", "amount": "100", "allocation_percentage": "100"}}},
			},
		})
	}))
	defer tradingSrv.Close()

	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "opra"}, AlpacaOptions{
		DataBaseURL:    dataSrv.URL,
		TradingBaseURL: tradingSrv.URL,
		NowFn:          func() time.Time { return asOf },
		MaxRetries:     2,
		RetryDelay:     time.Millisecond,
	})

	chain, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	if chain.Partial {
		t.Fatalf("expected complete chain, got partial (%s)", chain.PartialReason)
	}
	if chain.PagesFetched != 2 {
		t.Fatalf("PagesFetched = %d, want 2", chain.PagesFetched)
	}
	if len(chain.Contracts) != 3 {
		t.Fatalf("len(Contracts) = %d, want 3 (deduplicated)", len(chain.Contracts))
	}

	// Sorted alphabetically: 24500, 25000, 25500.
	c245 := chain.Contracts[0]
	c25 := chain.Contracts[1]
	c255 := chain.Contracts[2]
	if !c245.VolumeKnown || c245.Volume != 190 || c245.VolumeDate != "2026-07-06" {
		t.Fatalf("24.50P daily volume wrong: known=%v vol=%d date=%q", c245.VolumeKnown, c245.Volume, c245.VolumeDate)
	}
	if !c25.VolumeKnown || c25.Volume != 150 || c25.VolumeDate != "2026-07-06" {
		t.Fatalf("25.00P daily volume wrong: known=%v vol=%d date=%q", c25.VolumeKnown, c25.Volume, c25.VolumeDate)
	}
	if c255.VolumeKnown || c255.Volume != 0 || c255.LastTradeSize != 500 {
		t.Fatalf("25.50P must NOT substitute last trade size for daily volume: known=%v vol=%d lastSize=%d", c255.VolumeKnown, c255.Volume, c255.LastTradeSize)
	}
	if !c255.OpenInterestKnown || c255.OpenInterest != 1200 || c255.OpenInterestDate != "2026-07-05" || c255.DeliverableShares != 100 {
		t.Fatalf("25.50P metadata enrichment wrong: %+v", c255)
	}

	// End-to-end: qualifying $0.12 pair split across Page 1 and Page 2 must assemble and pass.
	cfg := config.SmallAccountProfile()
	cfg.Filters.RejectUnmodeledEarnings = false
	mp := mockProvider{
		quotes: map[string]*marketdata.Quote{
			"PFE": {Symbol: "PFE", Last: 25.40, Bid: 25.39, Ask: 25.41, Volume: 1000000, Timestamp: asOf},
			"SPY": {Symbol: "SPY", Last: 600, Timestamp: asOf},
		},
		daily: map[string][]marketdata.Candle{
			"PFE": {
				{Time: asOf.AddDate(0, 0, -2), Open: 25.2, High: 25.5, Low: 25.1, Close: 25.3, Volume: 1000000},
				{Time: asOf.AddDate(0, 0, -1), Open: 25.3, High: 25.6, Low: 25.2, Close: 25.4, Volume: 1000000},
			},
			"SPY": {
				{Time: asOf.AddDate(0, 0, -2), Open: 598, High: 601, Low: 597, Close: 599, Volume: 1000000},
				{Time: asOf.AddDate(0, 0, -1), Open: 599, High: 602, Low: 598, Close: 600, Volume: 1000000},
			},
		},
		intraday: map[string][]marketdata.Candle{
			"PFE": {{Time: asOf.Add(-40 * time.Minute), Open: 25.3, High: 25.4, Low: 25.2, Close: 25.4, Volume: 5000}},
		},
		chain: chain,
	}
	res, err := BuildAutoPacket(mp, cfg, BuildInput{
		Symbol:       "PFE",
		MaxRisk:      15,
		DTEMin:       7,
		DTEMax:       21,
		AsOf:         asOf,
		Direction:    "put",
		StrictQuotes: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packet.OptionCandidates) != 1 {
		t.Fatalf("expected split-page $0.12 pair to pass, got %d candidates (evals=%+v)", len(res.Packet.OptionCandidates), res.Evaluations)
	}
	got := res.Packet.OptionCandidates[0]
	if got.LongContractID != "PFE260717P00025000" || got.ShortContractID != "PFE260717P00024500" || got.EstimatedDebit != 0.12 {
		t.Fatalf("unexpected split-page winner: %+v", got)
	}
}

func TestQuoteQualityGatesRejectStaleSkewedIndicativeAndMissingFields(t *testing.T) {
	now := time.Date(2026, 7, 6, 10, 30, 0, 0, time.FixedZone("EDT", -4*3600))
	exp := time.Date(2026, 7, 17, 0, 0, 0, 0, time.UTC)
	std := false
	cfg := config.SmallAccountProfile()
	cfg.Filters.RejectUnmodeledEarnings = false

	baseLong := func() optionsdata.Contract {
		return optionsdata.Contract{
			Symbol: "PFE", ContractID: "PFE260717P00025000", Expiration: exp, Strike: 25.00, OptionType: "put",
			Bid: 0.20, Ask: 0.22, Mid: 0.21, BidSize: 20, AskSize: 20,
			QuoteTimestamp: now.Add(-10 * time.Second), QuoteFeed: "opra",
			Volume: 150, VolumeKnown: true, OpenInterest: 1200, OpenInterestKnown: true,
			DeliverableShares: 100, Multiplier: 100, DeliverableType: "standard", Adjusted: &std,
		}
	}
	baseShort := func() optionsdata.Contract {
		return optionsdata.Contract{
			Symbol: "PFE", ContractID: "PFE260717P00024500", Expiration: exp, Strike: 24.50, OptionType: "put",
			Bid: 0.10, Ask: 0.11, Mid: 0.105, BidSize: 20, AskSize: 20,
			QuoteTimestamp: now.Add(-10 * time.Second), QuoteFeed: "opra",
			Volume: 150, VolumeKnown: true, OpenInterest: 1200, OpenInterestKnown: true,
			DeliverableShares: 100, Multiplier: 100, DeliverableType: "standard", Adjusted: &std,
		}
	}

	cases := []struct {
		name       string
		mutate     func(l, s *optionsdata.Contract)
		wantReason string
	}{
		{"future quote", func(l, s *optionsdata.Contract) { s.QuoteTimestamp = now.Add(time.Nanosecond) }, "FUTURE_OPTION_QUOTE"},
		{"prior daily bar", func(l, s *optionsdata.Contract) { s.VolumeDate = "2026-07-02" }, "INVALID_LIQUIDITY_DATE"},
		{"unknown metadata", func(l, s *optionsdata.Contract) {
			s.DeliverableType = "unknown"
			s.Multiplier = 0
			s.DeliverableShares = 0
		}, "UNKNOWN_DELIVERABLE"},
		{"thin volume", func(l, s *optionsdata.Contract) { s.Volume = 9 }, "LOW_OPTION_LIQUIDITY"},
		{"thin OI", func(l, s *optionsdata.Contract) { s.OpenInterest = 99 }, "LOW_OPTION_LIQUIDITY"},
		{"no exit credit", func(l, s *optionsdata.Contract) { l.Bid = 0.11; l.Ask = 0.12 }, "UNCLOSEABLE_EXIT_QUOTE"},
		{"future OI", func(l, s *optionsdata.Contract) { s.OpenInterestDate = "2026-07-07" }, "INVALID_LIQUIDITY_DATE"},
		{"partial feed", func(l, s *optionsdata.Contract) {
			l.QuoteFeedProvenance = "RETURNED"
			s.QuoteFeed = ""
			s.QuoteFeedProvenance = "UNVERIFIED"
		}, "INCONSISTENT_QUOTE_FEED"},
		{"foreign deliverable", func(l, s *optionsdata.Contract) {
			l.DeliverableDetails = []optionsdata.Deliverable{{Type: "equity", Symbol: "XYZ", Amount: "100"}}
		}, "NON_STANDARD_DELIVERABLE"},
		{"stale quote", func(l, s *optionsdata.Contract) { l.QuoteTimestamp = now.Add(-10 * time.Minute) }, "STALE_OPTION_QUOTE"},
		{"unsynchronized legs", func(l, s *optionsdata.Contract) { s.QuoteTimestamp = now.Add(-120 * time.Second) }, "UNSYNCHRONIZED_LEG_QUOTES"},
		{"indicative quote", func(l, s *optionsdata.Contract) { l.Indicative = true }, "INDICATIVE_QUOTE"},
		{"not tradable", func(l, s *optionsdata.Contract) { f := false; l.Tradable = &f }, "NOT_TRADABLE"},
		{"inactive contract", func(l, s *optionsdata.Contract) { s.Status = "inactive" }, "CONTRACT_NOT_ACTIVE"},
		{"missing quote size", func(l, s *optionsdata.Contract) { s.AskSize = 0 }, "MISSING_QUOTE_SIZE"},
		{"missing daily volume", func(l, s *optionsdata.Contract) { l.VolumeKnown = false; l.LastTradeSize = 999 }, "MISSING_DAILY_VOLUME"},
		{"missing open interest", func(l, s *optionsdata.Contract) { s.OpenInterestKnown = false }, "MISSING_OPEN_INTEREST"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l, s := baseLong(), baseShort()
			tc.mutate(&l, &s)
			ev := evaluatePair("PFE", l, s, 25000, 24500, false, exp, 11, 25.40, 1500, nil,
				risk.CostSchedule{Known: true, CommissionPerLeg: 0.50, RegulatoryFeePerLeg: 0.04},
				BuildInput{StrictQuotes: true}, cfg, now, "alpaca")
			if tc.name == "partial feed" && (ev.QuoteFeed != "" || ev.QuoteFeedProvenance != "UNVERIFIED") {
				t.Error("upgraded feed")
			}
			if ev.Passed {
				t.Fatalf("expected pair to fail with %s, but it passed", tc.wantReason)
			}
			if !hasReason(ev.Reasons, tc.wantReason) {
				t.Fatalf("expected reason %s, got %v", tc.wantReason, ev.Reasons)
			}
		})
	}
}

func TestAlpacaMarketClockUsesTradingBaseURL(t *testing.T) {
	var tradingHit atomic.Int32
	dataSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "should not hit data base URL for /v2/clock", http.StatusNotFound)
	}))
	defer dataSrv.Close()

	tradingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/clock" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		tradingHit.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"timestamp":  "2026-07-06T14:30:00Z",
			"is_open":    true,
			"next_open":  "2026-07-07T13:30:00Z",
			"next_close": "2026-07-06T20:00:00Z",
		})
	}))
	defer tradingSrv.Close()

	p := NewAlpacaProviderWithOptions(config.DataConfig{}, AlpacaOptions{
		DataBaseURL:    dataSrv.URL,
		TradingBaseURL: tradingSrv.URL,
		MaxRetries:     1,
		RetryDelay:     time.Millisecond,
	})
	ci, err := p.MarketClock()
	if err != nil {
		t.Fatalf("MarketClock failed: %v", err)
	}
	if tradingHit.Load() != 1 || !ci.IsOpen {
		t.Fatalf("expected trading base URL /v2/clock hit=1 open=true, got hit=%d open=%v", tradingHit.Load(), ci.IsOpen)
	}
}

func TestAlpacaRepeatedPageTokenFlagsPartial(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"snapshots": map[string]any{
				"PFE260717P00025500": map[string]any{
					"latestQuote": map[string]any{"t": "2026-07-06T14:29:50Z", "bp": 0.34, "bs": 10, "ap": 0.36, "as": 10},
				},
			},
			"next_page_token": "LOOP_TOKEN",
		})
	}))
	defer srv.Close()

	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "opra"}, AlpacaOptions{
		DataBaseURL:    srv.URL,
		TradingBaseURL: "",
		MaxPages:       5,
		MaxRetries:     1,
		RetryDelay:     time.Millisecond,
	})
	chain, err := p.ChainWithContext(context.Background(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	if !chain.Partial || chain.PartialReason != "REPEATED_PAGE_TOKEN" {
		t.Fatalf("expected REPEATED_PAGE_TOKEN partial chain, got partial=%v reason=%q", chain.Partial, chain.PartialReason)
	}
}

func TestEnumerationDoesNotHideValidAlternativeOrCheaperThirdTrade(t *testing.T) {
	now := time.Date(2026, 7, 6, 10, 30, 0, 0, time.FixedZone("EDT", -4*3600))
	exp := time.Date(2026, 7, 17, 0, 0, 0, 0, time.UTC)
	std := false
	qts := now.Add(-10 * time.Second)

	cfg := config.SmallAccountProfile()
	cfg.Filters.RejectUnmodeledEarnings = false

	provider := mockProvider{
		quotes: map[string]*marketdata.Quote{
			"PFE": {Symbol: "PFE", Last: 25.40, Bid: 25.39, Ask: 25.41, Volume: 1000000, Timestamp: now},
			"SPY": {Symbol: "SPY", Last: 600, Timestamp: now},
		},
		daily: map[string][]marketdata.Candle{
			"PFE": {
				{Time: now.AddDate(0, 0, -2), Open: 25.2, High: 25.5, Low: 25.1, Close: 25.3, Volume: 1000000},
				{Time: now.AddDate(0, 0, -1), Open: 25.3, High: 25.6, Low: 25.2, Close: 25.4, Volume: 1000000},
			},
			"SPY": {
				{Time: now.AddDate(0, 0, -2), Open: 598, High: 601, Low: 597, Close: 599, Volume: 1000000},
				{Time: now.AddDate(0, 0, -1), Open: 599, High: 602, Low: 598, Close: 600, Volume: 1000000},
			},
		},
		intraday: map[string][]marketdata.Candle{
			"PFE": {{Time: now.Add(-40 * time.Minute), Open: 25.3, High: 25.4, Low: 25.2, Close: 25.4, Volume: 5000}},
		},
		chain: &optionsdata.Chain{
			Symbol:         "PFE",
			UnderlyingLast: 25.40,
			Contracts: []optionsdata.Contract{
				// Adjusted 25.50P should NOT hide valid standard 25.50P or cheaper $0.50-wide 25.00P/24.50P
				{Symbol: "PFE", ContractID: "PFE1260717P00025500", Expiration: exp, Strike: 25.50, OptionType: "put", Bid: 0.34, Ask: 0.36, Mid: 0.35, BidSize: 10, AskSize: 10, QuoteTimestamp: qts, QuoteFeed: "opra", Volume: 100, VolumeKnown: true, OpenInterest: 1000, OpenInterestKnown: true, DeliverableShares: 100, Multiplier: 100, DeliverableType: "adjusted"},
				// Expensive $0.16 debit ($16 > $15)
				{Symbol: "PFE", ContractID: "PFE260717P00025500", Expiration: exp, Strike: 25.50, OptionType: "put", Bid: 0.34, Ask: 0.36, Mid: 0.35, BidSize: 20, AskSize: 20, QuoteTimestamp: qts, QuoteFeed: "opra", Volume: 150, VolumeKnown: true, OpenInterest: 1200, OpenInterestKnown: true, DeliverableShares: 100, Multiplier: 100, DeliverableType: "standard", Adjusted: &std},
				// Valid $0.50-wide long leg (paired with 24.50P -> $0.12 debit = $12 gross, $14.16 all-in <= $15)
				{Symbol: "PFE", ContractID: "PFE260717P00025000", Expiration: exp, Strike: 25.00, OptionType: "put", Bid: 0.20, Ask: 0.22, Mid: 0.21, BidSize: 20, AskSize: 20, QuoteTimestamp: qts, QuoteFeed: "opra", Volume: 160, VolumeKnown: true, OpenInterest: 1300, OpenInterestKnown: true, DeliverableShares: 100, Multiplier: 100, DeliverableType: "standard", Adjusted: &std},
				{Symbol: "PFE", ContractID: "PFE260717P00024500", Expiration: exp, Strike: 24.50, OptionType: "put", Bid: 0.10, Ask: 0.11, Mid: 0.105, BidSize: 20, AskSize: 20, QuoteTimestamp: qts, QuoteFeed: "opra", Volume: 170, VolumeKnown: true, OpenInterest: 1400, OpenInterestKnown: true, DeliverableShares: 100, Multiplier: 100, DeliverableType: "standard", Adjusted: &std},
			},
		},
	}

	res, err := BuildAutoPacket(provider, cfg, BuildInput{
		Symbol:       "PFE",
		MaxRisk:      15,
		DTEMin:       7,
		DTEMax:       21,
		AsOf:         now,
		Direction:    "put",
		StrictQuotes: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Packet.OptionCandidates) != 1 {
		t.Fatalf("expected exactly 1 passing $0.50-wide candidate, got %d (evals=%d)", len(res.Packet.OptionCandidates), len(res.Evaluations))
	}
	got := res.Packet.OptionCandidates[0]
	if got.LongContractID != "PFE260717P00025000" || got.ShortContractID != "PFE260717P00024500" {
		t.Fatalf("unexpected winning pair: %s / %s", got.LongContractID, got.ShortContractID)
	}
	if res.Packet.TradeWindow != "DTE_7_21" || res.Packet.DTEMin != 7 || res.Packet.DTEMax != 21 {
		t.Fatalf("trade window/bounds wrong: %q [%d,%d]", res.Packet.TradeWindow, res.Packet.DTEMin, res.Packet.DTEMax)
	}

	// Add 2 more valid passing put spreads on the same side (including a cheaper 3rd trade) to verify no 2-per-side truncation.
	provider.chain.Contracts = append(provider.chain.Contracts,
		optionsdata.Contract{Symbol: "PFE", ContractID: "PFE260717P00024000", Expiration: exp, Strike: 24.00, OptionType: "put", Bid: 0.05, Ask: 0.055, Mid: 0.0525, BidSize: 20, AskSize: 20, QuoteTimestamp: qts, QuoteFeed: "opra", Volume: 180, VolumeKnown: true, OpenInterest: 1500, OpenInterestKnown: true, DeliverableShares: 100, Multiplier: 100, DeliverableType: "standard", Adjusted: &std},
		optionsdata.Contract{Symbol: "PFE", ContractID: "PFE260717P00023500", Expiration: exp, Strike: 23.50, OptionType: "put", Bid: 0.02, Ask: 0.022, Mid: 0.021, BidSize: 20, AskSize: 20, QuoteTimestamp: qts, QuoteFeed: "opra", Volume: 190, VolumeKnown: true, OpenInterest: 1600, OpenInterestKnown: true, DeliverableShares: 100, Multiplier: 100, DeliverableType: "standard", Adjusted: &std},
	)
	resAll, err := BuildAutoPacket(provider, cfg, BuildInput{
		Symbol:       "PFE",
		MaxRisk:      15,
		DTEMin:       7,
		DTEMax:       21,
		AsOf:         now,
		Direction:    "put",
		TopN:         0,
		StrictQuotes: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resAll.Packet.OptionCandidates) < 3 {
		t.Fatalf("expected >= 3 passing put spreads without 2-per-side truncation, got %d", len(resAll.Packet.OptionCandidates))
	}
	resTop2, err := BuildAutoPacket(provider, cfg, BuildInput{
		Symbol:       "PFE",
		MaxRisk:      15,
		DTEMin:       7,
		DTEMax:       21,
		AsOf:         now,
		Direction:    "put",
		TopN:         2,
		StrictQuotes: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resTop2.Packet.OptionCandidates) != 2 {
		t.Fatalf("expected TopN=2 applied last to yield 2 candidates, got %d", len(resTop2.Packet.OptionCandidates))
	}
}

func TestPriceCannotBorrowFreshTimestamp(t *testing.T) {
	now := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	if freshnessFromTimestamp(now.Add(time.Nanosecond), now) == FreshnessFresh {
		t.Error("future stock marked fresh")
	}
	if classifySession(now, &ClockInfo{Timestamp: now, IsOpen: false}) == SessionRegular {
		t.Error("closed provider clock overridden")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "stocks") {
			w.Write([]byte(`{"latestTrade":{"p":20},"latestQuote":{"t":"2026-07-06T14:30:00Z"}}`))
			return
		}
		w.Write([]byte(`{"snapshots":{"PFE260717P00025000":{"bid_price":0.2,"latestQuote":{"ap":0.21,"t":"2026-07-06T14:30:00Z","feed":"opra"}},"PFE260717P00025500":{},"bad":{}}}`))
	}))
	defer srv.Close()
	p := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "opra"}, AlpacaOptions{DataBaseURL: srv.URL, NowFn: func() time.Time { return now }})
	q, err := p.Quote("PFE")
	if err != nil || !q.Timestamp.IsZero() {
		t.Error(q, err)
	}
	_, ch, err := p.Observe(t.Context(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	if ch.Entitlement == "VERIFIED" || !ch.Partial || ch.Contracts[0].Bid != 0 {
		t.Error("missing marker, malformed series or missing side hidden", ch)
	}
}

func TestAlpacaDefaultFeedParameterInjection(t *testing.T) {
	now := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	var mu sync.Mutex
	seen := make(map[string]string)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.URL.Query().Get("feed")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v2/stocks/SPY/snapshot":
			_, _ = w.Write([]byte(`{"latestTrade":{"t":"2026-07-06T14:29:00Z","p":600}}`))
		case "/v2/stocks/bars":
			_, _ = w.Write([]byte(`{"bars":{"SPY":[{"t":"2026-07-06T14:29:00Z","o":599,"h":601,"l":598,"c":600,"v":100}]}}`))
		case "/v2/stocks/SPY/quotes/latest":
			_, _ = w.Write([]byte(`{"quote":{"t":"2026-07-06T14:29:00Z","bp":599.9,"ap":600.1}}`))
		case "/v2/stocks/SPY/trades/latest":
			_, _ = w.Write([]byte(`{"trade":{"t":"2026-07-06T14:29:00Z","p":600.0,"s":10}}`))
		case "/v2/stocks/SPY/bars/latest":
			_, _ = w.Write([]byte(`{"bar":{"t":"2026-07-06T14:29:00Z","o":599,"h":601,"l":598,"c":600,"v":50}}`))
		case "/v1beta1/options/snapshots/SPY":
			_, _ = w.Write([]byte(`{"snapshots":{"SPY260717C00600000":{"latestQuote":{"t":"2026-07-06T14:29:00Z","bp":1.0,"ap":1.1,"bs":5,"as":5}}}}`))
		case "/v1beta1/options/quotes/latest":
			_, _ = w.Write([]byte(`{"quotes":{"SPY260717C00600000":{"t":"2026-07-06T14:29:00Z","bp":1.0,"ap":1.1,"bs":5,"as":5,"feed":"indicative"}}}`))
		case "/v1beta1/options/trades/latest":
			_, _ = w.Write([]byte(`{"trades":{"SPY260717C00600000":{"t":"2026-07-06T14:29:00Z","p":1.05,"s":2}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Empty DataConfig must default to iex + indicative + 16m delay.
	p := NewAlpacaProviderWithOptions(config.DataConfig{}, AlpacaOptions{
		DataBaseURL:    srv.URL,
		TradingBaseURL: "",
		NowFn:          func() time.Time { return now },
		RetryDelay:     time.Millisecond,
	})
	if p.StockFeed() != "iex" || p.OptionsFeed() != "indicative" || p.SIPDelayMinutes() != 16 {
		t.Fatalf("unexpected defaults: stock=%q opt=%q delay=%d", p.StockFeed(), p.OptionsFeed(), p.SIPDelayMinutes())
	}

	ctx := context.Background()
	if _, err := p.Quote("SPY"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DailyCandles("SPY", 1); err != nil {
		t.Fatal(err)
	}
	if _, err := p.LatestStockQuote(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.LatestStockTrade(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.LatestStockBar(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.ChainWithContext(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.LatestOptionQuotes(ctx, []string{"SPY260717C00600000"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.LatestOptionTrades(ctx, []string{"SPY260717C00600000"}); err != nil {
		t.Fatal(err)
	}

	wantDefault := map[string]string{
		"/v2/stocks/SPY/snapshot":        "iex",
		"/v2/stocks/bars":                "iex",
		"/v2/stocks/SPY/quotes/latest":   "iex",
		"/v2/stocks/SPY/trades/latest":   "iex",
		"/v2/stocks/SPY/bars/latest":     "iex",
		"/v1beta1/options/snapshots/SPY": "indicative",
		"/v1beta1/options/quotes/latest": "indicative",
		"/v1beta1/options/trades/latest": "indicative",
	}
	mu.Lock()
	for path, want := range wantDefault {
		if got := seen[path]; got != want {
			t.Errorf("default %s feed = %q, want %q", path, got, want)
		}
	}
	seen = make(map[string]string)
	mu.Unlock()

	// Verify explicit upgrade overrides pass sip / opra.
	pUp := NewAlpacaProviderWithOptions(config.DataConfig{AlpacaFeed: "sip", OptionsFeed: "opra"}, AlpacaOptions{
		DataBaseURL:    srv.URL,
		TradingBaseURL: "",
		NowFn:          func() time.Time { return now },
		RetryDelay:     time.Millisecond,
	})
	if _, err := pUp.LatestStockQuote(ctx, "SPY"); err != nil {
		t.Fatal(err)
	}
	if _, err := pUp.LatestOptionQuotes(ctx, []string{"SPY260717C00600000"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pUp.LatestOptionTrades(ctx, []string{"SPY260717C00600000"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if seen["/v2/stocks/SPY/quotes/latest"] != "sip" {
		t.Errorf("override stock feed = %q, want sip", seen["/v2/stocks/SPY/quotes/latest"])
	}
	if seen["/v1beta1/options/quotes/latest"] != "opra" || seen["/v1beta1/options/trades/latest"] != "opra" {
		t.Errorf("override option feeds = %+v", seen)
	}
}

func TestAlpacaClampEndAndHistoricalEndpoints(t *testing.T) {
	now := time.Date(2026, 7, 6, 15, 0, 0, 0, time.UTC)
	cutoff16 := now.Add(-16 * time.Minute)
	older := now.Add(-2 * time.Hour)

	p := NewAlpacaProviderWithOptions(config.DataConfig{}, AlpacaOptions{
		NowFn: func() time.Time { return now },
	})
	if got := p.clampEnd(time.Time{}); !got.Equal(cutoff16) {
		t.Fatalf("clampEnd(zero) = %v, want %v", got, cutoff16)
	}
	if got := p.clampEnd(now.Add(10 * time.Minute)); !got.Equal(cutoff16) {
		t.Fatalf("clampEnd(future) = %v, want %v", got, cutoff16)
	}
	if got := p.clampEnd(now.Add(-5 * time.Minute)); !got.Equal(cutoff16) {
		t.Fatalf("clampEnd(within delay) = %v, want %v", got, cutoff16)
	}
	if got := p.clampEnd(older); !got.Equal(older) {
		t.Fatalf("clampEnd(older) = %v, want %v", got, older)
	}

	pZero := NewAlpacaProviderWithOptions(config.DataConfig{SIPDelayMinutes: 0, SIPDelaySet: true}, AlpacaOptions{
		NowFn: func() time.Time { return now },
	})
	if got := pZero.clampEnd(now.Add(-5 * time.Minute)); !got.Equal(now.Add(-5 * time.Minute)) {
		t.Fatalf("clampEnd with explicit 0 delay = %v, want %v", got, now.Add(-5*time.Minute))
	}

	type reqInfo struct {
		end     string
		hasFeed bool
		feed    string
	}
	var mu sync.Mutex
	reqs := make(map[string]reqInfo)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		mu.Lock()
		reqs[r.URL.Path] = reqInfo{end: q.Get("end"), hasFeed: q.Has("feed"), feed: q.Get("feed")}
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v2/stocks/bars":
			_, _ = w.Write([]byte(`{"bars":{"SPY":[]}}`))
		case "/v1beta1/options/bars":
			_, _ = w.Write([]byte(`{"bars":{"SPY260717C00600000":[]}}`))
		case "/v1beta1/options/trades":
			_, _ = w.Write([]byte(`{"trades":{"SPY260717C00600000":[]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pBasic := NewAlpacaProviderWithOptions(config.DataConfig{}, AlpacaOptions{
		DataBaseURL: srv.URL,
		NowFn:       func() time.Time { return now },
	})
	ctx := context.Background()
	wantEnd := cutoff16.Format(time.RFC3339)

	if _, err := pBasic.StockBars(ctx, "SPY", "1Day", now.Add(-24*time.Hour), now, 10, "sip"); err != nil {
		t.Fatal(err)
	}
	if _, err := pBasic.OptionBars(ctx, []string{"SPY260717C00600000"}, "1Day", now.Add(-24*time.Hour), now, 10); err != nil {
		t.Fatal(err)
	}
	if _, err := pBasic.OptionTrades(ctx, []string{"SPY260717C00600000"}, now.Add(-24*time.Hour), now, 10); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	if got := reqs["/v2/stocks/bars"]; got.feed != "sip" || got.end != wantEnd {
		t.Errorf("StockBars(sip) = %+v, want feed=sip end=%s", got, wantEnd)
	}
	if got := reqs["/v1beta1/options/bars"]; got.hasFeed || got.end != wantEnd {
		t.Errorf("OptionBars(indicative) = %+v, want no feed and end=%s", got, wantEnd)
	}
	if got := reqs["/v1beta1/options/trades"]; got.hasFeed || got.end != wantEnd {
		t.Errorf("OptionTrades(indicative) = %+v, want no feed and end=%s", got, wantEnd)
	}
	reqs = make(map[string]reqInfo)
	mu.Unlock()

	// When upgraded to opra, historical options requests must not clamp end.
	pOpra := NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "opra"}, AlpacaOptions{
		DataBaseURL: srv.URL,
		NowFn:       func() time.Time { return now },
	})
	if _, err := pOpra.OptionBars(ctx, []string{"SPY260717C00600000"}, "1Day", now.Add(-24*time.Hour), now, 10); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := reqs["/v1beta1/options/bars"]; got.hasFeed || got.end != now.Format(time.RFC3339) {
		t.Errorf("OptionBars(opra) = %+v, want no feed and unclamped end=%s", got, now.Format(time.RFC3339))
	}
}

func TestAlpacaStreamURLsAndBasicCapGuards(t *testing.T) {
	pBasic := NewAlpacaProvider(config.DataConfig{})
	if got := pBasic.StockStreamURL(); got != "wss://stream.data.alpaca.markets/v2/iex" {
		t.Fatalf("StockStreamURL = %q", got)
	}
	if got := pBasic.OptionsStreamURL(); got != "wss://stream.data.alpaca.markets/v1beta1/indicative" {
		t.Fatalf("OptionsStreamURL = %q", got)
	}
	if AlpacaOptionsMsgpackMIME != "application/msgpack" {
		t.Fatalf("AlpacaOptionsMsgpackMIME = %q", AlpacaOptionsMsgpackMIME)
	}

	makeSlice := func(prefix string, n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("%s%03d", prefix, i)
		}
		return out
	}

	if err := pBasic.ValidateStreamSubscriptions(makeSlice("S", 30), makeSlice("O", 200)); err != nil {
		t.Fatalf("expected Basic boundary (30/200) to pass, got %v", err)
	}
	if err := pBasic.ValidateStreamSubscriptions(makeSlice("S", 31), nil); err == nil {
		t.Fatal("expected error for 31 stock symbols on iex")
	}
	if err := pBasic.ValidateStreamSubscriptions(nil, makeSlice("O", 201)); err == nil {
		t.Fatal("expected error for 201 option contracts on indicative")
	}
	if err := pBasic.ValidateStreamSubscriptions(nil, []string{"*"}); err == nil {
		t.Fatal("expected wildcard option contract to be rejected")
	}

	pUp := NewAlpacaProvider(config.DataConfig{AlpacaFeed: "sip", OptionsFeed: "opra"})
	if got := pUp.StockStreamURL(); got != "wss://stream.data.alpaca.markets/v2/sip" {
		t.Fatalf("upgraded StockStreamURL = %q", got)
	}
	if got := pUp.OptionsStreamURL(); got != "wss://stream.data.alpaca.markets/v1beta1/opra" {
		t.Fatalf("upgraded OptionsStreamURL = %q", got)
	}
	if err := pUp.ValidateStreamSubscriptions(makeSlice("S", 31), makeSlice("O", 201)); err != nil {
		t.Fatalf("expected upgraded sip/opra to allow > Basic caps, got %v", err)
	}
}

func TestLiveCandleWindowsReturnLatestBarsInTimeOrder(t *testing.T) {
	now := time.Date(2026, 12, 23, 15, 59, 59, 0, optionsdata.ExchangeLocation())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		start, err := time.Parse(time.RFC3339, q.Get("start"))
		if err != nil || q.Get("sort") != "desc" || q.Get("end") != now.UTC().Format(time.RFC3339) {
			t.Errorf("unbounded or oldest-first query %v", q)
		}
		if q.Get("timeframe") == "1Day" {
			if !start.Before(now.AddDate(0, 0, -2)) {
				t.Error("daily window cannot include history")
			}
			w.Write([]byte(`{"bars":{"SPY":[{"t":"2026-12-23T05:00:00Z"},{"t":"2026-12-22T05:00:00Z"}]}}`))
			return
		}
		if !start.Equal(time.Date(2026, 12, 23, 9, 30, 0, 0, now.Location())) {
			t.Errorf("expected regular-session open start, got %v", start)
		}
		if q.Get("limit") != "10000" {
			t.Errorf("expected bounded large intraday page limit, got %q", q.Get("limit"))
		}
		w.Write([]byte(`{"bars":{"SPY":[{"t":"2026-12-23T20:59:00Z"},{"t":"2026-12-23T14:30:00Z"}]}}`))
	}))
	defer srv.Close()
	p := NewAlpacaProviderWithOptions(config.DataConfig{AlpacaFeed: "iex"}, AlpacaOptions{DataBaseURL: srv.URL, NowFn: func() time.Time { return now }})
	daily, err := p.DailyCandles("SPY", 2)
	if err != nil || len(daily) != 2 || !daily[0].Time.Before(daily[1].Time) {
		t.Fatalf("daily %v %v", daily, err)
	}
	intra, err := p.IntradayCandles("SPY", "1m", 390)
	if err != nil || len(intra) != 2 || !intra[0].Time.Before(intra[1].Time) {
		t.Fatalf("intraday %v %v", intra, err)
	}
}
