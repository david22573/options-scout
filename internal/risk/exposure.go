package risk

import (
	"encoding/json"
	"fmt"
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

	seenIDs := make(map[string]struct{}, len(events))
	type posRecord struct {
		direction string
		riskCents int64
		openDate  string
		pending   bool
		open      bool
	}
	positions := make(map[string]*posRecord)

	var dayRiskCents int64
	for _, ev := range events {
		if !ev.Timestamp.IsZero() && ev.Timestamp.After(asOf) {
			continue
		}
		if ev.EventID != "" {
			if _, dup := seenIDs[ev.EventID]; dup {
				snap.DuplicateEvents++
				continue
			}
			seenIDs[ev.EventID] = struct{}{}
		}
		evDate := ev.Timestamp.In(ny).Format("2006-01-02")
		totalCents := ev.RiskCents + ev.FeesCents
		if totalCents < 0 {
			totalCents = 0
		}
		posKey := strings.TrimSpace(ev.PositionID)
		if posKey == "" {
			posKey = fmt.Sprintf("%s|%s|%s", ev.Symbol, ev.LongContractID, ev.ShortContractID)
		}
		dir := strings.ToUpper(strings.TrimSpace(ev.Direction))

		switch ev.Type {
		case EventFill:
			if existing, ok := positions[posKey]; ok && existing.pending && existing.openDate == tradeDate && dayRiskCents >= existing.riskCents {
				dayRiskCents -= existing.riskCents
			}
			if evDate == tradeDate {
				dayRiskCents += totalCents
			}
			positions[posKey] = &posRecord{
				direction: dir,
				riskCents: totalCents,
				openDate:  evDate,
				open:      true,
				pending:   false,
			}
		case EventClose:
			if pr, ok := positions[posKey]; ok {
				pr.open = false
				pr.pending = false
			}
		case EventPendingOpen:
			if evDate == tradeDate {
				dayRiskCents += totalCents
			}
			positions[posKey] = &posRecord{
				direction: dir,
				riskCents: totalCents,
				openDate:  evDate,
				pending:   true,
				open:      false,
			}
		case EventPendingCancel:
			if pr, ok := positions[posKey]; ok && pr.pending {
				pr.pending = false
				if pr.openDate == tradeDate && dayRiskCents >= pr.riskCents {
					dayRiskCents -= pr.riskCents
				}
			}
		}
	}

	var openRiskCents int64
	openCount := 0
	pendingCount := 0
	for _, pr := range positions {
		if pr.open || pr.pending {
			openRiskCents += pr.riskCents
			openCount++
			if pr.pending {
				pendingCount++
			}
			if pr.direction != "" {
				snap.DirectionCounts[pr.direction]++
			}
		}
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
