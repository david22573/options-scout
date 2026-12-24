package direction

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/marketcalendar"
)

// TargetSymbols is the pre-registered Phase C directional research universe.
var TargetSymbols = []string{"SPY", "QQQ", "IWM", "F", "PFE", "SOFI", "NU", "T", "BAC", "INTC"}

// SectorETF maps each target to its market/sector benchmark ETF used only for feature inputs.
var SectorETF = map[string]string{
	"SPY": "SPY", "QQQ": "QQQ", "IWM": "IWM", "F": "XLY", "PFE": "XLV",
	"SOFI": "XLF", "NU": "XLF", "T": "XLC", "BAC": "XLF", "INTC": "XLK",
}

// Feature indexes in the exact pre-registered order.
const (
	FRsMarket5 = iota
	FRsMarket20
	FRsSector5
	FRsSector20
	FVolTrend20
	FVolTrend50
	FExhaustion5
	FRSI14Norm
	FDistHigh20
	FVolumeMom20
	FVolumeMom5
	FRegime
	FRsMarket20xRegime
	FVolTrend20xRegime
	FExhaustion5xRegime
	FRet20
	NumFeatures
)

// FeatureNames are the pre-registered feature names in index order.
var FeatureNames = []string{
	"rs_market_5", "rs_market_20", "rs_sector_5", "rs_sector_20",
	"vol_trend_20", "vol_trend_50", "exhaustion_5", "rsi14_norm",
	"dist_high20", "volume_mom_20", "volume_mom_5", "regime",
	"rs_market_20_x_regime", "vol_trend_20_x_regime", "exhaustion_5_x_regime",
	"ret20",
}

// Bar is one daily SIP adjusted bar from Alpaca.
type Bar struct {
	Timestamp string  `json:"t"`
	Open      float64 `json:"o"`
	High      float64 `json:"h"`
	Low       float64 `json:"l"`
	Close     float64 `json:"c"`
	Volume    float64 `json:"v"`
}

// Archive holds daily bars keyed by uppercase symbol.
type Archive map[string][]Bar

// LoadArchive reads the local daily bar JSON archive (symbol -> []Bar).
func LoadArchive(path string) (Archive, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("direction: read archive: %w", err)
	}
	var raw map[string][]Bar
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("direction: parse archive: %w", err)
	}
	out := make(Archive, len(raw))
	for k, bars := range raw {
		sym := strings.ToUpper(strings.TrimSpace(k))
		if sym == "" {
			continue
		}
		sort.Slice(bars, func(i, j int) bool { return barDate(bars[i].Timestamp) < barDate(bars[j].Timestamp) })
		out[sym] = bars
	}
	for _, sym := range TargetSymbols {
		if len(out[sym]) == 0 {
			return nil, fmt.Errorf("direction: archive missing target symbol %s", sym)
		}
	}
	if len(out["SPY"]) == 0 {
		return nil, fmt.Errorf("direction: archive missing SPY")
	}
	return out, nil
}

type series struct {
	Symbol string
	Dates  []string
	Bars   []Bar
	idx    map[string]int
}

func (a Archive) series(sym string) (*series, error) {
	bars := a[strings.ToUpper(sym)]
	if len(bars) == 0 {
		return nil, fmt.Errorf("missing series %s", sym)
	}
	s := &series{Symbol: strings.ToUpper(sym), Bars: bars, Dates: make([]string, len(bars)), idx: make(map[string]int, len(bars))}
	for i, b := range bars {
		d := barDate(b.Timestamp)
		if d == "" || (i > 0 && d <= s.Dates[i-1]) {
			return nil, fmt.Errorf("invalid or non-increasing %s session at row %d", sym, i)
		}
		s.Dates[i] = d
		s.idx[d] = i
	}
	return s, nil
}

func barDate(ts string) string {
	ts = strings.TrimSpace(ts)
	if _, err := time.Parse(time.DateOnly, ts); err == nil {
		return ts
	}
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return ""
	}
	return t.In(marketcalendar.ExchangeLocation()).Format(time.DateOnly)
}

// Sample is one point-in-time feature row with its forward label.
type Sample struct {
	Date     string
	DateIdx  int
	Symbol   string
	Features []float64
	Ret      float64 // forward h-session return
	Regime   int     // +1 risk-on (SPY > SMA200), -1 risk-off
}

