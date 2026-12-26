package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/earnings"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/packet"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/risk"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

const (
	DefaultExitPlan          = "Manual close 1 trading session prior to expiration at 15:30 ET (or 12:30 ET on early-close days). Do NOT hold the short leg into expiration."
	DefaultAssignmentWarning = "Short leg carries early assignment risk (especially deep ITM or ahead of ex-dividend dates) and pin risk near expiration. Defined-risk spread limits max loss only when both legs remain open; manual execution only."
)

// Options configures a deterministic read-only multi-symbol scan.
type Options struct {
	Symbols        []string
	SymbolMeta     map[string]config.WatchlistEntry
	Provider       autodata.Provider
	Cfg            *config.Config
	ProfileMeta    *config.ProfileMeta
	AsOf           time.Time
	Direction      string // "both" | "call" | "put"
	TopN           int
	Concurrency    int
	SymbolTimeout  time.Duration
	StrictQuotes   bool
	Shortlist      bool
	AccountState   *risk.AccountState
	ExposureEvents []risk.ExposureEvent
	// Optional live CLI source paths: when set on an unpinned live scan, exposure is reloaded
	// at the final publication cutoff so fills appended during the scan are not missed.
	AccountStatePath string
	LedgerPath       string
	Earnings         earnings.Provider
}

// ForecastMetrics holds validated out-of-sample metrics or explicit null unverified status.
type ForecastMetrics struct {
	Validated               bool     `json:"validated"`
	Status                  string   `json:"status"` // "UNVERIFIED" | "VALIDATED"
	ProbPositiveNetPnL      *float64 `json:"prob_positive_net_pnl"`
	ExpectedNetPnLUSD       *float64 `json:"expected_net_pnl_usd"`
	ExpectedNetReturnOnRisk *float64 `json:"expected_net_return_on_risk"`
	Note                    string   `json:"note"`
}

// ScanCandidate is a single evaluated vertical debit spread in the scan output.
type ScanCandidate struct {
	Symbol                    string             `json:"symbol"`
	Bucket                    string             `json:"decision_bucket"` // "QUALIFIED" | "RESEARCH_ONLY" | "REJECTED"
	Strategy                  string             `json:"strategy"`
	SpreadLabel               string             `json:"spread_label"`
	Expiration                string             `json:"expiration"`
	DTE                       int                `json:"dte"`
	LongContractID            string             `json:"long_contract_id"`
	ShortContractID           string             `json:"short_contract_id"`
	LongStrike                float64            `json:"long_strike"`
	ShortStrike               float64            `json:"short_strike"`
	WidthUSD                  float64            `json:"width_usd"`
	QuoteSource               string             `json:"quote_source"`
	QuoteFeed                 string             `json:"quote_feed,omitempty"`
	RequestedFeed             string             `json:"requested_feed,omitempty"`
	QuoteFeedProvenance       string             `json:"quote_feed_provenance,omitempty"`
	LongQuoteTimestamp        string             `json:"long_quote_timestamp,omitempty"`
	ShortQuoteTimestamp       string             `json:"short_quote_timestamp,omitempty"`
	QuoteAgeSeconds           *float64           `json:"quote_age_seconds,omitempty"`
	LegSkewSeconds            *float64           `json:"leg_skew_seconds,omitempty"`
	ConservativeEntryDebit    float64            `json:"conservative_entry_debit"`
	MidpointDebit             float64            `json:"midpoint_debit"`
	ConservativeExitCredit    float64            `json:"conservative_exit_credit"`
	UncloseableQuote          bool               `json:"uncloseable_quote"`
	UncloseableReason         string             `json:"uncloseable_reason,omitempty"`
	GrossMaxRiskUSD           float64            `json:"gross_max_risk_usd"`
	GrossMaxProfitUSD         float64            `json:"gross_max_profit_usd"`
	ExpiryBreakeven           float64            `json:"expiry_breakeven"`
	EntryFeesUSD              float64            `json:"entry_fees_usd"`
	ExitFeesUSD               float64            `json:"exit_fees_usd"`
	SlippageUSD               float64            `json:"slippage_usd"`
	TotalCostsUSD             float64            `json:"total_costs_usd"`
	AllInRiskUSD              float64            `json:"all_in_risk_usd"`
	CombinedSpreadFrictionUSD float64            `json:"combined_spread_friction_usd"`
	CombinedSpreadFrictionPct float64            `json:"combined_spread_friction_pct"`
	CostsKnown                bool               `json:"costs_known"`
	NetScenarios              []risk.NetScenario `json:"net_scenarios,omitempty"`
	ExitPlan                  string             `json:"exit_plan"`
	AssignmentExposure        string             `json:"assignment_exposure"`
	HeuristicScore            float64            `json:"heuristic_score"`
	HeuristicScoreDisclaimer  string             `json:"heuristic_score_disclaimer"`
	Forecast                  ForecastMetrics    `json:"forecast"`
	ReasonCodes               []string           `json:"reason_codes,omitempty"`
	AllInRiskCents            int64              `json:"-"`
	LongStrikeMilli           int64              `json:"-"`
	ShortStrikeMilli          int64              `json:"-"`
}

// SymbolCoverage records completeness and session readiness per requested symbol.
type SymbolCoverage struct {
	Symbol               string   `json:"symbol"`
	AssetClass           string   `json:"asset_class,omitempty"`
	Complete             bool     `json:"complete"`
	ChainCoverage        string   `json:"chain_coverage"`
	ChainPartial         bool     `json:"chain_partial,omitempty"`
	ChainPartialReason   string   `json:"chain_partial_reason,omitempty"`
	PacketSHA256         string   `json:"packet_sha256,omitempty"`
	Session              string   `json:"session"`
	DataFreshness        string   `json:"data_freshness"`
	EarningsKnown        bool     `json:"earnings_known"`
	EarningsSoon         bool     `json:"earnings_soon"`
	EarningsExempt       bool     `json:"earnings_exempt,omitempty"`
	EarningsExemptReason string   `json:"earnings_exempt_reason,omitempty"`
	Error                string   `json:"error,omitempty"`
	ReasonCodes          []string `json:"reason_codes,omitempty"`
}

// CoverageSummary discloses partial or missing coverage so no global winner is selected blindly.
type CoverageSummary struct {
	SymbolsRequested  int              `json:"symbols_requested"`
	SymbolsComplete   int              `json:"symbols_complete"`
	SymbolsIncomplete int              `json:"symbols_incomplete"`
	Complete          bool             `json:"complete"`
	PerSymbolStatus   []SymbolCoverage `json:"per_symbol_status"`
	Warnings          []string         `json:"warnings,omitempty"`
}

// ScanCounts aggregates exact candidate counts across buckets.
type ScanCounts struct {
	CandidatesEvaluated int `json:"candidates_evaluated"`
	Qualified           int `json:"qualified"`
	ResearchOnly        int `json:"research_only"`
	Rejected            int `json:"rejected"`
}

