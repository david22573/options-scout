// Package observe captures read-only, unqualified research observations.
package observe

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/marketcalendar"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/replay"
)

type Source interface {
	Name() string
	Observe(context.Context, string) (*marketdata.Quote, *optionsdata.Chain, error)
}

type Replay struct{ *replay.ReplayProvider }

func (r Replay) Observe(_ context.Context, symbol string) (*marketdata.Quote, *optionsdata.Chain, error) {
	q, err := r.Quote(symbol)
	if err != nil {
		return nil, nil, err
	}
	ch, err := r.Chain(symbol)
	return q, ch, err
}

type Record struct {
	Metadata    *Metadata                      `json:"local_metadata,omitempty"`
	Version     int                            `json:"schema_version"`
	Key         string                         `json:"key"`
	Decision    string                         `json:"decision"`
	Source      string                         `json:"source"`
	OptionsFeed string                         `json:"options_feed,omitempty"`
	StockFeed   string                         `json:"stock_feed"`
	Class       string                         `json:"class"`
	Slot        time.Time                      `json:"slot"`
	Observed    time.Time                      `json:"observed_at"`
	Underlying  *marketdata.Quote              `json:"underlying"`
	Chain       *optionsdata.Chain             `json:"chain"`
	AgeSeconds  map[string]*float64            `json:"quote_age_seconds"`
	Pairs       []autodata.CandidateEvaluation `json:"pair_diagnostics"`
	Reasons     []string                       `json:"reasons"`
	ExitTargets map[string]time.Time           `json:"exit_target_by_expiration"`
	Exit        *Exit                          `json:"scheduled_exit,omitempty"`
}

// IDs reference the observed rows in Chain.Contracts. Missing legs stay missing.
type Exit struct {
	Target     time.Time `json:"target"`
	Expiration string    `json:"expiration"`
	IDs        []string  `json:"contract_ids"`
}

func classify(source string, ch *optionsdata.Chain) string {
	if source == "replay" {
		return "replay"
	}
	verified := ch.RequestedFeed == "opra" && ch.ReturnedFeed == "opra" && ch.FeedProvenance == "RETURNED" &&
		ch.Entitlement == "VERIFIED" && !ch.Partial && ch.CoverageStatus == "COMPLETE" && len(ch.Contracts) > 0
	if strings.EqualFold(ch.RequestedFeed, "indicative") || strings.EqualFold(ch.ReturnedFeed, "indicative") {
		return "indicative"
	}
	for _, c := range ch.Contracts {
		if c.Indicative || strings.EqualFold(c.QuoteFeed, "indicative") || strings.EqualFold(c.RequestedFeed, "indicative") {
			return "indicative"
		}
		verified = verified && c.QuoteFeed == "opra" && c.RequestedFeed == "opra" && c.QuoteFeedProvenance == "RETURNED"
	}
	if verified {
		return "verified-opra"
	}
	return "unverified"
}

func exitTime(s marketcalendar.Session) time.Time { return s.Close.Add(-30 * time.Minute) }

func (o Options) record(key string, slot, at time.Time, s marketcalendar.Session, q *marketdata.Quote, ch *optionsdata.Chain) (Record, error) {
	source := o.Source.Name()
	r := Record{Version: 1, Key: key, Decision: "WAIT", Source: source, StockFeed: o.StockFeed, OptionsFeed: o.OptionsFeed, Class: classify(source, ch),
		Slot: slot, Observed: at, Underlying: q, Chain: ch,
		AgeSeconds: map[string]*float64{}, ExitTargets: map[string]time.Time{}}
	if r.Class != "verified-opra" {
		r.Reasons = append(r.Reasons, "NO_VERIFIED_CONSOLIDATED_FEED")
	}
	if ch.Partial {
		r.Reasons = append(r.Reasons, "PARTIAL_CHAIN")
	}
	if q.Timestamp.After(at) || ch.AsOf.After(at) {
		return Record{}, fmt.Errorf("future snapshot for %s", ch.Symbol)
	}
	if q.Last <= 0 || q.Timestamp.IsZero() {
		r.Reasons = append(r.Reasons, "INVALID_UNDERLYING")
	}
	// Calendar sessions are sorted and validated before collection. Only assign
	// a target when both sessions are in the cache.
	isExit := slot.Equal(exitTime(s)) && at.Sub(slot) < 5*time.Minute
	targets := map[string]time.Time{}
	for i, day := range o.Calendar.Sessions {
		if i > 0 {
			targets[day.Date] = exitTime(o.Calendar.Sessions[i-1])
		}
		if i > 0 && o.Calendar.Sessions[i-1].Date == s.Date && isExit {
			r.Exit = &Exit{Target: slot, Expiration: day.Date}
		}
	}
	if isExit && r.Exit == nil {
		r.Reasons = append(r.Reasons, "NO_NEXT_SESSION_IN_CACHE")
	}
	missingTarget := false
	day := at.In(optionsdata.ExchangeLocation()).Format(time.DateOnly)
	for _, c := range ch.Contracts {
		if c.VolumeDate > day || c.OpenInterestDate > day || c.LastTradeTimestamp.After(at) {
			return Record{}, fmt.Errorf("invalid observation dates for %s", c.ContractID)
		}
		id := strings.TrimSpace(c.ContractID)
		if id == "" {
			return Record{}, fmt.Errorf("missing contract ID for %s", ch.Symbol)
		}
		if _, exists := r.AgeSeconds[id]; exists {
			return Record{}, fmt.Errorf("duplicate contract %s", id)
		}
		r.AgeSeconds[id] = nil
		if !c.QuoteTimestamp.IsZero() {
			age := at.Sub(c.QuoteTimestamp).Seconds()
			r.AgeSeconds[id] = &age
			if age < 0 {
				return Record{}, fmt.Errorf("future quote for %s", id)
			}
		}
		exp := c.Expiration.Format(time.DateOnly)
		if r.Exit != nil && exp == r.Exit.Expiration {
			r.Exit.IDs = append(r.Exit.IDs, id)
		}
		if c.DTE >= 7 && c.DTE <= 21 {
			if target, ok := targets[exp]; ok {
				r.ExitTargets[exp] = target
			} else {
				missingTarget = true
			}
		}
	}
	if missingTarget {
		r.Reasons = append(r.Reasons, "MISSING_EXIT_CALENDAR")
	}
	if r.Exit != nil && len(r.Exit.IDs) == 0 {
		r.Reasons = append(r.Reasons, "MISSING_SCHEDULED_EXIT_QUOTES")
	}
	pairs, reasons := autodata.ResearchVerticals(ch, q.Last, at, config.SmallAccountProfile(), source)
	r.Pairs = pairs
	r.Reasons = append(r.Reasons, reasons...)
	return r, nil
}
