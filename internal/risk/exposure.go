package risk

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

// AccountState represents a dated broker account snapshot or explicit paper starting state.
// Missing or stale account state MUST force WAIT.
type AccountState struct {
	Mode          string    `json:"mode"` // "account_snapshot" | "paper_starting_state"
	AsOfDate      string    `json:"as_of_date"`
	UpdatedAt     time.Time `json:"updated_at"`
	CapitalUSD    float64   `json:"capital_usd"`
	CashUSD       float64   `json:"cash_usd"`
	ExplicitPaper bool      `json:"explicit_paper"`
	MaxStaleHours int       `json:"max_stale_hours,omitempty"`
	Notes         string    `json:"notes,omitempty"`
}

// ExposureEventType classifies manual confirmed execution events independently of recommendation records.
type ExposureEventType string

const (
	EventFill          ExposureEventType = "FILL"
	EventClose         ExposureEventType = "CLOSE"
	EventPendingOpen   ExposureEventType = "PENDING_OPEN"
	EventPendingCancel ExposureEventType = "PENDING_CANCEL"
)

// ExposureEvent records a single confirmed manual fill, close, or pending order exposure.
type ExposureEvent struct {
	EventID         string            `json:"event_id"`
	Timestamp       time.Time         `json:"timestamp"`
	Type            ExposureEventType `json:"type"`
	PositionID      string            `json:"position_id"`
	Symbol          string            `json:"symbol"`
	Direction       string            `json:"direction"` // "CALL" | "PUT"
	RiskCents       int64             `json:"risk_cents"`
	FeesCents       int64             `json:"fees_cents"`
	LongContractID  string            `json:"long_contract_id,omitempty"`
	ShortContractID string            `json:"short_contract_id,omitempty"`
	Notes           string            `json:"notes,omitempty"`
}

// ExposureSnapshot summarizes deduplicated active exposure and daily usage as of a given trade date.
type ExposureSnapshot struct {
	LedgerSource         string         `json:"ledger_source"`
	LedgerComplete       bool           `json:"ledger_complete"`
	StateValid           bool           `json:"state_valid"`
	StateMode            string         `json:"state_mode,omitempty"`
	StateAsOfDate        string         `json:"state_as_of_date,omitempty"`
	TradeDate            string         `json:"trade_date"`
	CapitalUSD           float64        `json:"capital_usd,omitempty"`
	CurrentDayRiskUSD    float64        `json:"current_day_risk_usd"`
	CurrentOpenRiskUSD   float64        `json:"current_open_risk_usd"`
	CurrentOpenPositions int            `json:"current_open_positions"`
	PendingPositions     int            `json:"pending_positions"`
	DirectionCounts      map[string]int `json:"direction_counts,omitempty"`
	DuplicateEvents      int            `json:"duplicate_events_ignored,omitempty"`
	ReasonCode           string         `json:"reason_code,omitempty"`
	CurrentDayRiskCents  int64          `json:"-"`
	CurrentOpenRiskCents int64          `json:"-"`
}

// LoadAccountState reads a JSON account snapshot or paper starting state file.
func LoadAccountState(path string) (*AccountState, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var state AccountState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, fmt.Errorf("account state: parse %s: %w", path, err)
	}
	return &state, nil
}

// LoadExposureEvents reads a JSONL file of confirmed manual fill/close/pending events.
func LoadExposureEvents(path string) ([]ExposureEvent, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	out := make([]ExposureEvent, 0)
	rawEvents := make(map[string]string)
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ev ExposureEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return nil, fmt.Errorf("exposure ledger line %d: %w", i+1, err)
		}
		if prior, ok := rawEvents[ev.EventID]; ok && prior != line {
			return nil, fmt.Errorf("exposure ledger line %d: conflicting event ID", i+1)
		}
		rawEvents[ev.EventID] = line
		out = append(out, ev)
	}
	return out, nil
}