// ShortlistCandidate is a Stage 1 non-executable candidate whose only remaining gate is INDICATIVE_QUOTE.
type ShortlistCandidate struct {
	Rank                   int      `json:"rank"`
	Symbol                 string   `json:"symbol"`
	Strategy               string   `json:"strategy"`
	SpreadLabel            string   `json:"spread_label"`
	Expiration             string   `json:"expiration"`
	DTE                    int      `json:"dte"`
	LongContractID         string   `json:"long_contract_id"`
	ShortContractID        string   `json:"short_contract_id"`
	LongStrike             float64  `json:"long_strike"`
	ShortStrike            float64  `json:"short_strike"`
	WidthUSD               float64  `json:"width_usd"`
	QuoteSource            string   `json:"quote_source"`
	RequestedFeed          string   `json:"requested_feed,omitempty"`
	ReturnedFeed           string   `json:"returned_feed,omitempty"`
	QuoteFeedProvenance    string   `json:"quote_feed_provenance,omitempty"`
	ConservativeEntryDebit float64  `json:"conservative_entry_debit"`
	MidpointDebit          float64  `json:"midpoint_debit"`
	AllInRiskUSD           float64  `json:"all_in_risk_usd"`
	HeuristicScore         float64  `json:"heuristic_score"`
	RemainingReasons       []string `json:"remaining_reasons"`
	Verdict                string   `json:"verdict"`
	Executable             bool     `json:"executable"`
	LiveReady              bool     `json:"live_ready"`
	Stage2Verification     []string `json:"stage2_verification"`

	allInRiskCents            int64
	combinedSpreadFrictionPct float64
	longStrikeMilli           int64
	shortStrikeMilli          int64
}

// Truncation records rows omitted by --top. Shortlist entries overlap rejected.
type Truncation struct {
	Top     int            `json:"top"`
	Omitted map[string]int `json:"omitted"`
}

// ScanReport is the deterministic, read-only output of options-scout scan.
type ScanReport struct {
	AsOf                       string                `json:"as_of"`
	Profile                    string                `json:"profile,omitempty"`
	ProfileDisclaimer          string                `json:"profile_disclaimer,omitempty"`
	Decision                   strategies.Decision   `json:"decision"`
	WaitReason                 string                `json:"wait_reason,omitempty"`
	Direction                  string                `json:"direction"`
	DTEMin                     int                   `json:"dte_min"`
	DTEMax                     int                   `json:"dte_max"`
	MaxRiskPerTrade            float64               `json:"max_risk_per_trade_usd"`
	PreferredRisk              float64               `json:"preferred_risk_usd,omitempty"`
	ShortlistMode              bool                  `json:"shortlist_mode,omitempty"`
	Stage                      string                `json:"stage,omitempty"`
	Executable                 *bool                 `json:"executable,omitempty"`
	LiveReady                  *bool                 `json:"live_ready,omitempty"`
	Stage2VerificationRequired bool                  `json:"stage2_verification_required,omitempty"`
	Shortlist                  []ShortlistCandidate  `json:"shortlist,omitempty"`
	Coverage                   CoverageSummary       `json:"coverage"`
	Truncation                 *Truncation           `json:"truncation,omitempty"`
	Counts                     ScanCounts            `json:"counts"`
	Exposure                   risk.ExposureSnapshot `json:"exposure_summary"`
	Qualified                  []ScanCandidate       `json:"qualified"`
	ResearchOnly               []ScanCandidate       `json:"research_only"`
	Rejected                   []ScanCandidate       `json:"rejected"`
	DataGaps                   []string              `json:"data_gaps,omitempty"`
}

