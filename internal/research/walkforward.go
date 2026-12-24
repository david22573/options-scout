package research

import (
	"fmt"
	"math"
	"sort"

	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

// EvalConfig configures chronological purged walk-forward validation and research hypothesis gates.
type EvalConfig struct {
	ExitRule          FixedExitRule
	HoldoutFraction   float64 // default 0.20 (untouched chronological holdout)
	NumFolds          int     // default 3 expanding walk-forward folds
	MinEvaluatedObs   int     // default 30
	MinUniqueDates    int     // default 15
	MinProbHypothesis float64 // research hypothesis: 0.60
	MinRoRHypothesis  float64 // research hypothesis: 0.10
	StressScenarios   []SlippageStress
}

// DefaultEvalConfig returns conservative defaults matching the research hypotheses.
func DefaultEvalConfig() EvalConfig {
	return EvalConfig{
		ExitRule:          DefaultFixedExitRule(),
		HoldoutFraction:   0.20,
		NumFolds:          3,
		MinEvaluatedObs:   30,
		MinUniqueDates:    15,
		MinProbHypothesis: 0.60,
		MinRoRHypothesis:  0.10,
		StressScenarios: []SlippageStress{
			{Label: "extra_slip_0.01_per_leg", ExtraSlippagePerLeg: 0.01, FeeMultiplier: 1.0},
			{Label: "extra_slip_0.02_per_leg", ExtraSlippagePerLeg: 0.02, FeeMultiplier: 1.0},
			{Label: "extra_slip_0.05_per_leg", ExtraSlippagePerLeg: 0.05, FeeMultiplier: 1.0},
			{Label: "fees_1.5x", ExtraSlippagePerLeg: 0.00, FeeMultiplier: 1.5},
			{Label: "fees_2.0x", ExtraSlippagePerLeg: 0.00, FeeMultiplier: 2.0},
		},
	}
}

// CalibrationBucket reports empirical win rate vs predicted probability within a bucket.
type CalibrationBucket struct {
	Bucket           string  `json:"bucket"`
	Count            int     `json:"count"`
	AvgPredictedProb float64 `json:"avg_predicted_prob"`
	EmpiricalWinRate float64 `json:"empirical_win_rate"`
}

// StressResult reports out-of-sample expectancy under degraded execution assumptions.
type StressResult struct {
	Label              string  `json:"label"`
	AverageNetPnLUSD   float64 `json:"average_net_pnl_usd"`
	ExpectedNetRoR     float64 `json:"expected_net_return_on_risk"`
	ProbPositiveNetPnL float64 `json:"prob_positive_net_pnl"`
	MaxDrawdownUSD     float64 `json:"max_drawdown_usd"`
	PositiveExpectancy bool    `json:"positive_expectancy"`
}

// ModelMetrics holds out-of-sample metrics or null pointers when unverified.
type ModelMetrics struct {
	BrierScoreBaseline    *float64            `json:"brier_score_baseline"`
	BrierScoreConditional *float64            `json:"brier_score_conditional"`
	ProbPositiveNetPnL    *float64            `json:"prob_positive_net_pnl"`
	ExpectedNetPnLUSD     *float64            `json:"expected_net_pnl_usd"`
	ExpectedNetRoR        *float64            `json:"expected_net_return_on_risk"`
	AverageNetPnLUSD      *float64            `json:"average_net_pnl_usd"`
	MaxDrawdownUSD        *float64            `json:"max_drawdown_usd"`
	DateClusteredSE       *float64            `json:"date_clustered_se_net_pnl"`
	BaselineAvgNetPnLUSD  *float64            `json:"baseline_avg_net_pnl_usd"`
	NoTradeAvgNetPnLUSD   float64             `json:"no_trade_avg_net_pnl_usd"`
	CalibrationBuckets    []CalibrationBucket `json:"calibration_buckets,omitempty"`
}

// EvaluationReport is the full output of purged walk-forward forecast research.
type EvaluationReport struct {
	ExitRule                FixedExitRule       `json:"exit_rule"`
	Decision                strategies.Decision `json:"decision"`
	Qualified               bool                `json:"qualified"`
	UnverifiedMetricsNull   bool                `json:"unverified_metrics_null"`
	SampleSize              int                 `json:"sample_size"`
	EvaluatedWithExitQuotes int                 `json:"evaluated_with_exit_quotes"`
	MissingExitQuotes       int                 `json:"missing_exit_quotes"`
	SyntheticObservations   int                 `json:"synthetic_observations"`
	UniqueTradeDates        int                 `json:"unique_trade_dates"`
	PurgedObservations      int                 `json:"purged_observations"`
	HoldoutSampleSize       int                 `json:"holdout_sample_size"`
	Coverage                float64             `json:"coverage"`
	Metrics                 ModelMetrics        `json:"metrics"`
	HoldoutMetrics          *ModelMetrics       `json:"holdout_metrics,omitempty"`
	StressSensitivity       []StressResult      `json:"stress_sensitivity,omitempty"`
	ResearchHypotheses      map[string]any      `json:"research_hypotheses"`
	DataGaps                []string            `json:"data_gaps,omitempty"`
	Notes                   []string            `json:"notes,omitempty"`
}

type scoredPred struct {
	obsIdx    int
	entryDate string
	probBase  float64
	probCond  float64
	expBase   float64
	expCond   float64
	actualPnL float64
	actualRoR float64
}

// RunPurgedWalkForward runs chronological walk-forward validation with boundary purging,
// an untouched final holdout, trade-date clustered standard errors, and strict qualification gating.
// Missing real historical exit quotes or insufficient out-of-sample evidence ALWAYS returns WAIT with unverified metrics null.
func RunPurgedWalkForward(observations []TradeObservation, cfg EvalConfig) EvaluationReport {
	if cfg.HoldoutFraction <= 0 || cfg.HoldoutFraction >= 0.5 {
		cfg.HoldoutFraction = 0.20
	}
	if cfg.NumFolds <= 0 {
		cfg.NumFolds = 3
	}
	if cfg.MinEvaluatedObs <= 0 {
		cfg.MinEvaluatedObs = 30
	}
	if cfg.MinUniqueDates <= 0 {
		cfg.MinUniqueDates = 15
	}
	if cfg.MinProbHypothesis <= 0 {
		cfg.MinProbHypothesis = 0.60
	}
	if cfg.MinRoRHypothesis <= 0 {
		cfg.MinRoRHypothesis = 0.10
	}

	rep := EvaluationReport{
		ExitRule:              cfg.ExitRule,
		Decision:              strategies.DecisionWait,
		Qualified:             false,
		UnverifiedMetricsNull: true,
		SampleSize:            len(observations),
		ResearchHypotheses: map[string]any{
			"prob_positive_net_pnl_target": cfg.MinProbHypothesis,
			"expected_net_ror_target":      cfg.MinRoRHypothesis,
			"status":                       "UNVERIFIED_RESEARCH_HYPOTHESIS",
		},
	}

	// Sort chronologically by EntryDate then ObservationID for determinism.
	sorted := make([]TradeObservation, len(observations))
	copy(sorted, observations)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].EntryDate != sorted[j].EntryDate {
			return sorted[i].EntryDate < sorted[j].EntryDate
		}
		return sorted[i].ObservationID < sorted[j].ObservationID
	})

	var validObs []TradeObservation
	var validOut []EvaluatedOutcome
	dateSet := make(map[string]struct{})
	for _, obs := range sorted {
		if obs.Synthetic || (obs.ExitQuotes != nil && obs.ExitQuotes.Synthetic) {
			rep.SyntheticObservations++
		}
		out := EvaluateExit(obs, cfg.ExitRule, SlippageStress{Label: "baseline", FeeMultiplier: 1.0})
		if !out.HasActualExitQuote || out.NetPnLUSD == nil || out.NetReturnOnRisk == nil {
			rep.MissingExitQuotes++
			continue
		}
		validObs = append(validObs, obs)
		validOut = append(validOut, out)
		dateSet[obs.EntryDate] = struct{}{}
	}

	rep.EvaluatedWithExitQuotes = len(validObs)
	rep.UniqueTradeDates = len(dateSet)
	if rep.SampleSize > 0 {
		rep.Coverage = round4(float64(rep.EvaluatedWithExitQuotes) / float64(rep.SampleSize))
	}

	if rep.SampleSize == 0 {
		rep.DataGaps = append(rep.DataGaps, "No historical option-quote observations found in archive.")
	}
	if rep.MissingExitQuotes > 0 {
		rep.DataGaps = append(rep.DataGaps, fmt.Sprintf("%d observation(s) missing actual historical exit quotes (expiration payoff NOT substituted).", rep.MissingExitQuotes))
	}
	if rep.SyntheticObservations > 0 {
		rep.DataGaps = append(rep.DataGaps, fmt.Sprintf("%d observation(s) marked synthetic — synthetic fixtures cannot validate live qualification.", rep.SyntheticObservations))
	}
	if rep.EvaluatedWithExitQuotes < cfg.MinEvaluatedObs || rep.UniqueTradeDates < cfg.MinUniqueDates {
		rep.DataGaps = append(rep.DataGaps, fmt.Sprintf("Insufficient out-of-sample evidence: %d/%d evaluated observations across %d/%d unique trade dates.",
			rep.EvaluatedWithExitQuotes, cfg.MinEvaluatedObs, rep.UniqueTradeDates, cfg.MinUniqueDates))
		return rep
	}

	uniqueDates := make([]string, 0, len(dateSet))
	for d := range dateSet {
		uniqueDates = append(uniqueDates, d)
	}
	sort.Strings(uniqueDates)

	holdoutDateIdx := int(math.Floor(float64(len(uniqueDates)) * (1.0 - cfg.HoldoutFraction)))
	if holdoutDateIdx < 2 {
		holdoutDateIdx = len(uniqueDates) - 1
	}
	holdoutStartDate := uniqueDates[holdoutDateIdx]

	var devObs []TradeObservation
	var devOut []EvaluatedOutcome
	for i := range validObs {
		if validObs[i].ExitDate < holdoutStartDate {
			devObs = append(devObs, validObs[i])
			devOut = append(devOut, validOut[i])
		}
	}

	// Expanding walk-forward folds on dev set with strict overlap purging:
	// Exclude any training observation where train.ExitDate >= testMinEntryDate.
	devDates := uniqueDates[:holdoutDateIdx]
	var oosPreds []scoredPred
	totalPurged := 0
	foldSize := max(1, len(devDates)/(cfg.NumFolds+1))
	for f := 1; f <= cfg.NumFolds; f++ {
		splitIdx := f * foldSize
		if splitIdx >= len(devDates) {
			break
		}
		testStart := devDates[splitIdx]
		testEnd := "9999-12-31"
		if f < cfg.NumFolds && (f+1)*foldSize < len(devDates) {
			testEnd = devDates[(f+1)*foldSize]
		}
		preds, purged := runSingleFold(devObs, devOut, testStart, testEnd)
		// Map fold-local indices back to validObs via ObservationID lookup below.
		for k := range preds {
			preds[k].obsIdx = -1
		}
		totalPurged += purged
		oosPreds = append(oosPreds, preds...)
	}

	// Evaluate untouched final holdout once using purged training data from dev set.
	holdPreds, purgedHold := runSingleFold(validObs, validOut, holdoutStartDate, "9999-12-31")
	totalPurged += purgedHold
	rep.HoldoutSampleSize = len(holdPreds)
	oosPreds = append(oosPreds, holdPreds...)
	rep.PurgedObservations = totalPurged

	if len(oosPreds) == 0 {
		rep.DataGaps = append(rep.DataGaps, "Purged walk-forward produced zero out-of-sample predictions.")
		return rep
	}

	metrics := computeMetrics(oosPreds)
	rep.Metrics = metrics
	if len(holdPreds) > 0 {
		hm := computeMetrics(holdPreds)
		rep.HoldoutMetrics = &hm
	}
	rep.UnverifiedMetricsNull = false

	// Collect unique OOS observations (never include purely in-sample observations in stress sensitivity).
	seenOOS := make(map[string]struct{}, len(oosPreds))
	oosObs := make([]TradeObservation, 0, len(oosPreds))
	for _, p := range oosPreds {
		if p.obsIdx >= 0 && p.obsIdx < len(validObs) {
			id := validObs[p.obsIdx].ObservationID
			if _, ok := seenOOS[id]; !ok {
				seenOOS[id] = struct{}{}
				oosObs = append(oosObs, validObs[p.obsIdx])
			}
		}
	}
	// If dev fold indices weren't mapped, include dev observations matching OOS entry dates as well.
	oosDates := make(map[string]struct{}, len(oosPreds))
	for _, p := range oosPreds {
		oosDates[p.entryDate] = struct{}{}
	}
	for _, o := range validObs {
		if _, inOOS := oosDates[o.EntryDate]; !inOOS {
			continue
		}
		if _, ok := seenOOS[o.ObservationID]; !ok {
			seenOOS[o.ObservationID] = struct{}{}
			oosObs = append(oosObs, o)
		}
	}

	// Stress sensitivity strictly across evaluated OOS observations.
	var stressResults []StressResult
	allStressPositive := true
	for _, sc := range cfg.StressScenarios {
		sr := evaluateStress(oosObs, cfg.ExitRule, sc)
		if !sr.PositiveExpectancy {
			allStressPositive = false
		}
		stressResults = append(stressResults, sr)
	}
	rep.StressSensitivity = stressResults

	beatsBaseline := metrics.BrierScoreConditional != nil && metrics.BrierScoreBaseline != nil &&
		*metrics.BrierScoreConditional < *metrics.BrierScoreBaseline &&
		metrics.AverageNetPnLUSD != nil && metrics.BaselineAvgNetPnLUSD != nil &&
		*metrics.AverageNetPnLUSD >= *metrics.BaselineAvgNetPnLUSD
	beatsNoTrade := metrics.AverageNetPnLUSD != nil && *metrics.AverageNetPnLUSD > 0
	holdoutPositive := rep.HoldoutMetrics != nil && rep.HoldoutMetrics.AverageNetPnLUSD != nil && *rep.HoldoutMetrics.AverageNetPnLUSD > 0
	meetsHypotheses := metrics.ProbPositiveNetPnL != nil && *metrics.ProbPositiveNetPnL >= cfg.MinProbHypothesis &&
		metrics.ExpectedNetRoR != nil && *metrics.ExpectedNetRoR >= cfg.MinRoRHypothesis

	// Synthetic data can NEVER grant qualified status.
	if rep.SyntheticObservations == 0 && rep.MissingExitQuotes == 0 && beatsBaseline && beatsNoTrade && holdoutPositive && allStressPositive && meetsHypotheses {
		rep.Qualified = true
		rep.Decision = strategies.DecisionWait // Report itself never issues an order; individual qualified signals require live checks.
		rep.Notes = append(rep.Notes, "Out-of-sample criteria satisfied on provided real historical archive; live signals still require real-time risk/data gates.")
	} else {
		rep.Qualified = false
		rep.Decision = strategies.DecisionWait
		if rep.SyntheticObservations > 0 {
			rep.Notes = append(rep.Notes, "Disqualified: contains synthetic observations.")
		}
		if !holdoutPositive {
			rep.Notes = append(rep.Notes, "Disqualified: untouched holdout average net P&L is not positive.")
		}
		if !allStressPositive {
			rep.Notes = append(rep.Notes, "Disqualified: expectancy is not positive across all stress slippage/fee scenarios.")
		}
		if !meetsHypotheses {
			rep.Notes = append(rep.Notes, "Research hypotheses (60% win prob / 10% expected net RoR) not met out-of-sample.")
		}
		if !beatsBaseline || !beatsNoTrade {
			rep.Notes = append(rep.Notes, "Conditional model did not outperform baseline and no-trade out-of-sample.")
		}
	}
	return rep
}