// ComputeExposure evaluates account state freshness and replays deduplicated exposure events
// relative to the exchange-local trading date of asOf.
// Daily usage resets on trading day rollover while still-open positions keep counting toward open risk.
func ComputeExposure(state *AccountState, events []ExposureEvent, asOf time.Time) ExposureSnapshot {
	ny := optionsdata.ExchangeLocation()
	if asOf.IsZero() {
		asOf = time.Now()
	}
	tradeDate := asOf.In(ny).Format("2006-01-02")

	snap := ExposureSnapshot{
		TradeDate:       tradeDate,
		LedgerSource:    "missing",
		DirectionCounts: make(map[string]int),
	}

	if state == nil {
		snap.ReasonCode = "ACCOUNT_STATE_MISSING"
		return snap
	}
	snap.StateMode = state.Mode
	snap.StateAsOfDate = state.AsOfDate
	snap.CapitalUSD = state.CapitalUSD

	if state.Mode != "account_snapshot" && !(state.Mode == "paper_starting_state" && state.ExplicitPaper) {
		snap.ReasonCode = "ACCOUNT_STATE_INVALID"
		return snap
	}
	if state.AsOfDate == "" && state.UpdatedAt.IsZero() {
		snap.ReasonCode = "ACCOUNT_STATE_UNDATED"
		return snap
	}
	maxStale := state.MaxStaleHours
	if maxStale <= 0 {
		maxStale = 24
	}
	if !state.UpdatedAt.IsZero() && state.UpdatedAt.Sub(asOf) > 5*time.Minute {
		snap.ReasonCode = "ACCOUNT_STATE_FUTURE"
		return snap
	}
	if !state.UpdatedAt.IsZero() && asOf.Sub(state.UpdatedAt) > time.Duration(maxStale)*time.Hour {
		snap.ReasonCode = "ACCOUNT_STATE_STALE"
		return snap
	}
	if state.AsOfDate != "" && state.AsOfDate != tradeDate && state.UpdatedAt.IsZero() {
		snap.ReasonCode = "ACCOUNT_STATE_STALE"
		return snap
	}
	if len(events) > 0 {
		snap.LedgerSource = "confirmed_events"
	} else if state.Mode == "paper_starting_state" && state.ExplicitPaper {
		snap.LedgerSource = "explicit_paper_start"
	} else {
		snap.ReasonCode = "EXPOSURE_LEDGER_MISSING"
		return snap
	}

	// Position IDs identify a single lifecycle. Only a pending reservation
	// may be replaced by a fill. Partial fills need a separate ledger model.
	seen := make(map[string]ExposureEvent)
	positions := make(map[string]ExposureEvent)
	var last time.Time
	var dayRiskCents int64
	invalid := func(reason string) ExposureSnapshot {
		snap.ReasonCode = reason
		return snap
	}
	for _, ev := range events {
		if ev.Timestamp.After(asOf) {
			continue
		}
		if !validExposureEvent(ev) {
			return invalid("INVALID_LEDGER_EVENT")
		}
		if prior, ok := seen[ev.EventID]; ok {
			if prior != ev {
				return invalid("CONFLICTING_LEDGER_EVENT")
			}
			snap.DuplicateEvents++
			continue
		}
		if ev.Timestamp.Before(last) {
			return invalid("OUT_OF_ORDER_LEDGER_EVENT")
		}
		last = ev.Timestamp
		seen[ev.EventID] = ev
		prev, exists := positions[ev.PositionID]
		if exists && (prev.Symbol != ev.Symbol || prev.Direction != ev.Direction ||
			prev.LongContractID != ev.LongContractID || prev.ShortContractID != ev.ShortContractID) {
			return invalid("LEDGER_IDENTITY_MISMATCH")
		}
		switch ev.Type {
		case EventPendingOpen:
			if exists {
				return invalid("INVALID_LEDGER_TRANSITION")
			}
		case EventFill:
			if exists && prev.Type != EventPendingOpen {
				return invalid("INVALID_LEDGER_TRANSITION")
			}
		case EventPendingCancel:
			if prev.Type != EventPendingOpen {
				return invalid("INVALID_LEDGER_TRANSITION")
			}
		case EventClose:
			if prev.Type != EventFill {
				return invalid("INVALID_LEDGER_TRANSITION")
			}
		}
		if prev.Type == EventPendingOpen && prev.Timestamp.In(ny).Format(time.DateOnly) == tradeDate {
			dayRiskCents -= prev.RiskCents + prev.FeesCents
		}
		if ev.Timestamp.In(ny).Format(time.DateOnly) == tradeDate {
			total := ev.RiskCents + ev.FeesCents
			if total > math.MaxInt64-dayRiskCents {
				return invalid("LEDGER_RISK_OVERFLOW")
			}
			dayRiskCents += total
		}
		positions[ev.PositionID] = ev
	}
	if len(seen) == 0 && state.Mode == "account_snapshot" {
		return invalid("EXPOSURE_LEDGER_MISSING")
	}

	var openRiskCents int64
	openCount, pendingCount := 0, 0
	for _, ev := range positions {
		if ev.Type != EventFill && ev.Type != EventPendingOpen {
			continue
		}
		total := ev.RiskCents + ev.FeesCents
		if total > math.MaxInt64-openRiskCents {
			return invalid("LEDGER_RISK_OVERFLOW")
		}
		openRiskCents += total
		openCount++
		if ev.Type == EventPendingOpen {
			pendingCount++
		}
		snap.DirectionCounts[ev.Direction]++
	}

	snap.StateValid = true
	snap.LedgerComplete = true
	snap.CurrentDayRiskCents = dayRiskCents
	snap.CurrentOpenRiskCents = openRiskCents
	snap.CurrentDayRiskUSD = CentsToDollars(dayRiskCents)
	snap.CurrentOpenRiskUSD = CentsToDollars(openRiskCents)
	snap.CurrentOpenPositions = openCount
	snap.PendingPositions = pendingCount
	return snap
}