// Run executes a bounded-concurrency, deterministic, read-only debit spread scan.
func Run(ctx context.Context, opts Options) (ScanReport, error) {
	cfg := opts.Cfg
	if cfg == nil {
		cfg = config.Default()
	}
	asOf := opts.AsOf
	var startProviderTime time.Time
	if asOf.IsZero() {
		if opts.Provider != nil {
			if clock, err := opts.Provider.MarketClock(); err == nil && clock != nil && !clock.Timestamp.IsZero() {
				asOf = clock.Timestamp
				startProviderTime = clock.Timestamp
			}
		}
	}
	if asOf.IsZero() {
		asOf = time.Now()
	}

	dir := strings.ToLower(strings.TrimSpace(opts.Direction))
	if dir == "" {
		dir = "both"
	}
	switch dir {
	case "both", "call", "calls", "put", "puts":
	default:
		return ScanReport{}, fmt.Errorf("invalid direction %q (expected both, call, or put)", opts.Direction)
	}

	dteMin := cfg.Filters.MinDTEDebit
	dteMax := cfg.Filters.MaxDTEDebit
	if dteMax <= 0 {
		dteMax = 21
	}

	symbols := normalizeSymbols(opts.Symbols)
	concurrency := opts.Concurrency
	if concurrency < 1 {
		concurrency = 1
	}
	if concurrency > 16 {
		concurrency = 16
	}
	symTimeout := opts.SymbolTimeout
	if symTimeout <= 0 {
		symTimeout = 20 * time.Second
	}

	report := ScanReport{
		AsOf:            asOf.Format(time.RFC3339Nano),
		Decision:        strategies.DecisionWait,
		Direction:       dir,
		DTEMin:          dteMin,
		DTEMax:          dteMax,
		MaxRiskPerTrade: cfg.Account.MaxRiskPerTrade,
		PreferredRisk:   cfg.Account.PreferredRiskPerTrade,
		Qualified:       []ScanCandidate{},
		ResearchOnly:    []ScanCandidate{},
		Rejected:        []ScanCandidate{},
	}
	if opts.ProfileMeta != nil {
		report.Profile = opts.ProfileMeta.Name
		report.ProfileDisclaimer = opts.ProfileMeta.Disclaimer
	}
	if opts.Shortlist {
		nonExecutable := false
		nonLiveReady := false
		report.ShortlistMode = true
		report.Stage = "STAGE1_SHORTLIST"
		report.Executable = &nonExecutable
		report.LiveReady = &nonLiveReady
		report.Stage2VerificationRequired = true
	}

	// Enforce account exposure limits BEFORE ranking.
	exposure := risk.ComputeExposure(opts.AccountState, opts.ExposureEvents, asOf)
	report.Exposure = exposure
	limitCheck := risk.BuildDailyLimitCheck(exposure, cfg.Account)
	preRankErr := error(nil)
	if !exposure.StateValid {
		preRankErr = fmt.Errorf("%s", exposure.ReasonCode)
	} else {
		preRankErr = limitCheck.CanAcceptNewTrade()
	}

	type symResult struct {
		evaluatedAt    time.Time
		hasBuilt       bool
		built          autodata.BuildResult
		in             autodata.BuildInput
		earningsPassed bool
		cov            SymbolCoverage
		candidates     []ScanCandidate
		shortlist      []ShortlistCandidate
		dataGaps       []string
	}
	results := make([]symResult, len(symbols))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup

	rp, isReplay := opts.Provider.(*replay.ReplayProvider)

	// For live scans without an explicit --as-of, let BuildAutoPacket resolve the provider
	// clock per symbol (quote/chain timestamps advance during a long scan; pinning the
	// scan-start time here misclassifies fresh data as FUTURE_OPTION_QUOTE / INCOMPLETE).
	// Replay and explicit --as-of scans stay pinned to the resolved as-of.
	buildAsOf := asOf
	if opts.AsOf.IsZero() && !isReplay {
		buildAsOf = time.Time{}
	}

	for idx, sym := range symbols {
		wg.Add(1)
		go func(i int, symbol string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results[i] = symResult{
					cov: SymbolCoverage{Symbol: symbol, Complete: false, ChainCoverage: "CANCELLED", Error: ctx.Err().Error()},
				}
				return
			}
			defer func() { <-sem }()

			symCtx, cancel := context.WithTimeout(ctx, symTimeout)
			defer cancel()

			in := autodata.BuildInput{
				Symbol:       symbol,
				MaxRisk:      cfg.Account.MaxRiskPerTrade,
				DTEMin:       dteMin,
				DTEMax:       dteMax,
				AsOf:         buildAsOf,
				Direction:    dir,
				TopN:         0, // Never truncate before final evaluation/sorting!
				StrictQuotes: opts.StrictQuotes,
			}

			metaEntry, hasMeta := lookupSymbolMeta(opts.SymbolMeta, symbol)
			assetClass := strings.ToLower(strings.TrimSpace(metaEntry.AssetClass))
			isExempt := hasMeta && metaEntry.IsEarningsExempt()
			exemptReason := ""
			if isExempt {
				exemptReason = metaEntry.EarningsExemptReason()
			}

			var gaps []string
			if isExempt {
				ek := true
				in.EarningsKnown = &ek
				in.EventSource = "WATCHLIST_EARNINGS_EXEMPT"
				in.EarningsSoon = false
				in.NextEarningsDate = ""
				in.EarningsExempt = true
				in.EarningsExemptReason = exemptReason
			} else if isReplay {
				if ef, err := rp.EventCoverage(symbol); err == nil && ef != nil {
					ek := ef.EarningsKnown
					in.EarningsKnown = &ek
					in.EarningsSoon = ef.EarningsSoon
					in.NextEarningsDate = ef.NextEarningsDate
					in.EventSource = ef.Source
				} else if cfg.Filters.RejectUnmodeledEarnings {
					gaps = append(gaps, fmt.Sprintf("%s: earnings event coverage unknown (no events/%s.json)", symbol, symbol))
				}
			} else if opts.Earnings != nil {
				cov, cerr := opts.Earnings.EarningsCoverage(symCtx, symbol, asOf)
				switch {
				case cerr != nil:
					ek := false
					in.EarningsKnown = &ek
					gaps = append(gaps, fmt.Sprintf("%s: earnings coverage unavailable (%v)", symbol, cerr))
				case cov.Unavailable || !cov.Known:
					ek := false
					in.EarningsKnown = &ek
					reason := cov.Reason
					if reason == "" {
						reason = "UNKNOWN_EARNINGS_COVERAGE"
					}
					gaps = append(gaps, fmt.Sprintf("%s: earnings coverage unavailable (%s)", symbol, reason))
				default:
					ek := true
					in.EarningsKnown = &ek
					in.EarningsSoon = cov.EarningsSoon
					in.NextEarningsDate = cov.NextEarningsDate
					in.EventSource = cov.Source
				}
			} else if cfg.Filters.RejectUnmodeledEarnings {
				gaps = append(gaps, fmt.Sprintf("%s: live earnings event feed not configured", symbol))
			}

			type buildOutcome struct {
				built autodata.BuildResult
				err   error
			}
			ch := make(chan buildOutcome, 1)
			go func() {
				b, berr := autodata.BuildAutoPacket(opts.Provider, cfg, in)
				ch <- buildOutcome{built: b, err: berr}
			}()
			var (
				built autodata.BuildResult
				err   error
			)
			select {
			case out := <-ch:
				built, err = out.built, out.err
			case <-symCtx.Done():
				results[i] = symResult{
					cov: SymbolCoverage{
						Symbol:               symbol,
						AssetClass:           assetClass,
						Complete:             false,
						ChainCoverage:        "TIMEOUT",
						EarningsExempt:       isExempt,
						EarningsExemptReason: exemptReason,
						Error:                symCtx.Err().Error(),
						ReasonCodes:          []string{"SYMBOL_TIMEOUT"},
					},
					dataGaps: append(gaps, fmt.Sprintf("%s: symbol scan timed out after %s", symbol, symTimeout)),
				}
				return
			}
			if err != nil {
				results[i] = symResult{
					cov: SymbolCoverage{
						Symbol:               symbol,
						AssetClass:           assetClass,
						Complete:             false,
						ChainCoverage:        "ERROR",
						EarningsExempt:       isExempt,
						EarningsExemptReason: exemptReason,
						Error:                err.Error(),
						ReasonCodes:          []string{"PROVIDER_ERROR"},
					},
					dataGaps: gaps,
				}
				return
			}

			// Use the same readiness blockers in symbol diagnostics and per-pair
			// decisions. Scan never opts into premarket planning.
			sessionBlockedReasons := built.Readiness.Reasons
			if built.Readiness.Clock.Session == autodata.SessionPremarket {
				sessionBlockedReasons = append(sessionBlockedReasons, "WAIT_FOR_MARKET_OPEN")
			}

			packetSHA := ""
			if encoded, merr := json.MarshalIndent(built.Packet, "", "  "); merr == nil {
				packetSHA = packet.SHA256(encoded)
			}

			complete := !built.EvaluationAborted && built.Readiness.OptionChainsLoaded && !built.ChainPartial && built.Readiness.HasQuote
			workerFreshness := string(built.Readiness.Clock.DataFreshness)
			if !built.Readiness.HasQuote {
				workerFreshness = string(autodata.FreshnessIncomplete)
			}
			cov := SymbolCoverage{
				Symbol:               symbol,
				AssetClass:           assetClass,
				Complete:             complete,
				ChainCoverage:        built.ChainCoverage,
				ChainPartial:         built.ChainPartial,
				ChainPartialReason:   built.ChainPartialReason,
				PacketSHA256:         packetSHA,
				Session:              string(built.Readiness.Clock.Session),
				DataFreshness:        workerFreshness,
				EarningsKnown:        in.EarningsKnown != nil && *in.EarningsKnown,
				EarningsSoon:         in.EarningsSoon,
				EarningsExempt:       isExempt,
				EarningsExemptReason: exemptReason,
				ReasonCodes:          uniqueStrings(append(built.ReasonCodes, sessionBlockedReasons...)),
			}
			if built.ChainPartial {
				gaps = append(gaps, fmt.Sprintf("%s: partial option chain (%s)", symbol, built.ChainPartialReason))
			}

			earningsPassed := isExempt || !cfg.Filters.RejectUnmodeledEarnings || (in.EarningsKnown != nil && *in.EarningsKnown && !in.EarningsSoon)
			symbolShortlistEligible := opts.Shortlist && complete && len(sessionBlockedReasons) == 0 && earningsPassed

			var cands []ScanCandidate
			var shortlist []ShortlistCandidate
			for _, ev := range built.Evaluations {
				sc := toScanCandidate(ev, sessionBlockedReasons, built.ChainPartial, exposure, limitCheck)
				cands = append(cands, sc)
				if symbolShortlistEligible && isShortlistEligibleEvaluation(ev) {
					shortlist = append(shortlist, toShortlistCandidate(ev))
				}
			}

			results[i] = symResult{
				evaluatedAt:    built.Readiness.Clock.Now,
				hasBuilt:       true,
				built:          built,
				in:             in,
				earningsPassed: earningsPassed,
				cov:            cov,
				candidates:     cands,
				shortlist:      shortlist,
				dataGaps:       gaps,
			}
		}(idx, sym)
	}
	wg.Wait()

	// A live unpinned scan is published at ONE verified completion cutoff. A failed,
	// zero or regressing final clock fails closed; every row is then re-gated against
	// that cutoff and the final account/exposure snapshot before publication.
	finalSession := ""
	clockUnavailable := false
	exchangeDateChanged := false
	var finalClock *autodata.ClockInfo
	if buildAsOf.IsZero() {
		maxTrusted := startProviderTime
		for _, r := range results {
			if r.hasBuilt && r.built.Readiness.Clock.UsedProviderClock && !r.built.Readiness.Clock.Now.IsZero() {
				if r.built.Readiness.Clock.Now.After(maxTrusted) {
					maxTrusted = r.built.Readiness.Clock.Now
				}
			}
		}
		if opts.Provider == nil {
			clockUnavailable = true
		} else if clock, err := opts.Provider.MarketClock(); err != nil || clock == nil || clock.Timestamp.IsZero() || (!maxTrusted.IsZero() && clock.Timestamp.Before(maxTrusted)) {
			clockUnavailable = true
		} else {
			finalClock = clock
			asOf = clock.Timestamp
			finalSession = string(autodata.ClassifySessionAt(asOf, clock))
			if finalSession == string(autodata.SessionUnknown) {
				clockUnavailable = true
			}
			ny := optionsdata.ExchangeLocation()
			finalDate := asOf.In(ny).Format(time.DateOnly)
			for _, r := range results {
				if r.hasBuilt && r.built.Readiness.Clock.UsedProviderClock && !r.built.Readiness.Clock.Now.IsZero() &&
					r.built.Readiness.Clock.Now.In(ny).Format(time.DateOnly) != finalDate {
					// A worker crossed an exchange-date boundary during publication.
					clockUnavailable = true
					exchangeDateChanged = true
				}
			}
		}
		if clockUnavailable {
			finalSession = string(autodata.SessionUnknown)
			if !maxTrusted.IsZero() {
				asOf = maxTrusted
			} else {
				asOf = time.Time{}
			}
		}

		// Reload account/ledger files at the publication cutoff when the CLI supplied
		// paths, so a fill appended during the scan cannot be missed. Unreadable
		// sources fail closed instead of silently becoming zero exposure.
		reloaded := true
		tradeDate := ""
		if !asOf.IsZero() {
			tradeDate = asOf.In(optionsdata.ExchangeLocation()).Format("2006-01-02")
		}
		statePath := strings.TrimSpace(opts.AccountStatePath)
		ledgerPath := strings.TrimSpace(opts.LedgerPath)
		if statePath != "" {
			st, err := risk.LoadAccountState(statePath)
			if err != nil {
				reloaded = false
				exposure = risk.ExposureSnapshot{StateValid: false, ReasonCode: "ACCOUNT_STATE_RELOAD_FAILED", LedgerSource: statePath, TradeDate: tradeDate}
			} else {
				opts.AccountState = st
			}
		}
		if ledgerPath != "" {
			evs, err := risk.LoadExposureEvents(ledgerPath)
			if err != nil {
				reloaded = false
				exposure = risk.ExposureSnapshot{StateValid: false, ReasonCode: "EXPOSURE_LEDGER_RELOAD_FAILED", LedgerSource: ledgerPath, TradeDate: tradeDate}
			} else {
				opts.ExposureEvents = evs
			}
		}
		if asOf.IsZero() {
			exposure = risk.ExposureSnapshot{StateValid: false, ReasonCode: "MARKET_CLOCK_UNAVAILABLE", TradeDate: ""}
			reloaded = false
		} else if reloaded {
			exposure = risk.ComputeExposure(opts.AccountState, opts.ExposureEvents, asOf)
		}
		limitCheck = risk.BuildDailyLimitCheck(exposure, cfg.Account)
		report.Exposure = exposure
		if asOf.IsZero() {
			report.AsOf = ""
		} else {
			report.AsOf = asOf.Format(time.RFC3339Nano)
		}
		preRankErr = nil
		switch {
		case !exposure.StateValid:
			preRankErr = fmt.Errorf("%s", exposure.ReasonCode)
		case clockUnavailable:
			preRankErr = fmt.Errorf("MARKET_CLOCK_UNAVAILABLE")
		default:
			preRankErr = limitCheck.CanAcceptNewTrade()
		}
	}

	// Rebuild live rows from captured pair evidence at the publication cutoff so every
	// time-dependent gate, exposure reason, bucket and shortlist decision shares one
	// cutoff and one final exposure snapshot.
	if buildAsOf.IsZero() {
		var closeOverride *time.Time
		if !clockUnavailable && finalClock != nil && !finalClock.NextClose.IsZero() {
			nc := finalClock.NextClose
			closeOverride = &nc
		}
		for idx := range results {
			r := &results[idx]
			if !r.hasBuilt {
				if clockUnavailable {
					r.cov.ReasonCodes = uniqueStrings(append(r.cov.ReasonCodes, "MARKET_CLOCK_UNAVAILABLE"))
					if exchangeDateChanged {
						r.cov.ReasonCodes = uniqueStrings(append(r.cov.ReasonCodes, "EXCHANGE_DATE_CHANGED"))
					}
				}
				continue
			}
			var blocks []string
			for _, code := range r.built.Readiness.Reasons {
				switch code {
				case "MARKET_CLOCK_UNAVAILABLE", "WAIT_FOR_MARKET_OPEN", "PREMARKET_SESSION", "STALE_DATA", "UNDERLYING_SNAPSHOT_INCOMPLETE":
					continue
				}
				blocks = append(blocks, code)
			}
			if clockUnavailable {
				blocks = append(blocks, "MARKET_CLOCK_UNAVAILABLE")
				if exchangeDateChanged {
					blocks = append(blocks, "EXCHANGE_DATE_CHANGED")
				}
			} else {
				switch autodata.MarketSession(finalSession) {
				case autodata.SessionClosed, autodata.SessionAfterHours:
					blocks = append(blocks, "WAIT_FOR_MARKET_OPEN")
				case autodata.SessionPremarket:
					blocks = append(blocks, "PREMARKET_SESSION", "WAIT_FOR_MARKET_OPEN")
				case autodata.SessionUnknown:
					blocks = append(blocks, "MARKET_CLOCK_UNAVAILABLE")
				}
			}
			freshness := autodata.FreshnessAt(r.built.Readiness.Clock.QuoteTimestamp, asOf)
			if !r.built.Readiness.HasQuote {
				// A fresh timestamp with a missing/invalid price is still an incomplete
				// underlying snapshot; never re-derive it as FRESH.
				freshness = autodata.FreshnessIncomplete
			}
			switch freshness {
			case autodata.FreshnessStale:
				blocks = append(blocks, "STALE_DATA")
			case autodata.FreshnessIncomplete:
				blocks = append(blocks, "UNDERLYING_SNAPSHOT_INCOMPLETE")
			}
			rowClose := closeOverride
			if r.built.TrustedClose != nil && !asOf.IsZero() {
				ny := optionsdata.ExchangeLocation()
				if r.built.TrustedClose.In(ny).Format(time.DateOnly) == asOf.In(ny).Format(time.DateOnly) {
					// Only adopt a worker close that is present, same-day, and never later
					// than an already tighter publication close.
					if rowClose == nil ||
						rowClose.In(ny).Format(time.DateOnly) != asOf.In(ny).Format(time.DateOnly) ||
						r.built.TrustedClose.Before(*rowClose) {
						c := *r.built.TrustedClose
						rowClose = &c
					}
				}
			}
			complete := !clockUnavailable && !r.built.EvaluationAborted && r.built.Readiness.OptionChainsLoaded && !r.built.ChainPartial && r.built.Readiness.HasQuote
			rowSession := finalSession
			if r.built.EvaluationAborted || clockUnavailable {
				rowSession = string(autodata.SessionUnknown)
			}
			if r.built.EvaluationAborted {
				block := "MARKET_CLOCK_UNAVAILABLE"
				if hasReason(r.built.ReasonCodes, "EXCHANGE_DATE_CHANGED") {
					block = "EXCHANGE_DATE_CHANGED"
				}
				blocks = append(blocks, block)
			}
			symShortlistEligible := opts.Shortlist && complete && len(blocks) == 0 && r.earningsPassed
			var cands []ScanCandidate
			var shortlist []ShortlistCandidate
			for _, ev := range r.built.Evaluations {
				rev := autodata.ReevaluateAt(ev, r.in, cfg, asOf, rowClose)
				sc := toScanCandidate(rev, blocks, r.built.ChainPartial, exposure, limitCheck)
				cands = append(cands, sc)
				if symShortlistEligible && isShortlistEligibleEvaluation(rev) {
					shortlist = append(shortlist, toShortlistCandidate(rev))
				}
			}
			r.candidates = cands
			r.shortlist = shortlist
			r.cov.Complete = complete
			r.cov.Session = rowSession
			r.cov.DataFreshness = string(freshness)
			// Worker-time clock/session/freshness codes are re-derived at the
			// publication cutoff above; keep only publication-current codes.
			pubReasons := make([]string, 0, len(r.built.ReasonCodes))
			for _, code := range r.built.ReasonCodes {
				switch code {
				case "MARKET_CLOCK_UNAVAILABLE", "WAIT_FOR_MARKET_OPEN", "PREMARKET_SESSION", "STALE_DATA", "UNDERLYING_SNAPSHOT_INCOMPLETE", "EXCHANGE_DATE_CHANGED":
					continue
				}
				pubReasons = append(pubReasons, code)
			}
			r.cov.ReasonCodes = uniqueStrings(append(pubReasons, blocks...))
		}
	}

	// Sort per-symbol coverage deterministically.
	sort.Slice(results, func(i, j int) bool {
		return results[i].cov.Symbol < results[j].cov.Symbol
	})

	var allResearch, allRejected, allQualified []ScanCandidate
	var allShortlist []ShortlistCandidate
	for _, r := range results {
		report.Coverage.SymbolsRequested++
		if r.cov.Complete {
			report.Coverage.SymbolsComplete++
		} else {
			report.Coverage.SymbolsIncomplete++
			report.Coverage.Warnings = append(report.Coverage.Warnings,
				fmt.Sprintf("%s coverage incomplete (chain=%s partial=%t err=%s)", r.cov.Symbol, r.cov.ChainCoverage, r.cov.ChainPartial, r.cov.Error))
		}
		report.Coverage.PerSymbolStatus = append(report.Coverage.PerSymbolStatus, r.cov)
		report.DataGaps = append(report.DataGaps, r.dataGaps...)

		for _, c := range r.candidates {
			switch c.Bucket {
			case "QUALIFIED":
				allQualified = append(allQualified, c)
			case "RESEARCH_ONLY":
				allResearch = append(allResearch, c)
			default:
				allRejected = append(allRejected, c)
			}
		}
		if opts.Shortlist && len(r.shortlist) > 0 {
			allShortlist = append(allShortlist, r.shortlist...)
		}
	}
	report.Coverage.Complete = report.Coverage.SymbolsRequested > 0 && report.Coverage.SymbolsIncomplete == 0
	if !report.Coverage.Complete {
		report.DataGaps = append(report.DataGaps, "incomplete scan coverage: global winner cannot be promoted without disclosing coverage gaps")
	}
	report.DataGaps = append(report.DataGaps, "no validated out-of-sample historical option-quote forecast attached: all forecast metrics remain null/UNVERIFIED and decision stays WAIT")
	report.DataGaps = uniqueStrings(report.DataGaps)

	// Live exposure, AsOf and preRankErr were rebuilt from the final cutoff above and
	// already assigned to the report; pinned/replay scans keep the initial gate.
	if clockUnavailable {
		report.WaitReason = "market clock unavailable or regressed at publication cutoff"
	} else if preRankErr != nil {
		report.WaitReason = fmt.Sprintf("exposure gate blocked trading: %s", preRankErr.Error())
	}
	postCheck := risk.BuildDailyLimitCheck(exposure, cfg.Account)
	filteredQualified := make([]ScanCandidate, 0, len(allQualified))
	for _, c := range allQualified {
		dir := "CALL"
		if c.Strategy == "PUT_DEBIT_SPREAD" {
			dir = "PUT"
		}
		if !exposure.StateValid {
			c.Bucket = "REJECTED"
			c.ReasonCodes = uniqueStrings(append(c.ReasonCodes, exposure.ReasonCode))
			allRejected = append(allRejected, c)
			continue
		}
		if err := postCheck.CheckCents(c.AllInRiskCents, dir); err != nil {
			code := strings.SplitN(err.Error(), ":", 2)[0]
			c.Bucket = "REJECTED"
			c.ReasonCodes = uniqueStrings(append(c.ReasonCodes, code))
			allRejected = append(allRejected, c)
			continue
		}
		filteredQualified = append(filteredQualified, c)
	}
	allQualified = filteredQualified

	filteredResearch := make([]ScanCandidate, 0, len(allResearch))
	for _, c := range allResearch {
		dir := "CALL"
		if c.Strategy == "PUT_DEBIT_SPREAD" {
			dir = "PUT"
		}
		if !exposure.StateValid {
			c.Bucket = "REJECTED"
			c.ReasonCodes = uniqueStrings(append(c.ReasonCodes, exposure.ReasonCode))
			allRejected = append(allRejected, c)
			continue
		}
		if err := postCheck.CheckCents(c.AllInRiskCents, dir); err != nil {
			code := strings.SplitN(err.Error(), ":", 2)[0]
			c.Bucket = "REJECTED"
			c.ReasonCodes = uniqueStrings(append(c.ReasonCodes, code))
			allRejected = append(allRejected, c)
			continue
		}
		filteredResearch = append(filteredResearch, c)
	}
	allResearch = filteredResearch

	sortScanCandidates(allQualified)
	sortScanCandidates(allResearch)
	sortScanCandidates(allRejected)

	report.Counts = ScanCounts{
		CandidatesEvaluated: len(allQualified) + len(allResearch) + len(allRejected),
		Qualified:           len(allQualified),
		ResearchOnly:        len(allResearch),
		Rejected:            len(allRejected),
	}

	// Count the shortlist separately because it overlaps the rejected bucket.
	shortlistTotal := 0
	report.Qualified = applyTop(allQualified, opts.TopN)
	report.ResearchOnly = applyTop(allResearch, opts.TopN)
	report.Rejected = applyTop(allRejected, opts.TopN)

	if opts.Shortlist && preRankErr == nil && exposure.StateValid && len(allShortlist) > 0 {
		filteredShortlist := make([]ShortlistCandidate, 0, len(allShortlist))
		for _, item := range allShortlist {
			dir := "CALL"
			if item.Strategy == "PUT_DEBIT_SPREAD" {
				dir = "PUT"
			}
			if err := postCheck.CheckCents(item.allInRiskCents, dir); err != nil {
				continue
			}
			filteredShortlist = append(filteredShortlist, item)
		}
		sortShortlistCandidates(filteredShortlist)
		shortlistTotal = len(filteredShortlist)
		if opts.TopN > 0 && len(filteredShortlist) > opts.TopN {
			filteredShortlist = filteredShortlist[:opts.TopN]
		}
		for i := range filteredShortlist {
			filteredShortlist[i].Rank = i + 1
			filteredShortlist[i].Executable = false
			filteredShortlist[i].LiveReady = false
		}
		report.Shortlist = filteredShortlist
	}

	if opts.TopN > 0 {
		omitted := map[string]int{}
		for name, count := range map[string]int{
			"qualified":     report.Counts.Qualified - len(report.Qualified),
			"research_only": report.Counts.ResearchOnly - len(report.ResearchOnly),
			"rejected":      report.Counts.Rejected - len(report.Rejected),
			"shortlist":     shortlistTotal - len(report.Shortlist),
		} {
			if count > 0 {
				omitted[name] = count
			}
		}
		if len(omitted) > 0 {
			report.Truncation = &Truncation{Top: opts.TopN, Omitted: omitted}
		}
	}

	// Never promote a trade to qualified without validated out-of-sample forecast evidence.
	report.Decision = strategies.DecisionWait
	if report.WaitReason == "" {
		switch {
		case len(allResearch) == 0:
			report.WaitReason = "no candidates passed hard risk/data/liquidity gates"
		case !report.Coverage.Complete:
			report.WaitReason = "incomplete coverage and unverified out-of-sample forecast"
		default:
			report.WaitReason = "research-only candidates available; out-of-sample forecast validation is UNVERIFIED — defaulting to WAIT"
		}
	}

	return report, nil
}

