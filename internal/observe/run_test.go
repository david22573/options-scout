package observe

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/marketcalendar"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/replay"
)

func fixture(t *testing.T) Options {
	t.Helper()
	at := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	frame, err := marketcalendar.ParseAlpacaCalendarJSON([]byte(`[
 {"date":"2026-07-06","open":"09:30","close":"16:00"},
 {"date":"2026-07-16","open":"09:30","close":"13:00"},
 {"date":"2026-07-17","open":"09:30","close":"16:00"}]`), at, "test")
	if err != nil {
		t.Fatal(err)
	}
	return Options{Source: Replay{replay.NewReplayProvider("../../examples/replay/pfe_small_account", at)}, Calendar: frame,
		Symbols: []string{"PFE"}, StockFeed: "fixture", OptionsFeed: "fixture", Dir: filepath.Join(t.TempDir(), "archive"),
		Interval: 30 * time.Minute, Duration: time.Minute, MaxObservations: 1, MaxBytes: PilotBytes, Now: func() time.Time { return at }}
}

func readRecord(t *testing.T, dir string) Record {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.jsonl.gz"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("%v %v", paths, err)
	}
	f, err := os.Open(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	b, err := io.ReadAll(z)
	if err != nil {
		t.Fatal(err)
	}
	var r Record
	if err = json.Unmarshal(b, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestResumeAndQuota(t *testing.T) {
	o := fixture(t)
	o.DryRun = true
	out, err := Run(t.Context(), o)
	if err != nil || len(out.Planned) != 1 {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(o.Dir); !os.IsNotExist(err) {
		t.Fatal("dry run wrote files")
	}
	o.DryRun = false
	o.MaxBytes = PilotBytes + 1
	if _, err := Run(t.Context(), o); err == nil {
		t.Fatal("pilot override")
	}
	o.MaxBytes = 100
	if got, err := Run(t.Context(), o); err != nil || got.Stop != "storage_limit" || got.Written != 0 {
		t.Fatal(got, err)
	}
	path := filepath.Join(o.Dir, ".incomplete-crash")
	if err := os.WriteFile(path, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	o.MaxBytes = 8192
	out, err = Run(t.Context(), o)
	if err != nil || out.Written != 1 || out.Reserved != 8192 {
		t.Fatal(out, err)
	}
	t.Logf("PFE gzip %d bytes", out.Bytes)
	r := readRecord(t, o.Dir)
	if r.Decision != "WAIT" || r.Class != "replay" || r.Version != 1 || len(r.Pairs) != 4 || r.ExitTargets["2026-07-17"].Hour() != 12 || r.Underlying.Last != 25.4 || *r.AgeSeconds["PFE260717P00025000"] != 10 {
		t.Fatal("incomplete observation")
	}
	for _, p := range r.Pairs {
		if p.Passed || !slices.Contains(p.Reasons, "UNKNOWN_EARNINGS_COVERAGE") {
			t.Fatal(p)
		}
	}
	if got, err := Run(t.Context(), o); err != nil || got.Duplicates != 1 || got.Written != 0 {
		t.Fatal(got, err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "partial" {
		t.Fatal("lost interrupted file")
	}
	o.Interval = 45 * time.Minute
	if got, err := Run(t.Context(), o); err != nil || got.Stop != "storage_limit" {
		t.Fatal(got, err)
	}
}

type mock struct{ ch *optionsdata.Chain }

func (m mock) Name() string { return "mock" }
func (m mock) Observe(_ context.Context, sym string) (*marketdata.Quote, *optionsdata.Chain, error) {
	return &marketdata.Quote{Symbol: sym, Last: 25, Timestamp: m.ch.AsOf}, m.ch, nil
}
func TestEarlyExitAndProvenance(t *testing.T) {
	o := fixture(t)
	day := o.Calendar.Sessions[1]
	target := day.Close.Add(-30 * time.Minute)
	at := target
	o.Now = func() time.Time { return at }
	o.Interval = 2 * time.Hour
	o.OptionsFeed = "opra"
	o.StockFeed = "sip"
	leg := optionsdata.Contract{ContractID: "PFE260717P00025000", Expiration: o.Calendar.Sessions[2].Close, Strike: 25, OptionType: "put", QuoteTimestamp: target, QuoteFeed: "opra", RequestedFeed: "opra", QuoteFeedProvenance: "RETURNED", Bid: .2, Ask: .21}
	ch := &optionsdata.Chain{Symbol: "PFE", AsOf: target, RequestedFeed: "opra", ReturnedFeed: "opra", FeedProvenance: "RETURNED", Entitlement: "VERIFIED", CoverageStatus: "COMPLETE", Contracts: []optionsdata.Contract{leg}}
	o.Source = mock{ch}
	if _, next := bucket(day, target.Add(-time.Minute), o.Interval); !next.Equal(target) {
		t.Fatal(next)
	}
	if got, err := Run(t.Context(), o); err != nil || got.Written != 1 {
		t.Fatal(got, err)
	}
	r := readRecord(t, o.Dir)
	if r.Class != "verified-opra" || r.Exit == nil || !r.Exit.Target.Equal(target) || !slices.Equal(r.Exit.IDs, []string{leg.ContractID}) {
		t.Fatal(r.Exit)
	}
	ch.Contracts[0].QuoteFeedProvenance = "UNVERIFIED"
	if classify("mock", ch) != "unverified" {
		t.Fatal("requested-only feed accepted")
	}
	ch.Contracts[0].Indicative = true
	if classify("mock", ch) != "indicative" {
		t.Fatal("indicative contamination")
	}
	for _, ts := range []time.Time{day.Close, day.Open.Add(-time.Second), day.Open.AddDate(0, 0, 2)} {
		at = ts
		if got, err := Run(t.Context(), o); err != nil || got.Stop != "outside_cached_session" {
			t.Fatal(got, err)
		}
	}
}

func TestLocalMetadataPointInTime(t *testing.T) {
	o := fixture(t)
	_, ch, err := o.Source.Observe(t.Context(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "PFE.json"), []byte(`{"symbol":"PFE","as_of":"2026-07-06T14:30:00Z","source":"test","contracts":[{"contract_id":"PFE260717P00025500","strike":25.5,"option_type":"put","expiration":"2026-07-17","open_interest":123,"open_interest_date":"2026-07-06","bid":999,"deliverable_details":[{"type":"equity","amount":"100"}]}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	ch.Contracts[0].OpenInterestKnown = false
	if _, err := enrich(dir, ch, o.Now().Add(-time.Second)); err == nil {
		t.Fatal("future metadata allowed")
	}
	m, err := enrich(dir, ch, o.Now())
	if err != nil || m.Matched != 1 || ch.Contracts[0].OpenInterest != 123 || ch.Contracts[0].Bid != .34 || !ch.Contracts[0].DeliverableKnown {
		t.Fatal(m, err)
	}
}

func TestCancellationAndExclusiveArchive(t *testing.T) {
	o := fixture(t)
	a, err := openArchive(o.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Run(t.Context(), o); err == nil {
		t.Fatal("second writer acquired archive")
	}
	if err = a.dir.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := Run(ctx, o); err == nil || got.Written != 0 {
		t.Fatal(got, err)
	}
}

func TestExitWindowDoesNotBackfillLateData(t *testing.T) {
	o := fixture(t)
	session := o.Calendar.Sessions[1]
	target := exitTime(session)
	at := target.Add(6 * time.Minute)
	slot, _ := bucket(session, at, 2*time.Hour)
	q, ch, err := o.Source.Observe(t.Context(), "PFE")
	if err != nil {
		t.Fatal(err)
	}
	r, err := o.record("late", slot, at, session, q, ch)
	if err != nil || r.Exit != nil {
		t.Fatal("late capture incorrectly assigned to fixed exit", err)
	}
	ch.Contracts[0].QuoteTimestamp = at.Add(time.Second)
	if _, err = o.record("future", slot, at, session, q, ch); err == nil {
		t.Fatal("accepted future quote")
	}
}
