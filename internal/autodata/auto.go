package autodata

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/features"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/packet"
	"github.com/davidmiguel22573/options-scout/internal/risk"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

type BuildInput struct {
	Symbol               string
	MaxRisk              float64
	DTEMin               int
	DTEMax               int
	AsOf                 time.Time
	Direction            string // "both" | "call" | "put"
	TopN                 int    // 0 means keep all evaluated passing candidates
	StrictQuotes         bool   // require quote timestamps, non-stale, non-skewed, sizes, known volume/OI
	EarningsKnown        *bool
	EarningsSoon         bool
	NextEarningsDate     string
	EventSource          string
	EarningsExempt       bool
	EarningsExemptReason string
}

// CandidateEvaluation captures full evaluation telemetry for both passed and rejected spread pairs.
type CandidateEvaluation struct {
	Symbol              string                   `json:"symbol"`
	Candidate           packet.OptionCandidate   `json:"candidate"`
	SpreadLabel         string                   `json:"spread_label"`
	DTE                 int                      `json:"dte"`
	LongContractID      string                   `json:"long_contract_id"`
	ShortContractID     string                   `json:"short_contract_id"`
	QuoteSource         string                   `json:"quote_source"`
	QuoteFeed           string                   `json:"quote_feed,omitempty"`
	RequestedFeed       string                   `json:"requested_feed,omitempty"`
	QuoteFeedProvenance string                   `json:"quote_feed_provenance,omitempty"`
	QuoteAgeSec         *float64                 `json:"quote_age_seconds,omitempty"`
	LegSkewSec          *float64                 `json:"leg_skew_seconds,omitempty"`
	Pricing             *risk.DebitSpreadPricing `json:"pricing,omitempty"`
	Passed              bool                     `json:"passed"`
	Reasons             []string                 `json:"reasons,omitempty"`
	Score               float64                  `json:"score"`
	LongStrikeMilli     int64                    `json:"-"`
	ShortStrikeMilli    int64                    `json:"-"`

	// Unexported capture of the original pair evidence so live scans can rerun
	// time-dependent gates against a later publication cutoff.
	longContract    optionsdata.Contract
	shortContract   optionsdata.Contract
	underlyingPrice float64
}

type BuildResult struct {
	Packet             packet.Packet
	ReasonCodes        []string
	Fatal              bool
	EvaluationAborted  bool
	WaitReason         string
	Readiness          Readiness
	Evaluations        []CandidateEvaluation
	ChainPartial       bool
	ChainPartialReason string
	ChainCoverage      string
	ChainPagesFetched  int
	ChainFilter        *ChainFilter
	TrustedClose       *time.Time
}