func validExposureEvent(ev ExposureEvent) bool {
	for _, id := range []string{ev.EventID, ev.PositionID, ev.Symbol} {
		if id == "" || strings.TrimSpace(id) != id {
			return false
		}
	}
	if ev.Timestamp.IsZero() || (ev.Direction != "CALL" && ev.Direction != "PUT") ||
		ev.RiskCents < 0 || ev.FeesCents < 0 || ev.RiskCents > math.MaxInt64-ev.FeesCents {
		return false
	}
	switch ev.Type {
	case EventPendingOpen, EventFill:
		return ev.RiskCents > 0
	case EventClose, EventPendingCancel:
		return ev.RiskCents == 0 && ev.FeesCents == 0
	default:
		return false
	}
}

// BuildDailyLimitCheck constructs an exact integer-cent DailyLimitCheck from an ExposureSnapshot and AccountConfig.
func BuildDailyLimitCheck(snap ExposureSnapshot, acct config.AccountConfig) DailyLimitCheck {
	perTrade, _ := MoneyCentsNonNegative(acct.MaxRiskPerTrade, "max_risk_per_trade")
	maxDay, _ := MoneyCentsNonNegative(acct.MaxRiskPerDay, "max_risk_per_day")
	maxOpen, _ := MoneyCentsNonNegative(acct.MaxOpenOptionRisk, "max_open_option_risk")
	if maxOpen == 0 {
		maxOpen = maxDay
	}
	return DailyLimitCheck{
		CurrentDayRisk:       snap.CurrentDayRiskUSD,
		CurrentOpenRisk:      snap.CurrentOpenRiskUSD,
		MaxDayRisk:           acct.MaxRiskPerDay,
		MaxOpenRisk:          acct.MaxOpenOptionRisk,
		PerTradeMaxCents:     perTrade,
		CurrentDayRiskCents:  snap.CurrentDayRiskCents,
		CurrentOpenRiskCents: snap.CurrentOpenRiskCents,
		MaxDayRiskCents:      maxDay,
		MaxOpenRiskCents:     maxOpen,
		CurrentOpenPositions: snap.CurrentOpenPositions,
		MaxOpenPositions:     acct.MaxOpenPositions,
		MaxSameDirection:     acct.MaxSameDirection,
		DirectionCounts:      snap.DirectionCounts,
	}
}
