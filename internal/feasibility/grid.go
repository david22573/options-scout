// Package feasibility counts deterministic mechanical stress cases. No
// probabilities, simulated fills, historical inference or qualification.
package feasibility

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

type Counts struct {
	Pairs      int `json:"pairs"`
	Affordable int `json:"all_in_within_cap"`
	Mechanical int `json:"mechanical_only"`
}

type Cell struct {
	Cap  int `json:"cap_usd"`
	Slip int `json:"extra_cents_per_leg_per_side"`
	Counts
	Gates            map[string]int    `json:"individual_mechanical_failures"`
	Overlap          map[string]int    `json:"exact_mechanical_failure_sets"`
	ByWidth          map[string]Counts `json:"by_width_usd"`
	BySide           map[string]Counts `json:"by_side"`
	ByDTE            map[int]Counts    `json:"by_dte"`
	WithinTenPercent map[int]int       `json:"mechanical_within_10pct_of_account_usd"`
	Capital          map[int]float64   `json:"cap_percent_by_account_usd"`
}

type Report struct {
	Evidence        string                         `json:"evidence"`
	Decision        string                         `json:"decision"`
	ExpectedValue   *float64                       `json:"expected_value_usd"`
	MarketFrequency *float64                       `json:"market_opportunity_frequency"`
	Grid            []Cell                         `json:"synthetic_grid"`
	Fixture         []Cell                         `json:"synthetic_pfe"`
	FixturePairs    []autodata.CandidateEvaluation `json:"pfe_base_15_pair_diagnostics"`
}

func newCell(cap, slip int) Cell {
	c := Cell{
		Cap: cap, Slip: slip, Gates: map[string]int{}, Overlap: map[string]int{},
		ByWidth: map[string]Counts{}, BySide: map[string]Counts{}, ByDTE: map[int]Counts{},
		WithinTenPercent: map[int]int{}, Capital: map[int]float64{},
	}
	for _, account := range []int{50, 100, 250, 500} {
		c.WithinTenPercent[account] = 0
		c.Capital[account] = float64(cap*100) / float64(account)
	}
	return c
}

func (c *Cell) add(ev autodata.CandidateEvaluation) {
	var reasons []string
	for _, code := range ev.Reasons {
		// Count the generic cap failure once. Earnings coverage remains unknown
		// for every synthetic pair and is outside the mechanical subtotal.
		switch code {
		case "MAX_RISK_EXCEEDED_GROSS", "MAX_RISK_EXCEEDED_ALL_IN", "UNKNOWN_EARNINGS_COVERAGE":
			continue
		}
		reasons = append(reasons, code)
		c.Gates[code]++
	}
	sort.Strings(reasons)
	if len(reasons) > 0 {
		c.Overlap[strings.Join(reasons, "+")]++
	}
	mechanical := len(reasons) == 0 && ev.Pricing != nil
	if mechanical {
		// A descriptive concentration sensitivity, never a higher allowable risk.
		for account := range c.WithinTenPercent {
			if ev.Pricing.AllInRiskCents <= int64(account*10) {
				c.WithinTenPercent[account]++
			}
		}
	}
	count := func(n Counts) Counts {
		n.Pairs++
		if ev.Pricing != nil && ev.Pricing.AllInRiskCents <= int64(c.Cap*100) {
			n.Affordable++
		}
		if mechanical {
			n.Mechanical++
		}
		return n
	}
	width := fmt.Sprintf("%.2f", float64(max(ev.LongStrikeMilli, ev.ShortStrikeMilli)-min(ev.LongStrikeMilli, ev.ShortStrikeMilli))/1000)
	side := string(ev.Candidate.LongLegType)
	c.Counts = count(c.Counts)
	c.ByWidth[width] = count(c.ByWidth[width])
	c.BySide[side] = count(c.BySide[side])
	c.ByDTE[ev.DTE] = count(c.ByDTE[ev.DTE])
}

// Each input is an isolated two-leg stress case, never a synthetic market
// surface. DTE and side are controls. Integer cents avoid quote drift.
func scenario(asOf time.Time, dte, width, pct, tick int, call, thin, noSize bool) *optionsdata.Chain {
	exp := asOf.AddDate(0, 0, dte)
	side, sign := "put", -1
	if call {
		side, sign = "call", 1
	}
	short := optionsdata.Contract{Symbol: "SYN", ContractID: "SHORT", Expiration: exp, OptionType: side, DTE: dte, Strike: 25 + float64(sign*width)/100,
		Bid: 0.20, Ask: float64(20+tick) / 100, BidSize: 1, AskSize: 1, QuoteTimestamp: asOf,
		VolumeKnown: true, Volume: 10, OpenInterestKnown: true, OpenInterest: 100, Multiplier: 100, DeliverableType: "standard", DeliverableShares: 100}
	long := short
	long.Strike = 25
	long.ContractID = "LONG"
	ask := 20 + width*pct/100
	long.Ask = float64(ask) / 100
	long.Bid = float64(ask-tick) / 100
	if thin {
		short.Volume = 9
		short.OpenInterest = 99
	}
	if noSize {
		long.AskSize = 0
	}
	return &optionsdata.Chain{Symbol: "SYN", UnderlyingLast: 25, AsOf: asOf, Contracts: []optionsdata.Contract{long, short}}
}

func Calculate(pfe *optionsdata.Chain) (Report, error) {
	r := Report{Evidence: "SYNTHETIC_EXPLORATORY_ONLY", Decision: "WAIT"}
	asOf := time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC)
	for _, slip := range []int{0, 1} {
		for _, cap := range []int{5, 10, 15} {
			cfg := config.SmallAccountProfile()
			cfg.Account.MaxRiskPerTrade = float64(cap)
			cfg.Fees.EntrySlippagePerLeg = float64(slip) / 100
			cfg.Fees.ExitSlippagePerLeg = float64(slip) / 100
			if slip > 0 {
				cfg.Fees.SlippageAssumption = "Research stress: one additional cent per leg each way."
			}
			fixture, grid := newCell(cap, slip), newCell(cap, slip)
			evals, _ := autodata.ResearchVerticals(pfe, pfe.UnderlyingLast, pfe.AsOf, cfg, "synthetic_pfe")
			if len(evals) == 0 {
				return Report{}, fmt.Errorf("no PFE fixture pairs")
			}
			for _, ev := range evals {
				fixture.add(ev)
			}
			if slip == 0 && cap == 15 {
				r.FixturePairs = evals
			}
			if err := grid.evaluate(cfg, asOf); err != nil {
				return Report{}, err
			}
			r.Grid = append(r.Grid, grid)
			r.Fixture = append(r.Fixture, fixture)
		}
	}
	return r, nil
}

func (grid *Cell) evaluate(cfg *config.Config, asOf time.Time) error {
	books := []struct{ thin, noSize bool }{{}, {thin: true}, {noSize: true}, {thin: true, noSize: true}}
	for dte := 7; dte <= 21; dte++ {
		for _, width := range []int{50, 100, 200} {
			for _, pct := range []int{4, 10, 20, 30} {
				for _, tick := range []int{1, 3} {
					for _, call := range []bool{true, false} {
						for _, book := range books {
							ch := scenario(asOf, dte, width, pct, tick, call, book.thin, book.noSize)
							pairs, _ := autodata.ResearchVerticals(ch, 25, asOf, cfg, "synthetic_grid")
							if len(pairs) != 1 {
								return fmt.Errorf("expected one synthetic pair, got %d", len(pairs))
							}
							grid.add(pairs[0])
						}
					}
				}
			}
		}
	}
	return nil
}