func BuildAutoPacket(provider Provider, cfg *config.Config, in BuildInput) (BuildResult, error) {
	if cfg == nil {
		cfg = config.Default()
	}
	symbol := strings.ToUpper(strings.TrimSpace(in.Symbol))
	now := in.AsOf
	if now.IsZero() {
		now = time.Now()
	}

	setup := packet.Setup{
		SetupType:         packet.SetupUnknown,
		EarningsKnown:     in.EarningsKnown,
		EarningsSoon:      in.EarningsSoon,
		NextEarningsDate:  in.NextEarningsDate,
		MajorNews:         "UNKNOWN_NEWS_STATUS",
		ConfirmationNotes: "UNKNOWN_EARNINGS_STATUS; UNKNOWN_NEWS_STATUS",
	}
	if in.EarningsExempt {
		setup.ConfirmationNotes = fmt.Sprintf("EARNINGS_EXEMPT (reason=%s source=%s); UNKNOWN_NEWS_STATUS", in.EarningsExemptReason, in.EventSource)
	} else if in.EarningsKnown != nil && *in.EarningsKnown {
		if in.EarningsSoon {
			setup.ConfirmationNotes = fmt.Sprintf("EARNINGS_SOON (%s); UNKNOWN_NEWS_STATUS", in.NextEarningsDate)
		} else {
			setup.ConfirmationNotes = fmt.Sprintf("EARNINGS_CLEAR (next=%s source=%s); UNKNOWN_NEWS_STATUS", in.NextEarningsDate, in.EventSource)
		}
	}

	result := BuildResult{
		Packet: packet.Packet{
			Symbol:         symbol,
			Timestamp:      now.Format(time.RFC3339Nano),
			AccountMaxRisk: in.MaxRisk,
			TradeWindow:    chooseTradeWindow(in.DTEMin, in.DTEMax),
			DTEMin:         in.DTEMin,
			DTEMax:         in.DTEMax,
			Goal:           chooseGoal(in.DTEMax),
			Underlying: packet.Underlying{
				PremarketDirection: "UNKNOWN",
				SPYDirection:       "UNKNOWN",
				QQQDirection:       "UNKNOWN",
			},
			Setup: setup,
		},
		ReasonCodes: []string{
			"AUTO_PACKET",
			"DATA_PROVIDER_" + strings.ToUpper(provider.Name()),
		},
		ChainCoverage: "UNKNOWN",
	}

	quote, err := provider.Quote(symbol)
	if err != nil {
		return result, fmt.Errorf("auto-packet: load quote for %s: %w", symbol, err)
	}
	var quoteTS *time.Time
	if quote != nil {
		quoteTS = &quote.Timestamp
	}
	result.Readiness.Clock = resolveMarketClock(provider, quoteTS, in.AsOf)
	if in.AsOf.IsZero() && !result.Readiness.Clock.Now.IsZero() {
		now = result.Readiness.Clock.Now
		result.Packet.Timestamp = now.Format(time.RFC3339Nano)
	}
	if quote == nil || quote.Last <= 0 {
		result.Fatal = true
		result.WaitReason = "underlying snapshot incomplete"
		result.Readiness.HasQuote = false
		return finalizeBuildResult(addReason(result, "UNDERLYING_SNAPSHOT_INCOMPLETE")), nil
	}
	result.Readiness.HasQuote = true
	daily, err := provider.DailyCandles(symbol, 60)
	if err != nil {
		return result, fmt.Errorf("auto-packet: load daily candles for %s: %w", symbol, err)
	}
	intraday, err := provider.IntradayCandles(symbol, "1m", 390)
	if err != nil {
		return result, fmt.Errorf("auto-packet: load intraday candles for %s: %w", symbol, err)
	}
	spy := loadBenchmark(provider, "SPY")
	qqq := loadBenchmark(provider, "QQQ")
	var chain *optionsdata.Chain
	if fp, ok := provider.(ChainFilterProvider); ok {
		filter := ChainFilterForDTE(now, in.DTEMin, in.DTEMax)
		if filter.ExpirationDateGTE != "" || filter.ExpirationDateLTE != "" {
			fCopy := filter
			result.ChainFilter = &fCopy
			chain, err = fp.ChainFiltered(symbol, filter)
		} else {
			chain, err = provider.Chain(symbol)
		}
	} else {
		chain, err = provider.Chain(symbol)
	}
	// Apply a single evaluation clock to both legs, the underlying and the packet.
	// A caller-supplied replay time stays fixed even during a slow fetch.
	var closeOverride *time.Time
	if in.AsOf.IsZero() {
		before := result.Readiness.Clock
		after := resolveMarketClock(provider, quoteTS)
		recordFetchedChain := func() {
			if err == nil && chain != nil && len(chain.Contracts) > 0 {
				result.Readiness.OptionChainsLoaded = true
				result.ChainPartial = chain.Partial
				result.ChainPartialReason = chain.PartialReason
				result.ChainPagesFetched = chain.PagesFetched
				if chain.CoverageStatus != "" {
					result.ChainCoverage = chain.CoverageStatus
				} else if chain.Partial {
					result.ChainCoverage = "PARTIAL"
				} else {
					result.ChainCoverage = "COMPLETE"
				}
			}
		}
		if !after.UsedProviderClock || (before.UsedProviderClock && after.Now.Before(before.Now)) {
			// A local fallback cannot confirm that a previously open session
			// is still trading (especially on an unscheduled close).
			recordFetchedChain()
			after.Session = SessionUnknown
			after.IsMarketOpen = false
			after.NextOpenTime, after.NextCloseTime = nil, nil
			result.Readiness.Clock = after
			result.Fatal = true
			result.EvaluationAborted = true
			result.WaitReason = "market clock unavailable or regressed during chain fetch"
			result = addReason(addReason(result, "MARKET_CLOCK_UNAVAILABLE"), "COMPUTATION_SKIPPED_CLOCK_UNAVAILABLE")
			return finalizeBuildResult(result), nil
		}
		ny := optionsdata.ExchangeLocation()
		if before.UsedProviderClock && before.Now.In(ny).Format(time.DateOnly) != after.Now.In(ny).Format(time.DateOnly) {
			// Date-bounded acquisition may already have used the wrong exchange date.
			recordFetchedChain()
			after.Session = SessionUnknown
			after.IsMarketOpen = false
			result.Readiness.Clock = after
			result.Fatal = true
			result.EvaluationAborted = true
			result.WaitReason = "exchange date changed during chain fetch"
			result = addReason(addReason(result, "EXCHANGE_DATE_CHANGED"), "COMPUTATION_SKIPPED_CLOCK_UNAVAILABLE")
			return finalizeBuildResult(result), nil
		}
		if before.UsedProviderClock && after.UsedProviderClock && before.NextCloseTime != nil && after.NextCloseTime != nil {
			beforeDate := before.NextCloseTime.In(ny).Format(time.DateOnly)
			afterDate := after.Now.In(ny).Format(time.DateOnly)
			afterCloseDate := after.NextCloseTime.In(ny).Format(time.DateOnly)
			if beforeDate == afterDate && afterCloseDate != afterDate {
				// Retain the trusted same-session close (e.g. an early-close day) when the
				// provider has rolled NextClose to the following session.
				closeOverride = before.NextCloseTime
			} else {
				closeOverride = after.NextCloseTime
			}
		} else if before.UsedProviderClock && after.NextCloseTime != nil {
			closeOverride = after.NextCloseTime
		} else if before.UsedProviderClock && before.NextCloseTime != nil {
			closeOverride = before.NextCloseTime
		} else if after.UsedProviderClock && after.NextCloseTime != nil {
			// A host-fallback pre-chain clock never supplies a trusted close; only the
			// post-chain provider clock may.
			closeOverride = after.NextCloseTime
		}
		result.Readiness.Clock = after
		now = after.Now
		result.Packet.Timestamp = now.Format(time.RFC3339Nano)
	} else if result.Readiness.Clock.UsedProviderClock && result.Readiness.Clock.NextCloseTime != nil {
		closeOverride = result.Readiness.Clock.NextCloseTime
	}
	if closeOverride != nil {
		c := *closeOverride
		result.TrustedClose = &c
	}
	result.Readiness.HasFreshData = result.Readiness.Clock.DataFreshness == FreshnessFresh
	switch result.Readiness.Clock.DataFreshness {
	case FreshnessStale:
		result.ReasonCodes = append(result.ReasonCodes, "STALE_DATA")
	case FreshnessIncomplete:
		result.ReasonCodes = append(result.ReasonCodes, "UNDERLYING_SNAPSHOT_INCOMPLETE")
	}

	daily = barsThrough(daily, now)
	intraday = barsThrough(intraday, now)
	regularIntraday := regularSessionCandles(intraday, result.Readiness.Clock.Now)
	result.ReasonCodes = append(result.ReasonCodes, "UNDERLYING_SNAPSHOT_LOADED")

	result.Packet.Underlying.CurrentPrice = quote.Last
	result.Packet.Underlying.DayHigh = currentDayHigh(quote.Last, daily, intraday)
	result.Packet.Underlying.DayLow = currentDayLow(quote.Last, daily, intraday)
	result.Packet.Underlying.MajorSupport = majorSupport(quote.Last, daily)
	result.Packet.Underlying.MajorResistance = majorResistance(quote.Last, daily)
	result.Packet.Underlying.RelativeVolume = relativeVolume(quote.Volume, quote.RelVolume, daily, intraday)
	result.Packet.Underlying.PremarketDirection = premarketDirection(daily, intraday)
	result.Packet.Underlying.SPYDirection = spy.direction(now)
	result.Packet.Underlying.QQQDirection = qqq.direction(now)

	vwap := features.CalculateVWAP(regularIntraday)
	if vwap.VWAP > 0 {
		above := vwap.AboveVWAP
		result.Packet.Underlying.VWAP = vwap.VWAP
		result.Packet.Underlying.AboveVWAP = &above
		result.Readiness.VWAPAvailable = true
	} else {
		result.ReasonCodes = append(result.ReasonCodes, "VWAP_UNKNOWN")
	}

	openingRange := features.OpeningRange(regularIntraday, 30)
	if len(regularIntraday) >= 30 && openingRange.High > 0 && openingRange.Low > 0 {
		result.Packet.Underlying.OpeningRangeHigh = openingRange.High
		result.Packet.Underlying.OpeningRangeLow = openingRange.Low
		result.Readiness.OpeningRangeAvailable = true
	} else {
		result.ReasonCodes = append(result.ReasonCodes, "OPENING_RANGE_UNKNOWN")
	}

	result.Packet.Bias = packet.BiasUnknown
	if result.Readiness.VWAPAvailable && result.Readiness.OpeningRangeAvailable {
		applySetup(&result.Packet)
	}
	if result.Packet.Bias == packet.BiasUnknown {
		result.ReasonCodes = append(result.ReasonCodes, "MARKET_CONTEXT_MIXED", "WAIT_FOR_MORNING_CONFIRMATION")
	}

	if err != nil {
		result.Fatal = true
		result.WaitReason = "option chain unavailable"
		result.ChainCoverage = "MISSING"
		return finalizeBuildResult(addReason(result, "NO_VALID_SPREADS")), nil
	}
	if chain == nil || len(chain.Contracts) == 0 {
		result.Fatal = true
		result.WaitReason = "missing option chain"
		result.ChainCoverage = "EMPTY"
		return finalizeBuildResult(addReason(result, "NO_VALID_SPREADS")), nil
	}
	result.ChainPartial = chain.Partial
	result.ChainPartialReason = chain.PartialReason
	result.ChainPagesFetched = chain.PagesFetched
	if chain.CoverageStatus != "" {
		result.ChainCoverage = chain.CoverageStatus
	} else if chain.Partial {
		result.ChainCoverage = "PARTIAL"
	} else {
		result.ChainCoverage = "COMPLETE"
	}
	if chain.Partial {
		result.ReasonCodes = append(result.ReasonCodes, "PARTIAL_OPTION_CHAIN")
	}

	result.ReasonCodes = append(result.ReasonCodes, "OPTION_CHAIN_LOADED")
	result.Readiness.OptionChainsLoaded = true
	if chain.UnderlyingLast <= 0 {
		chain.UnderlyingLast = quote.Last
	}

	evals, candidates, candidateReasons := evaluateAllVerticals(chain, quote.Last, in, cfg, now, closeOverride, provider.Name())
	result.Evaluations = evals
	result.ReasonCodes = append(result.ReasonCodes, candidateReasons...)
	result.Packet.OptionCandidates = candidates
	result.Packet.TemplateMode = false
	result.Packet.Underlying.Notes = strings.Join(uniqueStrings(result.ReasonCodes), ", ")

	if len(candidates) == 0 {
		result.Fatal = true
		if hasReason(result.ReasonCodes, "NO_EXPIRATION_IN_DTE_RANGE") {
			result.WaitReason = "no expiration in DTE range"
		} else {
			result.WaitReason = "no valid spreads"
			result.ReasonCodes = append(result.ReasonCodes, "NO_VALID_SPREADS")
		}
	}
	return finalizeBuildResult(result), nil
}

