// Package risk — daily and portfolio-level risk limit enforcement.
package risk

import (
	"fmt"
	"strings"
)

// DailyLimitCheck verifies that a proposed trade fits within per-trade, daily,
// open risk, open position count, and same-direction limits using exact integer cents when provided.
type DailyLimitCheck struct {
	CurrentDayRisk       float64
	CurrentOpenRisk      float64
	MaxDayRisk           float64
	MaxOpenRisk          float64
	PerTradeMaxCents     int64
	CurrentDayRiskCents  int64
	CurrentOpenRiskCents int64
	MaxDayRiskCents      int64
	MaxOpenRiskCents     int64
	CurrentOpenPositions int
	MaxOpenPositions     int
	MaxSameDirection     int
	DirectionCounts      map[string]int
}

// Check returns an error if adding newTradeRisk (dollars) would breach a daily or open risk limit.
func (d DailyLimitCheck) Check(newTradeRisk float64) error {
	cents, err := MoneyCentsNonNegative(newTradeRisk, "new_trade_risk")
	if err != nil {
		return err
	}
	return d.CheckCents(cents, "")
}

// CheckCents enforces exact integer-cent risk limits and optional position/direction caps.
func (d DailyLimitCheck) CheckCents(newTradeRiskCents int64, direction string) error {
	if newTradeRiskCents < 0 {
		return fmt.Errorf("risk limit: new trade risk must be >= 0")
	}

	curDay := d.CurrentDayRiskCents
	if curDay == 0 && d.CurrentDayRisk > 0 {
		curDay, _ = MoneyCents(d.CurrentDayRisk)
	}
	curOpen := d.CurrentOpenRiskCents
	if curOpen == 0 && d.CurrentOpenRisk > 0 {
		curOpen, _ = MoneyCents(d.CurrentOpenRisk)
	}
	maxDay := d.MaxDayRiskCents
	if maxDay == 0 && d.MaxDayRisk > 0 {
		maxDay, _ = MoneyCents(d.MaxDayRisk)
	}
	maxOpen := d.MaxOpenRiskCents
	if maxOpen == 0 && d.MaxOpenRisk > 0 {
		maxOpen, _ = MoneyCents(d.MaxOpenRisk)
	}

	if d.PerTradeMaxCents > 0 && newTradeRiskCents > d.PerTradeMaxCents {
		return fmt.Errorf("PER_TRADE_LIMIT_EXCEEDED: trade risk $%.2f exceeds per-trade cap $%.2f",
			CentsToDollars(newTradeRiskCents), CentsToDollars(d.PerTradeMaxCents))
	}
	if maxDay > 0 && curDay+newTradeRiskCents > maxDay {
		return fmt.Errorf("DAILY_LIMIT_EXCEEDED: daily limit $%.2f would be exceeded (current $%.2f + new $%.2f)",
			CentsToDollars(maxDay), CentsToDollars(curDay), CentsToDollars(newTradeRiskCents))
	}
	if maxOpen > 0 && curOpen+newTradeRiskCents > maxOpen {
		return fmt.Errorf("OPEN_RISK_LIMIT_EXCEEDED: open risk limit $%.2f would be exceeded (current $%.2f + new $%.2f)",
			CentsToDollars(maxOpen), CentsToDollars(curOpen), CentsToDollars(newTradeRiskCents))
	}
	if d.MaxOpenPositions > 0 && d.CurrentOpenPositions+1 > d.MaxOpenPositions {
		return fmt.Errorf("MAX_OPEN_POSITIONS_EXCEEDED: open positions %d already at limit %d",
			d.CurrentOpenPositions, d.MaxOpenPositions)
	}
	dir := strings.ToUpper(strings.TrimSpace(direction))
	if dir != "" && d.MaxSameDirection > 0 && d.DirectionCounts != nil {
		if d.DirectionCounts[dir]+1 > d.MaxSameDirection {
			return fmt.Errorf("MAX_SAME_DIRECTION_EXCEEDED: %s positions %d already at limit %d",
				dir, d.DirectionCounts[dir], d.MaxSameDirection)
		}
	}
	return nil
}

// CanAcceptNewTrade checks whether the account has any remaining capacity under daily/open/position caps.
func (d DailyLimitCheck) CanAcceptNewTrade() error {
	return d.CheckCents(0, "")
}
