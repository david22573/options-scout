package direction

import (
	"fmt"
	"math"
	"sort"
)

// Spec is a pre-registered model or baseline feature set.
type Spec struct {
	Name       string
	Features   []int
	Hypothesis bool
}

// ModelSpecs are fixed before holdout evaluation and match docs/DIRECTIONAL_RESEARCH_PROTOCOL.md.
var ModelSpecs = []Spec{
	{Name: "B0_unconditional", Features: nil},
	{Name: "B1_momentum_20d", Features: []int{FRet20}},
	{Name: "H1_relative_strength", Features: []int{FRsMarket5, FRsMarket20, FRsSector5, FRsSector20}, Hypothesis: true},
	{Name: "H2_volatility_trend", Features: []int{FVolTrend20, FVolTrend50}, Hypothesis: true},
	{Name: "H3_exhaustion_mean_reversion", Features: []int{FExhaustion5, FRSI14Norm, FDistHigh20}, Hypothesis: true},
	{Name: "H4_volume_confirmed_momentum", Features: []int{FVolumeMom20, FVolumeMom5}, Hypothesis: true},
	{Name: "H5_regime_conditioned", Features: []int{FRsMarket20, FVolTrend20, FExhaustion5, FRegime, FRsMarket20xRegime, FVolTrend20xRegime, FExhaustion5xRegime}, Hypothesis: true},
}

// LogisticModel is an L2-regularized logistic regression on standardized features.
type LogisticModel struct {
	Spec      Spec
	Means     []float64
	Stds      []float64
	Coef      []float64 // feature coefficients (standardized space)
	Intercept float64
	Lambda    float64
	TrainN    int
}

// FitLogistic fits the pre-registered logistic model with Newton/IRLS on samples.
func FitLogistic(samples []Sample, spec Spec, lambda float64) (*LogisticModel, error) {
	if len(samples) == 0 {
		return nil, fmt.Errorf("direction: no training samples for %s", spec.Name)
	}
	n := len(samples)
	ys := make([]float64, n)
	pos := 0
	for i, s := range samples {
		if s.Ret > 0 {
			ys[i] = 1
			pos++
		}
	}
	rate := float64(pos) / float64(n)
	if rate <= 0 {
		rate = 1e-6
	}
	if rate >= 1 {
		rate = 1 - 1e-6
	}
	m := &LogisticModel{Spec: spec, Lambda: lambda, TrainN: n}
	if len(spec.Features) == 0 {
		m.Intercept = logit(rate)
		return m, nil
	}
	d := len(spec.Features)
	m.Means = make([]float64, d)
	m.Stds = make([]float64, d)
	for j, fi := range spec.Features {
		sum := 0.0
		for _, s := range samples {
			sum += s.Features[fi]
		}
		mean := sum / float64(n)
		ss := 0.0
		for _, s := range samples {
			v := s.Features[fi] - mean
			ss += v * v
		}
		std := math.Sqrt(ss / float64(n))
		if !isFinite(std) || std < 1e-12 {
			std = 1
		}
		m.Means[j] = mean
		m.Stds[j] = std
	}
	// Design columns include intercept at index 0.
	cols := d + 1
	w := make([]float64, cols)
	z := make([]float64, cols)
	for iter := 0; iter < 30; iter++ {
		g := make([]float64, cols)
		H := make([][]float64, cols)
		for i := range H {
			H[i] = make([]float64, cols)
		}
		for _, s := range samples {
			z[0] = 1
			for j, fi := range spec.Features {
				z[j+1] = (s.Features[fi] - m.Means[j]) / m.Stds[j]
			}
			eta := 0.0
			for j := 0; j < cols; j++ {
				eta += w[j] * z[j]
			}
			p := sigmoid(eta)
			diff := p - 0
			y := 0.0
			if s.Ret > 0 {
				y = 1
			}
			diff = p - y
			wt := math.Max(p*(1-p), 1e-8)
			for j := 0; j < cols; j++ {
				g[j] += diff * z[j]
				// Only lower triangle accumulated then mirrored.
				for k := 0; k <= j; k++ {
					H[j][k] += wt * z[j] * z[k]
				}
			}
		}
		for j := 0; j < cols; j++ {
			for k := 0; k < j; k++ {
				H[k][j] = H[j][k]
			}
		}
		for j := 1; j < cols; j++ {
			g[j] += lambda * w[j]
			H[j][j] += lambda
		}
		for j := 0; j < cols; j++ {
			H[j][j] += 1e-8
		}
		delta, err := solveLinear(H, g)
		if err != nil {
			return nil, fmt.Errorf("direction: irls %s: %w", spec.Name, err)
		}
		maxDelta := 0.0
		for j := range w {
			w[j] -= delta[j]
			if a := math.Abs(delta[j]); a > maxDelta {
				maxDelta = a
			}
		}
		if maxDelta < 1e-7 {
			break
		}
	}
	m.Intercept = w[0]
	m.Coef = append([]float64(nil), w[1:]...)
	for _, c := range w {
		if !isFinite(c) {
			return nil, fmt.Errorf("direction: non-finite coefficient in %s", spec.Name)
		}
	}
	return m, nil
}

// Predict returns P(positive forward return) for one sample's feature vector.
func (m *LogisticModel) Predict(features []float64) float64 {
	eta := m.Intercept
	for j, c := range m.Coef {
		fi := m.Spec.Features[j]
		eta += c * ((features[fi] - m.Means[j]) / m.Stds[j])
	}
	return clipProb(sigmoid(eta))
}