func BuildWaitRecommendation(br BuildResult, packetPath, packetSHA string) packet.RecommendationResult {
	return packet.RecommendationResult{
		Symbol:       br.Packet.Symbol,
		Timestamp:    br.Readiness.Clock.Now,
		PacketPath:   packetPath,
		PacketSHA256: packetSHA,
		Decision:     strategies.DecisionWait,
		Grade:        "WAIT",
		Setup:        string(br.Packet.Setup.SetupType),
		WaitReason:   br.WaitReason,
		DTEMin:       br.Packet.DTEMin,
		DTEMax:       br.Packet.DTEMax,
		Validation:   packet.Validate(br.Packet),
		ReasonCodes:  uniqueStrings(br.ReasonCodes),
	}
}

// EvaluateSessionPolicy applies market session, freshness, chain, opening range, and VWAP gates.
// Shared by auto-recommend and the scan command.
func EvaluateSessionPolicy(rec packet.RecommendationResult, built BuildResult, premarketPlan bool) packet.RecommendationResult {
	switch built.Readiness.Clock.Session {
	case SessionUnknown:
		return waitPolicyResult(rec, built, "market session unconfirmed", "MARKET_CLOCK_UNAVAILABLE")
	case SessionClosed, SessionAfterHours:
		return waitPolicyResult(rec, built, "market is not in the regular session", "WAIT_FOR_MARKET_OPEN")
	case SessionPremarket:
		if !premarketPlan {
			return waitPolicyResult(rec, built, "premarket planning only; wait for the regular session", "WAIT_FOR_MARKET_OPEN")
		}
		rec = waitPolicyResult(rec, built, "premarket plan only; live recommendation blocked until regular session", "PREMARKET_PLAN_ONLY")
	}

	switch built.Readiness.Clock.DataFreshness {
	case FreshnessStale:
		return waitPolicyResult(rec, built, "underlying snapshot stale during regular session", "STALE_DATA")
	case FreshnessIncomplete:
		return waitPolicyResult(rec, built, "underlying snapshot incomplete", "UNDERLYING_SNAPSHOT_INCOMPLETE")
	}

	if !built.Readiness.OptionChainsLoaded {
		return waitPolicyResult(rec, built, "option chain unavailable", "OPTION_CHAIN_UNAVAILABLE")
	}
	if built.ChainPartial {
		return waitPolicyResult(rec, built, "option chain data is partial/incomplete", "PARTIAL_OPTION_CHAIN")
	}
	if !built.Readiness.OpeningRangeAvailable {
		return waitPolicyResult(rec, built, "opening range unavailable", "OPENING_RANGE_UNAVAILABLE")
	}
	if !built.Readiness.VWAPAvailable {
		return waitPolicyResult(rec, built, "VWAP unavailable", "VWAP_UNAVAILABLE")
	}
	return rec
}

func waitPolicyResult(rec packet.RecommendationResult, built BuildResult, reason, code string) packet.RecommendationResult {
	rec.Decision = strategies.DecisionWait
	rec.Grade = "WAIT"
	rec.WaitReason = reason
	rec.EntryTrigger = ""
	rec.Invalidation = ""
	rec.Spread = ""
	rec.LongContractID = ""
	rec.ShortContractID = ""
	rec.Expiration = ""
	rec.DebitOrCredit = ""
	rec.MaxRisk = 0
	rec.MaxProfit = 0
	rec.Breakeven = 0
	rec.TakeProfitPlan = ""
	rec.StopCondition = ""
	seen := make(map[string]struct{})
	var merged []string
	for _, grp := range [][]string{rec.ReasonCodes, built.Readiness.Reasons, {code}} {
		for _, c := range grp {
			if _, ok := seen[c]; !ok {
				seen[c] = struct{}{}
				merged = append(merged, c)
			}
		}
	}
	rec.ReasonCodes = merged
	return rec
}

