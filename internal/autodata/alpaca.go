package autodata

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

const (
	alpacaBaseURL        = "https://data.alpaca.markets"
	alpacaTradingBaseURL = "https://paper-api.alpaca.markets"
	alpacaStreamBaseURL  = "wss://stream.data.alpaca.markets"

	// Basic (free) tier market data limits.
	BasicHistoricalRESTReqPerMin = 200
	BasicMaxActiveWebSockets     = 1
	BasicMaxStockStreamSymbols   = 30
	BasicMaxOptionSubscriptions  = 200
	AlpacaOptionsMsgpackMIME     = "application/msgpack"

	// maxDetailLookups bounds per-symbol metadata detail requests per chain load.
	maxDetailLookups = 50
)

// AlpacaOptions configures endpoints, retries, pagination bounds, and clock injection for AlpacaProvider.
type AlpacaOptions struct {
	DataBaseURL    string
	TradingBaseURL string
	HTTPClient     *http.Client
	NowFn          func() time.Time
	MaxPages       int
	MaxRetries     int
	RetryDelay     time.Duration
}

type AlpacaProvider struct {
	apiKey          string
	apiSecret       string
	stockFeed       string
	optionsFeed     string
	sipDelayMinutes int
	dataBaseURL     string
	tradingBaseURL  string
	client          *http.Client
	nowFn           func() time.Time
	maxPages        int
	maxRetries      int
	retryDelay      time.Duration
}

func NewAlpacaProvider(cfg config.DataConfig) *AlpacaProvider {
	return NewAlpacaProviderWithOptions(cfg, AlpacaOptions{})
}

func NewAlpacaProviderWithOptions(cfg config.DataConfig, opts AlpacaOptions) *AlpacaProvider {
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	nowFn := opts.NowFn
	if nowFn == nil {
		nowFn = time.Now
	}
	maxPages := opts.MaxPages
	if maxPages <= 0 {
		maxPages = 50
	}
	maxRetries := opts.MaxRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}
	retryDelay := opts.RetryDelay
	if retryDelay <= 0 {
		retryDelay = 200 * time.Millisecond
	}
	sipDelay := config.DefaultSIPDelayMinutes
	if cfg.SIPDelayMinutes > 0 {
		sipDelay = cfg.SIPDelayMinutes
	} else if cfg.SIPDelayMinutes == 0 && cfg.SIPDelaySet {
		sipDelay = 0
	}
	return &AlpacaProvider{
		apiKey:          cfg.AlpacaAPIKey,
		apiSecret:       cfg.AlpacaAPISecret,
		stockFeed:       defaultString(cfg.AlpacaFeed, config.DefaultAlpacaStockFeed),
		optionsFeed:     defaultString(cfg.OptionsFeed, config.DefaultAlpacaOptionsFeed),
		sipDelayMinutes: sipDelay,
		dataBaseURL:     strings.TrimRight(defaultString(opts.DataBaseURL, alpacaBaseURL), "/"),
		tradingBaseURL:  strings.TrimRight(defaultString(opts.TradingBaseURL, alpacaTradingBaseURL), "/"),
		client:          client,
		nowFn:           nowFn,
		maxPages:        maxPages,
		maxRetries:      maxRetries,
		retryDelay:      retryDelay,
	}
}

// StockFeed returns the configured Alpaca stock data feed.
func (p *AlpacaProvider) StockFeed() string { return p.stockFeed }

// OptionsFeed returns the configured Alpaca options data feed.
func (p *AlpacaProvider) OptionsFeed() string { return p.optionsFeed }

// SIPDelayMinutes returns the delay buffer used when clamping historical end timestamps.
func (p *AlpacaProvider) SIPDelayMinutes() int { return p.sipDelayMinutes }

// StockStreamURL returns the Alpaca stock WebSocket endpoint URL for the configured feed.
// Note: options-scout does not include a WebSocket client; this helper defines the feed-driven URL.
func (p *AlpacaProvider) StockStreamURL() string {
	return alpacaStreamBaseURL + "/v2/" + url.PathEscape(p.stockFeed)
}

// OptionsStreamURL returns the Alpaca options WebSocket endpoint URL for the configured feed.
// Note: options-scout does not include a WebSocket client; this helper defines the feed-driven URL.
func (p *AlpacaProvider) OptionsStreamURL() string {
	return alpacaStreamBaseURL + "/v1beta1/" + url.PathEscape(p.optionsFeed)
}

// ValidateStreamSubscriptions enforces explicit option contract symbols and Basic-tier subscription caps.
func (p *AlpacaProvider) ValidateStreamSubscriptions(stockSymbols, optionContracts []string) error {
	for _, sym := range optionContracts {
		s := strings.TrimSpace(sym)
		if s == "" || s == "*" {
			return fmt.Errorf("alpaca stream: option contract subscription must be an explicit OCC symbol, got %q", sym)
		}
	}
	if strings.EqualFold(p.stockFeed, "iex") && len(stockSymbols) > BasicMaxStockStreamSymbols {
		return fmt.Errorf("alpaca stream: %d stock symbols exceeds Basic tier limit %d", len(stockSymbols), BasicMaxStockStreamSymbols)
	}
	if !strings.EqualFold(p.optionsFeed, "opra") && len(optionContracts) > BasicMaxOptionSubscriptions {
		return fmt.Errorf("alpaca stream: %d option contracts exceeds Basic tier limit %d", len(optionContracts), BasicMaxOptionSubscriptions)
	}
	return nil
}

// clampEnd clamps a requested historical end timestamp to min(end, UTC now - sipDelayMinutes).
// A zero end timestamp defaults to the cutoff (or UTC now when sipDelayMinutes <= 0).
func (p *AlpacaProvider) clampEnd(end time.Time) time.Time {
	nowUTC := p.nowFn().UTC()
	if p.sipDelayMinutes <= 0 {
		if end.IsZero() {
			return nowUTC
		}
		return end.UTC()
	}
	cutoff := nowUTC.Add(-time.Duration(p.sipDelayMinutes) * time.Minute)
	if end.IsZero() || end.UTC().After(cutoff) {
		return cutoff
	}
	return end.UTC()
}

func (p *AlpacaProvider) shouldClampStockFeed(feed string) bool {
	return strings.EqualFold(strings.TrimSpace(feed), "sip") && p.sipDelayMinutes > 0
}

func (p *AlpacaProvider) shouldClampOptionsHistory() bool {
	return !strings.EqualFold(strings.TrimSpace(p.optionsFeed), "opra") && p.sipDelayMinutes > 0
}

// OptionQuote represents a quote returned by Alpaca options quote endpoints.
type OptionQuote struct {
	Timestamp time.Time
	Bid       float64
	BidSize   int
	Ask       float64
	AskSize   int
	Feed      string
}

