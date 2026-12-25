package packet

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/risk"
	"github.com/davidmiguel22573/options-scout/internal/scoring"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

type RecommendationResult struct {
	Symbol                    string              `json:"symbol"`
	Timestamp                 time.Time           `json:"timestamp"`
	PacketPath                string              `json:"packet_path"`
	PacketSHA256              string              `json:"packet_sha256"`
	Decision                  strategies.Decision `json:"decision"`
	WaitReason                string              `json:"wait_reason,omitempty"`
	Grade                     string              `json:"grade"`
	Score                     int                 `json:"score"`
	Setup                     string              `json:"setup"`
	EntryTrigger              string              `json:"entry_trigger"`
	Invalidation              string              `json:"invalidation"`
	Spread                    string              `json:"spread"`
	LongContractID            string              `json:"long_contract_id,omitempty"`
	ShortContractID           string              `json:"short_contract_id,omitempty"`
	Expiration                string              `json:"expiration"`
	DTEMin                    int                 `json:"dte_min,omitempty"`
	DTEMax                    int                 `json:"dte_max,omitempty"`
	DebitOrCredit             string              `json:"debit_or_credit"`
	ConservativeDebit         float64             `json:"conservative_debit,omitempty"`
	MidpointDebit             float64             `json:"midpoint_debit,omitempty"`
	ExitCredit                float64             `json:"exit_credit,omitempty"`
	UncloseableQuote          bool                `json:"uncloseable_quote,omitempty"`
	UncloseableReason         string              `json:"uncloseable_reason,omitempty"`
	CombinedSpreadFrictionUSD float64             `json:"combined_spread_friction_usd,omitempty"`
	CombinedSpreadFrictionPct float64             `json:"combined_spread_friction_pct,omitempty"`
	FeeBreakdown              *risk.FeeBreakdown  `json:"fee_breakdown,omitempty"`
	AllInMaxRisk              float64             `json:"all_in_max_risk,omitempty"`
	MaxRisk                   float64             `json:"max_risk"`
	MaxProfit                 float64             `json:"max_profit"`
	Breakeven                 float64             `json:"breakeven"`
	TakeProfitPlan            string              `json:"take_profit_plan"`
	StopCondition             string              `json:"stop_condition"`
	ReasonCodes               []string            `json:"reason_codes"`
	MissingFields             []string            `json:"missing_fields,omitempty"`
	Validation                ValidationResult    `json:"validation"`
	CandidateSummary          string              `json:"candidate_summary,omitempty"`
}

func Recommend(p Packet, packetPath string, packetSHA string, maxRisk float64, cfg *config.Config) RecommendationResult {
	// A saved timestamp cannot establish a current market session.
	return RecommendWithClock(p, packetPath, packetSHA, maxRisk, cfg, time.Time{})
}

