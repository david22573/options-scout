// Package optionsdata — JSON file-based chain loader for V1 manual mode.
package optionsdata

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// chainJSON is the JSON schema for manual chain files.
type chainJSON struct {
	Symbol         string         `json:"symbol"`
	UnderlyingLast float64        `json:"underlying_last"`
	AsOf           string         `json:"as_of,omitempty"`
	Feed           string         `json:"feed,omitempty"`
	Partial        bool           `json:"partial,omitempty"`
	PartialReason  string         `json:"partial_reason,omitempty"`
	CoverageStatus string         `json:"coverage_status,omitempty"`
	PagesFetched   int            `json:"pages_fetched,omitempty"`
	Contracts      []contractJSON `json:"contracts"`
}

type contractJSON struct {
	ContractID        string  `json:"contract_id,omitempty"`
	Expiration        string  `json:"expiration"` // "2026-06-27"
	Strike            float64 `json:"strike"`
	OptionType        string  `json:"option_type"` // "call" | "put"
	Bid               float64 `json:"bid"`
	Ask               float64 `json:"ask"`
	BidSize           int     `json:"bid_size,omitempty"`
	AskSize           int     `json:"ask_size,omitempty"`
	QuoteTimestamp    string  `json:"quote_timestamp,omitempty"`
	QuoteFeed         string  `json:"quote_feed,omitempty"`
	Indicative        bool    `json:"indicative,omitempty"`
	LastTradeSize     int     `json:"last_trade_size,omitempty"`
	Volume            int     `json:"volume"`
	VolumeDate        string  `json:"volume_date,omitempty"`
	VolumeKnown       *bool   `json:"volume_known,omitempty"`
	OpenInterest      int     `json:"open_interest"`
	OpenInterestDate  string  `json:"open_interest_date,omitempty"`
	OpenInterestKnown *bool   `json:"open_interest_known,omitempty"`
	IV                float64 `json:"iv"`
	Delta             float64 `json:"delta"`
	Theta             float64 `json:"theta"`
	Multiplier        int     `json:"multiplier,omitempty"`
	DeliverableShares int     `json:"deliverable_shares,omitempty"`
	DeliverableType   string  `json:"deliverable_type,omitempty"`
	Adjusted          *bool   `json:"adjusted,omitempty"`
}

// FileProvider loads an option chain from a JSON file.
type FileProvider struct {
	path string
}

// NewFileProvider returns a FileProvider reading from path.
func NewFileProvider(path string) *FileProvider {
	return &FileProvider{path: path}
}

// Chain loads the chain from the configured JSON file using time.Now() as the reference clock.
func (p *FileProvider) Chain(symbol string) (*Chain, error) {
	return p.ChainAsOf(symbol, time.Now())
}

// ChainAsOf loads the chain from the configured JSON file computing exchange-local calendar DTE relative to asOf.
func (p *FileProvider) ChainAsOf(symbol string, asOf time.Time) (*Chain, error) {
	data, err := os.ReadFile(p.path)
	if err != nil {
		return nil, fmt.Errorf("chain file: read %s: %w", p.path, err)
	}
	return ParseChainJSON(data, asOf)
}

// ParseChainJSON decodes a chain JSON document and populates exchange-local calendar DTE relative to asOf.
func ParseChainJSON(data []byte, asOf time.Time) (*Chain, error) {
	var raw chainJSON
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("chain json: parse: %w", err)
	}

	if asOf.IsZero() && raw.AsOf != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, raw.AsOf); err == nil {
			asOf = parsed
		}
	}
	if asOf.IsZero() {
		asOf = time.Now()
	}

	coverage := raw.CoverageStatus
	if coverage == "" {
		if raw.Partial {
			coverage = "PARTIAL"
		} else {
			coverage = "COMPLETE"
		}
	}
	ch := &Chain{
		Symbol:         strings.ToUpper(strings.TrimSpace(raw.Symbol)),
		UnderlyingLast: raw.UnderlyingLast,
		AsOf:           asOf,
		Feed:           raw.Feed,
		Partial:        raw.Partial,
		PartialReason:  raw.PartialReason,
		PagesFetched:   raw.PagesFetched,
		CoverageStatus: coverage,
	}

	for _, r := range raw.Contracts {
		exp, err := time.Parse("2006-01-02", r.Expiration)
		if err != nil {
			return nil, fmt.Errorf("chain json: bad expiration %q: %w", r.Expiration, err)
		}
		dte := CalendarDTE(asOf, exp)
		mid := 0.0
		if r.Bid > 0 && r.Ask > 0 && r.Ask >= r.Bid {
			mid = (r.Bid + r.Ask) / 2
		}
		var qts time.Time
		if r.QuoteTimestamp != "" {
			if parsed, err := time.Parse(time.RFC3339Nano, r.QuoteTimestamp); err == nil {
				qts = parsed
			}
		}
		volKnown := r.Volume > 0 || r.VolumeDate != ""
		if r.VolumeKnown != nil {
			volKnown = *r.VolumeKnown
		}
		oiKnown := r.OpenInterest > 0 || r.OpenInterestDate != ""
		if r.OpenInterestKnown != nil {
			oiKnown = *r.OpenInterestKnown
		}
		feed := r.QuoteFeed
		if feed == "" {
			feed = raw.Feed
		}
		ch.Contracts = append(ch.Contracts, Contract{
			Symbol:            strings.ToUpper(strings.TrimSpace(raw.Symbol)),
			ContractID:        strings.TrimSpace(r.ContractID),
			Expiration:        exp,
			Strike:            r.Strike,
			OptionType:        strings.ToLower(strings.TrimSpace(r.OptionType)),
			Bid:               r.Bid,
			Ask:               r.Ask,
			Mid:               mid,
			BidSize:           r.BidSize,
			AskSize:           r.AskSize,
			QuoteTimestamp:    qts,
			QuoteFeed:         feed,
			Indicative:        r.Indicative || strings.EqualFold(feed, "indicative"),
			LastTradeSize:     r.LastTradeSize,
			Volume:            r.Volume,
			VolumeDate:        r.VolumeDate,
			VolumeKnown:       volKnown,
			OpenInterest:      r.OpenInterest,
			OpenInterestDate:  r.OpenInterestDate,
			OpenInterestKnown: oiKnown,
			IV:                r.IV,
			Delta:             r.Delta,
			Theta:             r.Theta,
			DTE:               dte,
			Multiplier:        r.Multiplier,
			DeliverableShares: r.DeliverableShares,
			DeliverableType:   r.DeliverableType,
			Adjusted:          r.Adjusted,
		})
	}

	return ch, nil
}