// OptionTrade represents a trade returned by Alpaca options trade endpoints.
type OptionTrade struct {
	Timestamp time.Time
	Price     float64
	Size      int
}

func (p *AlpacaProvider) Name() string {
	return "alpaca"
}

func (p *AlpacaProvider) Quote(symbol string) (*marketdata.Quote, error) {
	path := fmt.Sprintf("/v2/stocks/%s/snapshot", url.PathEscape(strings.ToUpper(symbol)))
	var payload stockSnapshotResponse
	if err := p.getWithRetry(context.Background(), p.dataBaseURL, path, url.Values{"feed": []string{p.stockFeed}}, &payload); err != nil {
		return nil, err
	}

	last, ts := payload.LatestTrade.Price, parseTimestamp(payload.LatestTrade.Timestamp)
	if last <= 0 {
		last, ts = payload.MinuteBar.Close, parseTimestamp(payload.MinuteBar.Timestamp)
	}
	if last <= 0 {
		last, ts = payload.DailyBar.Close, parseTimestamp(payload.DailyBar.Timestamp)
	}
	if last <= 0 && payload.LatestQuote.BidPrice > 0 && payload.LatestQuote.AskPrice >= payload.LatestQuote.BidPrice {
		last = (payload.LatestQuote.BidPrice + payload.LatestQuote.AskPrice) / 2
		ts = parseTimestamp(payload.LatestQuote.Timestamp)
	}

	return &marketdata.Quote{
		Symbol:    strings.ToUpper(symbol),
		Last:      last,
		Bid:       payload.LatestQuote.BidPrice,
		Ask:       payload.LatestQuote.AskPrice,
		Volume:    payload.DailyBar.Volume,
		RelVolume: 0,
		Timestamp: ts,
	}, nil
}

func (p *AlpacaProvider) DailyCandles(symbol string, count int) ([]marketdata.Candle, error) {
	return p.bars(symbol, "1Day", count)
}

func (p *AlpacaProvider) IntradayCandles(symbol, resolution string, count int) ([]marketdata.Candle, error) {
	return p.bars(symbol, normalizeTimeframe(resolution), count)
}

// ChainFilter bounds option chain snapshot pagination to an exchange-local expiration date window.
type ChainFilter struct {
	ExpirationDateGTE string `json:"expiration_date_gte,omitempty"` // YYYY-MM-DD
	ExpirationDateLTE string `json:"expiration_date_lte,omitempty"` // YYYY-MM-DD
}

// Validate checks that any configured filter dates are valid YYYY-MM-DD values and ordered.
func (f ChainFilter) Validate() error {
	gte := strings.TrimSpace(f.ExpirationDateGTE)
	lte := strings.TrimSpace(f.ExpirationDateLTE)
	var gteTime, lteTime time.Time
	if gte != "" {
		t, err := time.Parse("2006-01-02", gte)
		if err != nil {
			return fmt.Errorf("alpaca chain filter: invalid expiration_date_gte %q", gte)
		}
		gteTime = t
	}
	if lte != "" {
		t, err := time.Parse("2006-01-02", lte)
		if err != nil {
			return fmt.Errorf("alpaca chain filter: invalid expiration_date_lte %q", lte)
		}
		lteTime = t
	}
	if !gteTime.IsZero() && !lteTime.IsZero() && gteTime.After(lteTime) {
		return fmt.Errorf("alpaca chain filter: expiration_date_gte %q is after expiration_date_lte %q", gte, lte)
	}
	return nil
}

// ChainFilterForDTE builds an exact exchange-local calendar expiration window matching optionsdata.CalendarDTE.
func ChainFilterForDTE(asOf time.Time, dteMin, dteMax int) ChainFilter {
	if asOf.IsZero() {
		return ChainFilter{}
	}
	a := asOf.In(optionsdata.ExchangeLocation())
	base := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	minDays := dteMin
	if minDays < 0 {
		minDays = 0
	}
	f := ChainFilter{
		ExpirationDateGTE: base.AddDate(0, 0, minDays).Format("2006-01-02"),
	}
	if dteMax > 0 {
		f.ExpirationDateLTE = base.AddDate(0, 0, dteMax).Format("2006-01-02")
	}
	return f
}

func (p *AlpacaProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return p.ChainWithContext(ctx, symbol)
}

// ChainWithContext fetches the full paginated option snapshot chain with bounded retries,
// repeated-token protection, deduplication, and explicit partial-data reporting.
func (p *AlpacaProvider) ChainWithContext(ctx context.Context, symbol string) (*optionsdata.Chain, error) {
	return p.snapshotChain(ctx, symbol, false, ChainFilter{})
}

// ChainFiltered fetches a paginated option snapshot chain bounded by filter expiration dates.
func (p *AlpacaProvider) ChainFiltered(symbol string, filter ChainFilter) (*optionsdata.Chain, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	return p.ChainWithContextFiltered(ctx, symbol, filter)
}

// ChainWithContextFiltered fetches a paginated option snapshot chain bounded by filter expiration dates.
func (p *AlpacaProvider) ChainWithContextFiltered(ctx context.Context, symbol string, filter ChainFilter) (*optionsdata.Chain, error) {
	if err := filter.Validate(); err != nil {
		return nil, err
	}
	return p.snapshotChain(ctx, symbol, false, filter)
}

// Observe uses only market data GETs. Never contact the trading host for
// metadata, even when open interest or settlement terms are unavailable.
func (p *AlpacaProvider) Observe(ctx context.Context, symbol string) (*marketdata.Quote, *optionsdata.Chain, error) {
	var payload stockSnapshotResponse
	path := fmt.Sprintf("/v2/stocks/%s/snapshot", url.PathEscape(symbol))
	if err := p.getWithRetry(ctx, p.dataBaseURL, path, url.Values{"feed": {p.stockFeed}}, &payload); err != nil {
		return nil, nil, err
	}
	q := &marketdata.Quote{Symbol: symbol, Last: payload.LatestTrade.Price, Timestamp: parseTimestamp(payload.LatestTrade.Timestamp), Bid: payload.LatestQuote.BidPrice, Ask: payload.LatestQuote.AskPrice}
	chain, err := p.snapshotChain(ctx, symbol, true, ChainFilter{})
	return q, chain, err
}