// Dataset holds features and master trading dates for one horizon.
type Dataset struct {
	Horizon  int
	Dates    []string // master SPY calendar
	DateIdx  map[string]int
	Samples  []Sample
	Coverage map[string]SymbolCoverage
}

// SymbolCoverage records sample coverage and listing/warm-up data per symbol.
type SymbolCoverage struct {
	Symbol      string `json:"symbol"`
	Bars        int    `json:"bars"`
	FirstBar    string `json:"first_bar"`
	LastBar     string `json:"last_bar"`
	Samples     int    `json:"samples"`
	FirstSample string `json:"first_sample,omitempty"`
	LastSample  string `json:"last_sample,omitempty"`
	SectorETF   string `json:"sector_etf"`
	SectorBars  int    `json:"sector_bars"`
	SectorStart string `json:"sector_start,omitempty"`
}

// BuildDataset computes point-in-time features and forward returns for a horizon.
func BuildDataset(a Archive, horizon int) (*Dataset, error) {
	if horizon <= 0 {
		return nil, fmt.Errorf("horizon must be positive")
	}
	spy, err := a.series("SPY")
	if err != nil {
		return nil, err
	}
	ds := &Dataset{Horizon: horizon, Dates: spy.Dates, DateIdx: spy.idx, Coverage: map[string]SymbolCoverage{}}

	spyCache := computeIndicators(spy)
	for _, sym := range TargetSymbols {
		s, err := a.series(sym)
		if err != nil {
			return nil, err
		}
		secSym := SectorETF[sym]
		sec, err := a.series(secSym)
		if err != nil {
			return nil, fmt.Errorf("sector series %s for %s: %w", secSym, sym, err)
		}
		inh := computeIndicators(s)
		cov := SymbolCoverage{
			Symbol: sym, Bars: len(s.Bars), FirstBar: s.Dates[0], LastBar: s.Dates[len(s.Dates)-1],
			SectorETF: secSym, SectorBars: len(sec.Bars), SectorStart: sec.Dates[0],
		}
		for i := 60; i < len(s.Bars)-horizon; i++ {
			d := s.Dates[i]
			si, ok := spy.idx[d]
			// Purges use SPY session indices. Never substitute a later bar
			// when a symbol is missing a session in the forward window.
			if !ok || si < 200 || si+horizon >= len(spy.Dates) || s.Dates[i+horizon] != spy.Dates[si+horizon] {
				continue
			}
			if !inh.ready[i] {
				continue
			}
			secIdx, ok := sec.idx[d]
			if !ok || secIdx < 20 {
				continue
			}
			if spy.Bars[si].Close <= 0 || s.Bars[i].Close <= 0 || sec.Bars[secIdx].Close <= 0 {
				continue
			}
			ret1 := s.Bars[i].Close/s.Bars[i-1].Close - 1
			ret5 := s.Bars[i].Close/s.Bars[i-5].Close - 1
			ret20 := s.Bars[i].Close/s.Bars[i-20].Close - 1
			spyRet5 := spy.Bars[si].Close/spy.Bars[si-5].Close - 1
			spyRet20 := spy.Bars[si].Close/spy.Bars[si-20].Close - 1
			secRet5 := sec.Bars[secIdx].Close/sec.Bars[secIdx-5].Close - 1
			secRet20 := sec.Bars[secIdx].Close/sec.Bars[secIdx-20].Close - 1
			_ = ret1
			vol20 := math.Max(inh.vol20[i], 1e-4)
			spyVol20 := math.Max(spyCache.vol20[si], 1e-4)
			_ = spyVol20
			sma20 := meanClose(s.Bars, i-19, i+1)
			sma50 := meanClose(s.Bars, i-49, i+1)
			max20 := maxClose(s.Bars, i-19, i+1)
			volRatio := avgVolume(s.Bars, i-4, i+1) / math.Max(avgVolume(s.Bars, i-19, i+1), 1)
			regime := -1.0
			regimeInt := -1
			if spy.Bars[si].Close > spyCache.sma200[si] {
				regime = 1
				regimeInt = 1
			}
			rs20 := ret20 - spyRet20
			volTrend20 := math.Log(s.Bars[i].Close/sma20) / vol20
			exhaust5 := -(ret5 / math.Max(vol20*math.Sqrt(5), 1e-4))
			x := make([]float64, NumFeatures)
			x[FRsMarket5] = ret5 - spyRet5
			x[FRsMarket20] = rs20
			x[FRsSector5] = ret5 - secRet5
			x[FRsSector20] = ret20 - secRet20
			x[FVolTrend20] = volTrend20
			x[FVolTrend50] = math.Log(s.Bars[i].Close/sma50) / vol20
			x[FExhaustion5] = exhaust5
			x[FRSI14Norm] = (inh.rsi14[i] - 50) / 50
			x[FDistHigh20] = s.Bars[i].Close/max20 - 1
			x[FVolumeMom20] = ret20 * (volRatio - 1)
			x[FVolumeMom5] = ret5 * (volRatio - 1)
			x[FRegime] = regime
			x[FRsMarket20xRegime] = rs20 * regime
			x[FVolTrend20xRegime] = volTrend20 * regime
			x[FExhaustion5xRegime] = exhaust5 * regime
			x[FRet20] = ret20
			ret := s.Bars[i+horizon].Close/s.Bars[i].Close - 1
			if math.IsNaN(ret) || math.IsInf(ret, 0) {
				continue
			}
			ds.Samples = append(ds.Samples, Sample{
				Date: d, DateIdx: si, Symbol: sym, Features: x, Ret: ret, Regime: regimeInt,
			})
			cov.Samples++
			if cov.FirstSample == "" {
				cov.FirstSample = d
			}
			cov.LastSample = d
		}
		ds.Coverage[sym] = cov
	}
	return ds, nil
}

