package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/earnings"
)

type earningsSymbolStatus struct {
	Symbol               string `json:"symbol"`
	AssetClass           string `json:"asset_class,omitempty"`
	Status               string `json:"status"` // "EXEMPT" | "KNOWN" | "UNAVAILABLE"
	EarningsKnown        bool   `json:"earnings_known"`
	EarningsExempt       bool   `json:"earnings_exempt,omitempty"`
	EarningsExemptReason string `json:"earnings_exempt_reason,omitempty"`
	Unavailable          bool   `json:"unavailable,omitempty"`
	Reason               string `json:"reason,omitempty"`
	NextEarningsDate     string `json:"next_earnings_date,omitempty"`
	EarningsSoon         bool   `json:"earnings_soon"`
	Source               string `json:"source,omitempty"`
	Cached               bool   `json:"cached"`
	AsOf                 string `json:"as_of"`
}

type earningsReport struct {
	AsOf            string                 `json:"as_of"`
	CachePath       string                 `json:"cache_path"`
	CacheTTLMinutes int                    `json:"cache_ttl_minutes"`
	Refresh         bool                   `json:"refresh"`
	Symbols         []earningsSymbolStatus `json:"symbols"`
}

func earningsCmd() *cobra.Command {
	var (
		watchlistPath string
		symbolsRaw    string
		refresh       bool
		asOfRaw       string
		jsonOut       bool
		cachePath     string
		ttlMinutes    int
	)

	cmd := &cobra.Command{
		Use:   "earnings",
		Short: "Inspect or refresh cached Finnhub earnings coverage for a watchlist or symbol list",
		RunE: func(cmd *cobra.Command, args []string) error {
			wl, err := config.ResolveSymbolSource(watchlistPath, symbolsRaw)
			if err != nil {
				return err
			}

			asOf := time.Now()
			if strings.TrimSpace(asOfRaw) != "" {
				parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(asOfRaw))
				if err != nil {
					return fmt.Errorf("invalid --as-of (expected RFC3339): %w", err)
				}
				asOf = parsed
			}

			prov := earnings.NewCachedFinnhubFromEnv()
			if strings.TrimSpace(cachePath) != "" {
				prov.CachePath = strings.TrimSpace(cachePath)
			}
			if ttlMinutes > 0 {
				prov.TTL = time.Duration(ttlMinutes) * time.Minute
			}
			prov.ForceRefresh = refresh

			rep := runEarningsReport(cmd.Context(), wl, prov, asOf, refresh)
			if jsonOut {
				b, err := json.MarshalIndent(rep, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprint(cmd.OutOrStdout(), renderEarningsHuman(rep))
			return nil
		},
	}

	cmd.Flags().StringVar(&watchlistPath, "watchlist", "", "Path to watchlist YAML")
	cmd.Flags().StringVar(&symbolsRaw, "symbols", "", "Comma-separated ticker symbols")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Bypass cache read, fetch fresh coverage from Finnhub, and update cache")
	cmd.Flags().StringVar(&asOfRaw, "as-of", "", "Injected RFC3339 as-of clock (default: now)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit JSON output")
	cmd.Flags().StringVar(&cachePath, "cache", "", "Override earnings cache JSON path")
	cmd.Flags().IntVar(&ttlMinutes, "ttl-minutes", 0, "Override earnings cache TTL in minutes")
	return cmd
}

func runEarningsReport(ctx context.Context, wl *config.Watchlist, prov *earnings.CachedFinnhubProvider, asOf time.Time, refresh bool) earningsReport {
	if asOf.IsZero() {
		asOf = time.Now()
	}
	asOfStr := asOf.Format(time.RFC3339)
	rep := earningsReport{
		AsOf:            asOfStr,
		CachePath:       prov.CachePath,
		CacheTTLMinutes: prov.EffectiveTTLMinutes(),
		Refresh:         refresh,
		Symbols:         make([]earningsSymbolStatus, 0, len(wl.Entries)),
	}

	for _, entry := range wl.Entries {
		if entry.IsEarningsExempt() {
			rep.Symbols = append(rep.Symbols, earningsSymbolStatus{
				Symbol:               entry.Symbol,
				AssetClass:           entry.AssetClass,
				Status:               "EXEMPT",
				EarningsKnown:        true,
				EarningsExempt:       true,
				EarningsExemptReason: entry.EarningsExemptReason(),
				Source:               "WATCHLIST_EARNINGS_EXEMPT",
				Cached:               false,
				AsOf:                 asOfStr,
			})
			continue
		}

		cov, cached, err := prov.EarningsCoverageWithCacheInfo(ctx, entry.Symbol, asOf)
		if err != nil {
			rep.Symbols = append(rep.Symbols, earningsSymbolStatus{
				Symbol:        entry.Symbol,
				AssetClass:    entry.AssetClass,
				Status:        "UNAVAILABLE",
				EarningsKnown: false,
				Unavailable:   true,
				Reason:        err.Error(),
				Source:        earnings.FinnhubSource,
				Cached:        false,
				AsOf:          asOfStr,
			})
			continue
		}

		status := "UNAVAILABLE"
		if cov.Known && !cov.Unavailable {
			status = "KNOWN"
		}
		itemAsOf := cov.AsOf
		if itemAsOf == "" {
			itemAsOf = asOfStr
		}
		rep.Symbols = append(rep.Symbols, earningsSymbolStatus{
			Symbol:           entry.Symbol,
			AssetClass:       entry.AssetClass,
			Status:           status,
			EarningsKnown:    cov.Known,
			Unavailable:      cov.Unavailable,
			Reason:           cov.Reason,
			NextEarningsDate: cov.NextEarningsDate,
			EarningsSoon:     cov.EarningsSoon,
			Source:           cov.Source,
			Cached:           cached,
			AsOf:             itemAsOf,
		})
	}
	return rep
}

func renderEarningsHuman(rep earningsReport) string {
	var sb strings.Builder
	for _, s := range rep.Symbols {
		switch s.Status {
		case "EXEMPT":
			sb.WriteString(fmt.Sprintf("%s\tEXEMPT\tasset_class=%s\treason=%s\n",
				s.Symbol, defaultDisplay(s.AssetClass, "-"), defaultDisplay(s.EarningsExemptReason, "-")))
		case "KNOWN":
			sb.WriteString(fmt.Sprintf("%s\tKNOWN\tnext=%s\tsoon=%t\tcached=%t\tsource=%s\n",
				s.Symbol, defaultDisplay(s.NextEarningsDate, "none"), s.EarningsSoon, s.Cached, defaultDisplay(s.Source, "-")))
		default:
			sb.WriteString(fmt.Sprintf("%s\tUNAVAILABLE\treason=%s\tcached=%t\tsource=%s\n",
				s.Symbol, defaultDisplay(s.Reason, "UNKNOWN_EARNINGS_COVERAGE"), s.Cached, defaultDisplay(s.Source, "-")))
		}
	}
	return sb.String()
}

func defaultDisplay(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