func (p *AlpacaProvider) snapshotChain(ctx context.Context, symbol string, observationOnly bool, filter ChainFilter) (*optionsdata.Chain, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	path := fmt.Sprintf("/v1beta1/options/snapshots/%s", url.PathEscape(sym))
	asOf := p.nowFn()

	dedup := make(map[string]optionSnapshot)
	seenTokens := make(map[string]struct{})
	pageToken := ""
	pagesFetched := 0
	partial := false
	partialReason := ""
	requestedFeed := strings.TrimSpace(p.optionsFeed)

	for {
		q := url.Values{
			"feed":  []string{p.optionsFeed},
			"limit": []string{"1000"},
		}
		if observationOnly {
			date := asOf.In(optionsdata.ExchangeLocation())
			q.Set("expiration_date_gte", date.AddDate(0, 0, 1).Format(time.DateOnly))
			q.Set("expiration_date_lte", date.AddDate(0, 0, 21).Format(time.DateOnly))
		} else {
			if gte := strings.TrimSpace(filter.ExpirationDateGTE); gte != "" {
				q.Set("expiration_date_gte", gte)
			}
			if lte := strings.TrimSpace(filter.ExpirationDateLTE); lte != "" {
				q.Set("expiration_date_lte", lte)
			}
		}
		if pageToken != "" {
			q.Set("page_token", pageToken)
		}

		var payload optionChainResponse
		err := p.getWithRetry(ctx, p.dataBaseURL, path, q, &payload)
		if err != nil {
			if pagesFetched == 0 {
				return nil, err
			}
			partial = true
			partialReason = fmt.Sprintf("page %d fetch failed: %v", pagesFetched+1, err)
			break
		}
		pagesFetched++

		snapshots := payload.Snapshots
		if len(snapshots) == 0 {
			snapshots = payload.RootSnapshots
		}
		for k, v := range snapshots {
			dedup[strings.ToUpper(strings.TrimSpace(k))] = v
		}

		next := strings.TrimSpace(payload.NextPageToken)
		if next == "" {
			break
		}
		if _, seen := seenTokens[next]; seen {
			partial = true
			partialReason = "REPEATED_PAGE_TOKEN"
			break
		}
		if pagesFetched >= p.maxPages {
			partial = true
			partialReason = "MAX_PAGES_EXCEEDED"
			break
		}
		seenTokens[next] = struct{}{}
		pageToken = next
	}

	if len(dedup) == 0 {
		return nil, fmt.Errorf("alpaca options chain: no snapshots returned for %s", sym)
	}

	contractSymbols := make([]string, 0, len(dedup))
	for cs := range dedup {
		contractSymbols = append(contractSymbols, cs)
	}
	sort.Strings(contractSymbols)

	// Best-effort metadata enrichment from documented /v2/options/contracts endpoint
	// (active list first, then per-symbol fallback so inactive/expired contracts resolve).
	var metaMap map[string]optionContractMeta
	metaPartial, metaReason := false, ""
	if !observationOnly {
		metaMap, metaPartial, metaReason = p.fetchContractMetadata(ctx, sym, contractSymbols)
	}

	// Determine returned quote-feed provenance from payload markers only. Never infer "opra"
	// just because it was requested.
	returnedFeeds := map[string]struct{}{}
	returnedCount := 0
	for _, cs := range contractSymbols {
		if f := strings.ToLower(strings.TrimSpace(dedup[cs].LatestQuote.Feed)); f != "" {
			returnedFeeds[f] = struct{}{}
			returnedCount++
		}
	}
	returnedFeed := ""
	feedProvenance := "UNVERIFIED"
	if len(returnedFeeds) == 1 {
		for f := range returnedFeeds {
			returnedFeed = f
		}
		if returnedCount == len(contractSymbols) {
			feedProvenance = "RETURNED"
		} else {
			feedProvenance = "PARTIAL_RETURNED"
		}
	} else if len(returnedFeeds) > 1 {
		returnedFeed = "MIXED"
		feedProvenance = "PARTIAL_RETURNED"
	}
	entitlement := "UNVERIFIED"
	if returnedFeed != "" && returnedFeed != "MIXED" && requestedFeed != "" {
		if !strings.EqualFold(returnedFeed, requestedFeed) {
			entitlement = "MISMATCH"
		} else if feedProvenance == "RETURNED" {
			entitlement = "VERIFIED"
		}
	}

	coverage := "COMPLETE"
	if partial {
		coverage = "PARTIAL"
	}
	chainFeed := returnedFeed
	if chainFeed == "" {
		chainFeed = requestedFeed // legacy field reflects request; provenance below distinguishes it
	}
	if metaPartial {
		if !partial {
			partial = true
			coverage = "PARTIAL"
		}
		if partialReason == "" {
			partialReason = "CONTRACT_METADATA_PARTIAL"
			if strings.TrimSpace(metaReason) != "" {
				partialReason = "CONTRACT_METADATA_PARTIAL: " + strings.TrimSpace(metaReason)
			}
		}
	}
	chain := &optionsdata.Chain{
		Symbol:         sym,
		AsOf:           asOf,
		Feed:           chainFeed,
		RequestedFeed:  requestedFeed,
		ReturnedFeed:   returnedFeed,
		FeedProvenance: feedProvenance,
		Entitlement:    entitlement,
		Partial:        partial,
		PartialReason:  partialReason,
		PagesFetched:   pagesFetched,
		CoverageStatus: coverage,
	}

	for _, contractSymbol := range contractSymbols {
		snap := dedup[contractSymbol]
		expiration, strike, optionType, err := parseOptionSymbol(contractSymbol)
		root, ok := optionsdata.ExtractOCCRoot(contractSymbol)
		if err != nil || !ok || strings.TrimSpace(root) != sym || strike <= 0 {
			chain.Partial = true
			chain.CoverageStatus = "PARTIAL"
			if chain.PartialReason == "" {
				chain.PartialReason = "INVALID_CONTRACT_SYMBOL"
			}
			continue
		}
		// Only the nested quote carries its timestamp, sizes and feed.
		bid, ask := snap.LatestQuote.BidPrice, snap.LatestQuote.AskPrice
		mid := 0.0
		if bid > 0 && ask > 0 && ask >= bid {
			mid = (bid + ask) / 2
		}

		// NEVER substitute latestTrade.s for daily contract volume.
		dailyVol, volDate, volKnown := extractDailyVolume(snap)
		openInterest, oiDate, oiKnown := extractOpenInterest(snap)

		deliverableShares := 0
		multiplier := 0
		deliverableType := "unknown"
		deliverableKnown := false
		var deliverableDetails []optionsdata.Deliverable
		contractStatus := ""
		var tradable *bool
		style := ""
		var adjusted *bool
		if meta, ok := metaMap[contractSymbol]; ok {
			if !oiKnown && meta.OpenInterest != nil {
				if parsed, err := strconv.Atoi(strings.TrimSpace(*meta.OpenInterest)); err == nil && parsed >= 0 {
					openInterest = parsed
					oiDate = meta.OpenInterestDate
					oiKnown = true
				}
			}
			if len(meta.Deliverables) > 0 {
				deliverableDetails = meta.Deliverables
				deliverableKnown = true
				if amt, err := strconv.ParseFloat(strings.TrimSpace(meta.Deliverables[0].Amount), 64); err == nil && amt > 0 && amt == float64(int(amt)) {
					deliverableShares = int(amt)
				}
			}
			explicitInvalidMultiplier := false
			if multRaw := strings.TrimSpace(meta.Multiplier); multRaw != "" {
				if multVal, err := strconv.ParseFloat(multRaw, 64); err == nil && multVal > 0 && multVal == float64(int(multVal)) {
					multiplier = int(multVal)
				} else {
					// An explicit zero/negative/unparseable multiplier is not evidence of a standard contract.
					multiplier = 0
					explicitInvalidMultiplier = true
				}
			}
			contractStatus = meta.Status
			if meta.Tradable != nil {
				tradableVal := *meta.Tradable
				tradable = &tradableVal
			}
			style = meta.Style
			// Standard 100-share equity deliverable classification from explicit metadata.
			// Size is never substituted for deliverables or multiplier.
			probe := optionsdata.Contract{Symbol: sym, DeliverableDetails: deliverableDetails, DeliverableKnown: deliverableKnown, Multiplier: multiplier, DeliverableShares: deliverableShares}
			if explicitInvalidMultiplier {
				deliverableType = "non_standard"
				t := true
				adjusted = &t
			} else if len(deliverableDetails) > 0 {
				if okStd, _ := optionsdata.IsStandard100ShareContract(probe, true); okStd {
					deliverableType = "standard"
				} else {
					deliverableType = "non_standard"
					t := true
					adjusted = &t
				}
			} else if multiplier > 0 && multiplier != 100 {
				// An explicit non-100 multiplier without deliverables is evidence of an
				// adjusted contract; a bare multiplier=100 is not evidence of a standard
				// deliverable, so that stays "unknown".
				deliverableType = "non_standard"
				t := true
				adjusted = &t
			} else if multiplier == 100 {
				deliverableType = "unknown"
			}
		}

		returnedFeedForContract := strings.ToLower(strings.TrimSpace(snap.LatestQuote.Feed))
		feedProv := "UNVERIFIED"
		if returnedFeedForContract != "" {
			feedProv = "RETURNED"
		}
		indicative := snap.Indicative || strings.EqualFold(returnedFeedForContract, "indicative") || strings.EqualFold(requestedFeed, "indicative")
		qts := parseTimestamp(snap.LatestQuote.Timestamp)
		lastTradeTS := parseTimestamp(snap.LatestTrade.Timestamp)

		dte := optionsdata.CalendarDTE(asOf, expiration)
		chain.Contracts = append(chain.Contracts, optionsdata.Contract{
			Symbol:              sym,
			ContractID:          contractSymbol,
			Expiration:          expiration,
			Strike:              strike,
			OptionType:          optionType,
			Bid:                 bid,
			Ask:                 ask,
			Mid:                 mid,
			BidSize:             snap.LatestQuote.BidSize,
			AskSize:             snap.LatestQuote.AskSize,
			QuoteTimestamp:      qts,
			QuoteFeed:           returnedFeedForContract,
			RequestedFeed:       requestedFeed,
			QuoteFeedProvenance: feedProv,
			Indicative:          indicative,
			LastTradeSize:       snap.LatestTrade.Size,
			LastTradeTimestamp:  lastTradeTS,
			Volume:              dailyVol,
			VolumeDate:          volDate,
			VolumeKnown:         volKnown,
			OpenInterest:        openInterest,
			OpenInterestDate:    oiDate,
			OpenInterestKnown:   oiKnown,
			IV:                  firstPositive(snap.ImpliedVolatility, snap.ImpliedVolatilitySnake, snap.IV),
			Delta:               snap.Greeks.Delta,
			Gamma:               snap.Greeks.Gamma,
			Theta:               snap.Greeks.Theta,
			Vega:                snap.Greeks.Vega,
			Rho:                 snap.Greeks.Rho,
			DTE:                 dte,
			Multiplier:          multiplier,
			DeliverableShares:   deliverableShares,
			DeliverableType:     deliverableType,
			DeliverableKnown:    deliverableKnown,
			DeliverableDetails:  deliverableDetails,
			Status:              contractStatus,
			Tradable:            tradable,
			Style:               style,
			Adjusted:            adjusted,
		})
	}
	if len(chain.Contracts) == 0 {
		return nil, fmt.Errorf("alpaca options chain: no parseable contracts returned for %s", sym)
	}
	return chain, nil
}