// evaluateAllVerticals enumerates ALL same-expiry, same-type vertical pairs within configured widths,
// evaluates every pair through liquidity/deliverable/quote/cost/risk gates without premature truncation,
// sorts deterministically, and applies TopN strictly last.
func evaluateAllVerticals(chain *optionsdata.Chain, price float64, in BuildInput, cfg *config.Config, asOf time.Time, closeOverride *time.Time, source string) ([]CandidateEvaluation, []packet.OptionCandidate, []string) {
	expirations := eligibleExpirations(chain.Contracts, asOf, in.DTEMin, in.DTEMax, closeOverride)
	if len(expirations) == 0 {
		return nil, nil, []string{"NO_EXPIRATION_IN_DTE_RANGE"}
	}

	allowedWidths := allowedWidthMillis(cfg.Filters.AllowedWidths)
	dir := strings.ToLower(strings.TrimSpace(in.Direction))
	if dir == "" {
		dir = "both"
	}
	allowCalls := (dir == "both" || dir == "call" || dir == "calls") && strategyAllowed(cfg.Filters.AllowedStrategies, string(packet.StrategyCallDebit))
	allowPuts := (dir == "both" || dir == "put" || dir == "puts") && strategyAllowed(cfg.Filters.AllowedStrategies, string(packet.StrategyPutDebit))

	maxRisk := in.MaxRisk
	if maxRisk <= 0 {
		maxRisk = cfg.Account.MaxRiskPerTrade
	}
	if cfg.Account.MaxRiskPerTrade > 0 && maxRisk > cfg.Account.MaxRiskPerTrade {
		maxRisk = cfg.Account.MaxRiskPerTrade
	}
	maxRiskCents, maxRiskErr := risk.MoneyCentsPositive(maxRisk, "max_risk")

	costs := risk.CostSchedule{
		Known:               cfg.Fees.Known,
		CommissionPerLeg:    cfg.Fees.CommissionPerLeg,
		RegulatoryFeePerLeg: cfg.Fees.RegulatoryFeePerLeg,
		EntrySlippagePerLeg: cfg.Fees.EntrySlippagePerLeg,
		ExitSlippagePerLeg:  cfg.Fees.ExitSlippagePerLeg,
		SlippageAssumption:  cfg.Fees.SlippageAssumption,
	}

	var allEvals []CandidateEvaluation
	widthExcluded := false
	var reasons []string
	seenPairs := make(map[string]struct{})

	for _, exp := range expirations {
		expKey := exp.Format("2006-01-02")
		dte := optionsdata.CalendarDTE(asOf, exp)
		contracts := contractsForExpiration(chain.Contracts, expKey)

		var calls, puts []optionsdata.Contract
		for _, c := range contracts {
			switch strings.ToLower(strings.TrimSpace(c.OptionType)) {
			case "call":
				calls = append(calls, c)
			case "put":
				puts = append(puts, c)
			}
		}

		sides := []struct {
			allowed   bool
			isCall    bool
			contracts []optionsdata.Contract
		}{
			{allowCalls, true, calls},
			{allowPuts, false, puts},
		}

		for _, side := range sides {
			if !side.allowed {
				continue
			}
			for i := range side.contracts {
				long := side.contracts[i]
				longMilli, lerr := risk.StrikeMilli(long.Strike)
				if lerr != nil {
					continue
				}
				for j := range side.contracts {
					if i == j {
						continue
					}
					short := side.contracts[j]
					shortMilli, serr := risk.StrikeMilli(short.Strike)
					if serr != nil {
						continue
					}
					var widthMilli int64
					if side.isCall {
						widthMilli = shortMilli - longMilli
					} else {
						widthMilli = longMilli - shortMilli
					}
					if widthMilli <= 0 {
						continue
					}
					if !allowedWidths[widthMilli] {
						widthExcluded = true
						continue
					}

					longID := long.EffectiveID()
					shortID := short.EffectiveID()
					pairKey := dedupPairKey(side.isCall, expKey, longMilli, shortMilli, longID, shortID)
					if _, dup := seenPairs[pairKey]; dup {
						continue
					}
					seenPairs[pairKey] = struct{}{}

					eval := evaluatePair(strings.ToUpper(chain.Symbol), long, short, longMilli, shortMilli, side.isCall, exp, dte, price, maxRiskCents, maxRiskErr, costs, in, cfg, asOf, source)
					allEvals = append(allEvals, eval)
					if !eval.Passed {
						reasons = append(reasons, eval.Reasons...)
					}
				}
			}
		}
	}

	// Sort deterministically across all evaluations (passed first, then score desc, all-in risk asc, friction asc, expiry asc, strategy, strikes, IDs).
	sort.SliceStable(allEvals, func(i, j int) bool {
		return candidateEvalLess(allEvals[i], allEvals[j])
	})

	var passing []packet.OptionCandidate
	for _, ev := range allEvals {
		if !ev.Passed {
			continue
		}
		passing = append(passing, ev.Candidate)
		if in.TopN > 0 && len(passing) >= in.TopN {
			break
		}
	}
	if len(allEvals) == 0 && widthExcluded {
		reasons = append(reasons, "NO_ALLOWED_SPREAD_WIDTH")
	}
	if len(passing) == 0 {
		reasons = append(reasons, "NO_VALID_SPREADS")
	}
	return allEvals, passing, uniqueStrings(reasons)
}

