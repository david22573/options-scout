package risk

import (
	"strings"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
)

func TestExposureMissingAndStaleStateBlockTrading(t *testing.T) {
	now := time.Date(2026, 7, 6, 10, 30, 0, 0, time.UTC)

	missing := ComputeExposure(nil, nil, now)
	if missing.StateValid || missing.ReasonCode != "ACCOUNT_STATE_MISSING" {
		t.Fatalf("missing state: got valid=%v reason=%q", missing.StateValid, missing.ReasonCode)
	}

	stale := ComputeExposure(&AccountState{
		Mode:          "paper_starting_state",
		AsOfDate:      "2026-07-01",
		UpdatedAt:     now.Add(-72 * time.Hour),
		CapitalUSD:    50,
		ExplicitPaper: true,
		MaxStaleHours: 24,
	}, nil, now)
	if stale.StateValid || stale.ReasonCode != "ACCOUNT_STATE_STALE" {
		t.Fatalf("stale state: got valid=%v reason=%q", stale.StateValid, stale.ReasonCode)
	}
}

func TestExposureCumulativeDailyOpenDuplicateRolloverAndFees(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	day1 := time.Date(2026, 7, 6, 11, 0, 0, 0, ny)
	day2 := time.Date(2026, 7, 7, 11, 0, 0, 0, ny)
	acct := config.SmallAccountProfile().Account

	events := []ExposureEvent{
		// Open a $12.00 + $2.16 fee = $14.16 trade on day 1.
		{EventID: "ev1", Timestamp: day1, Type: EventFill, PositionID: "pos1", Symbol: "PFE", Direction: "PUT", RiskCents: 1200, FeesCents: 216},
		// Duplicate event ID must be ignored!
		{EventID: "ev1", Timestamp: day1, Type: EventFill, PositionID: "pos1", Symbol: "PFE", Direction: "PUT", RiskCents: 1200, FeesCents: 216},
	}

	stateDay1 := &AccountState{
		Mode:          "paper_starting_state",
		AsOfDate:      "2026-07-06",
		UpdatedAt:     day1,
		CapitalUSD:    50,
		ExplicitPaper: true,
	}
	snap1 := ComputeExposure(stateDay1, events, day1)
	if snap1.DuplicateEvents != 1 {
		t.Fatalf("DuplicateEvents = %d, want 1", snap1.DuplicateEvents)
	}
	if snap1.CurrentDayRiskCents != 1416 || snap1.CurrentOpenRiskCents != 1416 || snap1.CurrentOpenPositions != 1 {
		t.Fatalf("unexpected day1 snapshot: %+v", snap1)
	}

	// Fees push a $13.00 gross + $2.16 fees = $15.16 trade over $15.00 budget even with fresh day.
	freshSnap := ComputeExposure(stateDay1, nil, day1)
	check := BuildDailyLimitCheck(freshSnap, acct)
	if err := check.CheckCents(1516, "PUT"); err == nil || !strings.Contains(err.Error(), "PER_TRADE_LIMIT_EXCEEDED") {
		t.Fatalf("expected PER_TRADE_LIMIT_EXCEEDED for $15.16, got %v", err)
	}

	// Adding another trade on day 1 hits open/day/position limit.
	check1 := BuildDailyLimitCheck(snap1, acct)
	if err := check1.CheckCents(100, "CALL"); err == nil {
		t.Fatal("expected limit breach when already at $14.16 / $15.00 and 1 open position")
	}

	// Trading-day rollover resets daily usage but preserves still-open risk!
	stateDay2 := &AccountState{
		Mode:          "paper_starting_state",
		AsOfDate:      "2026-07-07",
		UpdatedAt:     day2,
		CapitalUSD:    50,
		ExplicitPaper: true,
	}
	snap2 := ComputeExposure(stateDay2, events, day2)
	if snap2.CurrentDayRiskCents != 0 {
		t.Fatalf("day2 daily risk should reset to 0, got %d", snap2.CurrentDayRiskCents)
	}
	if snap2.CurrentOpenRiskCents != 1416 || snap2.CurrentOpenPositions != 1 {
		t.Fatalf("day2 open risk must remain 1416 with 1 open pos, got open=%d pos=%d", snap2.CurrentOpenRiskCents, snap2.CurrentOpenPositions)
	}

	// Closing pos1 frees open risk and position count.
	events = append(events, ExposureEvent{EventID: "ev2", Timestamp: day2, Type: EventClose, PositionID: "pos1", Symbol: "PFE", Direction: "PUT"})
	snap3 := ComputeExposure(stateDay2, events, day2)
	if snap3.CurrentOpenRiskCents != 0 || snap3.CurrentOpenPositions != 0 {
		t.Fatalf("after close expected 0 open risk/positions, got open=%d pos=%d", snap3.CurrentOpenRiskCents, snap3.CurrentOpenPositions)
	}
}