func (p *AlpacaProvider) fetchContractMetadata(ctx context.Context, symbol string, needed []string) (map[string]optionContractMeta, bool, string) {
	out := make(map[string]optionContractMeta)
	if p.tradingBaseURL == "" {
		return out, true, "NO_TRADING_BASE_URL"
	}
	// The default list window can omit every expiration in the chain. Bound
	// the bulk request to the observed OCC range, even for unfiltered calls.
	var first, last string
	for _, id := range needed {
		exp, _, _, err := parseOptionSymbol(id)
		if err != nil {
			continue
		}
		date := exp.Format(time.DateOnly)
		if first == "" || date < first {
			first = date
		}
		if date > last {
			last = date
		}
	}
	if first == "" {
		return out, true, "NO_VALID_EXPIRATIONS"
	}
	partial := false
	reason := ""
	seenTokens := make(map[string]struct{})
	pageToken := ""
	pages := 0
	for {
		q := url.Values{
			"underlying_symbols":  []string{symbol},
			"expiration_date_gte": {first},
			"expiration_date_lte": {last},
			"show_deliverables":   {"true"},
			"status":              []string{"active"},
			"limit":               []string{"1000"},
		}
		if pageToken != "" {
			q.Set("page_token", pageToken)
		}
		var payload optionContractsResponse
		if err := p.getWithRetry(ctx, p.tradingBaseURL, "/v2/options/contracts", q, &payload); err != nil {
			partial = true
			reason = err.Error()
			break
		}
		pages++
		for _, c := range payload.OptionContracts {
			key := strings.ToUpper(strings.TrimSpace(c.Symbol))
			if key == "" || !metaIdentityMatches(c, symbol, key) {
				continue
			}
			out[key] = c
		}
		next := strings.TrimSpace(payload.NextPageToken)
		if next == "" {
			break
		}
		if _, seen := seenTokens[next]; seen {
			partial = true
			reason = "REPEATED_PAGE_TOKEN"
			break
		}
		if pages >= p.maxPages {
			partial = true
			reason = "MAX_PAGES_EXCEEDED"
			break
		}
		seenTokens[next] = struct{}{}
		pageToken = next
	}

	// Per-symbol lookup resolves inactive/expired contracts (status=expired returns empty on
	// Alpaca; the documented path endpoint works for both active and inactive symbols) and
	// supplies deliverables omitted from incomplete list responses.
	detailLookups := 0
	for _, raw := range needed {
		key := strings.ToUpper(strings.TrimSpace(raw))
		if key == "" {
			continue
		}
		if existing, ok := out[key]; ok && metaComplete(existing) {
			continue
		}
		if ctx.Err() != nil {
			partial = true
			if reason == "" {
				reason = ctx.Err().Error()
			}
			break
		}
		if detailLookups >= maxDetailLookups {
			partial = true
			if reason == "" {
				reason = "METADATA_LOOKUP_BUDGET_EXCEEDED"
			}
			break
		}
		detailLookups++
		meta, err := p.lookupContract(ctx, key)
		if err != nil {
			partial = true
			if reason == "" {
				reason = err.Error()
			}
			continue
		}
		if meta == nil || !metaIdentityMatches(*meta, symbol, key) {
			partial = true
			if reason == "" {
				reason = "CONTRACT_IDENTITY_MISMATCH"
			}
			continue
		}
		if existing, ok := out[key]; ok {
			merged := mergeContractMeta(existing, *meta)
			out[key] = merged
			if !metaComplete(merged) {
				partial = true
				if reason == "" {
					reason = "CONTRACT_METADATA_INCOMPLETE"
				}
			}
		} else {
			out[key] = *meta
			if !metaComplete(*meta) {
				partial = true
				if reason == "" {
					reason = "CONTRACT_METADATA_INCOMPLETE"
				}
			}
		}
	}
	return out, partial, reason
}

