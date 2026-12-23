package research

import (
	"math"
)

// historicalBaseline predicts the unconditional training-fold positive rate and average net P&L.
type historicalBaseline struct {
	probPos    float64
	meanNetPnL float64
	meanRoR    float64
}

func fitBaseline(ys []float64, rors []float64) historicalBaseline {
	if len(ys) == 0 {
		return historicalBaseline{probPos: 0.5}
	}
	pos := 0.0
	sumPnL := 0.0
	sumRoR := 0.0
	for i, y := range ys {
		if y > 0 {
			pos++
		}
		sumPnL += y
		sumRoR += rors[i]
	}
	n := float64(len(ys))
	return historicalBaseline{
		probPos:    pos / n,
		meanNetPnL: sumPnL / n,
		meanRoR:    sumRoR / n,
	}
}

// conditionalModel fits a deterministic L2-regularized logistic regression for P(net_pnl > 0 | X)
// and an L2-regularized linear model for E[net_pnl | X], standardized strictly on training data.
type conditionalModel struct {
	means     []float64
	stds      []float64
	logW      []float64
	logB      float64
	regW      []float64
	regB      float64
	fallbackP float64
	fallbackE float64
}

func fitConditional(xs [][]float64, ys []float64) conditionalModel {
	if len(xs) == 0 || len(xs[0]) == 0 {
		return conditionalModel{fallbackP: 0.5}
	}
	n := len(xs)
	d := len(xs[0])

	means := make([]float64, d)
	stds := make([]float64, d)
	for j := 0; j < d; j++ {
		s := 0.0
		for i := 0; i < n; i++ {
			s += xs[i][j]
		}
		means[j] = s / float64(n)
		v := 0.0
		for i := 0; i < n; i++ {
			diff := xs[i][j] - means[j]
			v += diff * diff
		}
		sd := math.Sqrt(v / float64(n))
		if sd < 1e-8 {
			sd = 1.0
		}
		stds[j] = sd
	}

	z := make([][]float64, n)
	pos := 0.0
	sumY := 0.0
	for i := 0; i < n; i++ {
		z[i] = make([]float64, d)
		for j := 0; j < d; j++ {
			z[i][j] = (xs[i][j] - means[j]) / stds[j]
		}
		if ys[i] > 0 {
			pos++
		}
		sumY += ys[i]
	}

	// Logistic regression via deterministic gradient descent with L2 regularization.
	logW := make([]float64, d)
	logB := logit(clampProb(pos / float64(n)))
	lr := 0.1
	reg := 1.0
	for iter := 0; iter < 150; iter++ {
		gradW := make([]float64, d)
		gradB := 0.0
		for i := 0; i < n; i++ {
			target := 0.0
			if ys[i] > 0 {
				target = 1.0
			}
			score := logB
			for j := 0; j < d; j++ {
				score += logW[j] * z[i][j]
			}
			err := sigmoid(score) - target
			gradB += err
			for j := 0; j < d; j++ {
				gradW[j] += err * z[i][j]
			}
		}
		nf := float64(n)
		logB -= lr * (gradB / nf)
		for j := 0; j < d; j++ {
			logW[j] -= lr * ((gradW[j] + reg*logW[j]) / nf)
		}
	}

	// Linear regression for expected net P&L via deterministic gradient descent with L2 regularization.
	regW := make([]float64, d)
	regB := sumY / float64(n)
	lrReg := 0.05
	for iter := 0; iter < 150; iter++ {
		gradW := make([]float64, d)
		gradB := 0.0
		for i := 0; i < n; i++ {
			pred := regB
			for j := 0; j < d; j++ {
				pred += regW[j] * z[i][j]
			}
			err := pred - ys[i]
			gradB += err
			for j := 0; j < d; j++ {
				gradW[j] += err * z[i][j]
			}
		}
		nf := float64(n)
		regB -= lrReg * (gradB / nf)
		for j := 0; j < d; j++ {
			regW[j] -= lrReg * ((gradW[j] + reg*regW[j]) / nf)
		}
	}

	return conditionalModel{
		means:     means,
		stds:      stds,
		logW:      logW,
		logB:      logB,
		regW:      regW,
		regB:      regB,
		fallbackP: pos / float64(n),
		fallbackE: sumY / float64(n),
	}
}

func (m conditionalModel) predict(x []float64) (probPos float64, expectedNetPnL float64) {
	if len(m.means) == 0 || len(x) != len(m.means) {
		return m.fallbackP, m.fallbackE
	}
	logitVal := m.logB
	expVal := m.regB
	for j := 0; j < len(x); j++ {
		zj := (x[j] - m.means[j]) / m.stds[j]
		logitVal += m.logW[j] * zj
		expVal += m.regW[j] * zj
	}
	return clampProb(sigmoid(logitVal)), expVal
}

func sigmoid(x float64) float64 {
	if x > 30 {
		return 1
	}
	if x < -30 {
		return 0
	}
	return 1.0 / (1.0 + math.Exp(-x))
}

func clampProb(p float64) float64 {
	if p < 1e-4 {
		return 1e-4
	}
	if p > 1-1e-4 {
		return 1 - 1e-4
	}
	return p
}

func logit(p float64) float64 {
	return math.Log(p / (1 - p))
}