type indicators struct {
	ready  []bool
	vol20  []float64
	rsi14  []float64
	sma200 []float64 // only used for SPY, filled for every series
}

func computeIndicators(s *series) indicators {
	n := len(s.Bars)
	out := indicators{ready: make([]bool, n), vol20: make([]float64, n), rsi14: make([]float64, n), sma200: make([]float64, n)}
	for i := range s.Bars {
		if i >= 20 {
			out.vol20[i] = stdevReturns(s.Bars, i-19, i+1)
		}
		if i >= 14 {
			out.rsi14[i] = rsiSimple(s.Bars, i-14, i+1)
		}
		if i >= 200 {
			out.sma200[i] = meanClose(s.Bars, i-199, i+1)
		}
		if i >= 60 {
			out.ready[i] = true
		}
	}
	return out
}

func meanClose(bars []Bar, start, end int) float64 {
	if start < 0 {
		start = 0
	}
	if end > len(bars) {
		end = len(bars)
	}
	if end <= start {
		return 0
	}
	sum := 0.0
	for _, b := range bars[start:end] {
		sum += b.Close
	}
	return sum / float64(end-start)
}

func maxClose(bars []Bar, start, end int) float64 {
	if start < 0 {
		start = 0
	}
	if end > len(bars) {
		end = len(bars)
	}
	m := 0.0
	for _, b := range bars[start:end] {
		if b.Close > m {
			m = b.Close
		}
	}
	return m
}

func avgVolume(bars []Bar, start, end int) float64 {
	if start < 0 {
		start = 0
	}
	if end > len(bars) {
		end = len(bars)
	}
	if end <= start {
		return 0
	}
	sum := 0.0
	for _, b := range bars[start:end] {
		sum += b.Volume
	}
	return sum / float64(end-start)
}

func stdevReturns(bars []Bar, start, end int) float64 {
	if start < 1 || end <= start+1 {
		return 0
	}
	n := 0
	sum := 0.0
	vals := make([]float64, 0, end-start-1)
	for i := start; i < end; i++ {
		if i-1 < 0 || bars[i-1].Close <= 0 {
			continue
		}
		r := bars[i].Close/bars[i-1].Close - 1
		vals = append(vals, r)
		sum += r
		n++
	}
	if n < 2 {
		return 0
	}
	mean := sum / float64(n)
	ss := 0.0
	for _, v := range vals {
		d := v - mean
		ss += d * d
	}
	return math.Sqrt(ss / float64(n-1))
}

func rsiSimple(bars []Bar, start, end int) float64 {
	gain, loss := 0.0, 0.0
	count := 0
	for i := start + 1; i < end; i++ {
		ch := bars[i].Close - bars[i-1].Close
		if ch > 0 {
			gain += ch
		} else {
			loss -= ch
		}
		count++
	}
	if count == 0 || (gain == 0 && loss == 0) {
		return 50
	}
	rs := gain / math.Max(loss, 1e-12)
	return 100 - 100/(1+rs)
}