// metaIdentityMatches rejects metadata rows whose symbol, underlying or root identity
// does not match the requested contract.
func metaIdentityMatches(m optionContractMeta, underlying, contractKey string) bool {
	if strings.TrimSpace(m.Symbol) == "" || !strings.EqualFold(strings.TrimSpace(m.Symbol), contractKey) {
		return false
	}
	if us := strings.TrimSpace(m.UnderlyingSymbol); us != "" && !strings.EqualFold(us, underlying) {
		return false
	}
	if rs := strings.TrimSpace(m.RootSymbol); rs != "" && !strings.EqualFold(rs, underlying) {
		return false
	}
	return true
}

// metaComplete reports whether metadata carries the required explicit contract evidence.
// Presence of a list row alone does not make an incomplete row authoritative.
func metaComplete(m optionContractMeta) bool {
	if strings.TrimSpace(m.Symbol) == "" {
		return false
	}
	if len(m.Deliverables) == 0 {
		return false
	}
	if strings.TrimSpace(m.Multiplier) == "" {
		return false
	}
	if strings.TrimSpace(m.Status) == "" || m.Tradable == nil {
		return false
	}
	return true
}

// mergeContractMeta overlays detail metadata onto a bulk list row, letting non-empty
// detail fields win while preserving list fields the detail response omits.
func mergeContractMeta(list, detail optionContractMeta) optionContractMeta {
	out := list
	if detail.ID != "" {
		out.ID = detail.ID
	}
	if detail.Symbol != "" {
		out.Symbol = detail.Symbol
	}
	if detail.Name != "" {
		out.Name = detail.Name
	}
	if detail.Status != "" {
		out.Status = detail.Status
	}
	if detail.RootSymbol != "" {
		out.RootSymbol = detail.RootSymbol
	}
	if detail.UnderlyingSymbol != "" {
		out.UnderlyingSymbol = detail.UnderlyingSymbol
	}
	if detail.ExpirationDate != "" {
		out.ExpirationDate = detail.ExpirationDate
	}
	if detail.Type != "" {
		out.Type = detail.Type
	}
	if detail.Style != "" {
		out.Style = detail.Style
	}
	if detail.StrikePrice != "" {
		out.StrikePrice = detail.StrikePrice
	}
	if detail.Multiplier != "" {
		out.Multiplier = detail.Multiplier
	}
	if detail.Size != "" {
		out.Size = detail.Size
	}
	if detail.OpenInterest != nil {
		out.OpenInterest = detail.OpenInterest
	}
	if detail.OpenInterestDate != "" {
		out.OpenInterestDate = detail.OpenInterestDate
	}
	if detail.ClosePrice != nil {
		out.ClosePrice = detail.ClosePrice
	}
	if detail.ClosePriceDate != "" {
		out.ClosePriceDate = detail.ClosePriceDate
	}
	if detail.PPIND != nil {
		out.PPIND = detail.PPIND
	}
	if detail.Tradable != nil {
		out.Tradable = detail.Tradable
	}
	if len(detail.Deliverables) > 0 {
		out.Deliverables = detail.Deliverables
	}
	return out
}