func evaluatePair(
	symbol string,
	long, short optionsdata.Contract,
	longMilli, shortMilli int64,
	isCall bool,
	exp time.Time,
	dte int,
	price float64,
	maxRiskCents int64,
	maxRiskErr error,
	costs risk.CostSchedule,
	in BuildInput,
	cfg *config.Config,
	asOf time.Time,
	source string,
) CandidateEvaluation {
	hint := packet.StrategyCallDebit
	optType := packet.OptionTypeCall
	if !isCall {
		hint = packet.StrategyPutDebit
		optType = packet.OptionTypePut
	}
	expStr := exp.Format("2006-01-02")
	longID := long.EffectiveID()
	shortID := short.EffectiveID()
	var reasons []string
	feed, requestedFeed, feedProvenance := long.QuoteFeed, long.RequestedFeed, long.QuoteFeedProvenance
	if feed != short.QuoteFeed || requestedFeed != short.RequestedFeed || feedProvenance != short.QuoteFeedProvenance || (requestedFeed != "" && feed != "" && !strings.EqualFold(requestedFeed, feed)) {
		reasons = append(reasons, "INCONSISTENT_QUOTE_FEED")
		if requestedFeed != short.RequestedFeed {
			requestedFeed = ""
		}
		feed, feedProvenance = "", "UNVERIFIED"
	}

	cand := packet.OptionCandidate{
		StrategyHint:           hint,
		Expiration:             expStr,
		LongContractID:         longID,
		LongLegType:            optType,
		LongLegStrike:          long.Strike,
		LongLegBid:             long.Bid,
		LongLegAsk:             long.Ask,
		LongBidSize:            long.BidSize,
		LongAskSize:            long.AskSize,
		LongLegVolume:          long.Volume,
		LongVolumeDate:         long.VolumeDate,
		LongLegOpenInterest:    long.OpenInterest,
		LongOpenInterestDate:   long.OpenInterestDate,
		LongDeliverableShares:  long.DeliverableShares,
		LongDeliverableType:    long.DeliverableType,
		ShortContractID:        shortID,
		ShortLegType:           optType,
		ShortLegStrike:         short.Strike,
		ShortLegBid:            short.Bid,
		ShortLegAsk:            short.Ask,
		ShortBidSize:           short.BidSize,
		ShortAskSize:           short.AskSize,
		ShortLegVolume:         short.Volume,
		ShortVolumeDate:        short.VolumeDate,
		ShortLegOpenInterest:   short.OpenInterest,
		ShortOpenInterestDate:  short.OpenInterestDate,
		ShortDeliverableShares: short.DeliverableShares,
		ShortDeliverableType:   short.DeliverableType,
		QuoteFeed:              feed,
		RequestedFeed:          requestedFeed,
		QuoteFeedProvenance:    feedProvenance,
		Indicative:             long.Indicative || short.Indicative,
		Adjusted:               (long.Adjusted != nil && *long.Adjusted) || (short.Adjusted != nil && *short.Adjusted),
		Notes:                  "AUTO_PACKET",
	}
	if !long.QuoteTimestamp.IsZero() {
		cand.LongQuoteTimestamp = long.QuoteTimestamp.Format(time.RFC3339Nano)
	}
	if !short.QuoteTimestamp.IsZero() {
		cand.ShortQuoteTimestamp = short.QuoteTimestamp.Format(time.RFC3339Nano)
	}

	ev := CandidateEvaluation{
		Symbol:              symbol,
		Candidate:           cand,
		SpreadLabel:         risk.FormatSpreadLabel(long.Strike, short.Strike, string(optType), exp),
		DTE:                 dte,
		LongContractID:      longID,
		ShortContractID:     shortID,
		QuoteSource:         source,
		QuoteFeed:           feed,
		RequestedFeed:       requestedFeed,
		QuoteFeedProvenance: feedProvenance,
		LongStrikeMilli:     longMilli,
		ShortStrikeMilli:    shortMilli,
		longContract:        long,
		shortContract:       short,
		underlyingPrice:     price,
	}

	// 1. Standard 100-share deliverable check and explicit contract tradability/status.
	if long.Tradable != nil && !*long.Tradable || short.Tradable != nil && !*short.Tradable {
		reasons = append(reasons, "NOT_TRADABLE")
	}
	if st := strings.ToLower(strings.TrimSpace(long.Status)); st != "" && st != "active" ||
		strings.ToLower(strings.TrimSpace(short.Status)) != "" && strings.ToLower(strings.TrimSpace(short.Status)) != "active" {
		reasons = append(reasons, "CONTRACT_NOT_ACTIVE")
	}
	if ok, r := optionsdata.IsStandard100ShareContract(long, cfg.Filters.RequireStandardDeliverable); !ok {
		reasons = append(reasons, r)
	}
	if ok, r := optionsdata.IsStandard100ShareContract(short, cfg.Filters.RequireStandardDeliverable); !ok {
		reasons = append(reasons, r)
	}

	// 2. Earnings event coverage check.
	if cfg.Filters.RejectUnmodeledEarnings && !in.EarningsExempt {
		if in.EarningsSoon {
			reasons = append(reasons, "EARNINGS_EVENT_RISK")
		} else if in.EarningsKnown == nil || !*in.EarningsKnown {
			reasons = append(reasons, "UNKNOWN_EARNINGS_COVERAGE")
		}
	}

	// 3. Quote validity, indicative feed, sizes, staleness, and synchronization.
	if long.Indicative || short.Indicative || strings.EqualFold(long.QuoteFeed, "indicative") || strings.EqualFold(short.QuoteFeed, "indicative") {
		reasons = append(reasons, "INDICATIVE_QUOTE")
	}
	if math.IsNaN(long.Bid) || math.IsInf(long.Bid, 0) || math.IsNaN(long.Ask) || math.IsInf(long.Ask, 0) ||
		math.IsNaN(short.Bid) || math.IsInf(short.Bid, 0) || math.IsNaN(short.Ask) || math.IsInf(short.Ask, 0) ||
		long.Bid <= 0 || long.Ask <= 0 || short.Bid <= 0 || short.Ask <= 0 {
		reasons = append(reasons, "MISSING_QUOTE")
	} else if long.Bid > long.Ask || short.Bid > short.Ask {
		reasons = append(reasons, "CROSSED_QUOTE")
	}
	quoteReasons, age, skew := packet.QuoteEvidence(cand, asOf, cfg.Filters, in.StrictQuotes)
	ev.QuoteAgeSec, ev.LegSkewSec = age, skew
	reasons = append(reasons, quoteReasons...)

	// 4. Relative bid-ask spread width per leg.
	if long.Bid > 0 && long.Ask >= long.Bid && short.Bid > 0 && short.Ask >= short.Bid {
		if long.BidAskSpreadPct() > cfg.Filters.MaxBidAskSpreadPct || short.BidAskSpreadPct() > cfg.Filters.MaxBidAskSpreadPct {
			reasons = append(reasons, "WIDE_BID_ASK")
		}
	}

	// 5. Daily volume and open interest liquidity (never substitute latest trade size).
	if in.StrictQuotes {
		if !long.VolumeKnown || !short.VolumeKnown {
			reasons = append(reasons, "MISSING_DAILY_VOLUME")
		}
		if !long.OpenInterestKnown || !short.OpenInterestKnown {
			reasons = append(reasons, "MISSING_OPEN_INTEREST")
		}
	}
	if long.OpenInterest < cfg.Filters.MinOpenInterest || short.OpenInterest < cfg.Filters.MinOpenInterest ||
		long.Volume < cfg.Filters.MinVolume || short.Volume < cfg.Filters.MinVolume {
		reasons = append(reasons, "LOW_OPTION_LIQUIDITY")
	}

	// 6. Unknown costs check.
	if cfg.Filters.DisallowUnknownCosts && !costs.Known {
		reasons = append(reasons, "UNKNOWN_COSTS")
	}

	// 7. Conservative entry/exit pricing and exact risk limits (always computed when quotes are valid so diagnostics are available).
	if long.Bid > 0 && long.Ask >= long.Bid && short.Bid > 0 && short.Ask >= short.Bid {
		pricing, err := risk.EvaluateDebitSpread(risk.DebitPricingInput{
			LongStrike:  long.Strike,
			ShortStrike: short.Strike,
			IsCall:      isCall,
			LongBid:     long.Bid,
			LongAsk:     long.Ask,
			ShortBid:    short.Bid,
			ShortAsk:    short.Ask,
			Costs:       costs,
		})
		if err != nil {
			reasons = append(reasons, "INVALID_SPREAD_MATH")
		} else {
			ev.Pricing = &pricing
			ev.Candidate.EstimatedDebit = pricing.ConservativeEntryDebit
			if pricing.UncloseableQuote {
				reasons = append(reasons, "UNCLOSEABLE_EXIT_QUOTE")
			}
			if maxRiskErr != nil {
				reasons = append(reasons, "INVALID_MAX_RISK")
			} else {
				if pricing.GrossRiskCents > maxRiskCents {
					reasons = append(reasons, "MAX_RISK_EXCEEDED_GROSS", "MAX_RISK_EXCEEDED")
				} else if pricing.AllInRiskCents > maxRiskCents {
					reasons = append(reasons, "MAX_RISK_EXCEEDED_ALL_IN", "MAX_RISK_EXCEEDED")
				}
			}
			ev.Score = candidateScore(long, short, price, pricing.ConservativeEntryDebit)
		}
	}

	ev.Reasons = uniqueStrings(reasons)
	ev.Passed = len(ev.Reasons) == 0 && ev.Pricing != nil
	return ev
}

