package direction

import (
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"
)

func makeSyntheticArchive(days int, seed int64) Archive {
	rng := rand.New(rand.NewSource(seed))
	symbols := []string{"SPY", "QQQ", "IWM", "F", "PFE", "SOFI", "NU", "T", "BAC", "INTC", "XLY", "XLV", "XLF", "XLC", "XLK"}
	start := time.Date(2020, 1, 2, 5, 0, 0, 0, time.UTC)
	type st struct {
		price, vol float64
		drift      float64
	}
	state := map[string]*st{}
	for _, s := range symbols {
		state[s] = &st{price: 50 + rng.Float64()*150, vol: 1e6, drift: (rng.Float64() - 0.5) * 0.001}
	}
	// Common market factor + idiosyncratic returns.
	out := Archive{}
	dates := make([]time.Time, 0, days)
	d := start
	for len(dates) < days {
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			dates = append(dates, d)
		}
		d = d.AddDate(0, 0, 1)
	}
	mkt := make([]float64, days)
	for i := range mkt {
		mkt[i] = rng.NormFloat64() * 0.008
	}
	for _, s := range symbols {
		bars := make([]Bar, 0, days)
		for i, dt := range dates {
			r := mkt[i] + rng.NormFloat64()*0.012 + state[s].drift
			state[s].price *= math.Exp(r)
			if state[s].price < 1 {
				state[s].price = 1
			}
			vol := state[s].vol * (0.6 + rng.Float64()*0.8)
			bars = append(bars, Bar{
				Timestamp: dt.Format("2006-01-02") + "T05:00:00Z",
				Open:      state[s].price * (1 + (rng.Float64()-0.5)*0.01),
				High:      state[s].price * 1.01,
				Low:       state[s].price * 0.99,
				Close:     state[s].price,
				Volume:    vol,
			})
		}
		out[s] = bars
	}
	return out
}

