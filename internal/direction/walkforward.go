package direction

import (
	"fmt"
	"math"
	"sort"
	"time"
)

// Options configures the pre-registered walk-forward evaluation.
type Options struct {
	Lambda               float64   `json:"lambda"`
	MinTrainSessions     int       `json:"min_train_sessions"`
	TestWindowSessions   int       `json:"test_window_sessions"`
	StepSessions         int       `json:"step_sessions"`
	HoldoutFraction      float64   `json:"holdout_fraction"`
	Horizons             []int     `json:"horizons"`
	ExceedanceThresholds []float64 `json:"exceedance_thresholds"`
}

// DefaultOptions returns the frozen protocol hyperparameters.
func DefaultOptions() Options {
	return Options{
		Lambda:               1.0,
		MinTrainSessions:     756,
		TestWindowSessions:   252,
		StepSessions:         252,
		HoldoutFraction:      0.20,
		Horizons:             []int{3, 5, 10},
		ExceedanceThresholds: []float64{0.01, 0.02, 0.03},
	}
}

// Report is the full directional research output.
type Report struct {
	GeneratedAt        string          `json:"generated_at"`
	ProtocolSHA256     string          `json:"protocol_sha256,omitempty"`
	Options            Options         `json:"options"`
	ModelSpecs         []SpecSummary   `json:"model_specs"`
	Horizons           []HorizonReport `json:"horizons"`
	MultipleTesting    []BHTest        `json:"multiple_testing"`
	ResearchCandidates []string        `json:"research_candidates"`
	Notes              []string        `json:"notes"`
}

// SpecSummary documents a pre-registered model's feature names.
type SpecSummary struct {
	Name       string   `json:"name"`
	Hypothesis bool     `json:"hypothesis"`
	Features   []string `json:"features"`
}

// HorizonReport groups model results at one forward horizon.
type HorizonReport struct {
	Horizon            int              `json:"horizon_sessions"`
	MasterSessions     int              `json:"master_sessions"`
	SampleCount        int              `json:"sample_count"`
	WalkForwardFolds   int              `json:"walk_forward_folds"`
	DevelopmentSamples int              `json:"development_samples"`
	HoldoutSamples     int              `json:"holdout_samples"`
	HoldoutStartDate   string           `json:"holdout_start_date"`
	HoldoutStartIndex  int              `json:"holdout_start_index"`
	Coverage           []SymbolCoverage `json:"coverage"`
	Models             []ModelResult    `json:"models"`
}

// ModelResult carries walk-forward OOS and untouched holdout metrics for one model/horizon.
type ModelResult struct {
	Model       string      `json:"model"`
	Hypothesis  bool        `json:"hypothesis"`
	Features    []string    `json:"features"`
	WalkForward EvalMetrics `json:"walk_forward_oos"`
	Holdout     EvalMetrics `json:"holdout"`
}

// EvalMetrics is the evaluation summary for one model on one dataset split.
type EvalMetrics struct {
	N                     int                 `json:"n"`
	PositiveRate          float64             `json:"positive_rate"`
	BrierScore            float64             `json:"brier_score"`
	LogLoss               float64             `json:"log_loss"`
	Accuracy              float64             `json:"accuracy"`
	BaseBrierScore        float64             `json:"baseline_unconditional_brier"`
	BaseLogLoss           float64             `json:"baseline_unconditional_log_loss"`
	BrierSkill            float64             `json:"brier_skill_vs_unconditional"`
	LogLossSkill          float64             `json:"log_loss_skill_vs_unconditional"`
	ClusterBrierDiff      ClusterDiff         `json:"date_clustered_brier_diff_vs_unconditional"`
	Calibration           []CalibrationBucket `json:"calibration"`
	SymbolStability       SymbolStability     `json:"symbol_stability"`
	RegimeStability       []RegimeMetric      `json:"regime_stability"`
	Exceedance            []ExceedanceMetric  `json:"exceedance"`
	ConditionalReturnBins []ConditionalBin    `json:"conditional_return_bins"`
}

