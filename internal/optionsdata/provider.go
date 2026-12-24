// Package optionsdata defines core types and the provider interface for options chain data.
package optionsdata

import (
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Contract is a single options contract row.
type Contract struct {
	Symbol             string
	ContractID         string // OCC symbol or canonical contract ID
	Expiration         time.Time
	Strike             float64
	OptionType         string // "call" | "put"
	Bid                float64
	Ask                float64
	Mid                float64
	BidSize            int
	AskSize            int
	QuoteTimestamp     time.Time
	QuoteFeed          string
	Indicative         bool
	LastTradeSize      int
	LastTradeTimestamp time.Time
	Volume             int
	VolumeDate         string
	VolumeKnown        bool
	OpenInterest       int
	OpenInterestDate   string
	OpenInterestKnown  bool
	IV                 float64 // implied volatility as decimal (0.35 = 35%)
	Delta              float64
	Gamma              float64
	Theta              float64
	Vega               float64
	Rho                float64
	DTE                int // calendar days to expiration in exchange-local time
	Multiplier         int // standard equity option = 100
	DeliverableShares  int // standard equity option = 100
	DeliverableType    string
	DeliverableKnown   bool
	DeliverableDetails []Deliverable
	Status             string
	Tradable           *bool
	Style              string
	Adjusted           *bool
	// RequestedFeed is the feed requested from the provider. QuoteFeed is the feed provenance
	// actually returned in the payload (empty when the payload carries no feed marker).
	RequestedFeed       string
	QuoteFeedProvenance string // "RETURNED" | "UNVERIFIED" | "LEGACY_REQUESTED" | ""
}

// Deliverable describes an option contract's settlement deliverable as reported by the contract master.
type Deliverable struct {
	Type                 string `json:"type,omitempty"`
	Symbol               string `json:"symbol,omitempty"`
	AssetID              string `json:"asset_id,omitempty"`
	Amount               string `json:"amount,omitempty"`
	AllocationPercentage string `json:"allocation_percentage,omitempty"`
	SettlementType       string `json:"settlement_type,omitempty"`
	SettlementMethod     string `json:"settlement_method,omitempty"`
	DelayedSettlement    bool   `json:"delayed_settlement,omitempty"`
}

// EffectiveID returns ContractID if present, otherwise Symbol.
func (c Contract) EffectiveID() string {
	if strings.TrimSpace(c.ContractID) != "" {
		return strings.TrimSpace(c.ContractID)
	}
	return strings.TrimSpace(c.Symbol)
}

// IsStandard100ShareContract verifies that a contract represents a standard 100-share equity/ETF deliverable.
// Adjusted, non-standard, or (when requireExplicit is true) unknown deliverables are rejected with a reason code.
func IsStandard100ShareContract(c Contract, requireExplicit bool) (bool, string) {
	if c.Adjusted != nil && *c.Adjusted {
		return false, "ADJUSTED_CONTRACT"
	}
	dt := strings.ToLower(strings.TrimSpace(c.DeliverableType))
	switch dt {
	case "adjusted", "non_standard", "nonstandard":
		return false, "ADJUSTED_CONTRACT"
	case "unknown":
		return false, "UNKNOWN_DELIVERABLE"
	}
	if c.Multiplier != 0 && c.Multiplier != 100 {
		return false, "NON_STANDARD_DELIVERABLE"
	}
	if c.DeliverableShares != 0 && c.DeliverableShares != 100 {
		return false, "NON_STANDARD_DELIVERABLE"
	}
	explicitDeliverable := false
	if len(c.DeliverableDetails) > 0 {
		if len(c.DeliverableDetails) != 1 {
			return false, "NON_STANDARD_DELIVERABLE"
		}
		d := c.DeliverableDetails[0]
		if sym := strings.TrimSpace(d.Symbol); sym != "" && c.Symbol != "" && !strings.EqualFold(sym, c.Symbol) {
			return false, "NON_STANDARD_DELIVERABLE"
		}
		if !strings.EqualFold(strings.TrimSpace(d.Type), "equity") {
			return false, "NON_STANDARD_DELIVERABLE"
		}
		amount, err := strconv.ParseFloat(strings.TrimSpace(d.Amount), 64)
		if err != nil || amount != 100 {
			return false, "NON_STANDARD_DELIVERABLE"
		}
		if strings.TrimSpace(d.AllocationPercentage) != "" {
			alloc, err := strconv.ParseFloat(strings.TrimSpace(d.AllocationPercentage), 64)
			if err != nil || alloc != 100 {
				return false, "NON_STANDARD_DELIVERABLE"
			}
		}
		explicitDeliverable = true
	} else if c.DeliverableKnown {
		return false, "UNKNOWN_DELIVERABLE"
	}
	if root, ok := ExtractOCCRoot(c.EffectiveID()); ok {
		for _, r := range root {
			if unicode.IsDigit(r) {
				return false, "ADJUSTED_CONTRACT"
			}
		}
	}
	if requireExplicit {
		explicit := explicitDeliverable || c.DeliverableShares == 100 || c.Multiplier == 100 || dt == "standard"
		if !explicit {
			return false, "UNKNOWN_DELIVERABLE"
		}
	}
	return true, ""
}

// ExtractOCCRoot returns the root symbol prefix of an OCC option symbol (e.g. "PFE" from "PFE260717P00025500").
func ExtractOCCRoot(symbol string) (string, bool) {
	s := strings.ToUpper(strings.TrimSpace(symbol))
	if len(s) < 16 {
		return "", false
	}
	suffixStart := len(s) - 15
	datePart := s[suffixStart : suffixStart+6]
	typePart := s[suffixStart+6]
	strikePart := s[suffixStart+7:]
	if _, err := time.Parse("060102", datePart); err != nil {
		return "", false
	}
	if typePart != 'C' && typePart != 'P' {
		return "", false
	}
	if _, err := strconv.Atoi(strikePart); err != nil {
		return "", false
	}
	root := strings.TrimSpace(s[:suffixStart])
	if root == "" {
		return "", false
	}
	return root, true
}

// BidAskSpreadPct returns the bid-ask spread as a fraction of the mid price.
// Returns 1.0 (100%) when mid is zero or quotes are crossed to force rejection.
func (c *Contract) BidAskSpreadPct() float64 {
	if c.Bid <= 0 || c.Ask <= 0 || c.Ask < c.Bid {
		return 1.0
	}
	mid := (c.Bid + c.Ask) / 2
	if mid <= 0 {
		return 1.0
	}
	return (c.Ask - c.Bid) / mid
}

// Chain is the full options chain for an underlying at a snapshot point in time.
type Chain struct {
	Symbol         string
	UnderlyingLast float64
	AsOf           time.Time
	Feed           string // effective returned feed when known, otherwise requested feed (legacy field)
	RequestedFeed  string
	ReturnedFeed   string
	FeedProvenance string // "RETURNED" | "PARTIAL_RETURNED" | "UNVERIFIED"
	Entitlement    string // "VERIFIED" | "MISMATCH" | "UNVERIFIED"
	Partial        bool
	PartialReason  string
	PagesFetched   int
	CoverageStatus string // "COMPLETE" | "PARTIAL" | "UNKNOWN"
	Contracts      []Contract
}

// CallsForExpiry returns all call contracts for a given DTE bucket (±2 days).
func (ch *Chain) CallsForExpiry(dte int) []Contract {
	return ch.filterByDTE("call", dte)
}

// PutsForExpiry returns all put contracts for a given DTE bucket.
func (ch *Chain) PutsForExpiry(dte int) []Contract {
	return ch.filterByDTE("put", dte)
}

func (ch *Chain) filterByDTE(optType string, dte int) []Contract {
	var out []Contract
	for _, c := range ch.Contracts {
		if c.OptionType == optType && abs(c.DTE-dte) <= 2 {
			out = append(out, c)
		}
	}
	return out
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// Provider is the interface that wraps options chain retrieval.
type Provider interface {
	// Chain returns the option chain for a symbol.
	Chain(symbol string) (*Chain, error)
}

// ValidLiquidityDates checks supplied dates only. Missing dates cannot
// establish historical availability, even when a snapshot has a value.
func (c Contract) ValidLiquidityDates(at time.Time) bool {
	day := at.In(ExchangeLocation()).Format(time.DateOnly)
	if c.VolumeDate != "" && c.VolumeDate != day {
		return false
	}
	if c.OpenInterestDate != "" {
		if _, err := time.Parse(time.DateOnly, c.OpenInterestDate); err != nil || c.OpenInterestDate > day {
			return false
		}
	}
	return true
}