// RecommendWithClock requires the caller to confirm a current open market.
func RecommendWithClock(p Packet, packetPath string, packetSHA string, maxRisk float64, cfg *config.Config, asOf time.Time) RecommendationResult {
	if cfg == nil {
		cfg = config.Default()
	}
	strict := *cfg
	strict.Filters = config.RequireQuoteEvidence(cfg.Filters)
	cfg = &strict
	validation := Validate(p)
	dteMin, dteMax := p.DTEMin, p.DTEMax
	hasDTEBounds := p.DTEMax > 0
	if dteMax == 0 {
		if lo, hi, ok := optionsdata.ParseTradeWindowBounds(string(p.TradeWindow)); ok {
			dteMin, dteMax = lo, hi
			hasDTEBounds = true
		}
	}
	result := RecommendationResult{
		Symbol:       p.Symbol,
		Timestamp:    asOf,
		PacketPath:   packetPath,
		PacketSHA256: packetSHA,
		Decision:     strategies.DecisionWait,
		Grade:        "WAIT",
		Score:        0,
		Setup:        string(p.Setup.SetupType),
		DTEMin:       dteMin,
		DTEMax:       dteMax,
		Validation:   validation,
	}

	if code := p.sessionBlock(asOf); code != "" {
		result.WaitReason = code
		result.ReasonCodes = []string{code}
		return result
	}
	if len(validation.MissingFields) > 0 || len(validation.Errors) > 0 || validation.TemplateMode {
		result.ReasonCodes = append(result.ReasonCodes, "MISSING_FIELDS")
		if containsString(validation.MissingFields, "setup.trigger_level") {
			result.ReasonCodes = append(result.ReasonCodes, "NO_TRIGGER")
		}
		if containsString(validation.MissingFields, "setup.invalidation_level") {
			result.ReasonCodes = append(result.ReasonCodes, "NO_INVALIDATION")
		}
		if validation.TemplateMode {
			result.ReasonCodes = append(result.ReasonCodes, "TEMPLATE_MODE")
		}
		if len(validation.Errors) > 0 {
			result.ReasonCodes = append(result.ReasonCodes, "INVALID_PACKET")
		}
		result.MissingFields = validation.MissingFields
		return result
	}

	if maxRisk <= 0 || maxRisk > p.AccountMaxRisk {
		maxRisk = p.AccountMaxRisk
	}
	if cfg != nil && cfg.Account.MaxRiskPerTrade > 0 && maxRisk > cfg.Account.MaxRiskPerTrade {
		maxRisk = cfg.Account.MaxRiskPerTrade
	}

	if cfg != nil && cfg.Filters.RejectUnmodeledEarnings {
		if p.Setup.EarningsSoon {
			result.WaitReason = "earnings event within trade window"
			result.ReasonCodes = []string{"EARNINGS_EVENT_RISK"}
			return result
		}
		if p.Setup.EarningsKnown == nil || !*p.Setup.EarningsKnown {
			result.WaitReason = "unknown earnings event coverage"
			result.ReasonCodes = []string{"UNKNOWN_EARNINGS_COVERAGE"}
			return result
		}
	}

	if p.Setup.TriggerLevel <= 0 || p.Setup.InvalidationLevel <= 0 {
		result.ReasonCodes = []string{"NO_TRIGGER", "NO_INVALIDATION"}
		return result
	}

	if shouldWaitForChop(p) {
		result.ReasonCodes = []string{"CHOP_NEAR_VWAP", "NO_CONFIRMATION"}
		return result
	}

	bestIdx := -1
	bestScore := -1.0
	var best recommendationCandidate
	for i, c := range p.OptionCandidates {
		eval := evaluateCandidate(p, c, maxRisk, cfg, asOf, dteMin, dteMax, hasDTEBounds)
		if eval.waitReason != "" {
			continue
		}
		if eval.score > bestScore {
			bestIdx = i
			bestScore = eval.score
			best = eval
		}
	}

	if bestIdx == -1 {
		for _, c := range p.OptionCandidates {
			eval := evaluateCandidate(p, c, maxRisk, cfg, asOf, dteMin, dteMax, hasDTEBounds)
			if eval.waitReason == "" {
				continue
			}
			result.ReasonCodes = append(result.ReasonCodes, eval.reasonCodes...)
			if result.WaitReason == "" {
				result.WaitReason = eval.waitReason
			}
			break
		}
		if len(result.ReasonCodes) == 0 {
			result.ReasonCodes = []string{"NO_VALID_CANDIDATE"}
		}
		return result
	}

	grade := scoring.Classify(best.totalScore)
	result.Decision = best.decision
	result.Grade = string(grade)
	result.Score = best.totalScore
	result.Setup = best.setup
	result.EntryTrigger = fmt.Sprintf("%.2f", p.Setup.TriggerLevel)
	result.Invalidation = fmt.Sprintf("%.2f", p.Setup.InvalidationLevel)
	result.Spread = best.spread
	result.LongContractID = best.longContractID
	result.ShortContractID = best.shortContractID
	result.Expiration = best.expiration.Format("2006-01-02")
	result.DebitOrCredit = best.debitOrCredit
	result.ConservativeDebit = best.conservativeDebit
	result.MidpointDebit = best.midpointDebit
	result.ExitCredit = best.exitCredit
	result.UncloseableQuote = best.uncloseableQuote
	result.UncloseableReason = best.uncloseableReason
	result.CombinedSpreadFrictionUSD = best.frictionUSD
	result.CombinedSpreadFrictionPct = best.frictionPct
	result.FeeBreakdown = best.feeBreakdown
	result.AllInMaxRisk = best.allInMaxRisk
	result.MaxRisk = best.math.MaxRisk
	result.MaxProfit = best.math.MaxProfit
	result.Breakeven = best.math.Breakeven
	result.TakeProfitPlan = best.takeProfit
	result.StopCondition = best.stopCondition
	result.ReasonCodes = best.reasonCodes
	result.CandidateSummary = fmt.Sprintf("selected option_candidates[%d]", bestIdx)
	return result
}

