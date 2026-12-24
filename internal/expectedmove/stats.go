package expectedmove

import (
	"math"
	"math/bits"
	"sort"
)

type Metrics struct {
	ForecastMAE, BenchmarkMAE, MeanDifference, ForecastMedianResidual, BenchmarkMedianResidual float64
	Interval                                                                                   *[2]float64
}
type Coverage struct {
	Scheduled, Forecasts, Paired, NonOverlapping int
	Fraction                                     *float64
	Exclusions                                   map[string]int
}
type observation struct {
	valid bool
	diff  float64
}

// NumPy PCG64 after SeedSequence(20261223). State and stream are fixed
// for protocol v1. Bounded integers consume the low 32 bits first.
type generator struct {
	hi, lo uint64
	spare  uint32
	cached bool
}

func seeded() generator { return generator{hi: 0xdf09de9974d9ecca, lo: 0x3cf98dc7418d80f6} }
func (r *generator) next() uint32 {
	if r.cached {
		r.cached = false
		return r.spare
	}
	const hi, lo uint64 = 0x2360ed051fc65da4, 0x4385df649fccf645
	h, l := bits.Mul64(r.lo, lo)
	h += r.lo*hi + r.hi*lo
	var carry uint64
	r.lo, carry = bits.Add64(l, 0x11142fc0026fc393, 0)
	r.hi = h + 0xc370541303233771 + carry
	x := bits.RotateLeft64(r.hi^r.lo, -int(r.hi>>58))
	r.spare, r.cached = uint32(x>>32), true
	return uint32(x)
}
func (r *generator) start(n uint32) int {
	for {
		h, l := bits.Mul32(r.next(), n)
		if l >= -n%n {
			return int(h)
		}
	}
}
func bootstrap(grid []observation) *[2]float64 {
	r := seeded()
	means := make([]float64, 10000)
	for i := range means {
		count := 0
		for j := 0; j < len(grid); j += 21 {
			start := r.start(uint32(len(grid)))
			for k := 0; k < min(21, len(grid)-j); k++ {
				p := grid[(start+k)%len(grid)]
				if p.valid {
					means[i] += p.diff
					count++
				}
			}
		}
		if count == 0 {
			return nil
		}
		means[i] /= float64(count)
	}
	sort.Float64s(means)
	return &[2]float64{means[249], means[9749]}
}
func score(fs []Signal, ys []Outcome) (Coverage, *Metrics, string) {
	c := Coverage{Exclusions: map[string]int{}}
	m := new(Metrics)
	var fr, br []float64
	rows := make([]observation, len(fs))
	last := ""
	for i, f := range fs {
		if f.Scheduled {
			c.Scheduled++
		}
		if f.F == nil {
			c.Exclusions["entry/"+f.Exclusion]++
			continue
		}
		c.Forecasts++
		o := ys[i]
		if o.Y == nil {
			c.Exclusions["outcome/"+o.Exclusion]++
			continue
		}
		c.Paired++
		if f.Date > last {
			c.NonOverlapping++
			last = f.Expiry
		}
		a, b := *f.F-*o.Y, *f.B-*o.Y
		fr = append(fr, a)
		br = append(br, b)
		d := math.Abs(a) - math.Abs(b)
		m.ForecastMAE += math.Abs(a)
		m.BenchmarkMAE += math.Abs(b)
		m.MeanDifference += d
		rows[i] = observation{true, d}
	}
	if c.Scheduled > 0 {
		v := float64(c.Paired) / float64(c.Scheduled)
		c.Fraction = &v
	}
	if c.Paired == 0 {
		return c, nil, "INCONCLUSIVE"
	}
	n := float64(c.Paired)
	m.ForecastMAE /= n
	m.BenchmarkMAE /= n
	m.MeanDifference /= n
	m.ForecastMedianResidual = median(fr)
	m.BenchmarkMedianResidual = median(br)
	m.Interval = bootstrap(rows)
	if c.Paired*5 < c.Scheduled*4 || c.NonOverlapping < 20 || m.Interval == nil {
		return c, m, "INCONCLUSIVE"
	}
	if m.MeanDifference < 0 && m.Interval[1] < 0 {
		return c, m, "PASSED"
	}
	return c, m, "NO_DEMONSTRATED_IMPROVEMENT"
}
