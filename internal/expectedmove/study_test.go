package expectedmove

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func quote(id string, t int64) Update {
	q := Update{Feed: "OPRA", Kind: "quote", Condition: "firm_regular", Instrument: id, Verified: true, Sequence: 1, Event: t - 2e9, Receipt: t - 1e9, Bid: "1.99", Ask: "2.01", BidSize: 1, AskSize: 1}
	if id == "SPY" {
		q.Feed = "SIP"
		q.Bid = "99.99"
		q.Ask = "100.01"
	}
	return q
}
func session(d time.Time) Session {
	s := Session{Date: days(d, 0), Close: "16:00", Revision: "fixture", FullJoint: true, Verified: true, InventoryComplete: true, Scheduled: []string{days(d, 14)}}
	t, _ := cutoff(s)
	s.CalendarAvailable = t - 1
	s.Vintage = "test"
	s.Stock = []Update{quote("SPY", t)}
	s.Options = map[string][]Update{}
	for i, id := range []string{"C", "P"} {
		s.Options[id] = []Update{quote(id, t)}
		s.Definitions = append(s.Definitions, Definition{ID: id, Right: id, Expiry: s.Scheduled[0], Sequence: int64(i + 1), Available: t - 1, Change: "add", Verified: true, Underlying: "SPY", Root: "SPY", Style: "American", Settlement: "physical", Multiplier: 100, Deliverable: "100 SPY", StrikeMilli: 100000})
	}
	return s
}
func fixture(n int) Archive {
	a := Archive{Protocol: Digest, PriceBasis: "unadjusted_usd", StockSchema: "sip_nbbo_updates", OptionSchema: "opra_cbbo_updates", Origin: "synthetic", Vintage: "test", Calendar: "weekdays", Rights: "fixture", ClockAudit: "test", CoverageAudit: "test", ActionAudit: "test", ClosedWeekdays: []string{"2027-01-01"}}
	d, _ := date("2027-01-04")
	for ; len(a.Sessions) < n; d = d.AddDate(0, 0, 1) {
		if d.Weekday() != 0 && d.Weekday() != 6 {
			a.Sessions = append(a.Sessions, session(d))
		}
	}
	return a
}
func TestQuotes(t *testing.T) {
	const end = 10e9
	q := quote("C", end)
	for name, edit := range map[string]func(*Update){
		"crossed":     func(q *Update) { q.Bid = "2.02" },
		"locked":      func(q *Update) { q.Ask = q.Bid },
		"wide":        func(q *Update) { q.Ask = "3" },
		"no_size":     func(q *Update) { q.AskSize = 0 },
		"nan":         func(q *Update) { q.Ask = "NaN" },
		"stale_event": func(q *Update) { q.Event = end - 5e9 - 1 },
		"bad_clock":   func(q *Update) { q.Event = q.Receipt + 1 },
		"no_clock":    func(q *Update) { q.Receipt = 0 },
		"condition":   func(q *Update) { q.Condition = "" },
		"unverified":  func(q *Update) { q.Verified = false },
		"gap":         func(q *Update) { q.Sequence = 3 },
		"tie":         func(q *Update) { q.Sequence = 1 },
		"wrong_id":    func(q *Update) { q.Instrument = "P" },
		"feed":        func(q *Update) { q.Feed = "cbbo-1m" },
	} {
		bad := q
		bad.Sequence++
		edit(&bad)
		if _, gap := latest([]Update{q, bad}, "C", end); gap == "" {
			t.Error(name)
		}
	}
	q.Event = end - 5e9
	q.Ask = "2.010000001"
	trade := q
	trade.Sequence++
	trade.Kind = "trade"
	trade.Event = trade.Receipt
	future := trade
	future.Sequence++
	future.Kind = "quote"
	future.Ask = "0"
	future.Receipt = end
	if s, gap := latest([]Update{q, trade, future}, "C", end); gap != "" || s.twice != 4000000001 || s.Event != q.Event {
		t.Fatal(s, gap)
	}
	if _, gap := latest([]Update{trade, future}, "C", end); gap != "missing" {
		t.Fatal(gap)
	}
	for _, c := range []Clock{{q.Event + 1e9 + 1, q.Receipt, 1}, {q.Event, q.Receipt - 1e9 - 1, 1}} {
		a := Clock{q.Event, q.Receipt, 1}
		if syncClocks(a, a, c) {
			t.Fatal("dual skew")
		}
	}
}
func TestInventory(t *testing.T) {
	d, _ := date("2027-03-10")
	s := session(d)
	end, _ := cutoff(s)
	for i := range s.Definitions {
		s.Definitions[i].StrikeMilli = 99000
	}
	add := func(id string, strike int64, expiry int, adjusted bool) {
		def := s.Definitions[0]
		def.ID = id
		def.StrikeMilli = strike
		def.Adjusted = adjusted
		def.Expiry = days(d, expiry)
		def.Sequence = int64(len(s.Definitions) + 1)
		s.Definitions = append(s.Definitions, def)
	}
	add("higher", 101000, 14, false)
	add("adjusted", 100000, 14, true)
	add("late", 100000, 14, false)
	s.Definitions[4].Available = end
	if p, gap := selectPair(s, end, 200e9); gap != "" || p.StrikeMilli != 99000 || p.D != 14 {
		t.Fatal(p, gap)
	}
	if p, gap := selectPair(s, end, 200e9+1); p.Call != "higher" || gap == "" {
		t.Fatal("incorrect strike fallback", p, gap)
	}
	s.Definitions = s.Definitions[:4]
	add("wrong_put", 100000, 14, false)
	if _, gap := selectPair(s, end, 200e9); gap == "" {
		t.Fatal("mismatched legs")
	}
	s.Definitions[4].StrikeMilli = 99000
	if _, gap := selectPair(s, end, 200e9); gap == "" {
		t.Fatal("duplicate")
	}
	s.Definitions = append(s.Definitions, Definition{ID: "wrong_put", Change: "delete", Sequence: 6, Available: end - 1, Verified: true})
	if _, gap := selectPair(s, end, 200e9); gap != "" {
		t.Fatal(gap)
	}
	s.Scheduled = []string{days(d, 13), days(d, 15)}
	add("13", 100000, 13, false)
	add("15", 100000, 15, false)
	if p, _ := selectPair(s, end, 200e9); p.D != 13 {
		t.Fatal(p)
	}
}
func TestWalk(t *testing.T) {
	a := fixture(confirmStart)
	i := evalStart
	s := &a.Sessions[i]
	end, _ := cutoff(*s)
	a.Actions = []Action{{daysFrom(s.Date, 2), "ordinary", end - 1}, {daysFrom(s.Date, 3), "split", end + 1}}
	a.Sessions[i+11].Stock = nil
	a.Sessions[i+12].CalendarAvailable -= 3 * 3600e9
	a.Sessions[i+12].Close = "13:00"
	a.Sessions[i+12].FullJoint = false
	a.Sessions[i+13].Halted = true
	g, e := prepare(a, time.Time{})
	if e != nil {
		t.Fatal(e)
	}
	f := g.forecast(i)
	if f.F == nil || *f.F != .04 || *f.B != 0 || f.Matches != 494 || g.points[272].regime != "" || g.points[273].regime != "low" {
		t.Fatal(f)
	}
	if o := g.label(f, false); o.Exclusion != "unexpected_action" || o.Y != nil {
		t.Fatal(o)
	}
	if g.forecast(i+1).Exclusion != "known_action" {
		t.Fatal("action vintage")
	}
	g.actions = nil
	if g.label(g.forecast(i+1), false).Exclusion != "stock_missing" || g.label(g.forecast(i+2), false).Exclusion != "disruption" || g.label(g.forecast(i+3), false).Y != nil {
		t.Fatal("missing maturity")
	}
	if g.forecast(i + 12).Scheduled {
		t.Fatal("short day")
	}
	f.Expiry = a.Sessions[confirmStart-1].Date
	g.index[f.Expiry] = confirmStart
	if g.label(f, false).Exclusion != "purged" {
		t.Fatal("purge")
	}
}
func daysFrom(s string, n int) string { d, _ := date(s); return days(d, n) }
func TestLagAndEarlyClose(t *testing.T) {
	a := fixture(280)
	s := &a.Sessions[20]
	s.Close = "13:00"
	s.FullJoint = false
	end, _ := cutoff(*s)
	s.CalendarAvailable = end - 1
	s.Stock = []Update{quote("SPY", end)}
	s.Stock[0].Bid = "109.99"
	s.Stock[0].Ask = "110.01"
	g, e := prepare(a, time.Time{})
	if e != nil || time.Unix(0, end).In(ny).Hour() != 12 || g.points[21].gap != "" {
		t.Fatal(e)
	}
	if math.Abs(g.points[21].hv-math.Sqrt(252.0/20)*math.Log(1.1)) > 1e-12 || g.points[273].regime == "" {
		t.Fatal("variance, lag or short day")
	}
	a.Sessions[0].Stock = nil
	g, _ = prepare(a, time.Time{})
	if g.points[273].regime != "" || g.points[274].regime == "" {
		t.Fatal("missing history incorrectly carried")
	}
}
func TestRunAndLedger(t *testing.T) {
	for _, confirmation := range []bool{false, true} {
		q := Request{Confirmation: confirmation}
		start, end := q.bounds()
		a := fixture(end + 10)
		b, _ := json.Marshal(a)
		a, h, e := Import(bytes.NewReader(b))
		if e != nil {
			t.Fatal(e)
		}
		r, e := Run(a, h, q, time.Time{})
		if e != nil || r.Status != "DATA_ACCESS_BLOCKED" || r.Coverage.Paired != end-start || r.Signals[0].Session != start+1 || r.Metrics != nil {
			t.Fatal(e, r.Status, r.Coverage)
		}
		var buf bytes.Buffer
		for _, f := range r.Signals {
			json.NewEncoder(&buf).Encode(f)
		}
		q.Ledger = &buf
		a.Sessions[start].Stock = nil
		if _, e = Run(a, h, q, time.Time{}); e == nil {
			t.Fatal("revised signal accepted")
		}
		a.Origin = "historical"
		if _, e = Run(a, h, q, time.Time{}); e == nil {
			t.Fatal("future / unauthorized")
		}
	}
	if _, _, e := Import(strings.NewReader("{}{}")); e == nil {
		t.Fatal("trailing content")
	}
	a := fixture(30)
	a.Sessions = append(a.Sessions[:1], a.Sessions[2:]...)
	if _, e := prepare(a, time.Time{}); e == nil {
		t.Fatal("session gap")
	}
}
func TestNumpyBlockStarts(t *testing.T) {
	// SHA256 of np.random.Generator(np.random.PCG64(20261223))
	// .integers(n,size=(10000,n//21)).astype('<u2').tobytes()
	for n, want := range map[int]string{504: "a27489e5d777a23acfda434714540c21eb5ec55c86cc661421ac84136740e31a", 252: "82fa1ee1bb4420801e010db09fd9917488b09ac11323b324f3fa3674f1b4159f"} {
		r := seeded()
		h := sha256.New()
		for i := 0; i < 10000*n/21; i++ {
			binary.Write(h, binary.LittleEndian, uint16(r.start(uint32(n))))
		}
		if fmt.Sprintf("%x", h.Sum(nil)) != want {
			t.Fatal(n)
		}
	}
}
func TestOverlapAndMissing(t *testing.T) {
	a := fixture(280)
	fs := make([]Signal, 252)
	os := make([]Outcome, 252)
	x, y := .01, .02
	for i := range fs {
		fs[i] = Signal{Date: a.Sessions[i].Date, Pair: Pair{Expiry: a.Sessions[i+12].Date}, F: &x, B: &y, Scheduled: true}
		os[i].Y = &x
	}
	c, m, v := score(fs, os)
	if c.NonOverlapping != 20 || v != "PASSED" || m.Interval[1] >= 0 {
		t.Fatal(c, m, v)
	}
	for i := range fs {
		fs[i].Expiry = a.Sessions[i+13].Date
	}
	if _, _, v := score(fs, os); v != "INCONCLUSIVE" {
		t.Fatal(v)
	}
	for i := 1; i < len(os); i++ {
		os[i].Y = nil
	}
	if c, m, v := score(fs, os); v != "INCONCLUSIVE" || m.Interval != nil || c.Paired != 1 {
		t.Fatal(c, m, v)
	}
}

