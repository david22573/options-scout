package observe

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/marketcalendar"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

type pilotFixture struct {
	now                     time.Time
	next, near, far         time.Time
	fail                    string
	stale, partial, unknown bool
}

func (f *pilotFixture) Name() string { return "synthetic" }
func (f *pilotFixture) after(d time.Duration) <-chan time.Time {
	f.now = f.now.Add(d)
	ch := make(chan time.Time)
	close(ch)
	return ch
}

func (f *pilotFixture) Observe(_ context.Context, sym string) (*marketdata.Quote, *optionsdata.Chain, error) {
	if f.fail == sym {
		return nil, nil, errors.New("fixture provider unavailable")
	}
	at := f.now
	q := &marketdata.Quote{Symbol: sym, Last: 25, Timestamp: at}
	ch := &optionsdata.Chain{Symbol: sym, AsOf: at, RequestedFeed: "indicative", FeedProvenance: "UNVERIFIED", Entitlement: "UNVERIFIED", CoverageStatus: "COMPLETE", Partial: f.partial}
	leg := func(exp time.Time, right string, strike, bid, ask int) {
		day := at.Format(time.DateOnly)
		c := optionsdata.Contract{Symbol: sym, ContractID: fmt.Sprintf("%s%s%c%08d", sym, exp.Format("060102"), right[0], strike),
			Expiration: exp, DTE: optionsdata.CalendarDTE(at, exp), OptionType: right, Strike: float64(strike) / 1000,
			Bid: float64(bid) / 100, Ask: float64(ask) / 100, BidSize: 2, AskSize: 2, QuoteTimestamp: at.Add(-time.Second),
			VolumeKnown: true, Volume: 20, VolumeDate: day, OpenInterestKnown: true, OpenInterest: 200, OpenInterestDate: day,
			Multiplier: 100, DeliverableShares: 100, DeliverableType: "standard", Indicative: true, RequestedFeed: "indicative", QuoteFeedProvenance: "UNVERIFIED"}
		if f.stale {
			c.QuoteTimestamp = at.Add(-301 * time.Second)
		}
		if f.unknown {
			c.QuoteTimestamp = time.Time{}
		}
		ch.Contracts = append(ch.Contracts, c)
	}
	leg(f.next, "CALL", 25000, 20, 21)
	// Independent arithmetic controls. The near call has a locked short leg.
	leg(f.near, "CALL", 25000, 21, 22)
	leg(f.near, "CALL", 25500, 20, 20)
	leg(f.near, "PUT", 25000, 24, 25)
	leg(f.near, "PUT", 24000, 20, 21)
	leg(f.far, "CALL", 25000, 28, 29)
	leg(f.far, "CALL", 27000, 20, 21)
	leg(f.far, "PUT", 25000, 33, 34)
	leg(f.far, "PUT", 24500, 20, 21)
	return q, ch, nil
}

func pilotOptions(frame *marketcalendar.Frame, i int, dir string) (Options, *pilotFixture) {
	f := &pilotFixture{now: frame.Sessions[i].Open, next: frame.Sessions[i+1].Close, near: frame.Sessions[i+5].Close, far: frame.Sessions[i+10].Close}
	return Options{Source: f, Calendar: frame, Symbols: pilotSymbols, StockFeed: "fixture", OptionsFeed: "indicative", Dir: dir,
		Interval: 30 * time.Minute, Duration: 6*time.Hour + 35*time.Minute, MaxObservations: 130, MaxBytes: PilotBytes, Now: func() time.Time { return f.now }}, f
}

// Run explicitly with -benchtime=1x. Refuse to reuse any existing output.
func BenchmarkPilotArchive(b *testing.B) {
	path, dir := os.Getenv("PHASE5A_CALENDAR"), os.Getenv("PHASE5A_ARCHIVE")
	if path == "" || dir == "" {
		b.Skip("requires PHASE5A_CALENDAR and a new PHASE5A_ARCHIVE")
	}
	if b.N != 1 {
		b.Fatal("use -benchtime=1x")
	}
	frame, err := marketcalendar.LoadFrame(path)
	if err != nil {
		b.Fatal(err)
	}
	if len(frame.Sessions) < 30 {
		b.Fatal("short calendar")
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		b.Fatal(err)
	}
	var bytes int64
	b.ResetTimer()
	for i, day := range pilotDates {
		s := frame.Sessions[i]
		if s.Date != day || !s.Open.Equal(pilotOpen(day)) || !s.Close.Equal(s.Open.Add(390*time.Minute)) || s.EarlyClose {
			b.Fatal("calendar mismatch", day)
		}
		o, f := pilotOptions(frame, i, dir)
		out, err := run(b.Context(), o, f.after)
		if err != nil || out.Written != 130 || out.Duplicates != 0 || out.Stop != "observation_limit" {
			b.Fatal(day, out, err)
		}
		bytes += out.Bytes
		if i == 0 || i == 19 {
			b.Logf("%s cumulative gzip=%d reserved=%d", day, bytes, out.Reserved)
		}
	}
}

