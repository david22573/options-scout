package expectedmove

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

const (
	evalStart    = 777
	evalEnd      = 1281
	confirmStart = 1297
	confirmEnd   = 1549
)

type Signal struct {
	Session                 int
	Date, Revision, Vintage string
	CalendarAvailable       int64
	Cutoff                  int64
	Scheduled               bool
	Pair
	Stock, CallClock, PutClock Clock
	Regime                     string
	Matches                    int
	F, B                       *float64
	Exclusion                  string
}
type Outcome struct {
	Session      int
	Date, Expiry string
	Stock        Clock
	Y            *float64
	Exclusion    string
}
type point struct {
	s           Session
	t           int64
	stock       state
	gap, regime string
	hv          float64
}
type grid struct {
	points  []point
	index   map[string]int
	actions []Action
}

func prepare(a Archive, now time.Time) (grid, error) {
	g := grid{index: map[string]int{}}
	if a.Protocol != Digest || a.Origin != "synthetic" && a.Origin != "historical" || a.Vintage == "" || a.Calendar == "" || a.Rights == "" || a.ClockAudit == "" || a.CoverageAudit == "" || a.ActionAudit == "" {
		return g, errors.New("unverified source or protocol")
	}
	if a.PriceBasis != "unadjusted_usd" || a.StockSchema != "sip_nbbo_updates" || a.OptionSchema != "opra_cbbo_updates" {
		return g, errors.New("require raw SIP and OPRA consolidated updates")
	}
	closed := map[string]bool{}
	for _, v := range a.ClosedWeekdays {
		d, err := date(v)
		if err != nil || closed[v] || d.Year() < 2027 || d.Weekday() == 0 || d.Weekday() == 6 {
			return g, errors.New("invalid closure")
		}
		closed[v] = true
	}
	if !closed["2027-01-01"] {
		return g, errors.New("missing New Year closure")
	}
	next, _ := date("2027-01-01")
	for i, s := range a.Sessions {
		for next.Weekday() == 0 || next.Weekday() == 6 || closed[next.Format(day)] {
			next = next.AddDate(0, 0, 1)
		}
		if s.Date != next.Format(day) || s.Revision == "" || s.FullJoint && s.Close != "16:00" {
			return g, fmt.Errorf("session %d calendar mismatch", i+1)
		}
		next = next.AddDate(0, 0, 1)
		t, e := cutoff(s)
		if e != nil {
			return g, e
		}
		if s.CalendarAvailable <= 0 || s.CalendarAvailable >= t || s.Vintage == "" {
			return g, fmt.Errorf("session %d missing point-in-time calendar or vintage", i+1)
		}
		if a.Origin == "historical" && t >= now.UnixNano() {
			return g, errors.New("future session")
		}
		p := point{s: s, t: t, hv: math.NaN()}
		if !s.Verified || s.Halted {
			p.gap = "session"
		} else {
			p.stock, p.gap = latest(s.Stock, "SPY", t)
		}
		g.index[s.Date] = i
		g.points = append(g.points, p)
	}
	for _, x := range a.Actions {
		if _, e := date(x.Effective); e != nil || x.Published <= 0 {
			return g, errors.New("invalid action")
		}
		switch x.Kind {
		case "ordinary", "split", "special", "reorganization", "deliverable":
		default:
			return g, errors.New("unknown action")
		}
		g.actions = append(g.actions, x)
	}
	sort.SliceStable(g.actions, func(i, j int) bool { return g.actions[i].Published < g.actions[j].Published })
	for i := range g.points {
		g.volatility(i)
	}
	return g, nil
}

func (g grid) change(from, to string, asOf int64) bool {
	for _, a := range g.actions {
		if a.Published >= asOf {
			break
		}
		if a.Kind != "ordinary" && a.Effective > from && a.Effective <= to {
			return true
		}
	}
	return false
}