// lookupContract fetches contract metadata by OCC symbol from the read-only Trading API.
// It works for both active and inactive/expired contracts; status=expired must not be used
// for enumeration because Alpaca returns an empty list for that filter.
func (p *AlpacaProvider) lookupContract(ctx context.Context, contractSymbol string) (*optionContractMeta, error) {
	sym := strings.ToUpper(strings.TrimSpace(contractSymbol))
	if sym == "" {
		return nil, fmt.Errorf("empty contract symbol")
	}
	if p.tradingBaseURL == "" {
		return nil, fmt.Errorf("no trading base URL")
	}
	var meta optionContractMeta
	if err := p.getWithRetry(ctx, p.tradingBaseURL, "/v2/options/contracts/"+url.PathEscape(sym), nil, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func extractDailyVolume(snap optionSnapshot) (vol int, date string, known bool) {
	if snap.DailyBar != nil && snap.DailyBar.Volume != nil {
		d := ""
		if ts := parseTimestamp(snap.DailyBar.Timestamp); !ts.IsZero() {
			d = ts.In(optionsdata.ExchangeLocation()).Format("2006-01-02")
		}
		return int(*snap.DailyBar.Volume), d, true
	}
	if snap.Day != nil && snap.Day.Volume != nil {
		return *snap.Day.Volume, snap.Day.Date, true
	}
	if snap.Volume != nil {
		return *snap.Volume, "", true
	}
	return 0, "", false
}

func extractOpenInterest(snap optionSnapshot) (oi int, date string, known bool) {
	if snap.OpenInterest != nil {
		return *snap.OpenInterest, snap.OpenInterestDate, true
	}
	if snap.OpenInterestAlt != nil {
		return *snap.OpenInterestAlt, snap.OpenInterestDate, true
	}
	return 0, "", false
}

func (p *AlpacaProvider) MarketClock() (*ClockInfo, error) {
	var payload struct {
		Timestamp string `json:"timestamp"`
		IsOpen    bool   `json:"is_open"`
		NextOpen  string `json:"next_open"`
		NextClose string `json:"next_close"`
	}
	base := p.tradingBaseURL
	if base == "" {
		base = p.dataBaseURL
	}
	if err := p.getWithRetry(context.Background(), base, "/v2/clock", nil, &payload); err != nil {
		return nil, err
	}
	return &ClockInfo{
		Timestamp: parseTimestamp(payload.Timestamp),
		IsOpen:    payload.IsOpen,
		NextOpen:  parseTimestamp(payload.NextOpen),
		NextClose: parseTimestamp(payload.NextClose),
	}, nil
}

func (p *AlpacaProvider) bars(symbol, timeframe string, count int) ([]marketdata.Candle, error) {
	ny := optionsdata.ExchangeLocation()
	end := p.nowFn().In(ny)
	start := time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, ny)
	limit := count
	if timeframe == "1Day" {
		start = start.AddDate(0, 0, -(2*count + 7))
	} else {
		// Bound intraday acquisition from the regular-session open instead of taking the
		// newest N rows (after-hours bars could otherwise displace the opening range/VWAP).
		openDay := end
		if end.Before(time.Date(end.Year(), end.Month(), end.Day(), 9, 30, 0, 0, ny)) {
			if prev, ok := previousTradingDate(end); ok {
				if parsed, err := time.ParseInLocation(time.DateOnly, prev, ny); err == nil {
					openDay = parsed
				}
			}
		}
		start = time.Date(openDay.Year(), openDay.Month(), openDay.Day(), 9, 30, 0, 0, ny)
		if limit < 10000 {
			limit = 10000 // page-sized bound covering regular + extended hours
		}
	}
	effectiveEnd := end
	if p.shouldClampStockFeed(p.stockFeed) {
		effectiveEnd = p.clampEnd(end).In(ny)
		if effectiveEnd.Before(start) {
			return []marketdata.Candle{}, nil
		}
	}
	return p.stockBars(context.Background(), symbol, timeframe, start, effectiveEnd, limit, p.stockFeed, "desc")
}

// StockBars fetches historical stock bars pinned to the specified feed (defaulting to the configured stock feed).
// When querying SIP with a positive delay buffer, end is clamped via clampEnd to avoid 403s near the 15-minute cutoff.
func (p *AlpacaProvider) StockBars(ctx context.Context, symbol, timeframe string, start, end time.Time, limit int, feed string) ([]marketdata.Candle, error) {
	return p.stockBars(ctx, symbol, timeframe, start, end, limit, feed, "asc")
}

func (p *AlpacaProvider) stockBars(ctx context.Context, symbol, timeframe string, start, end time.Time, limit int, feed, order string) ([]marketdata.Candle, error) {
	if limit <= 0 {
		limit = 1
	}
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	effectiveFeed := defaultString(strings.TrimSpace(feed), p.stockFeed)
	q := url.Values{
		"symbols":   []string{sym},
		"timeframe": []string{timeframe},
		"limit":     []string{strconv.Itoa(limit)},
		"sort":      []string{order},
		"feed":      []string{effectiveFeed},
	}
	if !start.IsZero() {
		q.Set("start", start.UTC().Format(time.RFC3339))
	}
	if p.shouldClampStockFeed(effectiveFeed) {
		q.Set("end", p.clampEnd(end).Format(time.RFC3339))
	} else if !end.IsZero() {
		q.Set("end", end.UTC().Format(time.RFC3339))
	}
	var payload stockBarsResponse
	if err := p.getWithRetry(ctx, p.dataBaseURL, "/v2/stocks/bars", q, &payload); err != nil {
		return nil, err
	}
	rows := payload.Bars[sym]
	candles := make([]marketdata.Candle, 0, len(rows))
	for _, row := range rows {
		candles = append(candles, marketdata.Candle{
			Time:   parseTimestamp(row.Timestamp),
			Open:   row.Open,
			High:   row.High,
			Low:    row.Low,
			Close:  row.Close,
			Volume: row.Volume,
		})
	}
	if order == "desc" {
		slices.Reverse(candles)
	}
	return candles, nil
}

// LatestStockQuote fetches the latest stock quote pinned to the configured stock feed.
func (p *AlpacaProvider) LatestStockQuote(ctx context.Context, symbol string) (*marketdata.Quote, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	path := fmt.Sprintf("/v2/stocks/%s/quotes/latest", url.PathEscape(sym))
	var payload struct {
		Quote snapshotQuote `json:"quote"`
	}
	if err := p.getWithRetry(ctx, p.dataBaseURL, path, url.Values{"feed": {p.stockFeed}}, &payload); err != nil {
		return nil, err
	}
	mid := 0.0
	if payload.Quote.BidPrice > 0 && payload.Quote.AskPrice >= payload.Quote.BidPrice {
		mid = (payload.Quote.BidPrice + payload.Quote.AskPrice) / 2
	}
	return &marketdata.Quote{
		Symbol:    sym,
		Last:      mid,
		Bid:       payload.Quote.BidPrice,
		Ask:       payload.Quote.AskPrice,
		Timestamp: parseTimestamp(payload.Quote.Timestamp),
	}, nil
}

// LatestStockTrade fetches the latest stock trade pinned to the configured stock feed.
func (p *AlpacaProvider) LatestStockTrade(ctx context.Context, symbol string) (float64, time.Time, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	path := fmt.Sprintf("/v2/stocks/%s/trades/latest", url.PathEscape(sym))
	var payload struct {
		Trade snapshotTrade `json:"trade"`
	}
	if err := p.getWithRetry(ctx, p.dataBaseURL, path, url.Values{"feed": {p.stockFeed}}, &payload); err != nil {
		return 0, time.Time{}, err
	}
	return payload.Trade.Price, parseTimestamp(payload.Trade.Timestamp), nil
}

// LatestStockBar fetches the latest stock bar pinned to the configured stock feed.
func (p *AlpacaProvider) LatestStockBar(ctx context.Context, symbol string) (*marketdata.Candle, error) {
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	path := fmt.Sprintf("/v2/stocks/%s/bars/latest", url.PathEscape(sym))
	var payload struct {
		Bar barRow `json:"bar"`
	}
	if err := p.getWithRetry(ctx, p.dataBaseURL, path, url.Values{"feed": {p.stockFeed}}, &payload); err != nil {
		return nil, err
	}
	return &marketdata.Candle{
		Time:   parseTimestamp(payload.Bar.Timestamp),
		Open:   payload.Bar.Open,
		High:   payload.Bar.High,
		Low:    payload.Bar.Low,
		Close:  payload.Bar.Close,
		Volume: payload.Bar.Volume,
	}, nil
}

// LatestOptionQuotes fetches latest option quotes pinned to the configured options feed.
func (p *AlpacaProvider) LatestOptionQuotes(ctx context.Context, contractSymbols []string) (map[string]OptionQuote, error) {
	syms := normalizeSymbolsParam(contractSymbols)
	if syms == "" {
		return nil, fmt.Errorf("alpaca options quotes latest: at least one contract symbol is required")
	}
	var payload struct {
		Quotes map[string]snapshotQuote `json:"quotes"`
	}
	q := url.Values{
		"symbols": {syms},
		"feed":    {p.optionsFeed},
	}
	if err := p.getWithRetry(ctx, p.dataBaseURL, "/v1beta1/options/quotes/latest", q, &payload); err != nil {
		return nil, err
	}
	out := make(map[string]OptionQuote, len(payload.Quotes))
	for k, v := range payload.Quotes {
		out[strings.ToUpper(strings.TrimSpace(k))] = OptionQuote{
			Timestamp: parseTimestamp(v.Timestamp),
			Bid:       v.BidPrice,
			BidSize:   v.BidSize,
			Ask:       v.AskPrice,
			AskSize:   v.AskSize,
			Feed:      strings.ToLower(strings.TrimSpace(v.Feed)),
		}
	}
	return out, nil
}

// LatestOptionTrades fetches latest option trades pinned to the configured options feed.
func (p *AlpacaProvider) LatestOptionTrades(ctx context.Context, contractSymbols []string) (map[string]OptionTrade, error) {
	syms := normalizeSymbolsParam(contractSymbols)
	if syms == "" {
		return nil, fmt.Errorf("alpaca options trades latest: at least one contract symbol is required")
	}
	var payload struct {
		Trades map[string]snapshotTrade `json:"trades"`
	}
	q := url.Values{
		"symbols": {syms},
		"feed":    {p.optionsFeed},
	}
	if err := p.getWithRetry(ctx, p.dataBaseURL, "/v1beta1/options/trades/latest", q, &payload); err != nil {
		return nil, err
	}
	out := make(map[string]OptionTrade, len(payload.Trades))
	for k, v := range payload.Trades {
		out[strings.ToUpper(strings.TrimSpace(k))] = OptionTrade{
			Timestamp: parseTimestamp(v.Timestamp),
			Price:     v.Price,
			Size:      v.Size,
		}
	}
	return out, nil
}

// OptionBars fetches historical option bars. Alpaca rejects a feed query parameter on /v1beta1/options/bars
// (HTTP 400); on non-OPRA feeds, end is clamped via clampEnd to avoid HTTP 403 within the 15-minute window.
func (p *AlpacaProvider) OptionBars(ctx context.Context, contractSymbols []string, timeframe string, start, end time.Time, limit int) (map[string][]marketdata.Candle, error) {
	syms := normalizeSymbolsParam(contractSymbols)
	if syms == "" {
		return nil, fmt.Errorf("alpaca options bars: at least one contract symbol is required")
	}
	if limit <= 0 {
		limit = 100
	}
	q := url.Values{
		"symbols":   {syms},
		"timeframe": {timeframe},
		"limit":     {strconv.Itoa(limit)},
	}
	if !start.IsZero() {
		q.Set("start", start.UTC().Format(time.RFC3339))
	}
	if p.shouldClampOptionsHistory() {
		q.Set("end", p.clampEnd(end).Format(time.RFC3339))
	} else if !end.IsZero() {
		q.Set("end", end.UTC().Format(time.RFC3339))
	}
	var payload struct {
		Bars map[string][]barRow `json:"bars"`
	}
	if err := p.getWithRetry(ctx, p.dataBaseURL, "/v1beta1/options/bars", q, &payload); err != nil {
		return nil, err
	}
	out := make(map[string][]marketdata.Candle, len(payload.Bars))
	for k, rows := range payload.Bars {
		candles := make([]marketdata.Candle, 0, len(rows))
		for _, row := range rows {
			candles = append(candles, marketdata.Candle{
				Time:   parseTimestamp(row.Timestamp),
				Open:   row.Open,
				High:   row.High,
				Low:    row.Low,
				Close:  row.Close,
				Volume: row.Volume,
			})
		}
		out[strings.ToUpper(strings.TrimSpace(k))] = candles
	}
	return out, nil
}

// OptionTrades fetches historical option trades. Alpaca rejects a feed query parameter on /v1beta1/options/trades
// (HTTP 400); on non-OPRA feeds, end is clamped via clampEnd to avoid HTTP 403 within the 15-minute window.
func (p *AlpacaProvider) OptionTrades(ctx context.Context, contractSymbols []string, start, end time.Time, limit int) (map[string][]OptionTrade, error) {
	syms := normalizeSymbolsParam(contractSymbols)
	if syms == "" {
		return nil, fmt.Errorf("alpaca options trades: at least one contract symbol is required")
	}
	if limit <= 0 {
		limit = 100
	}
	q := url.Values{
		"symbols": {syms},
		"limit":   {strconv.Itoa(limit)},
	}
	if !start.IsZero() {
		q.Set("start", start.UTC().Format(time.RFC3339))
	}
	if p.shouldClampOptionsHistory() {
		q.Set("end", p.clampEnd(end).Format(time.RFC3339))
	} else if !end.IsZero() {
		q.Set("end", end.UTC().Format(time.RFC3339))
	}
	var payload struct {
		Trades map[string][]snapshotTrade `json:"trades"`
	}
	if err := p.getWithRetry(ctx, p.dataBaseURL, "/v1beta1/options/trades", q, &payload); err != nil {
		return nil, err
	}
	out := make(map[string][]OptionTrade, len(payload.Trades))
	for k, rows := range payload.Trades {
		trades := make([]OptionTrade, 0, len(rows))
		for _, row := range rows {
			trades = append(trades, OptionTrade{
				Timestamp: parseTimestamp(row.Timestamp),
				Price:     row.Price,
				Size:      row.Size,
			})
		}
		out[strings.ToUpper(strings.TrimSpace(k))] = trades
	}
	return out, nil
}

func normalizeSymbolsParam(symbols []string) string {
	cleaned := make([]string, 0, len(symbols))
	for _, s := range symbols {
		if v := strings.ToUpper(strings.TrimSpace(s)); v != "" {
			cleaned = append(cleaned, v)
		}
	}
	return strings.Join(cleaned, ",")
}

func (p *AlpacaProvider) getWithRetry(ctx context.Context, baseURL, path string, query url.Values, dst any) error {
	var lastErr error
	for attempt := 0; attempt <= p.maxRetries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(p.retryDelay * time.Duration(attempt)):
			}
		}
		retryable, err := p.getOnce(ctx, baseURL, path, query, dst)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable {
			return err
		}
	}
	return lastErr
}