func TestExposurePendingTransitionCrossDayCancelAndFutureCausalGuards(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	day1 := time.Date(2026, 7, 6, 11, 0, 0, 0, ny)
	day2 := time.Date(2026, 7, 7, 11, 0, 0, 0, ny)

	stateDay1 := &AccountState{Mode: "paper_starting_state", AsOfDate: "2026-07-06", UpdatedAt: day1, CapitalUSD: 50, ExplicitPaper: true}
	stateDay2 := &AccountState{Mode: "paper_starting_state", AsOfDate: "2026-07-07", UpdatedAt: day2, CapitalUSD: 50, ExplicitPaper: true}

	// Future-dated account state must be rejected.
	futureState := ComputeExposure(stateDay2, nil, day1)
	if futureState.StateValid || futureState.ReasonCode != "ACCOUNT_STATE_FUTURE" {
		t.Fatalf("future state must fail: valid=%v reason=%q", futureState.StateValid, futureState.ReasonCode)
	}

	// Pending open -> fill on same day must NOT double count daily risk.
	sameDayFill := []ExposureEvent{
		{EventID: "p1", Timestamp: day1, Type: EventPendingOpen, PositionID: "pos1", Symbol: "PFE", Direction: "PUT", RiskCents: 1200, FeesCents: 216},
		{EventID: "f1", Timestamp: day1.Add(time.Minute), Type: EventFill, PositionID: "pos1", Symbol: "PFE", Direction: "PUT", RiskCents: 1200, FeesCents: 216},
		// Future event after day1+5m must be ignored during causal replay as of day1+2m.
		{EventID: "fut", Timestamp: day1.Add(10 * time.Minute), Type: EventFill, PositionID: "pos2", Symbol: "PFE", Direction: "CALL", RiskCents: 500, FeesCents: 216},
	}
	snap1 := ComputeExposure(stateDay1, sameDayFill, day1.Add(2*time.Minute))
	if snap1.CurrentDayRiskCents != 1416 || snap1.CurrentOpenRiskCents != 1416 || snap1.CurrentOpenPositions != 1 || snap1.PendingPositions != 0 {
		t.Fatalf("pending->fill double-counted or future leaked: %+v", snap1)
	}

	// Cancelling a day-1 pending order on day 2 must NOT subtract from day-2 daily risk.
	crossDayCancel := []ExposureEvent{
		{EventID: "p1", Timestamp: day1, Type: EventPendingOpen, PositionID: "pos1", Symbol: "PFE", Direction: "PUT", RiskCents: 1000, FeesCents: 216},
		{EventID: "f2", Timestamp: day2, Type: EventFill, PositionID: "pos2", Symbol: "PFE", Direction: "CALL", RiskCents: 800, FeesCents: 216},
		{EventID: "c1", Timestamp: day2.Add(time.Minute), Type: EventPendingCancel, PositionID: "pos1", Symbol: "PFE", Direction: "PUT"},
	}
	snap2 := ComputeExposure(stateDay2, crossDayCancel, day2.Add(2*time.Minute))
	if snap2.CurrentDayRiskCents != 1016 || snap2.CurrentOpenRiskCents != 1016 || snap2.CurrentOpenPositions != 1 {
		t.Fatalf("cross-day pending cancel corrupted day2 risk: %+v", snap2)
	}
}

func TestSnapshotWithoutConfirmedLedgerIsUnknown(t *testing.T) {
	now := time.Date(2026, 7, 6, 16, 0, 0, 0, time.UTC)
	state := &AccountState{Mode: "account_snapshot", UpdatedAt: now, CapitalUSD: 50}
	for _, events := range [][]ExposureEvent{nil, {}} {
		s := ComputeExposure(state, events, now)
		if s.StateValid || s.ReasonCode != "EXPOSURE_LEDGER_MISSING" {
			t.Fatal(s)
		}
	}
	state.Mode = "paper_starting_state"
	state.ExplicitPaper = true
	if s := ComputeExposure(state, nil, now); !s.StateValid || !s.LedgerComplete || s.LedgerSource != "explicit_paper_start" {
		t.Fatal("explicit paper baseline should work")
	}
}

