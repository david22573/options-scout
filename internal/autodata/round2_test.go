package autodata

import (
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

func TestContradictoryOpenFlagIsUnknown(t *testing.T) {
	ny := optionsdata.ExchangeLocation()
	at := time.Date(2026, 7, 6, 16, 1, 0, 0, ny)
	s := classifySession(at, &ClockInfo{Timestamp: at, IsOpen: true})
	if s != SessionUnknown {
		t.Fatalf("open flag after regular close must be inconsistent/UNKNOWN, got %s", s)
	}
	holiday := time.Date(2026, 7, 4, 11, 0, 0, 0, ny)
	if s := classifySession(holiday, &ClockInfo{Timestamp: holiday, IsOpen: true}); s != SessionUnknown {
		t.Fatalf("open flag on holiday must be UNKNOWN, got %s", s)
	}
}

func TestBenchmarkDirectionUsesPreviousCompletedSession(t *testing.T) {
	ny := optionsdata.ExchangeLocation()
	mon := time.Date(2026, 7, 13, 10, 31, 0, 0, ny)
	q := &marketdata.Quote{Symbol: "SPY", Last: 105, Timestamp: mon.Add(-10 * time.Second)}
	thu := marketdata.Candle{Time: time.Date(2026, 7, 9, 0, 0, 0, 0, ny), Close: 100}
	fri := marketdata.Candle{Time: time.Date(2026, 7, 10, 0, 0, 0, 0, ny), Close: 110}
	b := benchmark{quote: q, daily: []marketdata.Candle{thu, fri}}
	if got := b.direction(mon); got != "DOWN" {
		t.Fatalf("105 vs previous completed Friday 110 must be DOWN, got %s", got)
	}
	missing := benchmark{quote: q, daily: []marketdata.Candle{thu}}
	if got := missing.direction(mon); got != "UNKNOWN" {
		t.Fatalf("missing previous-session bar must be UNKNOWN, got %s", got)
	}
}
