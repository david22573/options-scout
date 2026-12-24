package observe

import (
	"fmt"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/risk"
)

type PilotArm struct {
	Cap     int          `json:"cap_usd"`
	Slip    int          `json:"extra_cents_per_leg_per_side"`
	Strict  *PilotCounts `json:"eligible"`
	Display *PilotCounts `json:"price_and_exit_only_including_rejections"`
}

type PilotCounts struct {
	Totals   PilotTotals            `json:"total"`
	BySymbol map[string]PilotTotals `json:"by_symbol"`
	ByRight  map[string]PilotTotals `json:"by_right"`
	ByWidth  map[string]PilotTotals `json:"by_width_usd"`
	ByBand   map[string]PilotTotals `json:"by_dte"`
}

type PilotTotals struct {
	Days                 int `json:"watchlist_sessions"`
	SymbolDays           int `json:"symbol_sessions"`
	Unique               int `json:"unique"`
	Snapshots            int `json:"pair_snapshots"`
	lastDay, lastSession string
}

type vertical struct {
	right, expiry string
	long, short   int64
}

type pilotHit struct {
	vertical
	slot        time.Time
	risk        int64
	exit        float64
	passed      bool
	band, width string
}

// Integer risk and strike fields are omitted from the v1 JSON. Recover
// them from the persisted dollar fields, never from an estimated midpoint.
func pricedHit(ev autodata.CandidateEvaluation, slot time.Time) (pilotHit, bool) {
	c := ev.Candidate
	if ev.Pricing == nil || ev.Pricing.UncloseableQuote || ev.DTE < 7 || ev.DTE > 21 || c.Expiration == "" {
		return pilotHit{}, false
	}
	cents, e := risk.MoneyCentsPositive(ev.Pricing.AllInRiskUSD, "all-in")
	l, el := risk.StrikeMilli(c.LongLegStrike)
	s, es := risk.StrikeMilli(c.ShortLegStrike)
	w := s - l
	if c.LongLegType == "PUT" {
		w = -w
	} else if c.LongLegType != "CALL" {
		return pilotHit{}, false
	}
	if e != nil || el != nil || es != nil || (w != 500 && w != 1000 && w != 2000) {
		return pilotHit{}, false
	}
	band := "7-13"
	if ev.DTE >= 14 {
		band = "14-21"
	}
	return pilotHit{vertical: vertical{string(c.LongLegType), c.Expiration, l, s}, slot: slot, risk: cents, exit: ev.Pricing.ConservativeExitCredit,
		passed: ev.Passed && len(ev.Reasons) == 0 && !c.Indicative, band: band, width: fmt.Sprintf("%.2f", float64(w)/1000)}, true
}

func newPilotCounts() *PilotCounts {
	return &PilotCounts{
		BySymbol: map[string]PilotTotals{},
		ByRight:  map[string]PilotTotals{"PUT": {}, "CALL": {}},
		ByWidth:  map[string]PilotTotals{"0.50": {}, "1.00": {}, "2.00": {}},
		ByBand:   map[string]PilotTotals{"7-13": {}, "14-21": {}},
	}
}

// Traverse in calendar and symbol order so group totals need only the
// previous day and symbol-session. Deduplication sets reset per symbol-day.
func (c *PilotCounts) count(day, sym string, whole bool, hits []pilotHit, arm *PilotArm, strict bool) {
	if _, ok := c.BySymbol[sym]; !ok {
		c.BySymbol[sym] = PilotTotals{}
	}
	seen := map[vertical]bool{}
	type occurrence struct {
		vertical
		slot time.Time
	}
	slots := map[occurrence]bool{}
	for _, h := range hits {
		if strict && !h.passed || h.risk+int64(400*arm.Slip) > int64(100*arm.Cap) || h.exit <= 0.02*float64(arm.Slip) {
			continue
		}
		k := occurrence{h.vertical, h.slot}
		if slots[k] {
			continue
		}
		slots[k] = true
		add := func(t PilotTotals) PilotTotals {
			t.Snapshots++
			if !seen[h.vertical] {
				t.Unique++
			}
			if whole && t.lastDay != day {
				t.Days++
				t.lastDay = day
			}
			if t.lastSession != day+sym {
				t.SymbolDays++
				t.lastSession = day + sym
			}
			return t
		}
		c.Totals = add(c.Totals)
		c.BySymbol[sym] = add(c.BySymbol[sym])
		c.ByRight[h.right] = add(c.ByRight[h.right])
		c.ByWidth[h.width] = add(c.ByWidth[h.width])
		c.ByBand[h.band] = add(c.ByBand[h.band])
		seen[h.vertical] = true
	}
}

func pilotResults(sessions map[string]*pilotSession, gaps map[string]map[string]int) []*PilotArm {
	var results []*PilotArm
	for _, slip := range []int{0, 1} {
		for _, cap := range []int{5, 10, 15} {
			arm := &PilotArm{Cap: cap, Slip: slip, Strict: newPilotCounts(), Display: newPilotCounts()}
			for _, day := range pilotDates {
				whole := true
				for _, sym := range pilotSymbols {
					if gaps[day+"/"+sym] != nil {
						whole = false
					}
				}
				for _, sym := range pilotSymbols {
					key := day + "/" + sym
					if gaps[key] != nil {
						continue
					}
					arm.Strict.count(day, sym, whole, sessions[key].hits, arm, true)
					arm.Display.count(day, sym, whole, sessions[key].hits, arm, false)
				}
			}
			results = append(results, arm)
		}
	}
	return results
}