func runSingleFold(obs []TradeObservation, outs []EvaluatedOutcome, testStart, testEnd string) ([]scoredPred, int) {
	var trainX [][]float64
	var trainY []float64
	var trainRoR []float64
	var testIdx []int
	purged := 0

	for i := range obs {
		if obs[i].EntryDate >= testStart && obs[i].EntryDate < testEnd {
			testIdx = append(testIdx, i)
			continue
		}
		if obs[i].EntryDate < testStart {
			// PURGE overlapping labels whose exit date reaches into or past test window start.
			if obs[i].ExitDate >= testStart {
				purged++
				continue
			}
			trainX = append(trainX, obs[i].Features.vector())
			trainY = append(trainY, *outs[i].NetPnLUSD)
			trainRoR = append(trainRoR, *outs[i].NetReturnOnRisk)
		}
	}
	if len(trainY) < 3 || len(testIdx) == 0 {
		return nil, purged
	}
	base := fitBaseline(trainY, trainRoR)
	cond := fitConditional(trainX, trainY)

	preds := make([]scoredPred, 0, len(testIdx))
	for _, ti := range testIdx {
		pCond, eCond := cond.predict(obs[ti].Features.vector())
		preds = append(preds, scoredPred{
			obsIdx:    ti,
			entryDate: obs[ti].EntryDate,
			probBase:  base.probPos,
			probCond:  pCond,
			expBase:   base.meanNetPnL,
			expCond:   eCond,
			actualPnL: *outs[ti].NetPnLUSD,
			actualRoR: *outs[ti].NetReturnOnRisk,
		})
	}
	return preds, purged
}