type recommendationCandidate struct {
	decision          strategies.Decision
	setup             string
	expiration        time.Time
	math              risk.SpreadMath
	debitOrCredit     string
	spread            string
	longContractID    string
	shortContractID   string
	conservativeDebit float64
	midpointDebit     float64
	exitCredit        float64
	uncloseableQuote  bool
	uncloseableReason string
	frictionUSD       float64
	frictionPct       float64
	feeBreakdown      *risk.FeeBreakdown
	allInMaxRisk      float64
	takeProfit        string
	stopCondition     string
	reasonCodes       []string
	totalScore        int
	score             float64
	waitReason        string
}

func evaluateCandidate(p Packet, c OptionCandidate, maxRisk float64, cfg *config.Config, asOf time.Time, dteMin, dteMax int, hasDTEBounds bool) recommendationCandidate {
	exp, err := time.Parse("2006-01-02", c.Expiration)
	if err != nil {
		return recommendationCandidate{
			waitReason:  "bad expiration",
			reasonCodes: []string{"INVALID_EXPIRATION"},
		}
	}
	if !asOf.IsZero() && optionsdata.IsContractExpired(asOf, exp, nil) {
		return recommendationCandidate{
			waitReason:  "contract expired",
			reasonCodes: []string{"EXPIRED_CONTRACT"},
		}
	}
	if !asOf.IsZero() && hasDTEBounds {
		dte := optionsdata.CalendarDTE(asOf, exp)
		if dte < dteMin || dte > dteMax || dte < cfg.Filters.MinDTEDebit || (cfg.Filters.MaxDTEDebit > 0 && dte > cfg.Filters.MaxDTEDebit) {
			return recommendationCandidate{
				waitReason:  fmt.Sprintf("calendar DTE %d outside [%d, %d]", dte, dteMin, dteMax),
				reasonCodes: []string{"DTE_OUT_OF_WINDOW"},
			}
		}
	}
	if code := candidateBlock(c, asOf, cfg.Filters); code != "" {
		return recommendationCandidate{waitReason: code, reasonCodes: []string{code}}
	}
	if c.LongLegBid > c.LongLegAsk || c.ShortLegBid > c.ShortLegAsk {
		return recommendationCandidate{
			waitReason:  "crossed quote rejected",
			reasonCodes: []string{"CROSSED_QUOTE"},
		}
	}
	if c.Adjusted {
		return recommendationCandidate{
			waitReason:  "adjusted deliverable rejected",
			reasonCodes: []string{"ADJUSTED_CONTRACT"},
		}
	}
	requireExplicit := cfg != nil && cfg.Filters.RequireStandardDeliverable
	adjFlag := c.Adjusted
	longContract := optionsdata.Contract{
		ContractID:        c.LongContractID,
		DeliverableShares: c.LongDeliverableShares,
		DeliverableType:   c.LongDeliverableType,
		Adjusted:          &adjFlag,
	}
	if ok, reason := optionsdata.IsStandard100ShareContract(longContract, requireExplicit); !ok {
		return recommendationCandidate{
			waitReason:  "non-standard or unknown long leg deliverable",
			reasonCodes: []string{reason},
		}
	}
	shortContract := optionsdata.Contract{
		ContractID:        c.ShortContractID,
		DeliverableShares: c.ShortDeliverableShares,
		DeliverableType:   c.ShortDeliverableType,
		Adjusted:          &adjFlag,
	}
	if ok, reason := optionsdata.IsStandard100ShareContract(shortContract, requireExplicit); !ok {
		return recommendationCandidate{
			waitReason:  "non-standard or unknown short leg deliverable",
			reasonCodes: []string{reason},
		}
	}
	if wideBidAsk(c, cfg.Filters.MaxBidAskSpreadPct) {
		return recommendationCandidate{
			waitReason:  "wide bid ask",
			reasonCodes: []string{"WIDE_BID_ASK"},
		}
	}

	if c.LongLegVolume < cfg.Filters.MinVolume || c.ShortLegVolume < cfg.Filters.MinVolume ||
		c.LongLegOpenInterest < cfg.Filters.MinOpenInterest || c.ShortLegOpenInterest < cfg.Filters.MinOpenInterest {
		return recommendationCandidate{
			waitReason:  "low liquidity",
			reasonCodes: []string{"LOW_LIQUIDITY"},
		}
	}

	maxRiskCents, err := risk.MoneyCentsPositive(maxRisk, "max_risk")
	if err != nil {
		return recommendationCandidate{waitReason: err.Error(), reasonCodes: []string{"INVALID_MAX_RISK"}}
	}

	costs := risk.CostSchedule{
		Known:               cfg.Fees.Known,
		CommissionPerLeg:    cfg.Fees.CommissionPerLeg,
		RegulatoryFeePerLeg: cfg.Fees.RegulatoryFeePerLeg,
		EntrySlippagePerLeg: cfg.Fees.EntrySlippagePerLeg,
		ExitSlippagePerLeg:  cfg.Fees.ExitSlippagePerLeg,
		SlippageAssumption:  cfg.Fees.SlippageAssumption,
	}
	if cfg.Filters.DisallowUnknownCosts && !costs.Known {
		return recommendationCandidate{waitReason: "unknown fees/slippage costs", reasonCodes: []string{"UNKNOWN_COSTS"}}
	}

	var (
		sm                risk.SpreadMath
		decision          strategies.Decision
		setup             string
		debitOrCredit     string
		conservativeDebit float64
		midpointDebit     float64
		exitCredit        float64
		uncloseable       bool
		uncloseableReason string
		frictionUSD       float64
		frictionPct       float64
		feeBreakdown      *risk.FeeBreakdown
		allInRisk         float64
		extraReasons      []string
	)

	switch c.StrategyHint {
	case StrategyCallDebit, StrategyPutDebit:
		isCall := c.StrategyHint == StrategyCallDebit
		if isCall && (c.LongLegType != OptionTypeCall || c.ShortLegType != OptionTypeCall || c.ShortLegStrike <= c.LongLegStrike) {
			return recommendationCandidate{waitReason: "invalid call debit structure", reasonCodes: []string{"INVALID_STRUCTURE"}}
		}
		if !isCall && (c.LongLegType != OptionTypePut || c.ShortLegType != OptionTypePut || c.LongLegStrike <= c.ShortLegStrike) {
			return recommendationCandidate{waitReason: "invalid put debit structure", reasonCodes: []string{"INVALID_STRUCTURE"}}
		}
		pricing, perr := risk.EvaluateDebitSpread(risk.DebitPricingInput{
			LongStrike:    c.LongLegStrike,
			ShortStrike:   c.ShortLegStrike,
			IsCall:        isCall,
			LongBid:       c.LongLegBid,
			LongAsk:       c.LongLegAsk,
			ShortBid:      c.ShortLegBid,
			ShortAsk:      c.ShortLegAsk,
			SuppliedDebit: c.EstimatedDebit,
			Costs:         costs,
		})
		if perr != nil {
			return recommendationCandidate{waitReason: perr.Error(), reasonCodes: []string{"INVALID_SPREAD_MATH"}}
		}
		if pricing.UncloseableQuote {
			return recommendationCandidate{waitReason: "uncloseable exit quote", reasonCodes: []string{"UNCLOSEABLE_EXIT_QUOTE"}}
		}
		if pricing.GrossRiskCents > maxRiskCents {
			return recommendationCandidate{waitReason: "gross max risk exceeded", reasonCodes: []string{"MAX_RISK_EXCEEDED_GROSS", "MAX_RISK_EXCEEDED"}}
		}
		if pricing.AllInRiskCents > maxRiskCents {
			return recommendationCandidate{waitReason: "all-in max risk exceeded (including fees/slippage)", reasonCodes: []string{"MAX_RISK_EXCEEDED_ALL_IN", "MAX_RISK_EXCEEDED"}}
		}
		if pricing.OptimisticEstimateIgnored {
			extraReasons = append(extraReasons, "OPTIMISTIC_DEBIT_OVERRIDDEN")
		}
		sm = pricing.Math
		conservativeDebit = pricing.ConservativeEntryDebit
		midpointDebit = pricing.MidpointDebit
		exitCredit = pricing.ConservativeExitCredit
		uncloseable = pricing.UncloseableQuote
		uncloseableReason = pricing.UncloseableReason
		frictionUSD = pricing.CombinedSpreadFrictionUSD
		frictionPct = pricing.CombinedSpreadFrictionPct
		fb := pricing.Fees
		feeBreakdown = &fb
		allInRisk = pricing.AllInRiskUSD
		if isCall {
			decision = strategies.DecisionCallDebitSpread
			setup = "CALL_DEBIT_SPREAD"
		} else {
			decision = strategies.DecisionPutDebitSpread
			setup = "PUT_DEBIT_SPREAD"
		}
		debitOrCredit = fmt.Sprintf("DEBIT %.2f", pricing.EffectiveEntryDebit)
	case StrategyBearCall:
		if c.LongLegType != OptionTypeCall || c.ShortLegType != OptionTypeCall || c.LongLegStrike <= c.ShortLegStrike {
			return recommendationCandidate{waitReason: "invalid bear call structure", reasonCodes: []string{"INVALID_STRUCTURE"}}
		}
		credit := resolvedCredit(c)
		sm, err = risk.CalcCreditSpread(c.ShortLegStrike, c.LongLegStrike, credit, true)
		decision = strategies.DecisionBearCallCredit
		setup = "BEAR_CALL_CREDIT_SPREAD"
		debitOrCredit = fmt.Sprintf("CREDIT %.2f", credit)
	case StrategyBullPut:
		if c.LongLegType != OptionTypePut || c.ShortLegType != OptionTypePut || c.ShortLegStrike <= c.LongLegStrike {
			return recommendationCandidate{waitReason: "invalid bull put structure", reasonCodes: []string{"INVALID_STRUCTURE"}}
		}
		credit := resolvedCredit(c)
		sm, err = risk.CalcCreditSpread(c.ShortLegStrike, c.LongLegStrike, credit, false)
		decision = strategies.DecisionBullPutCredit
		setup = "BULL_PUT_CREDIT_SPREAD"
		debitOrCredit = fmt.Sprintf("CREDIT %.2f", credit)
	default:
		return recommendationCandidate{waitReason: "unknown strategy", reasonCodes: []string{"UNKNOWN_STRATEGY"}}
	}
	if err != nil {
		return recommendationCandidate{waitReason: err.Error(), reasonCodes: []string{"INVALID_SPREAD_MATH"}}
	}
	if riskCents, cerr := risk.MoneyCents(sm.MaxRisk); cerr != nil || riskCents > maxRiskCents {
		return recommendationCandidate{
			waitReason:  "max risk exceeded",
			reasonCodes: []string{"MAX_RISK_EXCEEDED"},
		}
	}

	totalScore := scorePacket(p, c, sm)
	if !scoring.ShouldTrade(scoring.Score{Total: totalScore}, cfg.Scoring.MinScoreTrade) {
		return recommendationCandidate{waitReason: "score below trade threshold", reasonCodes: []string{"LOW_SCORE"}}
	}

	reasonCodes := append(scoreReasonCodes(p, c, sm), extraReasons...)
	return recommendationCandidate{
		decision:          decision,
		setup:             setup,
		expiration:        exp,
		math:              sm,
		debitOrCredit:     debitOrCredit,
		spread:            formatSpread(c, exp),
		longContractID:    c.LongContractID,
		shortContractID:   c.ShortContractID,
		conservativeDebit: conservativeDebit,
		midpointDebit:     midpointDebit,
		exitCredit:        exitCredit,
		uncloseableQuote:  uncloseable,
		uncloseableReason: uncloseableReason,
		frictionUSD:       frictionUSD,
		frictionPct:       frictionPct,
		feeBreakdown:      feeBreakdown,
		allInMaxRisk:      allInRisk,
		takeProfit:        takeProfitPlan(c.StrategyHint),
		stopCondition:     fmt.Sprintf("invalidate below/above %.2f or close 1 trading session prior to expiration", p.Setup.InvalidationLevel),
		reasonCodes:       reasonCodes,
		totalScore:        totalScore,
		score:             sm.RiskReward + float64(totalScore),
	}
}