func toScanCandidate(ev autodata.CandidateEvaluation, sessionBlocks []string, chainPartial bool, exposure risk.ExposureSnapshot, limitCheck risk.DailyLimitCheck) ScanCandidate {
	direction := "CALL"
	if ev.Candidate.StrategyHint == "PUT_DEBIT_SPREAD" {
		direction = "PUT"
	}

	reasons := append([]string(nil), ev.Reasons...)
	if chainPartial {
		reasons = append(reasons, "PARTIAL_OPTION_CHAIN")
	}
	reasons = append(reasons, sessionBlocks...)
	if !exposure.StateValid {
		reasons = append(reasons, exposure.ReasonCode)
	}

	sc := ScanCandidate{
		Symbol:                   ev.Symbol,
		Strategy:                 string(ev.Candidate.StrategyHint),
		SpreadLabel:              ev.SpreadLabel,
		Expiration:               ev.Candidate.Expiration,
		DTE:                      ev.DTE,
		LongContractID:           ev.LongContractID,
		ShortContractID:          ev.ShortContractID,
		LongStrike:               ev.Candidate.LongLegStrike,
		ShortStrike:              ev.Candidate.ShortLegStrike,
		QuoteSource:              ev.QuoteSource,
		QuoteFeed:                ev.QuoteFeed,
		RequestedFeed:            ev.RequestedFeed,
		QuoteFeedProvenance:      ev.QuoteFeedProvenance,
		LongQuoteTimestamp:       ev.Candidate.LongQuoteTimestamp,
		ShortQuoteTimestamp:      ev.Candidate.ShortQuoteTimestamp,
		QuoteAgeSeconds:          ev.QuoteAgeSec,
		LegSkewSeconds:           ev.LegSkewSec,
		ExitPlan:                 DefaultExitPlan,
		AssignmentExposure:       DefaultAssignmentWarning,
		HeuristicScore:           ev.Score,
		HeuristicScoreDisclaimer: "Heuristic ranking score only — NOT a probability or validated odds.",
		Forecast: ForecastMetrics{
			Validated:               false,
			Status:                  "UNVERIFIED",
			ProbPositiveNetPnL:      nil,
			ExpectedNetPnLUSD:       nil,
			ExpectedNetReturnOnRisk: nil,
			Note:                    "No validated out-of-sample forecast using historical exit quotes.",
		},
		LongStrikeMilli:  ev.LongStrikeMilli,
		ShortStrikeMilli: ev.ShortStrikeMilli,
	}

	if ev.Pricing != nil {
		sc.WidthUSD = ev.Pricing.SpreadWidthUSD
		sc.ConservativeEntryDebit = ev.Pricing.ConservativeEntryDebit
		sc.MidpointDebit = ev.Pricing.MidpointDebit
		sc.ConservativeExitCredit = ev.Pricing.ConservativeExitCredit
		sc.UncloseableQuote = ev.Pricing.UncloseableQuote
		sc.UncloseableReason = ev.Pricing.UncloseableReason
		sc.GrossMaxRiskUSD = ev.Pricing.GrossMaxRiskUSD
		sc.GrossMaxProfitUSD = ev.Pricing.GrossMaxProfitUSD
		sc.ExpiryBreakeven = ev.Pricing.ExpiryBreakeven
		sc.EntryFeesUSD = ev.Pricing.Fees.EntryFeesUSD
		sc.ExitFeesUSD = ev.Pricing.Fees.ExitFeesUSD
		sc.SlippageUSD = ev.Pricing.Fees.TotalSlippageUSD
		sc.TotalCostsUSD = ev.Pricing.Fees.TotalCostsUSD
		sc.AllInRiskUSD = ev.Pricing.AllInRiskUSD
		sc.CombinedSpreadFrictionUSD = ev.Pricing.CombinedSpreadFrictionUSD
		sc.CombinedSpreadFrictionPct = ev.Pricing.CombinedSpreadFrictionPct
		sc.CostsKnown = ev.Pricing.Fees.Known
		sc.NetScenarios = ev.Pricing.NetScenarios
		sc.AllInRiskCents = ev.Pricing.AllInRiskCents

		if exposure.StateValid {
			if err := limitCheck.CheckCents(ev.Pricing.AllInRiskCents, direction); err != nil {
				code := strings.SplitN(err.Error(), ":", 2)[0]
				reasons = append(reasons, code)
			}
		}
	}

	sc.ReasonCodes = uniqueStrings(reasons)
	if len(sc.ReasonCodes) == 0 && ev.Passed {
		sc.Bucket = "RESEARCH_ONLY"
		sc.ReasonCodes = []string{"FORECAST_UNVERIFIED"}
	} else {
		sc.Bucket = "REJECTED"
	}
	return sc
}

