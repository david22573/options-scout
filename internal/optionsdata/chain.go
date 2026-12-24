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
	RequestedFeed  string         `json:"requested_feed,omitempty"`
	ReturnedFeed   string         `json:"returned_feed,omitempty"`
	FeedProvenance string         `json:"feed_provenance,omitempty"`
	Entitlement    string         `json:"entitlement_status,omitempty"`
	Partial        bool           `json:"partial,omitempty"`
	PartialReason  string         `json:"partial_reason,omitempty"`
	CoverageStatus string         `json:"coverage_status,omitempty"`
	PagesFetched   int            `json:"pages_fetched,omitempty"`
	Contracts      []contractJSON `json:"contracts"`
}

type contractJSON struct {
	ContractID          string        `json:"contract_id,omitempty"`
	Expiration          string        `json:"expiration"` // "2026-06-27"
	Strike              float64       `json:"strike"`
	OptionType          string        `json:"option_type"` // "call" | "put"
	Bid                 float64       `json:"bid"`
	Ask                 float64       `json:"ask"`
	BidSize             int           `json:"bid_size,omitempty"`
	AskSize             int           `json:"ask_size,omitempty"`
	QuoteTimestamp      string        `json:"quote_timestamp,omitempty"`
	QuoteFeed           string        `json:"quote_feed,omitempty"`
	RequestedFeed       string        `json:"requested_feed,omitempty"`
	QuoteFeedProvenance string        `json:"quote_feed_provenance,omitempty"`
	Indicative          bool          `json:"indicative,omitempty"`
	LastTradeSize       int           `json:"last_trade_size,omitempty"`
	Volume              int           `json:"volume"`
	VolumeDate          string        `json:"volume_date,omitempty"`
	VolumeKnown         *bool         `json:"volume_known,omitempty"`
	OpenInterest        int           `json:"open_interest"`
	OpenInterestDate    string        `json:"open_interest_date,omitempty"`
	OpenInterestKnown   *bool         `json:"open_interest_known,omitempty"`
	IV                  float64       `json:"iv"`
	Delta               float64       `json:"delta"`
	Gamma               float64       `json:"gamma,omitempty"`
	Theta               float64       `json:"theta"`
	Vega                float64       `json:"vega,omitempty"`
	Rho                 float64       `json:"rho,omitempty"`
	Multiplier          int           `json:"multiplier,omitempty"`
	DeliverableShares   int           `json:"deliverable_shares,omitempty"`
	DeliverableType     string        `json:"deliverable_type,omitempty"`
	DeliverableKnown    bool          `json:"deliverable_known,omitempty"`
	DeliverableDetails  []Deliverable `json:"deliverable_details,omitempty"`
	Status              string        `json:"status,omitempty"`
	Tradable            *bool         `json:"tradable,omitempty"`
	Style               string        `json:"style,omitempty"`
	Adjusted            *bool         `json:"adjusted,omitempty"`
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

	if raw.AsOf != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw.AsOf)
		if err != nil || (!asOf.IsZero() && parsed.After(asOf)) {
			return nil, fmt.Errorf("chain json: invalid or future as_of %q", raw.AsOf)
		}
		if asOf.IsZero() {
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
		RequestedFeed:  raw.RequestedFeed,
		ReturnedFeed:   raw.ReturnedFeed,
		FeedProvenance: raw.FeedProvenance,
		Entitlement:    raw.Entitlement,
		Partial:        raw.Partial,
		PartialReason:  raw.PartialReason,
		PagesFetched:   raw.PagesFetched,
		CoverageStatus: coverage,
	}
	if ch.RequestedFeed == "" {
		ch.RequestedFeed = raw.Feed
	}
	if ch.FeedProvenance == "" {
		if ch.ReturnedFeed != "" {
			ch.FeedProvenance = "RETURNED"
		} else if raw.Feed != "" {
			ch.FeedProvenance = "LEGACY_REQUESTED"
		} else {
			ch.FeedProvenance = "UNVERIFIED"
		}
	}
	if ch.Entitlement == "" {
		if ch.ReturnedFeed != "" && ch.RequestedFeed != "" && strings.EqualFold(ch.ReturnedFeed, ch.RequestedFeed) {
			ch.Entitlement = "VERIFIED"
		} else if ch.ReturnedFeed != "" && ch.RequestedFeed != "" {
			ch.Entitlement = "MISMATCH"
		} else {
			ch.Entitlement = "UNVERIFIED"
		}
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
		feedProv := r.QuoteFeedProvenance
		if feed != "" {
			if feedProv == "" {
				feedProv = "RETURNED"
			}
		} else if feedProv == "" && raw.Feed != "" {
			// Legacy fixture compatibility: explicit fixture-level feed, marked as legacy requested
			// rather than silently claiming it was returned by a provider.
			feed = raw.Feed
			feedProv = "LEGACY_REQUESTED"
		}
		if feedProv == "" {
			feedProv = "UNVERIFIED"
		}
		reqFeed := r.RequestedFeed
		if reqFeed == "" {
			reqFeed = raw.RequestedFeed
		}
		if reqFeed == "" {
			reqFeed = raw.Feed
		}
		ch.Contracts = append(ch.Contracts, Contract{
			Symbol:              strings.ToUpper(strings.TrimSpace(raw.Symbol)),
			ContractID:          strings.TrimSpace(r.ContractID),
			Expiration:          exp,
			Strike:              r.Strike,
			OptionType:          strings.ToLower(strings.TrimSpace(r.OptionType)),
			Bid:                 r.Bid,
			Ask:                 r.Ask,
			Mid:                 mid,
			BidSize:             r.BidSize,
			AskSize:             r.AskSize,
			QuoteTimestamp:      qts,
			QuoteFeed:           feed,
			RequestedFeed:       reqFeed,
			QuoteFeedProvenance: feedProv,
			Indicative:          r.Indicative || strings.EqualFold(feed, "indicative") || strings.EqualFold(reqFeed, "indicative"),
			LastTradeSize:       r.LastTradeSize,
			Volume:              r.Volume,
			VolumeDate:          r.VolumeDate,
			VolumeKnown:         volKnown,
			OpenInterest:        r.OpenInterest,
			OpenInterestDate:    r.OpenInterestDate,
			OpenInterestKnown:   oiKnown,
			IV:                  r.IV,
			Delta:               r.Delta,
			Gamma:               r.Gamma,
			Theta:               r.Theta,
			Vega:                r.Vega,
			Rho:                 r.Rho,
			DTE:                 dte,
			Multiplier:          r.Multiplier,
			DeliverableShares:   r.DeliverableShares,
			DeliverableType:     r.DeliverableType,
			DeliverableKnown:    r.DeliverableKnown,
			DeliverableDetails:  r.DeliverableDetails,
			Status:              r.Status,
			Tradable:            r.Tradable,
			Style:               r.Style,
			Adjusted:            r.Adjusted,
		})
	}

	return ch, nil
}
