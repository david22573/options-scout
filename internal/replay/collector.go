package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

// CollectResult summarizes what was captured by CollectSnapshot and any gaps encountered.
type CollectResult struct {
	OutDir   string   `json:"out_dir"`
	Symbols  []string `json:"symbols"`
	Captured []string `json:"captured"`
	Gaps     []string `json:"gaps,omitempty"`
}

// CollectSnapshot performs a read-only capture of clock, underlying bars/quotes, and full option chains
// into outDir in replay format so scans and exit evaluations can be replayed deterministically offline.
func CollectSnapshot(ctx context.Context, provider autodata.Provider, symbols []string, outDir string, asOf time.Time) (CollectResult, error) {
	pending := make(map[string]serialChain)
	if err := os.MkdirAll(filepath.Join(outDir, "underlying"), 0755); err != nil {
		return CollectResult{}, err
	}
	if err := os.MkdirAll(filepath.Join(outDir, "chains"), 0755); err != nil {
		return CollectResult{}, err
	}
	if err := os.MkdirAll(filepath.Join(outDir, "events"), 0755); err != nil {
		return CollectResult{}, err
	}

	norm := make([]string, 0, len(symbols))
	seen := make(map[string]struct{})
	for _, s := range symbols {
		u := strings.ToUpper(strings.TrimSpace(s))
		if u == "" {
			continue
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		norm = append(norm, u)
	}
	sort.Strings(norm)

	res := CollectResult{
		OutDir:  outDir,
		Symbols: norm,
	}

	rp, isReplay := provider.(*ReplayProvider)
	synthetic := false
	if isReplay {
		if srcManifest, err := rp.Manifest(); err == nil && srcManifest != nil {
			synthetic = srcManifest.Synthetic
		}
	}

	for _, sym := range norm {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		q, qerr := provider.Quote(sym)
		daily, derr := provider.DailyCandles(sym, 60)
		intra, ierr := provider.IntradayCandles(sym, "1m", 390)
		if qerr != nil || derr != nil || ierr != nil {
			res.Gaps = append(res.Gaps, fmt.Sprintf("%s underlying incomplete (quote=%v daily=%v intraday=%v)", sym, qerr, derr, ierr))
			continue
		}
		if err := writeJSON(filepath.Join(outDir, "underlying", sym+".json"), UnderlyingFixture{
			Symbol:   sym,
			Quote:    q,
			Daily:    daily,
			Intraday: intra,
		}); err != nil {
			return res, err
		}

		ch, cerr := provider.Chain(sym)
		if cerr != nil || ch == nil {
			res.Gaps = append(res.Gaps, fmt.Sprintf("%s option chain unavailable: %v", sym, cerr))
			continue
		}
		if ch.Partial {
			res.Gaps = append(res.Gaps, fmt.Sprintf("%s option chain partial: %s", sym, ch.PartialReason))
		}
		pending[sym] = serializeChain(ch, asOf)
		if isReplay {
			if ef, err := rp.EventCoverage(sym); err == nil && ef != nil {
				if err := writeJSON(filepath.Join(outDir, "events", sym+".json"), ef); err != nil {
					return res, err
				}
			}
		}
		res.Captured = append(res.Captured, sym)
	}

	// Replay uses one clock for every symbol. Sample it after the last fetch
	// so quotes captured during pagination are not future data on replay.
	if clock, err := provider.MarketClock(); err == nil && clock != nil {
		cf := ClockFixture{
			Timestamp: clock.Timestamp,
			IsOpen:    clock.IsOpen,
			NextOpen:  clock.NextOpen,
			NextClose: clock.NextClose,
		}
		if asOf.IsZero() {
			asOf = cf.Timestamp
		}
		cf.Timestamp = asOf
		if err := writeJSON(filepath.Join(outDir, "clock.json"), cf); err != nil {
			return res, err
		}
	} else {
		res.Gaps = append(res.Gaps, fmt.Sprintf("clock unavailable: %v", err))
	}

	if asOf.IsZero() {
		asOf = time.Now()
	}
	for _, sym := range res.Captured {
		ch := pending[sym]
		ch.AsOf = asOf.Format(time.RFC3339Nano)
		if err := writeJSON(filepath.Join(outDir, "chains", sym+".json"), ch); err != nil {
			return res, err
		}
	}

	manifest := Manifest{
		Name:       filepath.Base(outDir),
		CreatedAt:  time.Now().UTC(),
		AsOf:       asOf,
		Symbols:    norm,
		DataSource: provider.Name(),
		Synthetic:  synthetic,
		Notes:      "Read-only snapshot capture; no historical exit quotes recorded until subsequent collection at fixed exit rule timestamp.",
	}
	if err := writeJSON(filepath.Join(outDir, "manifest.json"), manifest); err != nil {
		return res, err
	}
	return res, nil
}

type serialChain struct {
	Symbol         string           `json:"symbol"`
	UnderlyingLast float64          `json:"underlying_last"`
	AsOf           string           `json:"as_of"`
	Feed           string           `json:"feed,omitempty"`
	RequestedFeed  string           `json:"requested_feed,omitempty"`
	ReturnedFeed   string           `json:"returned_feed,omitempty"`
	FeedProvenance string           `json:"feed_provenance,omitempty"`
	Entitlement    string           `json:"entitlement_status,omitempty"`
	Partial        bool             `json:"partial,omitempty"`
	PartialReason  string           `json:"partial_reason,omitempty"`
	CoverageStatus string           `json:"coverage_status,omitempty"`
	PagesFetched   int              `json:"pages_fetched,omitempty"`
	Contracts      []serialContract `json:"contracts"`
}

type serialContract struct {
	ContractID          string                    `json:"contract_id,omitempty"`
	Expiration          string                    `json:"expiration"`
	Strike              float64                   `json:"strike"`
	OptionType          string                    `json:"option_type"`
	Bid                 float64                   `json:"bid"`
	Ask                 float64                   `json:"ask"`
	BidSize             int                       `json:"bid_size,omitempty"`
	AskSize             int                       `json:"ask_size,omitempty"`
	QuoteTimestamp      string                    `json:"quote_timestamp,omitempty"`
	QuoteFeed           string                    `json:"quote_feed,omitempty"`
	RequestedFeed       string                    `json:"requested_feed,omitempty"`
	QuoteFeedProvenance string                    `json:"quote_feed_provenance,omitempty"`
	Indicative          bool                      `json:"indicative,omitempty"`
	LastTradeSize       int                       `json:"last_trade_size,omitempty"`
	Volume              int                       `json:"volume"`
	VolumeDate          string                    `json:"volume_date,omitempty"`
	VolumeKnown         *bool                     `json:"volume_known,omitempty"`
	OpenInterest        int                       `json:"open_interest"`
	OpenInterestDate    string                    `json:"open_interest_date,omitempty"`
	OpenInterestKnown   *bool                     `json:"open_interest_known,omitempty"`
	IV                  float64                   `json:"iv,omitempty"`
	Delta               float64                   `json:"delta,omitempty"`
	Theta               float64                   `json:"theta,omitempty"`
	Multiplier          int                       `json:"multiplier,omitempty"`
	DeliverableShares   int                       `json:"deliverable_shares,omitempty"`
	DeliverableType     string                    `json:"deliverable_type,omitempty"`
	DeliverableKnown    bool                      `json:"deliverable_known,omitempty"`
	DeliverableDetails  []optionsdata.Deliverable `json:"deliverable_details,omitempty"`
	Adjusted            *bool                     `json:"adjusted,omitempty"`
}

func serializeChain(ch *optionsdata.Chain, asOf time.Time) serialChain {
	sc := serialChain{
		Symbol:         ch.Symbol,
		UnderlyingLast: ch.UnderlyingLast,
		AsOf:           asOf.Format(time.RFC3339Nano),
		Feed:           ch.Feed,
		RequestedFeed:  ch.RequestedFeed,
		ReturnedFeed:   ch.ReturnedFeed,
		FeedProvenance: ch.FeedProvenance,
		Entitlement:    ch.Entitlement,
		Partial:        ch.Partial,
		PartialReason:  ch.PartialReason,
		CoverageStatus: ch.CoverageStatus,
		PagesFetched:   ch.PagesFetched,
		Contracts:      make([]serialContract, 0, len(ch.Contracts)),
	}
	for _, c := range ch.Contracts {
		vk := c.VolumeKnown
		ok := c.OpenInterestKnown
		row := serialContract{
			ContractID:          c.EffectiveID(),
			Expiration:          c.Expiration.Format("2006-01-02"),
			Strike:              c.Strike,
			OptionType:          c.OptionType,
			Bid:                 c.Bid,
			Ask:                 c.Ask,
			BidSize:             c.BidSize,
			AskSize:             c.AskSize,
			QuoteFeed:           c.QuoteFeed,
			RequestedFeed:       c.RequestedFeed,
			QuoteFeedProvenance: c.QuoteFeedProvenance,
			Indicative:          c.Indicative,
			LastTradeSize:       c.LastTradeSize,
			Volume:              c.Volume,
			VolumeDate:          c.VolumeDate,
			VolumeKnown:         &vk,
			OpenInterest:        c.OpenInterest,
			OpenInterestDate:    c.OpenInterestDate,
			OpenInterestKnown:   &ok,
			IV:                  c.IV,
			Delta:               c.Delta,
			Theta:               c.Theta,
			Multiplier:          c.Multiplier,
			DeliverableShares:   c.DeliverableShares,
			DeliverableType:     c.DeliverableType,
			DeliverableKnown:    c.DeliverableKnown,
			DeliverableDetails:  c.DeliverableDetails,
			Adjusted:            c.Adjusted,
		}
		if !c.QuoteTimestamp.IsZero() {
			row.QuoteTimestamp = c.QuoteTimestamp.Format(time.RFC3339Nano)
		}
		sc.Contracts = append(sc.Contracts, row)
	}
	return sc
}

func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}
