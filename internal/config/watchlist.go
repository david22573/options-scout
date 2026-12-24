// Package config — watchlist loader.
package config

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// WatchlistEntry describes a single ticker entry and optional asset/exemption metadata.
type WatchlistEntry struct {
	Symbol         string `yaml:"symbol" json:"symbol"`
	AssetClass     string `yaml:"asset_class,omitempty" json:"asset_class,omitempty"`
	EarningsExempt bool   `yaml:"earnings_exempt,omitempty" json:"earnings_exempt,omitempty"`
}

// IsEarningsExempt returns true if the entry is explicitly earnings-exempt or has asset_class "etf".
func (e WatchlistEntry) IsEarningsExempt() bool {
	return e.EarningsExempt || strings.EqualFold(strings.TrimSpace(e.AssetClass), "etf")
}

// EarningsExemptReason returns the standardized exemption reason when exempt, or empty string otherwise.
func (e WatchlistEntry) EarningsExemptReason() string {
	if !e.IsEarningsExempt() {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(e.AssetClass), "etf") {
		return "etf_asset_class"
	}
	return "watchlist_earnings_exempt"
}

// Watchlist is a named list of ticker symbols with optional per-symbol metadata.
type Watchlist struct {
	Symbols []string         `yaml:"symbols" json:"symbols"`
	Entries []WatchlistEntry `yaml:"-" json:"entries,omitempty"`
}

// UnmarshalYAML supports both legacy plain string lists and per-symbol mapping entries.
func (w *Watchlist) UnmarshalYAML(value *yaml.Node) error {
	var raw struct {
		Symbols []yaml.Node `yaml:"symbols"`
	}
	if err := value.Decode(&raw); err != nil {
		return err
	}

	symbols := make([]string, 0, len(raw.Symbols))
	entries := make([]WatchlistEntry, 0, len(raw.Symbols))
	seen := make(map[string]struct{}, len(raw.Symbols))

	for i, item := range raw.Symbols {
		var entry WatchlistEntry
		switch item.Kind {
		case yaml.ScalarNode:
			var s string
			if err := item.Decode(&s); err != nil {
				return fmt.Errorf("watchlist symbol[%d]: %w", i, err)
			}
			entry.Symbol = strings.ToUpper(strings.TrimSpace(s))
		case yaml.MappingNode:
			var m struct {
				Symbol         string `yaml:"symbol"`
				AssetClass     string `yaml:"asset_class"`
				EarningsExempt *bool  `yaml:"earnings_exempt"`
			}
			if err := item.Decode(&m); err != nil {
				return fmt.Errorf("watchlist symbol[%d]: %w", i, err)
			}
			entry.Symbol = strings.ToUpper(strings.TrimSpace(m.Symbol))
			entry.AssetClass = strings.ToLower(strings.TrimSpace(m.AssetClass))
			if m.EarningsExempt != nil {
				entry.EarningsExempt = *m.EarningsExempt
			}
		default:
			return fmt.Errorf("watchlist symbol[%d]: expected ticker string or mapping", i)
		}

		if entry.Symbol == "" {
			return fmt.Errorf("watchlist symbol[%d]: empty symbol", i)
		}
		if _, dup := seen[entry.Symbol]; dup {
			continue
		}
		seen[entry.Symbol] = struct{}{}
		symbols = append(symbols, entry.Symbol)
		entries = append(entries, entry)
	}

	w.Symbols = symbols
	w.Entries = entries
	return nil
}

// Entry looks up metadata for symbol (case-insensitive).
func (w *Watchlist) Entry(symbol string) (WatchlistEntry, bool) {
	if w == nil {
		return WatchlistEntry{}, false
	}
	sym := strings.ToUpper(strings.TrimSpace(symbol))
	for _, e := range w.Entries {
		if strings.ToUpper(strings.TrimSpace(e.Symbol)) == sym {
			return e, true
		}
	}
	return WatchlistEntry{}, false
}

