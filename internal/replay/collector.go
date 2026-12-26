package replay

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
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
//
// The capture is written into an isolated generation directory and published with atomic renames
// only after the completion clock and every observation cutoff validate. A failed or cancelled
// capture leaves any prior archive at outDir intact and never reports symbols as captured.
func CollectSnapshot(ctx context.Context, provider autodata.Provider, symbols []string, outDir string, asOf time.Time) (CollectResult, error) {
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

	trimmedOut := strings.TrimSpace(outDir)
	cleanOut := filepath.Clean(trimmedOut)
	if trimmedOut == "" || cleanOut == "." || cleanOut == ".." || filepath.Base(cleanOut) == ".." || filepath.Base(cleanOut) == string(filepath.Separator) {
		return CollectResult{OutDir: outDir, Symbols: norm}, fmt.Errorf("replay capture: invalid output directory %q", outDir)
	}
	outDir = cleanOut
	res := CollectResult{
		OutDir:  outDir,
		Symbols: norm,
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if info, lerr := os.Lstat(outDir); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return res, fmt.Errorf("replay capture: output directory %s is a symlink", outDir)
		}
		if !info.IsDir() {
			return res, fmt.Errorf("replay capture: output path %s exists and is not a directory", outDir)
		}
	} else if !os.IsNotExist(lerr) {
		return res, fmt.Errorf("replay capture: stat %s: %w", outDir, lerr)
	}

	parent := filepath.Dir(outDir)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return res, err
	}
	genDir, err := os.MkdirTemp(parent, "."+filepath.Base(outDir)+".gen-")
	if err != nil {
		return res, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(genDir)
		}
	}()
	for _, sub := range []string{"underlying", "chains", "events"} {
		if err := os.MkdirAll(filepath.Join(genDir, sub), 0755); err != nil {
			return res, err
		}
	}

	rp, isReplay := provider.(*ReplayProvider)
	synthetic := false
	if isReplay {
		if srcManifest, err := rp.Manifest(); err == nil && srcManifest != nil {
			synthetic = srcManifest.Synthetic
		}
	}

	type pendingSymbol struct {
		sym string
		ch  *optionsdata.Chain
	}
	var pending []pendingSymbol
	var maxObserved time.Time
	noteObserved := func(ts time.Time) {
		if ts.After(maxObserved) {
			maxObserved = ts
		}
	}

	for _, sym := range norm {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		q, qerr := provider.Quote(sym)
		daily, derr := provider.DailyCandles(sym, 60)
		intra, ierr := provider.IntradayCandles(sym, "1m", 390)
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if qerr != nil || derr != nil || ierr != nil {
			res.Gaps = append(res.Gaps, fmt.Sprintf("%s underlying incomplete (quote=%v daily=%v intraday=%v)", sym, qerr, derr, ierr))
			continue
		}
		if q == nil {
			res.Gaps = append(res.Gaps, fmt.Sprintf("%s underlying quote missing", sym))
			continue
		}
		noteObserved(q.Timestamp)
		for _, b := range daily {
			noteObserved(b.Time)
		}
		for _, b := range intra {
			noteObserved(b.Time)
		}
		underlying := UnderlyingFixture{
			Symbol:   sym,
			Quote:    q,
			Daily:    daily,
			Intraday: intra,
		}

		ch, cerr := provider.Chain(sym)
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if cerr != nil || ch == nil {
			res.Gaps = append(res.Gaps, fmt.Sprintf("%s option chain unavailable: %v", sym, cerr))
			continue
		}
		// Only persist the underlying once the chain fetch succeeds so a failed
		// symbol never leaves an orphan underlying file in the generation.
		if err := writeJSON(filepath.Join(genDir, "underlying", sym+".json"), underlying); err != nil {
			return res, err
		}
		if ch.Partial {
			res.Gaps = append(res.Gaps, fmt.Sprintf("%s option chain partial: %s", sym, ch.PartialReason))
		}
		for _, c := range ch.Contracts {
			noteObserved(c.QuoteTimestamp)
		}
		pending = append(pending, pendingSymbol{sym: sym, ch: ch})
		if isReplay {
			if ef, err := rp.EventCoverage(sym); err == nil && ef != nil {
				if err := writeJSON(filepath.Join(genDir, "events", sym+".json"), ef); err != nil {
					return res, err
				}
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return res, err
	}
	if len(pending) == 0 {
		return res, fmt.Errorf("replay capture: no symbol observations captured; refusing to publish empty archive")
	}

	// Replay uses one coherent clock for every symbol. Sample it after the last fetch so
	// quotes captured during pagination are not future data on replay. A zero/absent clock
	// can never be synthesized from host wall time or a prior archive's clock.json.
	clock, cerr := provider.MarketClock()
	if cerr != nil || clock == nil || clock.Timestamp.IsZero() {
		return res, fmt.Errorf("replay capture: completion clock unavailable or zero (err=%v)", cerr)
	}
	cutoff := asOf
	if cutoff.IsZero() {
		cutoff = clock.Timestamp
	} else if !clock.Timestamp.Equal(cutoff) {
		return res, fmt.Errorf("replay capture: pinned as-of %s does not match provider clock %s", cutoff.Format(time.RFC3339Nano), clock.Timestamp.Format(time.RFC3339Nano))
	}
	if !maxObserved.IsZero() && maxObserved.After(cutoff) {
		return res, fmt.Errorf("replay capture: observation timestamp %s is after capture cutoff %s", maxObserved.Format(time.RFC3339Nano), cutoff.Format(time.RFC3339Nano))
	}
	if session := autodata.ClassifySessionAt(cutoff, clock); session == autodata.SessionUnknown {
		return res, fmt.Errorf("replay capture: inconsistent market clock at cutoff %s (is_open=%t)", cutoff.Format(time.RFC3339Nano), clock.IsOpen)
	}
	cf := ClockFixture{
		Timestamp: cutoff,
		IsOpen:    clock.IsOpen,
		NextOpen:  clock.NextOpen,
		NextClose: clock.NextClose,
	}
	if err := writeJSON(filepath.Join(genDir, "clock.json"), cf); err != nil {
		return res, err
	}

	captured := make([]string, 0, len(pending))
	for _, item := range pending {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		sc := serializeChain(item.ch, cutoff)
		if err := writeJSON(filepath.Join(genDir, "chains", item.sym+".json"), sc); err != nil {
			return res, err
		}
		captured = append(captured, item.sym)
	}

	manifest := Manifest{
		Name:       filepath.Base(outDir),
		CreatedAt:  time.Now().UTC(),
		AsOf:       cutoff,
		Symbols:    captured,
		DataSource: provider.Name(),
		Synthetic:  synthetic,
		Notes:      "Read-only snapshot capture; no historical exit quotes recorded until subsequent collection at fixed exit rule timestamp.",
	}
	if err := writeJSON(filepath.Join(genDir, "manifest.json"), manifest); err != nil {
		return res, err
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}

	if err := publishGeneration(genDir, outDir); err != nil {
		return res, err
	}
	committed = true
	res.Captured = captured
	return res, nil
}

// publishGeneration replaces target with genDir via same-parent renames.
// If a previous target exists it is moved aside to a unique backup name and
// restored when the replacement rename fails. Symlinks are never followed.
func publishGeneration(genDir, target string) error {
	backup := ""
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("replay capture: refusing to replace non-directory target %s", target)
		}
		backup = fmt.Sprintf("%s.bak-%d-%d", target, os.Getpid(), backupSeq.Add(1))
		if err := os.Rename(target, backup); err != nil {
			return fmt.Errorf("replay capture: could not move previous archive aside: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("replay capture: stat %s: %w", target, err)
	}
	if err := os.Rename(genDir, target); err != nil {
		if backup != "" {
			_ = os.Rename(backup, target)
		}
		return fmt.Errorf("replay capture: publish archive: %w", err)
	}
	if backup != "" {
		_ = os.RemoveAll(backup)
	}
	return nil
}

var backupSeq atomic.Uint64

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
	Gamma               float64                   `json:"gamma,omitempty"`
	Theta               float64                   `json:"theta,omitempty"`
	Vega                float64                   `json:"vega,omitempty"`
	Rho                 float64                   `json:"rho,omitempty"`
	Status              string                    `json:"status,omitempty"`
	Tradable            *bool                     `json:"tradable,omitempty"`
	Style               string                    `json:"style,omitempty"`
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
			Gamma:               c.Gamma,
			Theta:               c.Theta,
			Vega:                c.Vega,
			Rho:                 c.Rho,
			Status:              c.Status,
			Tradable:            c.Tradable,
			Style:               c.Style,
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