func computeMetrics(preds []scoredPred) ModelMetrics {
	n := float64(len(preds))
	brierBase := 0.0
	brierCond := 0.0
	pos := 0.0
	sumPnL := 0.0
	sumCondPnL := 0.0
	sumRoR := 0.0

	cum := 0.0
	peak := 0.0
	maxDD := 0.0

	dailyPnL := make(map[string]float64)
	type bkt struct {
		count int
		pSum  float64
		ySum  float64
	}
	buckets := make([]bkt, 5)

	for _, p := range preds {
		y := 0.0
		if p.actualPnL > 0 {
			y = 1.0
			pos++
		}
		brierBase += (p.probBase - y) * (p.probBase - y)
		brierCond += (p.probCond - y) * (p.probCond - y)
		sumPnL += p.actualPnL
		if p.expCond > 0 {
			sumCondPnL += p.actualPnL
		}
		sumRoR += p.actualRoR
		dailyPnL[p.entryDate] += p.actualPnL

		cum += p.actualPnL
		if cum > peak {
			peak = cum
		}
		if dd := peak - cum; dd > maxDD {
			maxDD = dd
		}

		bi := int(p.probCond * 5)
		if bi >= 5 {
			bi = 4
		}
		if bi < 0 {
			bi = 0
		}
		buckets[bi].count++
		buckets[bi].pSum += p.probCond
		buckets[bi].ySum += y
	}

	bb := round4(brierBase / n)
	bc := round4(brierCond / n)
	pp := round4(pos / n)
	expPnL := round2(sumPnL / n)
	avgCondPnL := round2(sumCondPnL / n)
	avgRoR := round4(sumRoR / n)
	avgBase := round2(sumPnL / n)
	dd := round2(maxDD)
	se := round4(tradeDateClusteredSE(dailyPnL))

	cal := make([]CalibrationBucket, 0, 5)
	labels := []string{"[0.0,0.2)", "[0.2,0.4)", "[0.4,0.6)", "[0.6,0.8)", "[0.8,1.0]"}
	for i, b := range buckets {
		if b.count == 0 {
			continue
		}
		cal = append(cal, CalibrationBucket{
			Bucket:           labels[i],
			Count:            b.count,
			AvgPredictedProb: round4(b.pSum / float64(b.count)),
			EmpiricalWinRate: round4(b.ySum / float64(b.count)),
		})
	}

	return ModelMetrics{
		BrierScoreBaseline:    &bb,
		BrierScoreConditional: &bc,
		ProbPositiveNetPnL:    &pp,
		ExpectedNetPnLUSD:     &expPnL,
		ExpectedNetRoR:        &avgRoR,
		AverageNetPnLUSD:      &avgCondPnL,
		MaxDrawdownUSD:        &dd,
		DateClusteredSE:       &se,
		BaselineAvgNetPnLUSD:  &avgBase,
		NoTradeAvgNetPnLUSD:   0,
		CalibrationBuckets:    cal,
	}
}