// IsEarningsExempt reports whether symbol is exempt from earnings checks in this watchlist.
func (w *Watchlist) IsEarningsExempt(symbol string) bool {
	e, ok := w.Entry(symbol)
	if !ok {
		return false
	}
	return e.IsEarningsExempt()
}

// EntryMap returns a normalized map keyed by uppercase ticker symbol.
func (w *Watchlist) EntryMap() map[string]WatchlistEntry {
	if w == nil || len(w.Entries) == 0 {
		return nil
	}
	out := make(map[string]WatchlistEntry, len(w.Entries))
	for _, e := range w.Entries {
		sym := strings.ToUpper(strings.TrimSpace(e.Symbol))
		if sym == "" {
			continue
		}
		e.Symbol = sym
		e.AssetClass = strings.ToLower(strings.TrimSpace(e.AssetClass))
		out[sym] = e
	}
	return out
}

// ParseSymbolCSV splits, trims, uppercases, and deduplicates a comma-separated symbol string,
// preserving deterministic first-seen order.
func ParseSymbolCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		sym := strings.ToUpper(strings.TrimSpace(part))
		if sym == "" {
			continue
		}
		if _, ok := seen[sym]; ok {
			continue
		}
		seen[sym] = struct{}{}
		out = append(out, sym)
	}
	return out
}

// ResolveSymbolSource resolves mutually exclusive --watchlist and --symbols inputs into a Watchlist.
func ResolveSymbolSource(watchlistPath, symbolsRaw string) (*Watchlist, error) {
	wlPath := strings.TrimSpace(watchlistPath)
	symsRaw := strings.TrimSpace(symbolsRaw)
	if wlPath != "" && symsRaw != "" {
		return nil, fmt.Errorf("--watchlist and --symbols are mutually exclusive")
	}
	if wlPath == "" && symsRaw == "" {
		return nil, fmt.Errorf("specify --watchlist or --symbols")
	}
	if wlPath != "" {
		return LoadWatchlist(wlPath)
	}
	syms := ParseSymbolCSV(symsRaw)
	if len(syms) == 0 {
		return nil, fmt.Errorf("specify --watchlist or --symbols")
	}
	entries := make([]WatchlistEntry, len(syms))
	for i, s := range syms {
		entries[i] = WatchlistEntry{Symbol: s}
	}
	return &Watchlist{
		Symbols: syms,
		Entries: entries,
	}, nil
}

// LoadWatchlist reads a YAML watchlist file.
func LoadWatchlist(path string) (*Watchlist, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("watchlist: read %s: %w", path, err)
	}

	var wl Watchlist
	if err := yaml.Unmarshal(data, &wl); err != nil {
		return nil, fmt.Errorf("watchlist: parse %s: %w", path, err)
	}

	if len(wl.Symbols) == 0 {
		return nil, fmt.Errorf("watchlist: %s has no symbols", path)
	}

	return &wl, nil
}

// DefaultWatchlist returns the liquid core symbols used for paper trading.
func DefaultWatchlist() *Watchlist {
	entries := []WatchlistEntry{
		{Symbol: "SPY", AssetClass: "etf", EarningsExempt: true},
		{Symbol: "QQQ", AssetClass: "etf", EarningsExempt: true},
		{Symbol: "IWM", AssetClass: "etf", EarningsExempt: true},
		{Symbol: "AAPL", AssetClass: "equity"},
		{Symbol: "MSFT", AssetClass: "equity"},
		{Symbol: "NVDA", AssetClass: "equity"},
		{Symbol: "TSLA", AssetClass: "equity"},
		{Symbol: "AMD", AssetClass: "equity"},
		{Symbol: "META", AssetClass: "equity"},
		{Symbol: "AMZN", AssetClass: "equity"},
	}
	symbols := make([]string, len(entries))
	for i, e := range entries {
		symbols[i] = e.Symbol
	}
	return &Watchlist{
		Symbols: symbols,
		Entries: entries,
	}
}