// DistBin is an empirical conditional return distribution for one predicted-probability decile.
type DistBin struct {
	Index       int        `json:"index"`
	TrainN      int        `json:"train_n"`
	MeanPred    float64    `json:"train_mean_pred"`
	ProbPos     float64    `json:"prob_positive"`
	ProbNeg     float64    `json:"prob_negative"`
	PExceed1Pct float64    `json:"prob_abs_gt_1pct"`
	PExceed2Pct float64    `json:"prob_abs_gt_2pct"`
	PExceed3Pct float64    `json:"prob_abs_gt_3pct"`
	Quantiles   [5]float64 `json:"quantiles_5_25_50_75_95"`
}

// DistModel maps predicted probabilities to training-set empirical deciles.
type DistModel struct {
	Thresholds []float64 `json:"thresholds"`
	Bins       []DistBin `json:"bins"`
}

// BuildDistModel builds ten training-set predicted-probability deciles and conditional return
// statistics. Exceedance probabilities and quantiles come from realized training-fold returns.
func BuildDistModel(m *LogisticModel, train []Sample) (*DistModel, error) {
	if len(train) < 10 {
		return nil, fmt.Errorf("direction: too few samples (%d) for deciles", len(train))
	}
	preds := make([]float64, len(train))
	sorted := make([]float64, len(train))
	for i, s := range train {
		p := m.Predict(s.Features)
		preds[i] = p
		sorted[i] = p
	}
	sort.Float64s(sorted)
	thresholds := make([]float64, 9)
	for i := 1; i <= 9; i++ {
		thresholds[i-1] = quantileSorted(sorted, float64(i)/10.0)
	}
	bins := make([][]float64, 10)
	predLists := make([][]float64, 10)
	for i, s := range train {
		b := assignBin(preds[i], thresholds)
		bins[b] = append(bins[b], s.Ret)
		predLists[b] = append(predLists[b], preds[i])
	}
	dm := &DistModel{Thresholds: thresholds, Bins: make([]DistBin, 10)}
	for b := 0; b < 10; b++ {
		rets := bins[b]
		sort.Float64s(rets)
		n := len(rets)
		db := DistBin{Index: b, TrainN: n}
		if n == 0 {
			dm.Bins[b] = db
			continue
		}
		sumP := 0.0
		for _, p := range predLists[b] {
			sumP += p
		}
		db.MeanPred = sumP / float64(n)
		pos, neg, ex1, ex2, ex3 := 0, 0, 0, 0, 0
		for _, r := range rets {
			if r > 0 {
				pos++
			} else if r < 0 {
				neg++
			}
			a := math.Abs(r)
			if a > 0.01 {
				ex1++
			}
			if a > 0.02 {
				ex2++
			}
			if a > 0.03 {
				ex3++
			}
		}
		fn := float64(n)
		db.ProbPos = float64(pos) / fn
		db.ProbNeg = float64(neg) / fn
		db.PExceed1Pct = float64(ex1) / fn
		db.PExceed2Pct = float64(ex2) / fn
		db.PExceed3Pct = float64(ex3) / fn
		for qi, q := range []float64{0.05, 0.25, 0.50, 0.75, 0.95} {
			db.Quantiles[qi] = quantileSorted(rets, q)
		}
		dm.Bins[b] = db
	}
	return dm, nil
}

// Assign returns the decile bin index for a predicted probability.
func (dm *DistModel) Assign(p float64) int {
	if dm == nil {
		return 0
	}
	return assignBin(p, dm.Thresholds)
}

func assignBin(p float64, thresholds []float64) int {
	for i, t := range thresholds {
		if p < t {
			return i
		}
	}
	return len(thresholds)
}

func quantileSorted(sorted []float64, q float64) float64 {
	n := len(sorted)
	if n == 0 {
		return math.NaN()
	}
	if n == 1 {
		return sorted[0]
	}
	if q <= 0 {
		return sorted[0]
	}
	if q >= 1 {
		return sorted[n-1]
	}
	pos := (float64(n) - 1) * q
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	if lo == hi {
		return sorted[lo]
	}
	frac := pos - float64(lo)
	return sorted[lo]*(1-frac) + sorted[hi]*frac
}

func sigmoid(x float64) float64 {
	if x > 40 {
		return 1
	}
	if x < -40 {
		return 0
	}
	return 1 / (1 + math.Exp(-x))
}

func logit(p float64) float64 {
	return math.Log(p / (1 - p))
}

func clipProb(p float64) float64 {
	if math.IsNaN(p) {
		return 0.5
	}
	if p < 1e-6 {
		return 1e-6
	}
	if p > 1-1e-6 {
		return 1 - 1e-6
	}
	return p
}

func isFinite(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }

func solveLinear(A [][]float64, b []float64) ([]float64, error) {
	n := len(b)
	M := make([][]float64, n)
	for i := range M {
		M[i] = make([]float64, n+1)
		copy(M[i], A[i])
		M[i][n] = b[i]
	}
	for col := 0; col < n; col++ {
		piv := col
		best := math.Abs(M[col][col])
		for r := col + 1; r < n; r++ {
			if v := math.Abs(M[r][col]); v > best {
				best = v
				piv = r
			}
		}
		if best < 1e-14 {
			return nil, fmt.Errorf("singular normal equations")
		}
		if piv != col {
			M[col], M[piv] = M[piv], M[col]
		}
		pv := M[col][col]
		for c := col; c <= n; c++ {
			M[col][c] /= pv
		}
		for r := 0; r < n; r++ {
			if r == col {
				continue
			}
			f := M[r][col]
			if f == 0 {
				continue
			}
			for c := col; c <= n; c++ {
				M[r][c] -= f * M[col][c]
			}
		}
	}
	x := make([]float64, n)
	for i := range x {
		x[i] = M[i][n]
	}
	return x, nil
}