func testPilot(t *testing.T) (Options, *pilotFixture) {
	t.Helper()
	frame := &marketcalendar.Frame{}
	for _, day := range pilotDates {
		open := pilotOpen(day)
		frame.Sessions = append(frame.Sessions, marketcalendar.Session{Date: day, Open: open, Close: open.Add(390 * time.Minute)})
	}
	return pilotOptions(frame, 0, t.TempDir())
}

func TestPilotDay(t *testing.T) {
	o, f := testPilot(t)
	if out, err := run(t.Context(), o, f.after); err != nil || out.Written != 130 {
		t.Fatal(out, err)
	}
	p, err := PilotReportFor(o.Dir, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Completed != 130 || p.Scheduled != 2600 || p.CompleteDays != 1 || p.CompleteSymbolDays != 10 || len(p.Gaps) != 190 || p.Status != "INCONCLUSIVE" || p.Rejections["UNKNOWN_EARNINGS_COVERAGE"] != 520 || p.Rejections["INDICATIVE_QUOTE"] != 520 || len(p.Results) != 6 {
		t.Fatal(p)
	}
	for i, a := range p.Results {
		n := []int{1, 2, 3, 0, 0, 1}[i]
		if a.Strict.Totals.Unique != 0 || a.Display.Totals.Unique != 10*n || a.Display.Totals.Snapshots != 130*n || a.Display.BySymbol["SPY"].Unique != n || a.Display.Totals.Days != min(1, n) {
			t.Fatal(i, a.Display)
		}
	}
	if p.Results[2].Display.ByRight["CALL"].Unique != 20 || p.Results[2].Display.ByWidth["1.00"].Unique != 10 || p.Results[2].Display.ByBand["14-21"].Unique != 10 {
		t.Fatal(p.Results[2])
	}
	real, err := PilotReportFor(o.Dir, false, nil)
	if err != nil || real.Recorded != 0 || real.Results != nil || real.ByClass["synthetic"] != 130 {
		t.Fatal(real, err)
	}
}

func TestPilotFailureResume(t *testing.T) {
	o, f := testPilot(t)
	f.fail = "QQQ"
	if got, err := run(t.Context(), o, f.after); err == nil || got.Written != 1 {
		t.Fatal(got, err)
	}
	causes := map[string]string{"2027-01-04/QQQ/09:30": "failed_request", "2027-01-04/T/09:30": "stopped_pass"}
	p, err := PilotReportFor(o.Dir, true, causes)
	if err != nil || p.Results != nil || p.Gaps["2027-01-04/QQQ"]["failed_request"] != 1 {
		t.Fatal(p, err)
	}
	f.fail = ""
	o.MaxObservations = 9
	if got, err := run(t.Context(), o, f.after); err != nil || got.Written != 9 || got.Duplicates != 1 {
		t.Fatal(got, err)
	}
	if _, err = PilotReportFor(o.Dir, true, causes); err == nil {
		t.Fatal("accepted gap labels for recorded slots")
	}
	o.MaxBytes = p.Reserved * 10
	f.now = f.now.Add(30 * time.Minute)
	if got, err := run(t.Context(), o, f.after); err != nil || got.Written != 0 || got.Stop != "storage_limit" {
		t.Fatal(got, err)
	}
}

func TestPilotCoverage(t *testing.T) {
	o, f := testPilot(t)
	o.MaxObservations = 1
	for i := range 4 {
		f.partial = i == 0
		f.unknown = i == 1
		f.stale = i == 2
		f.now = pilotOpen(pilotDates[0]).Add(time.Duration(i) * 30 * time.Minute)
		if i == 3 {
			f.now = pilotOpen(pilotDates[0]).Add(365 * time.Minute)
		}
		if got, err := Run(t.Context(), o); err != nil || got.Written != 1 {
			t.Fatal(got, err)
		}
	}
	p, err := PilotReportFor(o.Dir, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	gaps := p.Gaps["2027-01-04/SPY"]
	if p.Recorded != 4 || p.Completed != 1 || p.Results != nil || gaps["partial_chain"] != 1 || gaps["unknown_timestamp"] != 1 || gaps["late_or_missing_slot_target"] != 1 || p.Rejections["STALE_OPTION_QUOTE"] != 4 {
		t.Fatal(gaps, p.Rejections)
	}
}

func TestPilotStrictBoundaries(t *testing.T) {
	h := pilotHit{vertical: vertical{"CALL", "2027-01-11", 25000, 25500}, risk: 600, exit: .02, passed: true, slot: pilotOpen(pilotDates[0])}
	c := newPilotCounts()
	arm := &PilotArm{Cap: 10, Slip: 1}
	add := func(day string) { c.count(day, "F", false, slices.Repeat([]pilotHit{h}, 2), arm, true) }
	add(pilotDates[0])
	h.exit = .03
	h.risk++
	add(pilotDates[0])
	if c.Totals.Snapshots != 0 {
		t.Fatal("zero stressed exit or over cap")
	}
	h.risk--
	add(pilotDates[0])
	add(pilotDates[1])
	if c.Totals.Unique != 2 || c.Totals.Snapshots != 2 || c.Totals.SymbolDays != 2 || c.Totals.Days != 0 {
		t.Fatal(c.Totals)
	}
}

// Exercise both live-format partitions using only in-memory test data.
type pilotProvider struct {
	*pilotFixture
	opra bool
}

func (p pilotProvider) Name() string { return "alpaca" }
func (p pilotProvider) Observe(ctx context.Context, sym string) (*marketdata.Quote, *optionsdata.Chain, error) {
	q, ch, err := p.pilotFixture.Observe(ctx, sym)
	if err == nil && p.opra {
		ch.RequestedFeed, ch.ReturnedFeed, ch.FeedProvenance, ch.Entitlement = "opra", "opra", "RETURNED", "VERIFIED"
		for i := range ch.Contracts {
			c := &ch.Contracts[i]
			c.RequestedFeed, c.QuoteFeed, c.QuoteFeedProvenance, c.Indicative = "opra", "opra", "RETURNED", false
		}
	}
	return q, ch, err
}

func TestPilotPartitions(t *testing.T) {
	o, f := testPilot(t)
	o.Source = pilotProvider{f, false}
	o.StockFeed = "iex"
	o.Symbols = []string{"SPY"}
	o.MaxObservations = 13
	if out, err := run(t.Context(), o, f.after); err != nil || out.Written != 13 {
		t.Fatal(out, err)
	}
	o.Source = pilotProvider{f, true}
	o.OptionsFeed = "opra"
	o.MaxObservations = 1
	if out, err := Run(t.Context(), o); err != nil || out.Written != 1 {
		t.Fatal(out, err)
	}
	p, err := PilotReportFor(o.Dir, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Unconfirmed != 13 || p.BySymbol["SPY"] != 1 || p.BySymbol["F"] != 0 || p.ByClass["verified-opra"] != 1 || p.ByClass["indicative"] != 13 || p.CompleteSymbolDays != 1 || p.CompleteDays != 0 || p.Pairs != 52 || p.Results[2].Display.Totals.Unique != 3 || p.Results[2].Strict.Totals.Unique != 0 {
		t.Fatal(p)
	}
}

// Sensitivity to chain density, independent of any provider inventory.
func TestPilotDenseStorage(t *testing.T) {
	o, f := testPilot(t)
	_, ch, err := f.Observe(t.Context(), "SPY")
	if err != nil {
		t.Fatal(err)
	}
	leg := ch.Contracts[1]
	ch.Contracts = nil
	for i := range 400 {
		leg.Strike = 25 + float64(i)/2
		leg.ContractID = fmt.Sprintf("SPY%sC%08d", f.near.Format("060102"), 25000+500*i)
		leg.Bid = float64(500-i) / 100
		leg.Ask = float64(501-i) / 100
		ch.Contracts = append(ch.Contracts, leg)
	}
	o.Source = mock{ch}
	o.MaxObservations = 1
	out, err := Run(t.Context(), o)
	if err != nil || out.Written != 1 {
		t.Fatal(out, err)
	}
	r := readRecord(t, o.Dir)
	if len(r.Pairs) != 1193 {
		t.Fatal(len(r.Pairs))
	}
	t.Logf("400 contracts, %d pairs, gzip=%d reserved=%d", len(r.Pairs), out.Bytes, out.Reserved)
}