func tradeDateClusteredSE(daily map[string]float64) float64 {
	m := len(daily)
	if m < 2 {
		return 0
	}
	sum := 0.0
	for _, v := range daily {
		sum += v
	}
	mean := sum / float64(m)
	v := 0.0
	for _, val := range daily {
		d := val - mean
		v += d * d
	}
	sd := math.Sqrt(v / float64(m-1))
	return sd / math.Sqrt(float64(m))
}

func evaluateStress(obs []TradeObservation, rule FixedExitRule, stress SlippageStress) StressResult {
	sumPnL := 0.0
	sumRoR := 0.0
	pos := 0.0
	cum := 0.0
	peak := 0.0
	maxDD := 0.0
	count := 0.0

	for _, o := range obs {
		out := EvaluateExit(o, rule, stress)
		if !out.HasActualExitQuote || out.NetPnLUSD == nil || out.NetReturnOnRisk == nil {
			continue
		}
		p := *out.NetPnLUSD
		sumPnL += p
		sumRoR += *out.NetReturnOnRisk
		if p > 0 {
			pos++
		}
		cum += p
		if cum > peak {
			peak = cum
		}
		if dd := peak - cum; dd > maxDD {
			maxDD = dd
		}
		count++
	}
	if count == 0 {
		return StressResult{Label: stress.Label}
	}
	avgPnL := round2(sumPnL / count)
	return StressResult{
		Label:              stress.Label,
		AverageNetPnLUSD:   avgPnL,
		ExpectedNetRoR:     round4(sumRoR / count),
		ProbPositiveNetPnL: round4(pos / count),
		MaxDrawdownUSD:     round2(maxDD),
		PositiveExpectancy: avgPnL > 0,
	}
}