// ClassifySessionAt exposes the provider-clock session classification for a scan
// publication cutoff without duplicating timezone/holiday logic.
func ClassifySessionAt(now time.Time, info *ClockInfo) MarketSession {
	return classifySession(now, info)
}

// FreshnessAt exposes quote freshness relative to a publication cutoff.
func FreshnessAt(ts, now time.Time) DataFreshnessStatus {
	return freshnessFromTimestamp(ts, now)
}

// ReevaluateAt reruns every time-dependent gate of a captured candidate pair at a
// later (or pinned) cutoff. The original contracts and underlying price are kept
// unexported on CandidateEvaluation, so no prices or evidence are refetched.
// An explicit as-of/replay call must pass the same cutoff used to build the row
// (the result is then deterministic and identical).
func ReevaluateAt(ev CandidateEvaluation, in BuildInput, cfg *config.Config, asOf time.Time, closeOverride *time.Time) CandidateEvaluation {
	if cfg == nil {
		cfg = config.Default()
	}
	long, short := ev.longContract, ev.shortContract
	if long.EffectiveID() == "" || short.EffectiveID() == "" || asOf.IsZero() {
		return ev
	}
	price := ev.underlyingPrice
	exp := long.Expiration
	if exp.IsZero() {
		if parsed, err := time.ParseInLocation("2006-01-02", ev.Candidate.Expiration, optionsdata.ExchangeLocation()); err == nil {
			exp = parsed
		}
	}
	maxRisk := in.MaxRisk
	if maxRisk <= 0 {
		maxRisk = cfg.Account.MaxRiskPerTrade
	}
	if cfg.Account.MaxRiskPerTrade > 0 && maxRisk > cfg.Account.MaxRiskPerTrade {
		maxRisk = cfg.Account.MaxRiskPerTrade
	}
	maxRiskCents, maxRiskErr := risk.MoneyCentsPositive(maxRisk, "max_risk")
	costs := risk.CostSchedule{
		Known:               cfg.Fees.Known,
		CommissionPerLeg:    cfg.Fees.CommissionPerLeg,
		RegulatoryFeePerLeg: cfg.Fees.RegulatoryFeePerLeg,
		EntrySlippagePerLeg: cfg.Fees.EntrySlippagePerLeg,
		ExitSlippagePerLeg:  cfg.Fees.ExitSlippagePerLeg,
		SlippageAssumption:  cfg.Fees.SlippageAssumption,
	}
	dte := optionsdata.CalendarDTE(asOf, exp)
	expiredOrOutOfRange := exp.IsZero() || optionsdata.IsContractExpired(asOf, exp, closeOverride) || dte < in.DTEMin || dte > in.DTEMax
	isCall := ev.Candidate.StrategyHint == packet.StrategyCallDebit
	longMilli, shortMilli := int64(0), int64(0)
	if lm, err := risk.StrikeMilli(long.Strike); err == nil {
		longMilli = lm
	}
	if sm, err := risk.StrikeMilli(short.Strike); err == nil {
		shortMilli = sm
	}
	out := evaluatePair(ev.Symbol, long, short, longMilli, shortMilli, isCall, exp, dte, price, maxRiskCents, maxRiskErr, costs, in, cfg, asOf, ev.QuoteSource)
	if expiredOrOutOfRange {
		out.Reasons = uniqueStrings(append(out.Reasons, "EXPIRATION_OUT_OF_RANGE"))
		out.Passed = false
	}
	return out
}

