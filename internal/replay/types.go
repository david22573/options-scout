package replay

import (
	"time"

	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/risk"
)

// Manifest describes a reproducible timestamped replay snapshot archive.
type Manifest struct {
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"created_at"`
	AsOf       time.Time `json:"as_of"`
	Symbols    []string  `json:"symbols"`
	DataSource string    `json:"data_source"`
	Synthetic  bool      `json:"synthetic"`
	Notes      string    `json:"notes,omitempty"`
}

// ClockFixture stores the exchange clock state captured for offline replay.
type ClockFixture struct {
	Timestamp time.Time `json:"timestamp"`
	IsOpen    bool      `json:"is_open"`
	NextOpen  time.Time `json:"next_open,omitempty"`
	NextClose time.Time `json:"next_close,omitempty"`
}

// UnderlyingFixture stores quote, daily bars, and intraday bars for a single symbol.
type UnderlyingFixture struct {
	Symbol   string              `json:"symbol"`
	Quote    *marketdata.Quote   `json:"quote"`
	Daily    []marketdata.Candle `json:"daily"`
	Intraday []marketdata.Candle `json:"intraday"`
}

// NewsAnnotation is a timestamped, sourced news item. It can NEVER override hard risk/data gates.
type NewsAnnotation struct {
	Timestamp               time.Time `json:"timestamp"`
	Source                  string    `json:"source"`
	Headline                string    `json:"headline"`
	Sentiment               string    `json:"sentiment,omitempty"`
	CannotOverrideHardGates bool      `json:"cannot_override_hard_gates"`
}

// EventFixture stores earnings and news event coverage metadata for a symbol.
type EventFixture struct {
	Symbol           string           `json:"symbol"`
	EarningsKnown    bool             `json:"earnings_known"`
	EarningsSoon     bool             `json:"earnings_soon"`
	NextEarningsDate string           `json:"next_earnings_date,omitempty"`
	Source           string           `json:"source,omitempty"`
	UpdatedAt        time.Time        `json:"updated_at,omitempty"`
	News             []NewsAnnotation `json:"news,omitempty"`
}

// ExitContractQuote records a historical exit bid/ask quote for a contract at a fixed exit rule timestamp.
type ExitContractQuote struct {
	ContractID     string    `json:"contract_id"`
	Bid            float64   `json:"bid"`
	Ask            float64   `json:"ask"`
	QuoteTimestamp time.Time `json:"quote_timestamp"`
	QuoteFeed      string    `json:"quote_feed,omitempty"`
	Indicative     bool      `json:"indicative,omitempty"`
}

// ExitQuoteSnapshot holds timestamped exit quotes for evaluating a fixed exit rule without fabricating payoff data.
type ExitQuoteSnapshot struct {
	Symbol     string                       `json:"symbol"`
	ExitRule   string                       `json:"exit_rule"`
	CapturedAt time.Time                    `json:"captured_at"`
	Source     string                       `json:"source"`
	Synthetic  bool                         `json:"synthetic,omitempty"`
	Quotes     map[string]ExitContractQuote `json:"quotes"`
}

// DecisionRecord captures a timestamped scan decision persisted for later replay/evaluation.
type DecisionRecord struct {
	Timestamp   time.Time                `json:"timestamp"`
	Symbol      string                   `json:"symbol"`
	Decision    string                   `json:"decision"`
	Profile     string                   `json:"profile,omitempty"`
	ReasonCodes []string                 `json:"reason_codes,omitempty"`
	SpreadLabel string                   `json:"spread_label,omitempty"`
	LongID      string                   `json:"long_contract_id,omitempty"`
	ShortID     string                   `json:"short_contract_id,omitempty"`
	Pricing     *risk.DebitSpreadPricing `json:"pricing,omitempty"`
}