func (p *AlpacaProvider) getOnce(ctx context.Context, baseURL, path string, query url.Values, dst any) (bool, error) {
	u := baseURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return false, fmt.Errorf("alpaca request build failed: %s", p.redactSecrets(err.Error()))
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("APCA-API-KEY-ID", p.apiKey)
	req.Header.Set("APCA-API-SECRET-KEY", p.apiSecret)

	resp, err := p.client.Do(req)
	if err != nil {
		return true, fmt.Errorf("alpaca request failed: %s", p.redactSecrets(err.Error()))
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		retryable := resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
		var apiErr struct {
			Message string `json:"message"`
			Code    int    `json:"code"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&apiErr)
		if apiErr.Message != "" {
			return retryable, fmt.Errorf("alpaca request failed (http %d): %s", resp.StatusCode, p.redactSecrets(apiErr.Message))
		}
		return retryable, fmt.Errorf("alpaca request failed: http %d", resp.StatusCode)
	}

	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return false, fmt.Errorf("alpaca decode failed: %s", p.redactSecrets(err.Error()))
	}
	return false, nil
}

func (p *AlpacaProvider) redactSecrets(s string) string {
	out := s
	if p.apiKey != "" {
		out = strings.ReplaceAll(out, p.apiKey, "<REDACTED>")
	}
	if p.apiSecret != "" {
		out = strings.ReplaceAll(out, p.apiSecret, "<REDACTED>")
	}
	return out
}

type stockSnapshotResponse struct {
	LatestTrade snapshotTrade `json:"latestTrade"`
	LatestQuote snapshotQuote `json:"latestQuote"`
	MinuteBar   barRow        `json:"minuteBar"`
	DailyBar    barRow        `json:"dailyBar"`
}

type stockBarsResponse struct {
	Bars map[string][]barRow `json:"bars"`
}

type barRow struct {
	Timestamp string  `json:"t"`
	Open      float64 `json:"o"`
	High      float64 `json:"h"`
	Low       float64 `json:"l"`
	Close     float64 `json:"c"`
	Volume    float64 `json:"v"`
}

type optionDailyBar struct {
	Timestamp string   `json:"t"`
	Volume    *float64 `json:"v"`
}

type snapshotTrade struct {
	Timestamp string  `json:"t"`
	Price     float64 `json:"p"`
	Size      int     `json:"s"`
}

type snapshotQuote struct {
	Timestamp string  `json:"t"`
	BidPrice  float64 `json:"bp"`
	BidSize   int     `json:"bs"`
	AskPrice  float64 `json:"ap"`
	AskSize   int     `json:"as"`
	Feed      string  `json:"feed,omitempty"`
}

type optionChainResponse struct {
	Snapshots     map[string]optionSnapshot `json:"snapshots"`
	NextPageToken string                    `json:"next_page_token"`
	RootSnapshots map[string]optionSnapshot `json:"-"`
}

func (r *optionChainResponse) UnmarshalJSON(data []byte) error {
	type alias optionChainResponse
	var withWrapper alias
	if err := json.Unmarshal(data, &withWrapper); err == nil && (len(withWrapper.Snapshots) > 0 || withWrapper.NextPageToken != "") {
		*r = optionChainResponse(withWrapper)
		return nil
	}
	var root map[string]optionSnapshot
	if err := json.Unmarshal(data, &root); err != nil {
		return err
	}
	r.RootSnapshots = root
	return nil
}

type optionSnapshot struct {
	LatestQuote            snapshotQuote   `json:"latestQuote"`
	LatestTrade            snapshotTrade   `json:"latestTrade"`
	DailyBar               *optionDailyBar `json:"dailyBar,omitempty"`
	Greeks                 greeks          `json:"greeks"`
	Day                    *optionDay      `json:"day,omitempty"`
	BidPrice               float64         `json:"bid_price"`
	AskPrice               float64         `json:"ask_price"`
	OpenInterest           *int            `json:"open_interest,omitempty"`
	OpenInterestAlt        *int            `json:"oi,omitempty"`
	OpenInterestDate       string          `json:"open_interest_date,omitempty"`
	Volume                 *int            `json:"volume,omitempty"`
	ImpliedVolatility      float64         `json:"impliedVolatility"`
	ImpliedVolatilitySnake float64         `json:"implied_volatility"`
	IV                     float64         `json:"iv"`
	Indicative             bool            `json:"indicative,omitempty"`
}

type optionDay struct {
	Volume *int   `json:"volume,omitempty"`
	Date   string `json:"date,omitempty"`
}

type greeks struct {
	Delta float64 `json:"delta"`
	Gamma float64 `json:"gamma"`
	Theta float64 `json:"theta"`
	Vega  float64 `json:"vega"`
	Rho   float64 `json:"rho"`
}

type optionContractsResponse struct {
	OptionContracts []optionContractMeta `json:"option_contracts"`
	NextPageToken   string               `json:"next_page_token"`
}

type optionContractMeta struct {
	ID               string                    `json:"id"`
	Symbol           string                    `json:"symbol"`
	Name             string                    `json:"name"`
	Status           string                    `json:"status"`
	RootSymbol       string                    `json:"root_symbol"`
	UnderlyingSymbol string                    `json:"underlying_symbol"`
	ExpirationDate   string                    `json:"expiration_date"`
	Type             string                    `json:"type"`
	Style            string                    `json:"style"`
	StrikePrice      string                    `json:"strike_price"`
	Multiplier       string                    `json:"multiplier"`
	Size             string                    `json:"size"`
	OpenInterest     *string                   `json:"open_interest"`
	OpenInterestDate string                    `json:"open_interest_date"`
	ClosePrice       *string                   `json:"close_price"`
	ClosePriceDate   string                    `json:"close_price_date"`
	PPIND            *bool                     `json:"ppind"`
	Tradable         *bool                     `json:"tradable"`
	Deliverables     []optionsdata.Deliverable `json:"deliverables,omitempty"`
}

func normalizeTimeframe(resolution string) string {
	switch strings.ToLower(strings.TrimSpace(resolution)) {
	case "1m", "1min":
		return "1Min"
	case "5m", "5min":
		return "5Min"
	case "15m", "15min":
		return "15Min"
	case "30m", "30min":
		return "30Min"
	case "1h", "60m":
		return "1Hour"
	default:
		return "1Min"
	}
}

func parseTimestamp(v string) time.Time {
	if v == "" {
		return time.Time{}
	}
	layouts := []string{time.RFC3339Nano, time.RFC3339}
	for _, layout := range layouts {
		ts, err := time.Parse(layout, v)
		if err == nil {
			return ts
		}
	}
	return time.Time{}
}

func parseOptionSymbol(symbol string) (time.Time, float64, string, error) {
	symbol = strings.ToUpper(strings.TrimSpace(symbol))
	for i := 0; i < len(symbol); i++ {
		if i+15 > len(symbol) {
			break
		}
		datePart := symbol[i : i+6]
		typePart := symbol[i+6 : i+7]
		strikePart := symbol[i+7 : i+15]
		if _, err := time.Parse("060102", datePart); err != nil {
			continue
		}
		if typePart != "C" && typePart != "P" {
			continue
		}
		rawStrike, err := strconv.Atoi(strikePart)
		if err != nil {
			continue
		}
		expiration, _ := time.Parse("060102", datePart)
		optionType := "call"
		if typePart == "P" {
			optionType = "put"
		}
		return expiration, float64(rawStrike) / 1000.0, optionType, nil
	}
	return time.Time{}, 0, "", fmt.Errorf("unrecognized option symbol %q", symbol)
}

func defaultString(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func firstPositive(values ...float64) float64 {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}