// ClusterDiff is a date-clustered paired Brier difference (model - unconditional).
type ClusterDiff struct {
	Dates    int     `json:"dates"`
	MeanDiff float64 `json:"mean_diff"`
	StdErr   float64 `json:"std_err"`
	CI95Low  float64 `json:"ci95_low"`
	CI95High float64 `json:"ci95_high"`
	TStat    float64 `json:"t_stat"`
	PValue   float64 `json:"p_value"`
}

// CalibrationBucket summarizes predicted probabilities in a 0.1-width bucket.
type CalibrationBucket struct {
	LowerBound       float64 `json:"lower_bound"`
	UpperBound       float64 `json:"upper_bound"`
	Count            int     `json:"count"`
	MeanPredicted    float64 `json:"mean_predicted"`
	ObservedPositive float64 `json:"observed_positive_rate"`
}

// SymbolStability reports per-symbol Brier and skill.
type SymbolStability struct {
	Symbols              []SymbolMetric `json:"symbols"`
	PositiveSkillSymbols int            `json:"positive_skill_symbols"`
	MinBrierSkill        float64        `json:"min_brier_skill"`
	MaxBrierSkill        float64        `json:"max_brier_skill"`
}

// SymbolMetric is one symbol's evaluation slice.
type SymbolMetric struct {
	Symbol     string  `json:"symbol"`
	N          int     `json:"n"`
	BrierScore float64 `json:"brier_score"`
	BaseBrier  float64 `json:"baseline_brier"`
	BrierSkill float64 `json:"brier_skill"`
}

// RegimeMetric is one market-regime slice.
type RegimeMetric struct {
	Regime     int     `json:"regime"`
	N          int     `json:"n"`
	BrierScore float64 `json:"brier_score"`
	BaseBrier  float64 `json:"baseline_brier"`
	BrierSkill float64 `json:"brier_skill"`
}

// ExceedanceMetric summarizes conditional magnitude-probability predictions.
type ExceedanceMetric struct {
	Threshold     float64 `json:"threshold"`
	MeanPredicted float64 `json:"mean_predicted_probability"`
	ObservedRate  float64 `json:"observed_rate"`
	BrierScore    float64 `json:"brier_score"`
}

// ConditionalBin reports realized returns grouped by predicted-probability decile.
type ConditionalBin struct {
	Bin       int        `json:"bin"`
	Count     int        `json:"count"`
	Quantiles [5]float64 `json:"quantiles_5_25_50_75_95"`
}

// BHTest records a Benjamini-Hochberg correction for one hypothesis/horizon test.
type BHTest struct {
	Model      string  `json:"model"`
	Horizon    int     `json:"horizon_sessions"`
	PValue     float64 `json:"p_value"`
	QValue     float64 `json:"q_value"`
	BrierSkill float64 `json:"brier_skill"`
	CI95Low    float64 `json:"ci95_low"`
}

type dateAgg struct {
	sum   float64
	count int
}

type calAgg struct {
	count   int
	sumPred float64
	sumPos  float64
}

type symAgg struct {
	n         int
	brier     float64
	baseBrier float64
}

type regAgg struct {
	n         int
	brier     float64
	baseBrier float64
}

type exceedAgg struct {
	predSum float64
	obs     int
	brier   float64
}

type accumulator struct {
	n           int
	pos         int
	brier       float64
	logLoss     float64
	baseBrier   float64
	baseLogLoss float64
	correct     int
	dateDiffs   map[string]*dateAgg
	calib       [10]calAgg
	symbols     map[string]*symAgg
	regimes     map[int]*regAgg
	exceed      []exceedAgg
	binReturns  [10][]float64
	thresholds  []float64
}

func newAccumulator(thresholds []float64) *accumulator {
	return &accumulator{
		dateDiffs:  map[string]*dateAgg{},
		symbols:    map[string]*symAgg{},
		regimes:    map[int]*regAgg{},
		exceed:     make([]exceedAgg, len(thresholds)),
		thresholds: thresholds,
	}
}