func TestBuildDatasetPointInTimeAndForwardLabel(t *testing.T) {
	arch := makeSyntheticArchive(320, 42)
	ds, err := BuildDataset(arch, 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(ds.Samples) == 0 {
		t.Fatal("no samples built")
	}
	// Pick a mid-history sample and confirm forward return matches bars.
	var sample Sample
	for _, s := range ds.Samples {
		if s.Symbol == "SPY" && s.DateIdx > 210 && s.DateIdx < 260 {
			sample = s
			break
		}
	}
	if sample.Symbol == "" {
		t.Fatal("no mid sample")
	}
	bars := arch["SPY"]
	idx := -1
	for i, b := range bars {
		if barDate(b.Timestamp) == sample.Date {
			idx = i
			break
		}
	}
	wantRet := bars[idx+3].Close/bars[idx].Close - 1
	if math.Abs(sample.Ret-wantRet) > 1e-12 {
		t.Fatalf("forward return mismatch: got %v want %v", sample.Ret, wantRet)
	}
	// Mutate every bar strictly after sample date; point-in-time features must be unchanged,
	// while the forward label must change because t+h is in the mutated future.
	mut := Archive{}
	for sym, bs := range arch {
		cp := make([]Bar, len(bs))
		copy(cp, bs)
		for i := range cp {
			if cp[i].Timestamp[:10] > sample.Date {
				cp[i].Open *= 3
				cp[i].High *= 3
				cp[i].Low *= 3
				cp[i].Close *= 3
				cp[i].Volume *= 5
			}
		}
		mut[sym] = cp
	}
	ds2, err := BuildDataset(mut, 3)
	if err != nil {
		t.Fatal(err)
	}
	var found *Sample
	for i := range ds2.Samples {
		if ds2.Samples[i].Symbol == "SPY" && ds2.Samples[i].Date == sample.Date {
			found = &ds2.Samples[i]
			break
		}
	}
	if found == nil {
		t.Fatal("mutated dataset missing sample")
	}
	for j := range sample.Features {
		if math.Abs(sample.Features[j]-found.Features[j]) > 1e-12 {
			t.Fatalf("feature %s used future data: before=%v after=%v", FeatureNames[j], sample.Features[j], found.Features[j])
		}
	}
	if math.Abs(found.Ret-sample.Ret) < 1e-6 {
		t.Fatalf("forward label did not change after mutating t+h (got %v)", found.Ret)
	}
}

func TestFitLogisticAndDecileDistributions(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	var samples []Sample
	for i := 0; i < 2000; i++ {
		x := rng.NormFloat64()
		p := 1 / (1 + math.Exp(-(1.5*x - 0.2)))
		ret := -0.02
		if rng.Float64() < p {
			ret = 0.02 + rng.Float64()*0.02
		}
		f := make([]float64, NumFeatures)
		f[FRet20] = x
		samples = append(samples, Sample{Date: fmt.Sprintf("2020-01-%02d", i%28+1), Symbol: "SPY", Features: f, Ret: ret, Regime: 1})
	}
	m, err := FitLogistic(samples, ModelSpecs[1], 1.0)
	if err != nil {
		t.Fatal(err)
	}
	lo := make([]float64, NumFeatures)
	hi := lo
	hi = append([]float64(nil), lo...)
	lo[FRet20], hi[FRet20] = -2, 2
	plo, phi := m.Predict(lo), m.Predict(hi)
	if !(phi > 0.75 && plo < 0.25 && phi > plo) {
		t.Fatalf("logistic did not learn signal: plo=%v phi=%v", plo, phi)
	}
	dm, err := BuildDistModel(m, samples)
	if err != nil {
		t.Fatal(err)
	}
	if len(dm.Bins) != 10 {
		t.Fatalf("bins=%d", len(dm.Bins))
	}
	if dm.Bins[9].ProbPos <= dm.Bins[0].ProbPos {
		t.Fatalf("deciles not monotone in trained signal: bin0=%v bin9=%v", dm.Bins[0].ProbPos, dm.Bins[9].ProbPos)
	}
}

func TestEvaluateSyntheticWalkForwardAndHoldout(t *testing.T) {
	arch := makeSyntheticArchive(420, 3)
	opts := DefaultOptions()
	opts.Horizons = []int{3}
	opts.MinTrainSessions = 220
	opts.TestWindowSessions = 40
	opts.StepSessions = 40
	rep, err := Evaluate(arch, opts, "testhash")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Horizons) != 1 {
		t.Fatalf("horizons=%d", len(rep.Horizons))
	}
	hr := rep.Horizons[0]
	if hr.WalkForwardFolds == 0 || hr.HoldoutSamples == 0 || hr.DevelopmentSamples == 0 {
		t.Fatalf("empty evaluation split: folds=%d dev=%d hold=%d", hr.WalkForwardFolds, hr.DevelopmentSamples, hr.HoldoutSamples)
	}
	if hr.HoldoutStartIndex != int(math.Floor(0.8*float64(hr.MasterSessions))) {
		t.Fatalf("holdout index wrong: %d vs %d", hr.HoldoutStartIndex, int(math.Floor(0.8*float64(hr.MasterSessions))))
	}
	if len(hr.Models) != len(ModelSpecs) {
		t.Fatalf("models=%d", len(hr.Models))
	}
	for _, mr := range hr.Models {
		if mr.WalkForward.N <= 0 || mr.Holdout.N != hr.HoldoutSamples {
			t.Fatalf("model %s sample counts wrong: oos=%d holdout=%d want holdout=%d", mr.Model, mr.WalkForward.N, mr.Holdout.N, hr.HoldoutSamples)
		}
		if math.IsNaN(mr.WalkForward.BrierScore) || math.IsNaN(mr.Holdout.LogLoss) {
			t.Fatalf("NaN metrics for %s", mr.Model)
		}
		if len(mr.Holdout.Exceedance) != 3 || len(mr.Holdout.ConditionalReturnBins) == 0 {
			t.Fatalf("missing conditional stats for %s", mr.Model)
		}
		if mr.WalkForward.ClusterBrierDiff.Dates == 0 {
			t.Fatalf("missing clustered intervals for %s", mr.Model)
		}
	}
	if len(rep.MultipleTesting) != 5 {
		t.Fatalf("multiple testing rows=%d want 5", len(rep.MultipleTesting))
	}
	for _, mt := range rep.MultipleTesting {
		if mt.QValue < mt.PValue-1e-12 || mt.QValue > 1 {
			t.Fatalf("invalid BH q: %+v", mt)
		}
	}
}

func TestMasterSessionAlignment(t *testing.T) {
	a := makeSyntheticArchive(240, 42)
	// A gap would push the third following bar into the first test session.
	a["F"] = append(a["F"][:211], a["F"][212:]...)
	ds, err := BuildDataset(a, 3)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range ds.Samples {
		if s.Symbol == "F" && s.DateIdx == 210 {
			t.Error("shifted label crosses purge boundary")
		}
	}
	a["F"][210].Timestamp = a["F"][209].Timestamp
	if _, err := BuildDataset(a, 3); err == nil {
		t.Error("duplicate session accepted")
	}
	if barDate("2026-07-07T00:30:00Z") != "2026-07-06" {
		t.Error("wrong exchange date")
	}
}

func TestVol20ExactlyTwentyReturns(t *testing.T) {
	bars := make([]Bar, 22)
	for i := range bars {
		bars[i].Close = 100
	}
	bars[0].Close = 1
	if v := computeIndicators(&series{Bars: bars}).vol20[21]; v != 0 {
		t.Fatalf("included return before window: %g", v)
	}
}

func TestDevelopmentEndpoints(t *testing.T) {
	ds, err := BuildDataset(makeSyntheticArchive(320, 5), 3)
	if err != nil {
		t.Fatal(err)
	}
	opts := DefaultOptions()
	opts.MinTrainSessions = 205
	hr, err := evaluateHorizon(ds, opts)
	if err != nil {
		t.Fatal(err)
	}
	want := 0
	for _, s := range ds.Samples {
		if s.DateIdx+ds.Horizon < hr.HoldoutStartIndex {
			want++
		}
	}
	if hr.DevelopmentSamples != want {
		t.Errorf("development includes %d labels touching holdout", hr.DevelopmentSamples-want)
	}
}