func lookupSymbolMeta(meta map[string]config.WatchlistEntry, symbol string) (config.WatchlistEntry, bool) {
	if len(meta) == 0 {
		return config.WatchlistEntry{}, false
	}
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	if e, ok := meta[sym]; ok {
		return e, true
	}
	for k, v := range meta {
		if strings.ToUpper(strings.TrimSpace(k)) == sym {
			return v, true
		}
	}
	return config.WatchlistEntry{}, false
}

func isShortlistEligibleEvaluation(ev autodata.CandidateEvaluation) bool {
	if ev.Pricing == nil || ev.Passed {
		return false
	}
	if len(ev.Reasons) != 1 || ev.Reasons[0] != "INDICATIVE_QUOTE" {
		return false
	}
	return true
}

func toShortlistCandidate(ev autodata.CandidateEvaluation) ShortlistCandidate {
	return ShortlistCandidate{
		Symbol:                    ev.Symbol,
		Strategy:                  string(ev.Candidate.StrategyHint),
		SpreadLabel:               ev.SpreadLabel,
		Expiration:                ev.Candidate.Expiration,
		DTE:                       ev.DTE,
		LongContractID:            ev.LongContractID,
		ShortContractID:           ev.ShortContractID,
		LongStrike:                ev.Candidate.LongLegStrike,
		ShortStrike:               ev.Candidate.ShortLegStrike,
		WidthUSD:                  ev.Pricing.SpreadWidthUSD,
		QuoteSource:               ev.QuoteSource,
		RequestedFeed:             ev.RequestedFeed,
		ReturnedFeed:              ev.QuoteFeed,
		QuoteFeedProvenance:       ev.QuoteFeedProvenance,
		ConservativeEntryDebit:    ev.Pricing.ConservativeEntryDebit,
		MidpointDebit:             ev.Pricing.MidpointDebit,
		AllInRiskUSD:              ev.Pricing.AllInRiskUSD,
		HeuristicScore:            ev.Score,
		RemainingReasons:          []string{"INDICATIVE_QUOTE"},
		Verdict:                   "STAGE1_SHORTLIST_ONLY",
		Executable:                false,
		LiveReady:                 false,
		Stage2Verification:        []string{"VERIFY_LIVE_OPRA_QUOTES_AND_SIZES", "VERIFY_ACCOUNT_AND_EXPOSURE"},
		allInRiskCents:            ev.Pricing.AllInRiskCents,
		combinedSpreadFrictionPct: ev.Pricing.CombinedSpreadFrictionPct,
		longStrikeMilli:           ev.LongStrikeMilli,
		shortStrikeMilli:          ev.ShortStrikeMilli,
	}
}

