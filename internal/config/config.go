// Package config loads and validates options-scout configuration.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	DefaultAlpacaStockFeed   = "iex"
	DefaultAlpacaOptionsFeed = "indicative"
	DefaultSIPDelayMinutes   = 16
)

// Config is the root configuration struct.
type Config struct {
	Profile string        `yaml:"profile,omitempty" json:"profile,omitempty"`
	Account AccountConfig `yaml:"account"`
	Scoring ScoringConfig `yaml:"scoring"`
	Filters FilterConfig  `yaml:"filters"`
	Exit    ExitConfig    `yaml:"exit"`
	Fees    FeeConfig     `yaml:"fees,omitempty"`
	Data    DataConfig    `yaml:"data"`
}

// AccountConfig holds per-trade and per-day risk limits.
type AccountConfig struct {
	CapitalUSD            float64 `yaml:"capital_usd,omitempty"`
	PreferredRiskPerTrade float64 `yaml:"preferred_risk_per_trade,omitempty"`
	MaxRiskPerTrade       float64 `yaml:"max_risk_per_trade"`
	MaxRiskPerDay         float64 `yaml:"max_risk_per_day"`
	MaxOpenOptionRisk     float64 `yaml:"max_open_option_risk"`
	MaxOpenPositions      int     `yaml:"max_open_positions,omitempty"`
	MaxSameDirection      int     `yaml:"max_same_direction"`
}

// FeeConfig holds explicit fee and slippage assumptions for vertical spreads.
type FeeConfig struct {
	Known               bool    `yaml:"known" json:"known"`
	CommissionPerLeg    float64 `yaml:"commission_per_leg" json:"commission_per_leg"`
	RegulatoryFeePerLeg float64 `yaml:"regulatory_fee_per_leg" json:"regulatory_fee_per_leg"`
	EntrySlippagePerLeg float64 `yaml:"entry_slippage_per_leg" json:"entry_slippage_per_leg"`
	ExitSlippagePerLeg  float64 `yaml:"exit_slippage_per_leg" json:"exit_slippage_per_leg"`
	SlippageAssumption  string  `yaml:"slippage_assumption,omitempty" json:"slippage_assumption,omitempty"`
}

// ScoringConfig holds decision thresholds.
type ScoringConfig struct {
	MinScoreTrade int `yaml:"min_score_trade"`
	MinScoreWatch int `yaml:"min_score_watch"`
}

// FilterConfig holds option quality filters.
type FilterConfig struct {
	MaxBidAskSpreadPct         float64   `yaml:"max_bid_ask_spread_pct"`
	MinOpenInterest            int       `yaml:"min_open_interest"`
	MinVolume                  int       `yaml:"min_volume"`
	MaxDTEDebit                int       `yaml:"max_dte_debit"`
	MinDTEDebit                int       `yaml:"min_dte_debit"`
	MaxDTECredit               int       `yaml:"max_dte_credit"`
	MinDTECredit               int       `yaml:"min_dte_credit"`
	AllowedStrategies          []string  `yaml:"allowed_strategies,omitempty"`
	AllowedWidths              []float64 `yaml:"allowed_widths,omitempty"`
	RequireStandardDeliverable bool      `yaml:"require_standard_deliverable,omitempty"`
	DisallowUnknownCosts       bool      `yaml:"disallow_unknown_costs,omitempty"`
	RejectUnmodeledEarnings    bool      `yaml:"reject_unmodeled_earnings,omitempty"`
	RequireQuoteSizes          bool      `yaml:"require_quote_sizes,omitempty"`
	MaxOptionQuoteAgeSec       int       `yaml:"max_option_quote_age_sec,omitempty"`
	MaxLegQuoteSkewSec         int       `yaml:"max_leg_quote_skew_sec,omitempty"`
}

// ExitConfig holds profit-taking and stop-loss parameters.
type ExitConfig struct {
	TakeProfitMinPct float64 `yaml:"take_profit_min_pct"`
	TakeProfitMaxPct float64 `yaml:"take_profit_max_pct"`
	StopLossMinPct   float64 `yaml:"stop_loss_min_pct"`
	StopLossMaxPct   float64 `yaml:"stop_loss_max_pct"`
}