func (a *accumulator) add(s Sample, p, baseP float64, bin int, db *DistBin) {
	y := 0.0
	isPos := s.Ret > 0
	if isPos {
		y = 1
		a.pos++
	}
	a.n++
	p = clipProb(p)
	baseP = clipProb(baseP)
	br := (p - y) * (p - y)
	baseBr := (baseP - y) * (baseP - y)
	a.brier += br
	a.baseBrier += baseBr
	a.logLoss += -y*math.Log(p) - (1-y)*math.Log(1-p)
	a.baseLogLoss += -y*math.Log(baseP) - (1-y)*math.Log(1-baseP)
	if (p >= 0.5 && y == 1) || (p < 0.5 && y == 0) {
		a.correct++
	}
	d := a.dateDiffs[s.Date]
	if d == nil {
		d = &dateAgg{}
		a.dateDiffs[s.Date] = d
	}
	d.sum += br - baseBr
	d.count++
	ci := int(p * 10)
	if ci < 0 {
		ci = 0
	}
	if ci > 9 {
		ci = 9
	}
	a.calib[ci].count++
	a.calib[ci].sumPred += p
	a.calib[ci].sumPos += y
	sym := a.symbols[s.Symbol]
	if sym == nil {
		sym = &symAgg{}
		a.symbols[s.Symbol] = sym
	}
	sym.n++
	sym.brier += br
	sym.baseBrier += baseBr
	reg := a.regimes[s.Regime]
	if reg == nil {
		reg = &regAgg{}
		a.regimes[s.Regime] = reg
	}
	reg.n++
	reg.brier += br
	reg.baseBrier += baseBr
	if db != nil {
		a.binReturns[bin] = append(a.binReturns[bin], s.Ret)
		preds := []float64{db.PExceed1Pct, db.PExceed2Pct, db.PExceed3Pct}
		for i, thr := range a.thresholds {
			if i >= len(preds) {
				break
			}
			pr := preds[i]
			obs := 0.0
			if math.Abs(s.Ret) > thr {
				obs = 1
				a.exceed[i].obs++
			}
			a.exceed[i].predSum += pr
			a.exceed[i].brier += (pr - obs) * (pr - obs)
		}
	}
}

func (a *accumulator) finalize() EvalMetrics {
	m := EvalMetrics{N: a.n}
	if a.n == 0 {
		return m
	}
	fn := float64(a.n)
	m.PositiveRate = float64(a.pos) / fn
	m.BrierScore = a.brier / fn
	m.LogLoss = a.logLoss / fn
	m.Accuracy = float64(a.correct) / fn
	m.BaseBrierScore = a.baseBrier / fn
	m.BaseLogLoss = a.baseLogLoss / fn
	if m.BaseBrierScore > 0 {
		m.BrierSkill = 1 - m.BrierScore/m.BaseBrierScore
	}
	if m.BaseLogLoss > 0 {
		m.LogLossSkill = 1 - m.LogLoss/m.BaseLogLoss
	}
	m.ClusterBrierDiff = clusterDiff(a.dateDiffs)
	for i := 0; i < 10; i++ {
		ca := a.calib[i]
		if ca.count == 0 {
			continue
		}
		m.Calibration = append(m.Calibration, CalibrationBucket{
			LowerBound: float64(i) / 10, UpperBound: float64(i+1) / 10, Count: ca.count,
			MeanPredicted: ca.sumPred / float64(ca.count), ObservedPositive: ca.sumPos / float64(ca.count),
		})
	}
	// Symbol stability sorted by symbol for deterministic output.
	syms := make([]string, 0, len(a.symbols))
	for s := range a.symbols {
		syms = append(syms, s)
	}
	sort.Strings(syms)
	st := SymbolStability{MinBrierSkill: math.Inf(1), MaxBrierSkill: math.Inf(-1)}
	for _, s := range syms {
		sa := a.symbols[s]
		met := SymbolMetric{Symbol: s, N: sa.n, BrierScore: sa.brier / float64(sa.n), BaseBrier: sa.baseBrier / float64(sa.n)}
		if met.BaseBrier > 0 {
			met.BrierSkill = 1 - met.BrierScore/met.BaseBrier
		}
		if met.BrierSkill > 0 {
			st.PositiveSkillSymbols++
		}
		if met.BrierSkill < st.MinBrierSkill {
			st.MinBrierSkill = met.BrierSkill
		}
		if met.BrierSkill > st.MaxBrierSkill {
			st.MaxBrierSkill = met.BrierSkill
		}
		st.Symbols = append(st.Symbols, met)
	}
	if len(st.Symbols) == 0 {
		st.MinBrierSkill, st.MaxBrierSkill = 0, 0
	}
	m.SymbolStability = st
	for _, r := range []int{1, -1} {
		ra := a.regimes[r]
		if ra == nil || ra.n == 0 {
			continue
		}
		rm := RegimeMetric{Regime: r, N: ra.n, BrierScore: ra.brier / float64(ra.n), BaseBrier: ra.baseBrier / float64(ra.n)}
		if rm.BaseBrier > 0 {
			rm.BrierSkill = 1 - rm.BrierScore/rm.BaseBrier
		}
		m.RegimeStability = append(m.RegimeStability, rm)
	}
	for i, thr := range a.thresholds {
		if i >= len(a.exceed) {
			break
		}
		ea := a.exceed[i]
		m.Exceedance = append(m.Exceedance, ExceedanceMetric{
			Threshold: thr, MeanPredicted: ea.predSum / fn, ObservedRate: float64(ea.obs) / fn, BrierScore: ea.brier / fn,
		})
	}
	for b := 0; b < 10; b++ {
		rets := a.binReturns[b]
		if len(rets) == 0 {
			continue
		}
		sort.Float64s(rets)
		cb := ConditionalBin{Bin: b, Count: len(rets)}
		for qi, q := range []float64{0.05, 0.25, 0.50, 0.75, 0.95} {
			cb.Quantiles[qi] = quantileSorted(rets, q)
		}
		m.ConditionalReturnBins = append(m.ConditionalReturnBins, cb)
	}
	return m
}