func TestAmbiguousLedgerInvalidatesSnapshot(t *testing.T) {
	now := time.Date(2026, 7, 6, 16, 0, 0, 0, time.UTC)
	state := &AccountState{Mode: "account_snapshot", UpdatedAt: now}
	fill := ExposureEvent{EventID: "f", PositionID: "A", Symbol: "PFE", Direction: "CALL", Timestamp: now.Add(-time.Minute), Type: EventFill, RiskCents: 1200}
	event := func(kind ExposureEventType) ExposureEvent {
		e := fill
		e.EventID = string(kind)
		e.Type = kind
		e.Timestamp = now
		if kind == EventClose || kind == EventPendingCancel {
			e.RiskCents = 0
		}
		return e
	}
	pending, cancel, close := event(EventPendingOpen), event(EventPendingCancel), event(EventClose)
	for name, seq := range map[string][]ExposureEvent{
		"pending overwrites fill": {fill, pending, cancel}, "second fill": {fill, event(EventFill)}, "cancel fill": {fill, cancel},
		"orphan close": {close}, "orphan cancel": {cancel}, "close pending": {pending, close}, "reused position": {fill, close, event(EventFill)},
	} {
		t.Run(name, func(t *testing.T) {
			s := ComputeExposure(state, seq, now)
			if s.StateValid || s.LedgerComplete || s.ReasonCode != "INVALID_LEDGER_TRANSITION" {
				t.Fatal(s)
			}
		})
	}
	for name, change := range map[string]func(*ExposureEvent){
		"missing event id": func(e *ExposureEvent) { e.EventID = "" }, "missing position id": func(e *ExposureEvent) { e.PositionID = " " },
		"missing symbol": func(e *ExposureEvent) { e.Symbol = "" }, "missing time": func(e *ExposureEvent) { e.Timestamp = time.Time{} },
		"blank direction": func(e *ExposureEvent) { e.Direction = "" }, "strategy instead of direction": func(e *ExposureEvent) { e.Direction = "CALL_DEBIT_SPREAD" },
		"zero risk": func(e *ExposureEvent) { e.RiskCents = 0 }, "negative fee": func(e *ExposureEvent) { e.FeesCents = -1200 },
		"overflow": func(e *ExposureEvent) { e.RiskCents = 1<<63 - 1; e.FeesCents = 1 }, "unknown type": func(e *ExposureEvent) { e.Type = "OTHER" },
	} {
		t.Run(name, func(t *testing.T) {
			e := fill
			change(&e)
			if s := ComputeExposure(state, []ExposureEvent{e}, now); s.StateValid || s.ReasonCode != "INVALID_LEDGER_EVENT" {
				t.Fatal(s)
			}
		})
	}
	for name, change := range map[string]func(*ExposureEvent){
		"conflicting duplicate": func(e *ExposureEvent) { e.EventID = fill.EventID },
		"out of order":          func(e *ExposureEvent) { e.Timestamp = fill.Timestamp.Add(-time.Minute) },
		"direction changed":     func(e *ExposureEvent) { e.Direction = "PUT" },
		"symbol changed":        func(e *ExposureEvent) { e.Symbol = "QQQ" },
		"legs changed":          func(e *ExposureEvent) { e.LongContractID = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			e := close
			change(&e)
			if s := ComputeExposure(state, []ExposureEvent{fill, e}, now); s.StateValid || s.ReasonCode == "" {
				t.Fatal(s)
			}
		})
	}
	future := fill
	future.Timestamp = now.Add(time.Minute)
	if s := ComputeExposure(state, []ExposureEvent{future}, now); s.StateValid {
		t.Fatal("future rows cannot confirm broker exposure")
	}
}

func TestRiskSumsCannotWrap(t *testing.T) {
	at := time.Now()
	a := ExposureEvent{EventID: "1", PositionID: "A", Symbol: "PFE", Direction: "PUT", Timestamp: at, Type: EventFill, RiskCents: 1<<63 - 1}
	b := a
	b.PositionID = "B"
	b.EventID = "2"
	if s := ComputeExposure(&AccountState{Mode: "account_snapshot", UpdatedAt: at}, []ExposureEvent{a, b}, at); s.StateValid {
		t.Fatal("wrapped exposure")
	}
	if err := (DailyLimitCheck{MaxDayRiskCents: 1500, CurrentDayRiskCents: a.RiskCents}).CheckCents(1416, "PUT"); err == nil {
		t.Fatal("wrapped limit")
	}
}