func scorePacket(p Packet, c OptionCandidate, math risk.SpreadMath) int {
	liquidity := 18
	if !wideBidAsk(c, 0.05) {
		liquidity += 4
	}
	if c.LongLegOpenInterest >= 500 && c.ShortLegOpenInterest >= 500 {
		liquidity += 3
	}

	setupScore := 10
	switch p.Setup.SetupType {
	case SetupBreakout, SetupBreakdown, SetupVWAPReclaim, SetupVWAPReject, SetupFailedRetest:
		setupScore = 20
	case SetupNewsPump:
		setupScore = 14
	case SetupChop, SetupUnknown:
		setupScore = 5
	}
	if strings.TrimSpace(p.Setup.ConfirmationNotes) != "" {
		setupScore += 3
	}

	market := 10
	if p.Underlying.RelativeVolume >= 1.5 {
		market += 4
	}
	if alignedWithBias(p, c) {
		market += 4
	}

	optionQuality := 12
	if c.LongLegVolume >= 100 && c.ShortLegVolume >= 100 {
		optionQuality += 4
	}
	if c.Notes != "" {
		optionQuality += 2
	}

	rr := 4
	if math.RiskReward >= 1.5 {
		rr = 8
	}
	if math.RiskReward >= 2.0 {
		rr = 10
	}

	return scoring.Calculate(liquidity, setupScore, market, optionQuality, rr).Total
}