func sortShortlistCandidates(items []ShortlistCandidate) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.HeuristicScore != b.HeuristicScore {
			return a.HeuristicScore > b.HeuristicScore
		}
		if a.allInRiskCents != b.allInRiskCents {
			return a.allInRiskCents < b.allInRiskCents
		}
		if a.combinedSpreadFrictionPct != b.combinedSpreadFrictionPct {
			return a.combinedSpreadFrictionPct < b.combinedSpreadFrictionPct
		}
		if a.Symbol != b.Symbol {
			return a.Symbol < b.Symbol
		}
		if a.Expiration != b.Expiration {
			return a.Expiration < b.Expiration
		}
		if a.Strategy != b.Strategy {
			return a.Strategy < b.Strategy
		}
		if a.longStrikeMilli != b.longStrikeMilli {
			return a.longStrikeMilli < b.longStrikeMilli
		}
		if a.shortStrikeMilli != b.shortStrikeMilli {
			return a.shortStrikeMilli < b.shortStrikeMilli
		}
		if a.LongContractID != b.LongContractID {
			return a.LongContractID < b.LongContractID
		}
		return a.ShortContractID < b.ShortContractID
	})
}

func sortScanCandidates(items []ScanCandidate) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.HeuristicScore != b.HeuristicScore {
			return a.HeuristicScore > b.HeuristicScore
		}
		if a.AllInRiskCents != b.AllInRiskCents {
			return a.AllInRiskCents < b.AllInRiskCents
		}
		if a.CombinedSpreadFrictionPct != b.CombinedSpreadFrictionPct {
			return a.CombinedSpreadFrictionPct < b.CombinedSpreadFrictionPct
		}
		if a.Symbol != b.Symbol {
			return a.Symbol < b.Symbol
		}
		if a.Expiration != b.Expiration {
			return a.Expiration < b.Expiration
		}
		if a.Strategy != b.Strategy {
			return a.Strategy < b.Strategy
		}
		if a.LongStrikeMilli != b.LongStrikeMilli {
			return a.LongStrikeMilli < b.LongStrikeMilli
		}
		if a.ShortStrikeMilli != b.ShortStrikeMilli {
			return a.ShortStrikeMilli < b.ShortStrikeMilli
		}
		if a.LongContractID != b.LongContractID {
			return a.LongContractID < b.LongContractID
		}
		return a.ShortContractID < b.ShortContractID
	})
}