func candidateEvalLess(a, b CandidateEvaluation) bool {
	if a.Passed != b.Passed {
		return a.Passed
	}
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	var aRisk, bRisk int64 = math.MaxInt64, math.MaxInt64
	var aFric, bFric float64 = math.MaxFloat64, math.MaxFloat64
	if a.Pricing != nil {
		aRisk = a.Pricing.AllInRiskCents
		aFric = a.Pricing.CombinedSpreadFrictionPct
	}
	if b.Pricing != nil {
		bRisk = b.Pricing.AllInRiskCents
		bFric = b.Pricing.CombinedSpreadFrictionPct
	}
	if aRisk != bRisk {
		return aRisk < bRisk
	}
	if aFric != bFric {
		return aFric < bFric
	}
	if a.Candidate.Expiration != b.Candidate.Expiration {
		return a.Candidate.Expiration < b.Candidate.Expiration
	}
	if a.Candidate.StrategyHint != b.Candidate.StrategyHint {
		return a.Candidate.StrategyHint < b.Candidate.StrategyHint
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
}

func allowedWidthMillis(widths []float64) map[int64]bool {
	out := make(map[int64]bool)
	if len(widths) == 0 {
		widths = []float64{0.50, 1.00, 2.00}
	}
	for _, w := range widths {
		if m, err := risk.StrikeMilli(w); err == nil && m > 0 {
			out[m] = true
		}
	}
	return out
}

func strategyAllowed(allowed []string, target string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, s := range allowed {
		if strings.EqualFold(strings.TrimSpace(s), target) {
			return true
		}
	}
	return false
}

func dedupPairKey(isCall bool, exp string, longMilli, shortMilli int64, longID, shortID string) string {
	side := "C"
	if !isCall {
		side = "P"
	}
	if longID != "" && shortID != "" {
		return fmt.Sprintf("%s|%s|%s|%s", side, exp, longID, shortID)
	}
	return fmt.Sprintf("%s|%s|%d|%d", side, exp, longMilli, shortMilli)
}

func candidateScore(long, short optionsdata.Contract, price, debit float64) float64 {
	liquidity := float64(long.OpenInterest+short.OpenInterest+long.Volume+short.Volume) / 100.0
	spreadPenalty := long.BidAskSpreadPct()*100 + short.BidAskSpreadPct()*100
	distancePenalty := math.Abs(long.Strike-price) * 5
	debitPenalty := debit * 10
	return liquidity - spreadPenalty - distancePenalty - debitPenalty
}

func eligibleExpirations(contracts []optionsdata.Contract, asOf time.Time, dteMin, dteMax int, closeOverride *time.Time) []time.Time {
	seen := make(map[string]time.Time)
	for _, contract := range contracts {
		if contract.Expiration.IsZero() {
			continue
		}
		if optionsdata.IsContractExpired(asOf, contract.Expiration, closeOverride) {
			continue
		}
		dte := optionsdata.CalendarDTE(asOf, contract.Expiration)
		if dte < dteMin || dte > dteMax {
			continue
		}
		seen[contract.Expiration.Format("2006-01-02")] = contract.Expiration
	}
	out := make([]time.Time, 0, len(seen))
	for _, expiration := range seen {
		out = append(out, expiration)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

func contractsForExpiration(contracts []optionsdata.Contract, expKey string) []optionsdata.Contract {
	var out []optionsdata.Contract
	for _, contract := range contracts {
		if contract.Expiration.Format("2006-01-02") == expKey {
			out = append(out, contract)
		}
	}
	return out
}

func chooseTradeWindow(dteMin, dteMax int) packet.TradeWindow {
	return packet.TradeWindow(optionsdata.FormatTradeWindow(dteMin, dteMax))
}

func chooseGoal(dteMax int) packet.Goal {
	if dteMax <= 3 {
		return packet.GoalDayTrade
	}
	return packet.GoalSwing
}

func applySetup(p *packet.Packet) {
	price := p.Underlying.CurrentPrice
	orHigh := p.Underlying.OpeningRangeHigh
	orLow := p.Underlying.OpeningRangeLow
	vwap := p.Underlying.VWAP

	switch {
	case price >= orHigh && price >= vwap:
		p.Bias = packet.BiasBullish
		p.Setup.SetupType = packet.SetupBreakout
		p.Setup.TriggerLevel = orHigh
		p.Setup.InvalidationLevel = math.Min(vwap, orLow)
		p.Setup.ConfirmationNotes = strings.TrimSpace(p.Setup.ConfirmationNotes + "; opening range breakout above VWAP")
	case price <= orLow && price <= vwap:
		p.Bias = packet.BiasBearish
		p.Setup.SetupType = packet.SetupBreakdown
		p.Setup.TriggerLevel = orLow
		p.Setup.InvalidationLevel = math.Max(vwap, orHigh)
		p.Setup.ConfirmationNotes = strings.TrimSpace(p.Setup.ConfirmationNotes + "; opening range breakdown below VWAP")
	default:
		p.Bias = packet.BiasUnknown
		p.Setup.SetupType = packet.SetupChop
		p.Setup.TriggerLevel = price
		p.Setup.InvalidationLevel = price
	}
}

func currentDayHigh(last float64, daily, intraday []marketdata.Candle) float64 {
	high := last
	if len(daily) > 0 && daily[len(daily)-1].High > high {
		high = daily[len(daily)-1].High
	}
	for _, candle := range intraday {
		if candle.High > high {
			high = candle.High
		}
	}
	return high
}

func currentDayLow(last float64, daily, intraday []marketdata.Candle) float64 {
	low := last
	if len(daily) > 0 && daily[len(daily)-1].Low > 0 && daily[len(daily)-1].Low < low {
		low = daily[len(daily)-1].Low
	}
	for _, candle := range intraday {
		if candle.Low > 0 && candle.Low < low {
			low = candle.Low
		}
	}
	return low
}

func majorSupport(last float64, daily []marketdata.Candle) float64 {
	if len(daily) == 0 {
		return last
	}
	support := daily[0].Low
	for _, candle := range daily {
		if candle.Low > 0 && candle.Low < support {
			support = candle.Low
		}
	}
	return support
}

func majorResistance(last float64, daily []marketdata.Candle) float64 {
	if len(daily) == 0 {
		return last
	}
	resistance := daily[0].High
	for _, candle := range daily {
		if candle.High > resistance {
			resistance = candle.High
		}
	}
	return resistance
}

func relativeVolume(quoteVolume, relVolume float64, daily, intraday []marketdata.Candle) float64 {
	if relVolume > 0 {
		return relVolume
	}
	if len(intraday) == 0 || len(daily) < 2 {
		return 1
	}
	var intradayVolume float64
	for _, candle := range intraday {
		intradayVolume += candle.Volume
	}
	if intradayVolume == 0 {
		intradayVolume = quoteVolume
	}
	var avg float64
	var count int
	for i := 0; i < len(daily)-1; i++ {
		if daily[i].Volume <= 0 {
			continue
		}
		avg += daily[i].Volume
		count++
	}
	if count == 0 || avg == 0 {
		return 1
	}
	return intradayVolume / (avg / float64(count))
}

func premarketDirection(daily, intraday []marketdata.Candle) string {
	if len(daily) == 0 || len(intraday) == 0 {
		return "UNKNOWN"
	}
	prevDate, ok := previousTradingDate(intraday[0].Time)
	if !ok {
		return "UNKNOWN"
	}
	prevClose, ok := closeOnSessionDate(daily, prevDate, intraday[0].Time.Add(time.Hour))
	if !ok {
		return "UNKNOWN"
	}
	firstOpen := intraday[0].Open
	return directionFromPrices(firstOpen, prevClose)
}

func barsThrough(bars []marketdata.Candle, cutoff time.Time) []marketdata.Candle {
	out := make([]marketdata.Candle, 0, len(bars))
	for _, bar := range bars {
		if !bar.Time.IsZero() && !bar.Time.After(cutoff) {
			out = append(out, bar)
		}
	}
	return out
}

type benchmark struct {
	quote *marketdata.Quote
	daily []marketdata.Candle
}

func loadBenchmark(provider Provider, symbol string) benchmark {
	quote, err := provider.Quote(symbol)
	if err != nil || quote == nil || quote.Last <= 0 {
		return benchmark{}
	}
	daily, err := provider.DailyCandles(symbol, 2)
	if err != nil {
		return benchmark{}
	}
	return benchmark{quote, daily}
}

func previousTradingDate(now time.Time) (string, bool) {
	ny := optionsdata.ExchangeLocation()
	t := now.In(ny)
	for i := 0; i < 15; i++ {
		t = t.AddDate(0, 0, -1)
		if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday || optionsdata.IsMarketHoliday(t) {
			continue
		}
		return t.Format(time.DateOnly), true
	}
	return "", false
}

func closeOnSessionDate(daily []marketdata.Candle, date string, cutoff time.Time) (float64, bool) {
	ny := optionsdata.ExchangeLocation()
	for _, bar := range daily {
		if bar.Close <= 0 || bar.Time.IsZero() || bar.Time.After(cutoff) {
			continue
		}
		if bar.Time.In(ny).Format(time.DateOnly) == date {
			return bar.Close, true
		}
	}
	return 0, false
}

func (b benchmark) direction(cutoff time.Time) string {
	if b.quote == nil || freshnessFromTimestamp(b.quote.Timestamp, cutoff) != FreshnessFresh {
		return "UNKNOWN"
	}
	// Compare against the previous completed exchange session by date; never assume
	// the second-to-last row is that session when today's bar is absent.
	prevDate, ok := previousTradingDate(cutoff)
	if !ok {
		return "UNKNOWN"
	}
	base, ok := closeOnSessionDate(b.daily, prevDate, cutoff)
	if !ok {
		return "UNKNOWN"
	}
	return directionFromPrices(b.quote.Last, base)
}

func directionFromPrices(current, base float64) string {
	switch {
	case current > base:
		return "UP"
	case current < base:
		return "DOWN"
	default:
		return "FLAT"
	}
}

func dedupeReasons(result BuildResult) BuildResult {
	result.ReasonCodes = uniqueStrings(result.ReasonCodes)
	result.Readiness.Reasons = uniqueStrings(result.Readiness.Reasons)
	return result
}

func addReason(result BuildResult, code string) BuildResult {
	result.ReasonCodes = append(result.ReasonCodes, code)
	return dedupeReasons(result)
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, item := range in {
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

func hasReason(codes []string, target string) bool {
	for _, code := range codes {
		if code == target {
			return true
		}
	}
	return false
}

func readinessReasons(result BuildResult) []string {
	var reasons []string
	switch result.Readiness.Clock.Session {
	case SessionUnknown:
		reasons = append(reasons, "MARKET_CLOCK_UNAVAILABLE")
	case SessionClosed, SessionAfterHours:
		reasons = append(reasons, "WAIT_FOR_MARKET_OPEN")
	case SessionPremarket:
		reasons = append(reasons, "PREMARKET_SESSION")
	}
	switch result.Readiness.Clock.DataFreshness {
	case FreshnessStale:
		reasons = append(reasons, "STALE_DATA")
	case FreshnessIncomplete:
		reasons = append(reasons, "UNDERLYING_SNAPSHOT_INCOMPLETE")
	}
	if !result.Readiness.OptionChainsLoaded {
		reasons = append(reasons, "OPTION_CHAIN_UNAVAILABLE")
	}
	if result.ChainPartial {
		reasons = append(reasons, "PARTIAL_OPTION_CHAIN")
	}
	if !result.Readiness.OpeningRangeAvailable {
		reasons = append(reasons, "OPENING_RANGE_UNAVAILABLE")
	}
	if !result.Readiness.VWAPAvailable {
		reasons = append(reasons, "VWAP_UNAVAILABLE")
	}
	return uniqueStrings(reasons)
}

func recommendationAllowed(readiness Readiness, chainPartial bool) bool {
	return readiness.Clock.Session == SessionRegular &&
		readiness.Clock.DataFreshness == FreshnessFresh &&
		readiness.OptionChainsLoaded &&
		!chainPartial &&
		readiness.OpeningRangeAvailable &&
		readiness.VWAPAvailable
}

func finalizeBuildResult(result BuildResult) BuildResult {
	result.Readiness.Reasons = readinessReasons(result)
	clock := result.Readiness.Clock
	e := &packet.SessionEvidence{
		Regular:       clock.Session == SessionRegular && clock.UsedProviderClock,
		ChainComplete: result.Readiness.OptionChainsLoaded && !result.ChainPartial && result.ChainCoverage == "COMPLETE",
		OpeningRange:  result.Readiness.OpeningRangeAvailable, VWAP: result.Readiness.VWAPAvailable,
		UnderlyingAt: clock.QuoteTimestamp, Blockers: result.Readiness.Reasons,
	}
	if result.TrustedClose != nil {
		e.Close = *result.TrustedClose
	} else if clock.NextCloseTime != nil {
		e.Close = *clock.NextCloseTime
	}
	result.Packet.Evidence = e
	result.Readiness.RecommendationAllowed = !result.Fatal && recommendationAllowed(result.Readiness, result.ChainPartial)
	return dedupeReasons(result)
}

// ResearchVerticals evaluates strict pair diagnostics without issuing recommendations.
// Unknown event coverage stays unknown. Account, session and forecast qualification
// are intentionally outside this research-only result.
func ResearchVerticals(chain *optionsdata.Chain, price float64, asOf time.Time, cfg *config.Config, source string) ([]CandidateEvaluation, []string) {
	in := BuildInput{Symbol: chain.Symbol, AsOf: asOf, DTEMin: cfg.Filters.MinDTEDebit, DTEMax: cfg.Filters.MaxDTEDebit, Direction: "both", StrictQuotes: true}
	evals, _, reasons := evaluateAllVerticals(chain, price, in, cfg, asOf, nil, source)
	return evals, reasons
}