func alignedWithBias(p Packet, c OptionCandidate) bool {
	switch p.Bias {
	case BiasBullish:
		return c.StrategyHint == StrategyCallDebit || c.StrategyHint == StrategyBullPut
	case BiasBearish:
		return c.StrategyHint == StrategyPutDebit || c.StrategyHint == StrategyBearCall
	default:
		return false
	}
}

func wideBidAsk(c OptionCandidate, maxSpread float64) bool {
	return legSpread(c.LongLegBid, c.LongLegAsk) > maxSpread || legSpread(c.ShortLegBid, c.ShortLegAsk) > maxSpread
}

func legSpread(bid, ask float64) float64 {
	mid := (bid + ask) / 2
	if mid <= 0 {
		return math.MaxFloat64
	}
	return (ask - bid) / mid
}

func resolvedDebit(c OptionCandidate) float64 {
	if math.IsNaN(c.LongLegAsk) || math.IsInf(c.LongLegAsk, 0) ||
		math.IsNaN(c.ShortLegBid) || math.IsInf(c.ShortLegBid, 0) ||
		math.IsNaN(c.EstimatedDebit) || math.IsInf(c.EstimatedDebit, 0) {
		return 0
	}
	conservative := c.LongLegAsk - c.ShortLegBid
	if c.LongLegAsk > 0 && c.ShortLegBid > 0 && conservative > 0 {
		if c.EstimatedDebit > conservative {
			return c.EstimatedDebit
		}
		return conservative
	}
	if c.EstimatedDebit > 0 {
		return c.EstimatedDebit
	}
	return 0
}

