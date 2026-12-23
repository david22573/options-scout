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
	Theta              float64
	DTE                int // calendar days to expiration in exchange-local time
	Multiplier         int // standard equity option = 100
	DeliverableShares  int // standard equity option = 100
	DeliverableType    string
	Adjusted           *bool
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
	if root, ok := ExtractOCCRoot(c.EffectiveID()); ok {
		for _, r := range root {
			if unicode.IsDigit(r) {
				return false, "ADJUSTED_CONTRACT"
			}
		}
	}
	if requireExplicit {
		explicit := c.DeliverableShares == 100 || c.Multiplier == 100 || dt == "standard"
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
	mid := c.Mid
	if mid <= 0 {
		mid = (c.Bid + c.Ask) / 2
	}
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
	Feed           string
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