// DataConfig holds market data provider settings.
type DataConfig struct {
	Provider        string `yaml:"provider" json:"provider"`
	PolygonAPIKey   string `yaml:"polygon_api_key" json:"polygon_api_key,omitempty"`
	AlpacaAPIKey    string `yaml:"alpaca_api_key" json:"alpaca_api_key,omitempty"`
	AlpacaAPISecret string `yaml:"alpaca_api_secret" json:"alpaca_api_secret,omitempty"`
	AlpacaFeed      string `yaml:"alpaca_feed" json:"alpaca_feed,omitempty"`
	OptionsFeed     string `yaml:"options_feed" json:"options_feed,omitempty"`
	SIPDelayMinutes int    `yaml:"sip_delay_minutes,omitempty" json:"sip_delay_minutes,omitempty"`
	SIPDelaySet     bool   `yaml:"-" json:"-"`
}

// Load reads a YAML config file and returns a Config.
// Environment variables override file values for sensitive keys.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}

	// Override with env vars if set.
	if v := os.Getenv("MARKETDATA_PROVIDER"); v != "" {
		cfg.Data.Provider = v
	}
	if v := os.Getenv("POLYGON_API_KEY"); v != "" {
		cfg.Data.PolygonAPIKey = v
	}
	if v := os.Getenv("ALPACA_API_KEY"); v != "" {
		cfg.Data.AlpacaAPIKey = v
	}
	if v := os.Getenv("ALPACA_API_KEY_ID"); v != "" {
		cfg.Data.AlpacaAPIKey = v
	}
	if v := os.Getenv("ALPACA_API_SECRET"); v != "" {
		cfg.Data.AlpacaAPISecret = v
	}
	if v := os.Getenv("ALPACA_API_SECRET_KEY"); v != "" {
		cfg.Data.AlpacaAPISecret = v
	}
	// Feed precedence: new env vars > legacy env vars > YAML > free-tier defaults.
	if v := strings.TrimSpace(os.Getenv("ALPACA_STOCK_FEED")); v != "" {
		cfg.Data.AlpacaFeed = v
	} else if v := strings.TrimSpace(os.Getenv("ALPACA_FEED")); v != "" {
		cfg.Data.AlpacaFeed = v
	} else if strings.TrimSpace(cfg.Data.AlpacaFeed) == "" {
		cfg.Data.AlpacaFeed = DefaultAlpacaStockFeed
	}

	if v := strings.TrimSpace(os.Getenv("ALPACA_OPTIONS_FEED")); v != "" {
		cfg.Data.OptionsFeed = v
	} else if v := strings.TrimSpace(os.Getenv("OPTIONS_FEED")); v != "" {
		cfg.Data.OptionsFeed = v
	} else if strings.TrimSpace(cfg.Data.OptionsFeed) == "" {
		cfg.Data.OptionsFeed = DefaultAlpacaOptionsFeed
	}

	if v := strings.TrimSpace(os.Getenv("ALPACA_SIP_DELAY_MINUTES")); v != "" {
		parsed, err := strconv.Atoi(v)
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("config: invalid ALPACA_SIP_DELAY_MINUTES %q", v)
		}
		cfg.Data.SIPDelayMinutes = parsed
		cfg.Data.SIPDelaySet = true
	} else if cfg.Data.SIPDelayMinutes == 0 {
		cfg.Data.SIPDelayMinutes = DefaultSIPDelayMinutes
	}

	if err := validate(&cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// Default returns a safe default configuration.
func Default() *Config {
	return &Config{
		Account: AccountConfig{
			MaxRiskPerTrade:   150,
			MaxRiskPerDay:     300,
			MaxOpenOptionRisk: 500,
			MaxSameDirection:  2,
		},
		Scoring: ScoringConfig{
			MinScoreTrade: 70,
			MinScoreWatch: 60,
		},
		Filters: FilterConfig{
			MaxBidAskSpreadPct: 0.15,
			MinOpenInterest:    100,
			MinVolume:          10,
			MaxDTEDebit:        7,
			MinDTEDebit:        1,
			MaxDTECredit:       45,
			MinDTECredit:       14,
		},
		Exit: ExitConfig{
			TakeProfitMinPct: 0.30,
			TakeProfitMaxPct: 0.70,
			StopLossMinPct:   0.25,
			StopLossMaxPct:   0.40,
		},
		Data: DataConfig{
			Provider:        "manual",
			AlpacaFeed:      DefaultAlpacaStockFeed,
			OptionsFeed:     DefaultAlpacaOptionsFeed,
			SIPDelayMinutes: DefaultSIPDelayMinutes,
		},
	}
}

func (cfg Config) String() string {
	data, err := json.Marshal(cfg)
	if err != nil {
		return "config<redacted>"
	}
	return string(data)
}

func (d DataConfig) String() string {
	return fmt.Sprintf(
		"provider=%s polygon_api_key=%s alpaca_api_key=%s alpaca_api_secret=%s alpaca_feed=%s options_feed=%s sip_delay_minutes=%d",
		d.Provider,
		maskSecret(d.PolygonAPIKey),
		maskSecret(d.AlpacaAPIKey),
		maskSecret(d.AlpacaAPISecret),
		d.AlpacaFeed,
		d.OptionsFeed,
		d.SIPDelayMinutes,
	)
}

func (d DataConfig) MarshalJSON() ([]byte, error) {
	type redactedDataConfig struct {
		Provider        string `json:"provider"`
		PolygonAPIKey   string `json:"polygon_api_key,omitempty"`
		AlpacaAPIKey    string `json:"alpaca_api_key,omitempty"`
		AlpacaAPISecret string `json:"alpaca_api_secret,omitempty"`
		AlpacaFeed      string `json:"alpaca_feed,omitempty"`
		OptionsFeed     string `json:"options_feed,omitempty"`
		SIPDelayMinutes int    `json:"sip_delay_minutes,omitempty"`
	}
	return json.Marshal(redactedDataConfig{
		Provider:        d.Provider,
		PolygonAPIKey:   maskSecret(d.PolygonAPIKey),
		AlpacaAPIKey:    maskSecret(d.AlpacaAPIKey),
		AlpacaAPISecret: maskSecret(d.AlpacaAPISecret),
		AlpacaFeed:      d.AlpacaFeed,
		OptionsFeed:     d.OptionsFeed,
		SIPDelayMinutes: d.SIPDelayMinutes,
	})
}

func maskSecret(v string) string {
	if v == "" {
		return ""
	}
	return "set"
}

func validate(cfg *Config) error {
	if cfg.Account.MaxRiskPerTrade <= 0 {
		return fmt.Errorf("config: max_risk_per_trade must be > 0")
	}
	if cfg.Account.MaxRiskPerDay < cfg.Account.MaxRiskPerTrade {
		return fmt.Errorf("config: max_risk_per_day must be >= max_risk_per_trade")
	}
	if cfg.Account.MaxOpenOptionRisk > 0 && cfg.Account.MaxOpenOptionRisk < cfg.Account.MaxRiskPerTrade {
		return fmt.Errorf("config: max_open_option_risk must be >= max_risk_per_trade")
	}
	if cfg.Filters.MinDTEDebit < 0 || (cfg.Filters.MaxDTEDebit > 0 && cfg.Filters.MaxDTEDebit < cfg.Filters.MinDTEDebit) {
		return fmt.Errorf("config: invalid debit DTE bounds [%d, %d]", cfg.Filters.MinDTEDebit, cfg.Filters.MaxDTEDebit)
	}
	if cfg.Fees.Known {
		if cfg.Fees.CommissionPerLeg < 0 || cfg.Fees.RegulatoryFeePerLeg < 0 ||
			cfg.Fees.EntrySlippagePerLeg < 0 || cfg.Fees.ExitSlippagePerLeg < 0 {
			return fmt.Errorf("config: fee and slippage values must be >= 0")
		}
	}
	if cfg.Data.SIPDelayMinutes < 0 {
		return fmt.Errorf("config: sip_delay_minutes must be >= 0")
	}
	return nil
}