func clusterDiff(dates map[string]*dateAgg) ClusterDiff {
	n := len(dates)
	if n == 0 {
		return ClusterDiff{}
	}
	keys := make([]string, 0, n)
	for k := range dates {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	vals := make([]float64, n)
	sum := 0.0
	for i, k := range keys {
		da := dates[k]
		vals[i] = da.sum / float64(da.count)
		sum += vals[i]
	}
	mean := sum / float64(n)
	var ss float64
	for _, v := range vals {
		d := v - mean
		ss += d * d
	}
	var se float64
	if n > 1 {
		se = math.Sqrt((ss / float64(n-1)) / float64(n))
	}
	if math.Abs(mean) < 1e-12 && se < 1e-12 {
		return ClusterDiff{Dates: n, MeanDiff: 0, StdErr: 0, CI95Low: 0, CI95High: 0, TStat: 0, PValue: 1}
	}
	out := ClusterDiff{Dates: n, MeanDiff: mean, StdErr: se, CI95Low: mean - 1.96*se, CI95High: mean + 1.96*se}
	if se > 0 {
		out.TStat = mean / se
		out.PValue = math.Erfc(math.Abs(out.TStat) / math.Sqrt2)
	} else if mean != 0 {
		out.TStat = math.Copysign(math.Inf(1), mean)
		out.PValue = 0
	} else {
		out.PValue = 1
	}
	return out
}

type modelState struct {
	spec Spec
	oos  *accumulator
	hold *accumulator
}

func processSplit(train, test []Sample, states []modelState, holdout bool, thresholds []float64, lambda float64) error {
	if len(train) < 30 || len(test) == 0 {
		return nil
	}
	models := make([]*LogisticModel, len(states))
	dms := make([]*DistModel, len(states))
	for i, st := range states {
		m, err := FitLogistic(train, st.spec, lambda)
		if err != nil {
			return err
		}
		dm, err := BuildDistModel(m, train)
		if err != nil {
			return err
		}
		models[i] = m
		dms[i] = dm
	}
	// Baseline unconditional predictions for paired comparisons.
	baseIdx := 0
	for i, st := range states {
		if st.spec.Name == "B0_unconditional" {
			baseIdx = i
			break
		}
	}
	basePreds := make([]float64, len(test))
	for ti, s := range test {
		basePreds[ti] = models[baseIdx].Predict(s.Features)
	}
	for i, st := range states {
		acc := st.oos
		if holdout {
			acc = st.hold
		}
		for ti, s := range test {
			p := models[i].Predict(s.Features)
			bin := dms[i].Assign(p)
			var db *DistBin
			if bin >= 0 && bin < len(dms[i].Bins) {
				db = &dms[i].Bins[bin]
			}
			acc.add(s, p, basePreds[ti], bin, db)
		}
	}
	return nil
}

// Evaluate runs the frozen walk-forward and single holdout evaluation.
func Evaluate(a Archive, opts Options, protocolHash string) (*Report, error) {
	if opts.Horizons == nil || len(opts.Horizons) == 0 {
		opts.Horizons = []int{3, 5, 10}
	}
	if len(opts.ExceedanceThresholds) == 0 {
		opts.ExceedanceThresholds = []float64{0.01, 0.02, 0.03}
	}
	report := &Report{
		GeneratedAt:        time.Now().UTC().Format(time.RFC3339),
		ProtocolSHA256:     protocolHash,
		Options:            opts,
		ResearchCandidates: []string{},
	}
	for _, sp := range ModelSpecs {
		ss := SpecSummary{Name: sp.Name, Hypothesis: sp.Hypothesis, Features: []string{}}
		for _, fi := range sp.Features {
			ss.Features = append(ss.Features, FeatureNames[fi])
		}
		report.ModelSpecs = append(report.ModelSpecs, ss)
	}
	for _, h := range opts.Horizons {
		ds, err := BuildDataset(a, h)
		if err != nil {
			return nil, err
		}
		hr, err := evaluateHorizon(ds, opts)
		if err != nil {
			return nil, err
		}
		report.Horizons = append(report.Horizons, hr)
	}
	// Benjamini-Hochberg over hypothesis x horizon walk-forward tests.
	m := len(report.Horizons) * 5
	type ref struct{ h, mi int }
	var refs []ref
	for hi := range report.Horizons {
		for mi := range report.Horizons[hi].Models {
			if report.Horizons[hi].Models[mi].Hypothesis {
				refs = append(refs, ref{hi, mi})
			}
		}
	}
	tests := make([]BHTest, 0, len(refs))
	for _, r := range refs {
		mr := report.Horizons[r.h].Models[r.mi]
		tests = append(tests, BHTest{
			Model: mr.Model, Horizon: report.Horizons[r.h].Horizon,
			PValue: mr.WalkForward.ClusterBrierDiff.PValue, BrierSkill: mr.WalkForward.BrierSkill,
			CI95Low: mr.WalkForward.ClusterBrierDiff.CI95Low,
		})
	}
	sort.Slice(tests, func(i, j int) bool {
		if tests[i].PValue == tests[j].PValue {
			if tests[i].Model == tests[j].Model {
				return tests[i].Horizon < tests[j].Horizon
			}
			return tests[i].Model < tests[j].Model
		}
		return tests[i].PValue < tests[j].PValue
	})
	if len(tests) > 0 && m == 0 {
		m = len(tests)
	}
	for i := range tests {
		q := tests[i].PValue * float64(m) / float64(i+1)
		if q > 1 {
			q = 1
		}
		tests[i].QValue = q
	}
	for i := len(tests) - 2; i >= 0; i-- {
		if tests[i+1].QValue < tests[i].QValue {
			tests[i].QValue = tests[i+1].QValue
		}
	}
	report.MultipleTesting = tests
	// Research candidate criterion, evaluated without using holdout for selection.
	qByKey := map[string]float64{}
	for _, t := range tests {
		qByKey[fmt.Sprintf("%d/%s", t.Horizon, t.Model)] = t.QValue
	}
	for _, hr := range report.Horizons {
		for _, mr := range hr.Models {
			if !mr.Hypothesis {
				continue
			}
			cd := mr.WalkForward.ClusterBrierDiff
			q := qByKey[fmt.Sprintf("%d/%s", hr.Horizon, mr.Model)]
			if mr.WalkForward.BrierSkill > 0 && cd.CI95Low > 0 && q < 0.05 && mr.Holdout.BrierSkill > 0 {
				report.ResearchCandidates = append(report.ResearchCandidates, fmt.Sprintf("%s@h%d", mr.Model, hr.Horizon))
			}
		}
	}
	report.Notes = []string{
		"Directional research on adjusted daily underlying closes only; does not establish profitable option execution.",
		"Holdout was not used for feature, model, threshold or hypothesis selection; all decisions were pre-registered.",
		"Conditional exceedance/quantiles are empirical training-fold decile estimates, not separate magnitude classifiers.",
		"Multiple-testing correction is Benjamini-Hochberg across all hypothesis x horizon walk-forward tests.",
	}
	return report, nil
}

func evaluateHorizon(ds *Dataset, opts Options) (HorizonReport, error) {
	hr := HorizonReport{
		Horizon:        ds.Horizon,
		MasterSessions: len(ds.Dates),
		SampleCount:    len(ds.Samples),
	}
	// Coverage in deterministic target order.
	for _, sym := range TargetSymbols {
		if cov, ok := ds.Coverage[sym]; ok {
			hr.Coverage = append(hr.Coverage, cov)
		}
	}
	if len(ds.Dates) == 0 {
		return hr, fmt.Errorf("empty master calendar")
	}
	holdoutIdx := int(math.Floor((1 - opts.HoldoutFraction) * float64(len(ds.Dates))))
	if holdoutIdx < 1 {
		holdoutIdx = 1
	}
	if holdoutIdx > len(ds.Dates) {
		holdoutIdx = len(ds.Dates)
	}
	hr.HoldoutStartIndex = holdoutIdx
	if holdoutIdx < len(ds.Dates) {
		hr.HoldoutStartDate = ds.Dates[holdoutIdx]
	}
	var dev, holdTest []Sample
	for _, s := range ds.Samples {
		if s.DateIdx+ds.Horizon < holdoutIdx {
			hr.DevelopmentSamples++
			dev = append(dev, s)
		} else if s.DateIdx >= holdoutIdx {
			hr.HoldoutSamples++
			holdTest = append(holdTest, s)
		}
	}
	states := make([]modelState, len(ModelSpecs))
	for i, sp := range ModelSpecs {
		states[i] = modelState{spec: sp, oos: newAccumulator(opts.ExceedanceThresholds), hold: newAccumulator(opts.ExceedanceThresholds)}
	}
	// Walk-forward folds on development period only.
	folds := 0
	for start := opts.MinTrainSessions; start < holdoutIdx; start += opts.StepSessions {
		end := start + opts.TestWindowSessions
		if end > holdoutIdx {
			end = holdoutIdx
		}
		var train, test []Sample
		for _, s := range dev {
			if s.DateIdx+ds.Horizon < start {
				train = append(train, s)
			}
			if s.DateIdx >= start && s.DateIdx < end {
				test = append(test, s)
			}
		}
		if len(test) == 0 {
			continue
		}
		if err := processSplit(train, test, states, false, opts.ExceedanceThresholds, opts.Lambda); err != nil {
			return hr, err
		}
		folds++
	}
	// Single untouched holdout evaluation: train on all development samples whose label
	// doesn't overlap the holdout start.
	var holdTrain []Sample
	for _, s := range dev {
		if s.DateIdx+ds.Horizon < holdoutIdx {
			holdTrain = append(holdTrain, s)
		}
	}
	if len(holdTest) > 0 {
		if err := processSplit(holdTrain, holdTest, states, true, opts.ExceedanceThresholds, opts.Lambda); err != nil {
			return hr, err
		}
	}
	// Add fold count into notes? stored via model? put in report options? Leave in HorizonReport? Add Folds field maybe.
	hr.WalkForwardFolds = folds
	for i, st := range states {
		featNames := make([]string, 0, len(st.spec.Features))
		for _, fi := range st.spec.Features {
			featNames = append(featNames, FeatureNames[fi])
		}
		hr.Models = append(hr.Models, ModelResult{
			Model: st.spec.Name, Hypothesis: st.spec.Hypothesis, Features: featNames,
			WalkForward: st.oos.finalize(), Holdout: st.hold.finalize(),
		})
		_ = i
	}
	return hr, nil
}