func TestIndependentMaskedIntervals(t *testing.T) {
	// NumPy nanmean over circular gathers, sorted indices 249 and 9749.
	for n, want := range map[int][2]float64{
		252: {-2.4139534883720932, 1.3867403314917126},
		504: {-1.6204379562043796, 0.9975845410628019},
	} {
		rows := make([]observation, n)
		for i := range rows {
			rows[i] = observation{i%7 != 2 && (i <= 52 || i >= 89), float64(i%31 - 15)}
		}
		got := bootstrap(rows)
		if got == nil || *got != want {
			t.Fatal(n, got)
		}
	}
}

func TestRecordBeforeOutcome(t *testing.T) {
	a := fixture(evalStart + 11)
	prefix := a
	prefix.Sessions = a.Sessions[:evalStart+1]
	f, e := Record(prefix, Request{}, time.Time{})
	if e != nil || f.F == nil {
		t.Fatal(e)
	}
	// Change only the target and a quote unavailable at the decision.
	a.Sessions[evalStart+10].Stock[0].Bid = "88.99"
	a.Sessions[evalStart+10].Stock[0].Ask = "89.01"
	future := quote("P", f.Cutoff)
	future.Receipt = f.Cutoff
	future.Sequence = 2
	future.Bid = "0"
	s := &a.Sessions[evalStart]
	s.Options["P"] = append(s.Options["P"], future)
	g, e := prepare(a, time.Time{})
	if e != nil {
		t.Fatal(e)
	}
	got := g.forecast(evalStart)
	if got.Stock != f.Stock || got.PutClock != f.PutClock || *got.F != *f.F || *got.B != *f.B {
		t.Fatal("future leakage")
	}
	if o := g.label(got, false); o.Y == nil || math.Abs(*o.Y-.11) > 1e-12 {
		t.Fatal(o)
	}
	// Historical endpoints, kept separate from option availability.
	for j := 273; j < evalStart; j++ {
		g.points[j].s.Options = nil
	}
	if b, n := g.benchmark(evalStart, 14); b == nil || n != 494 {
		t.Fatal(b, n)
	}
	for j := 273; j < 273+465; j++ {
		g.points[j].regime = "high"
	}
	if b, n := g.benchmark(evalStart, 14); b != nil || n != 29 {
		t.Fatal(b, n)
	}
	g.points[273].regime = "low"
	if b, n := g.benchmark(evalStart, 14); b == nil || n != 30 {
		t.Fatal(b, n)
	}
}
func TestSourcesAndBoundaries(t *testing.T) {
	a := fixture(evalEnd)
	if _, e := Run(a, "", Request{}, time.Time{}); e == nil {
		t.Fatal("missing runoff")
	}
	a.ClockAudit = ""
	if _, e := prepare(a, time.Time{}); e == nil {
		t.Fatal("untrusted archive")
	}
	s := a.Sessions[evalStart]
	s.Definitions[0].Deliverable = "100 XYZ"
	end, _ := cutoff(s)
	if _, gap := selectPair(s, end, 200e9); gap == "" {
		t.Fatal("foreign deliverable")
	}
	q := quote("SPY", end)
	q.Bid = "99.95"
	q.Ask = "100.05"
	if _, gap := latest([]Update{q}, "SPY", end); gap != "" {
		t.Fatal(gap)
	}
	q.Ask = "100.050000001"
	if _, gap := latest([]Update{q}, "SPY", end); gap != "width" {
		t.Fatal(gap)
	}
}

func TestAmbiguousArchive(t *testing.T) {
	if _, _, e := Import(strings.NewReader(`{"Sessions":[{"Definitions":[{"Adjusted":true,"adjusted":false}]}]}`)); e == nil {
		t.Fatal("duplicate field")
	}
	a := fixture(1)
	a.OptionSchema = "cbbo-1m"
	if _, e := prepare(a, time.Time{}); e == nil {
		t.Fatal("interval")
	}
	a = fixture(1)
	a.PriceBasis = "adjusted"
	if _, e := prepare(a, time.Time{}); e == nil {
		t.Fatal("adjusted")
	}
}