func median(v []float64) float64 {
	sort.Float64s(v)
	return (v[(len(v)-1)/2] + v[len(v)/2]) / 2
}
func (g grid) volatility(i int) {
	v := g.points
	if i < 21 || g.change(v[i-21].s.Date, v[i-1].s.Date, v[i].t) {
		return
	}
	var mean, m2 float64
	for j := i - 20; j < i; j++ {
		if v[j-1].gap != "" || v[j].gap != "" {
			return
		}
		x := math.Log(v[j].stock.price() / v[j-1].stock.price())
		delta := x - mean
		mean += delta / float64(j-(i-21))
		m2 += delta * (x - mean)
	}
	v[i].hv = math.Sqrt(252) * math.Sqrt(m2/19)
	if i < 273 {
		return
	}
	trail := make([]float64, 0, 252)
	for _, p := range v[i-252 : i] {
		if math.IsNaN(p.hv) {
			return
		}
		trail = append(trail, p.hv)
	}
	v[i].regime = "low"
	if v[i].hv > median(trail) {
		v[i].regime = "high"
	}
}

func (g grid) benchmark(i, n int) (*float64, int) {
	v := g.points
	var samples []float64
	for _, u := range v[i-504 : i] {
		if u.regime != v[i].regime || !u.s.usable() || u.gap != "" {
			continue
		}
		d, _ := date(u.s.Date)
		k, ok := g.index[days(d, n)]
		if !ok || k >= i {
			continue
		}
		m := v[k]
		if !m.s.usable() || m.gap != "" || m.t >= v[i].t || m.stock.Receipt >= v[i].t || g.change(u.s.Date, m.s.Date, v[i].t) {
			continue
		}
		samples = append(samples, math.Abs(m.stock.price()/u.stock.price()-1))
	}
	if len(samples) < 30 {
		return nil, len(samples)
	}
	b := median(samples)
	return &b, len(samples)
}

func (g grid) forecast(i int) Signal {
	p := g.points[i]
	s := p.s
	f := Signal{Session: i + 1, Date: s.Date, Revision: s.Revision, Vintage: s.Vintage, CalendarAvailable: s.CalendarAvailable, Cutoff: p.t, Scheduled: s.full(), Stock: p.stock.Clock, Regime: p.regime}
	if !s.usable() {
		f.Exclusion = "unverified_session"
		if !s.full() {
			f.Exclusion = "short_or_nonjoint"
		} else if s.Halted {
			f.Exclusion = "halt"
		}
		return f
	}
	if p.gap != "" {
		f.Exclusion = "stock_" + p.gap
		return f
	}
	f.Pair, f.Exclusion = selectPair(s, p.t, p.stock.twice)
	if f.Exclusion != "" {
		return f
	}
	if g.change(s.Date, f.Expiry, p.t) {
		f.Exclusion = "known_action"
		return f
	}
	c, ce := latest(s.Options[f.Call], f.Call, p.t)
	put, pe := latest(s.Options[f.Put], f.Put, p.t)
	f.CallClock, f.PutClock = c.Clock, put.Clock
	switch {
	case ce != "":
		f.Exclusion = "call_" + ce
	case pe != "":
		f.Exclusion = "put_" + pe
	case !syncClocks(f.Stock, c.Clock, put.Clock):
		f.Exclusion = "skew"
	case p.regime == "":
		f.Exclusion = "regime"
	default:
		f.B, f.Matches = g.benchmark(i, f.D)
		if f.B == nil {
			f.Exclusion = "benchmark"
			break
		}
		move := float64(c.twice+put.twice) / float64(p.stock.twice)
		f.F = &move
	}
	return f
}

func (g grid) label(f Signal, confirmation bool) Outcome {
	o := Outcome{Session: f.Session, Date: f.Date, Expiry: f.Expiry}
	if f.F == nil {
		o.Exclusion = "no_forecast"
		return o
	}
	k, ok := g.index[f.Expiry]
	if !ok {
		o.Exclusion = "missing_session"
		return o
	}
	if !confirmation && k >= confirmStart {
		o.Exclusion = "purged"
		return o
	}
	m := g.points[k]
	o.Stock = m.stock.Clock
	switch {
	case !m.s.usable():
		o.Exclusion = "disruption"
	case m.gap != "":
		o.Exclusion = "stock_" + m.gap
	case g.change(f.Date, f.Expiry, m.t):
		o.Exclusion = "unexpected_action"
	default:
		y := math.Abs(m.stock.price()/g.points[f.Session-1].stock.price() - 1)
		o.Y = &y
	}
	return o
}