func applyTop(items []ScanCandidate, topN int) []ScanCandidate {
	if len(items) == 0 {
		return []ScanCandidate{}
	}
	if topN <= 0 || len(items) <= topN {
		return items
	}
	return items[:topN]
}

func normalizeSymbols(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		u := strings.ToUpper(strings.TrimSpace(s))
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func hasReason(codes []string, target string) bool {
	for _, c := range codes {
		if c == target {
			return true
		}
	}
	return false
}

// RenderMarkdown produces a concise, human-readable scan report disclosing counts, coverage, costs,
// exit plans, assignment risk, and exact rejection reasons even when zero candidates qualify.
func RenderMarkdown(r ScanReport) string {
	var sb strings.Builder
	sb.WriteString("# Options Scout — Small-Account Debit Spread Scan\n\n")
	sb.WriteString(fmt.Sprintf("- **As-of:** `%s`\n", r.AsOf))
	sb.WriteString(fmt.Sprintf("- **Decision:** `%s`\n", r.Decision))
	if r.WaitReason != "" {
		sb.WriteString(fmt.Sprintf("- **Reason:** %s\n", r.WaitReason))
	}
	if r.Profile != "" {
		sb.WriteString(fmt.Sprintf("- **Profile:** `%s` (%s)\n", r.Profile, r.ProfileDisclaimer))
	}
	sb.WriteString(fmt.Sprintf("- **Window / Direction / Max Risk:** `%d-%d DTE` | `%s` | `$%.2f` (preferred `$%.2f`)\n",
		r.DTEMin, r.DTEMax, r.Direction, r.MaxRiskPerTrade, r.PreferredRisk))
	sb.WriteString(fmt.Sprintf("- **Coverage:** %d/%d complete (`complete=%t`)\n",
		r.Coverage.SymbolsComplete, r.Coverage.SymbolsRequested, r.Coverage.Complete))
	sb.WriteString(fmt.Sprintf("- **Counts:** evaluated=%d | qualified=%d | research_only=%d | rejected=%d\n",
		r.Counts.CandidatesEvaluated, r.Counts.Qualified, r.Counts.ResearchOnly, r.Counts.Rejected))
	if r.Truncation != nil {
		sb.WriteString(fmt.Sprintf("- `--top %d` limits each list. Counts include all evaluated candidates. Omitted rows", r.Truncation.Top))
		for _, name := range []string{"qualified", "research_only", "rejected", "shortlist"} {
			if n := r.Truncation.Omitted[name]; n > 0 {
				fmt.Fprintf(&sb, " %s=%d", name, n)
			}
		}
		sb.WriteString("\n")
	}
	sb.WriteString(fmt.Sprintf("- **Exposure:** valid=%t mode=`%s` day=$%.2f open=$%.2f positions=%d\n\n",
		r.Exposure.StateValid, r.Exposure.StateMode, r.Exposure.CurrentDayRiskUSD, r.Exposure.CurrentOpenRiskUSD, r.Exposure.CurrentOpenPositions))

	if len(r.Coverage.PerSymbolStatus) > 0 {
		sb.WriteString("## Per-Symbol Coverage\n\n")
		for _, st := range r.Coverage.PerSymbolStatus {
			reasons := st.ReasonCodes
			omitted := 0
			if len(reasons) > 8 {
				omitted = len(reasons) - 8
				reasons = reasons[:8]
			}
			reasonText := "none"
			if len(reasons) > 0 {
				reasonText = strings.Join(reasons, "`, `")
			}
			extra := ""
			if omitted > 0 {
				extra = fmt.Sprintf(" (+%d more)", omitted)
			}
			sb.WriteString(fmt.Sprintf("- **%s**: complete=%t session=`%s` freshness=`%s` chain=`%s` reasons=`%s`%s\n",
				st.Symbol, st.Complete, st.Session, st.DataFreshness, st.ChainCoverage, reasonText, extra))
			if st.ChainPartialReason != "" {
				sb.WriteString(fmt.Sprintf("  - chain_partial_reason: %s\n", st.ChainPartialReason))
			}
			if st.Error != "" {
				sb.WriteString(fmt.Sprintf("  - error: %s\n", st.Error))
			}
		}
		sb.WriteString("\n")
	}
	if len(r.Qualified) > 0 {
		sb.WriteString("## Qualified Candidates\n\n")
		for _, c := range r.Qualified {
			renderCandidateMD(&sb, c)
		}
	}
	if r.ShortlistMode {
		sb.WriteString("## Stage 1 Shortlist — Non-Executable (Stage 2 Verification Required)\n\n")
		sb.WriteString("> Shortlist entries are NOT executable (`executable=false`, `live_ready=false`) and require Stage 2 live verification of OPRA quotes, sizes, and account exposure.\n\n")
		if len(r.Shortlist) == 0 {
			sb.WriteString("- No indicative-only candidates eligible for Stage 1 shortlist.\n\n")
		} else {
			for _, s := range r.Shortlist {
				returnedFeed := s.ReturnedFeed
				if returnedFeed == "" {
					returnedFeed = "unverified"
				}
				requestedFeed := s.RequestedFeed
				if requestedFeed == "" {
					requestedFeed = "unknown"
				}
				provenance := s.QuoteFeedProvenance
				if provenance == "" {
					provenance = "UNVERIFIED"
				}
				sb.WriteString(fmt.Sprintf("### #%d %s %s (`%s`)\n", s.Rank, s.Symbol, s.SpreadLabel, s.Verdict))
				sb.WriteString(fmt.Sprintf("- Contracts: Long `%s` / Short `%s` | Exp `%s` (%d DTE)\n", s.LongContractID, s.ShortContractID, s.Expiration, s.DTE))
				sb.WriteString(fmt.Sprintf("- Status: `executable=%t` | `live_ready=%t` | Remaining reasons: `%s`\n", s.Executable, s.LiveReady, strings.Join(s.RemainingReasons, "`, `")))
				sb.WriteString(fmt.Sprintf("- Quote source: `%s` | Requested feed: `%s` | Returned feed: `%s` | Provenance: `%s`\n", s.QuoteSource, requestedFeed, returnedFeed, provenance))
				sb.WriteString(fmt.Sprintf("- Entry debit: `$%s` (conservative) | Midpoint: `$%s` | All-in risk: `$%.2f` | Heuristic score: `%.2f`\n",
					formatPricePrecision(s.ConservativeEntryDebit), formatPricePrecision(s.MidpointDebit), s.AllInRiskUSD, s.HeuristicScore))
				sb.WriteString(fmt.Sprintf("- Stage 2 verification required: `%s`\n\n", strings.Join(s.Stage2Verification, "`, `")))
			}
		}
	}
	if len(r.ResearchOnly) > 0 {
		sb.WriteString("## Research-Only Candidates (Forecast Unverified)\n\n")
		for _, c := range r.ResearchOnly {
			renderCandidateMD(&sb, c)
		}
	}
	if len(r.Rejected) > 0 {
		sb.WriteString("## Rejected Candidates\n\n")
		for _, c := range r.Rejected {
			renderCandidateMD(&sb, c)
		}
	}
	if len(r.DataGaps) > 0 {
		sb.WriteString("## Data Gaps & Disclosures\n\n")
		for _, g := range r.DataGaps {
			sb.WriteString(fmt.Sprintf("- %s\n", g))
		}
	}
	return sb.String()
}

func formatPricePrecision(v float64) string {
	s3 := fmt.Sprintf("%.3f", v)
	if strings.HasSuffix(s3, "0") {
		return fmt.Sprintf("%.2f", v)
	}
	return s3
}

func renderCandidateMD(sb *strings.Builder, c ScanCandidate) {
	sb.WriteString(fmt.Sprintf("### %s %s (`%s`)\n", c.Symbol, c.SpreadLabel, c.Bucket))
	sb.WriteString(fmt.Sprintf("- Contracts: Long `%s` / Short `%s` | Exp `%s` (%d DTE)\n", c.LongContractID, c.ShortContractID, c.Expiration, c.DTE))
	quoteAge := "unknown"
	if c.QuoteAgeSeconds != nil {
		quoteAge = fmt.Sprintf("%.0fs", *c.QuoteAgeSeconds)
	}
	feed := c.QuoteFeed
	if feed == "" {
		feed = "unverified"
	}
	requestedFeed := c.RequestedFeed
	if requestedFeed == "" {
		requestedFeed = "unknown"
	}
	provenance := c.QuoteFeedProvenance
	if provenance == "" {
		provenance = "UNVERIFIED"
	}
	sb.WriteString(fmt.Sprintf("- Quote source: `%s` | Requested feed: `%s` | Returned feed: `%s` | Provenance: `%s` | Age: `%s`\n", c.QuoteSource, requestedFeed, feed, provenance, quoteAge))
	sb.WriteString(fmt.Sprintf("- Entry debit: `$%s` (conservative ask-bid) | Midpoint (info only): `$%s` | Exit credit: `$%s`\n",
		formatPricePrecision(c.ConservativeEntryDebit), formatPricePrecision(c.MidpointDebit), formatPricePrecision(c.ConservativeExitCredit)))
	sb.WriteString(fmt.Sprintf("- Combined spread friction: `$%.2f` (%.2f%%)\n",
		c.CombinedSpreadFrictionUSD, c.CombinedSpreadFrictionPct*100))
	sb.WriteString(fmt.Sprintf("- Gross risk: `$%.2f` | Gross max gain: `$%.2f` | Expiry breakeven: `$%.2f` | Costs: `$%.2f` | All-in risk: `$%.2f`\n",
		c.GrossMaxRiskUSD, c.GrossMaxProfitUSD, c.ExpiryBreakeven, c.TotalCostsUSD, c.AllInRiskUSD))
	if len(c.NetScenarios) > 0 {
		parts := make([]string, 0, len(c.NetScenarios))
		for _, ns := range c.NetScenarios {
			parts = append(parts, fmt.Sprintf("%s: $%.2f net ($%.2f gross)", ns.Label, ns.NetPnLUSD, ns.GrossPnLUSD))
		}
		sb.WriteString(fmt.Sprintf("- Net scenarios: %s\n", strings.Join(parts, "; ")))
	}
	sb.WriteString(fmt.Sprintf("- Reasons: `%s`\n", strings.Join(c.ReasonCodes, "`, `")))
	sb.WriteString(fmt.Sprintf("- Exit plan: %s\n", c.ExitPlan))
	sb.WriteString(fmt.Sprintf("- Assignment exposure: %s\n\n", c.AssignmentExposure))
}