func resolvedCredit(c OptionCandidate) float64 {
	conservative := c.ShortLegBid - c.LongLegAsk
	if c.ShortLegBid > 0 && c.LongLegAsk > 0 && conservative > 0 {
		if c.EstimatedCredit > 0 && c.EstimatedCredit < conservative {
			return c.EstimatedCredit
		}
		return conservative
	}
	if c.EstimatedCredit > 0 {
		return c.EstimatedCredit
	}
	return (c.ShortLegBid+c.ShortLegAsk)/2 - (c.LongLegBid+c.LongLegAsk)/2
}

func shouldWaitForChop(p Packet) bool {
	if p.Setup.SetupType != SetupChop && p.Setup.SetupType != SetupUnknown {
		return false
	}
	nearVWAP := math.Abs(p.Underlying.CurrentPrice-p.Underlying.VWAP) <= math.Max(0.25, p.Underlying.CurrentPrice*0.0015)
	return nearVWAP && strings.TrimSpace(p.Setup.ConfirmationNotes) == ""
}

func formatSpread(c OptionCandidate, exp time.Time) string {
	return risk.FormatSpreadLabel(c.LongLegStrike, c.ShortLegStrike, string(c.LongLegType), exp)
}

func takeProfitPlan(hint StrategyHint) string {
	switch hint {
	case StrategyBearCall, StrategyBullPut:
		return "Take 30%-50% of max profit early; exit faster on adverse move."
	default:
		return "Scale at 30%-50%, leave runner to 70% if trend and volume hold."
	}
}

func scoreReasonCodes(p Packet, c OptionCandidate, math risk.SpreadMath) []string {
	codes := []string{"MANUAL_PACKET"}
	if alignedWithBias(p, c) {
		codes = append(codes, "BIAS_ALIGNED")
	}
	if math.RiskReward >= 1.5 {
		codes = append(codes, "GOOD_RR")
	}
	if p.Underlying.RelativeVolume >= 1.5 {
		codes = append(codes, "RELVOL_CONFIRMED")
	}
	if strings.TrimSpace(p.Setup.ConfirmationNotes) != "" {
		codes = append(codes, "CONFIRMED")
	}
	return codes
}

func containsString(values []string, target string) bool {
	for _, v := range values {
		if v == target {
			return true
		}
	}
	return false
}
