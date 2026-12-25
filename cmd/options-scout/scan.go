package main

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/earnings"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/report"
	"github.com/davidmiguel22573/options-scout/internal/risk"
	"github.com/davidmiguel22573/options-scout/internal/scan"
)

func scanCmd() *cobra.Command {
	var (
		watchlistPath    string
		symbolsRaw       string
		profile          string
		asOfRaw          string
		replayDir        string
		direction        string
		topN             int
		jsonOut          bool
		outPath          string
		cfgPath          string
		accountStatePath string
		ledgerPath       string
		maxRisk          float64
		concurrency      int
		timeoutSec       int
		live             bool
		shortlist        bool
		noJournal        bool
	)

	cmd := &cobra.Command{
		Use:   "scan",
		Short: "Read-only deterministic debit spread scanner with offline replay support",
		RunE: func(cmd *cobra.Command, args []string) error {
			baseCfg := loadCfg(cfgPath)
			effCfg, meta, err := config.ResolveEffectiveConfig(baseCfg, profile, maxRisk)
			if err != nil {
				return err
			}

			wl, err := config.ResolveSymbolSource(watchlistPath, symbolsRaw)
			if err != nil {
				return err
			}
			symbols := wl.Symbols
			var symbolMeta map[string]config.WatchlistEntry
			if strings.TrimSpace(watchlistPath) != "" {
				symbolMeta = wl.EntryMap()
			}

			var asOf time.Time
			if strings.TrimSpace(asOfRaw) != "" {
				parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(asOfRaw))
				if err != nil {
					return fmt.Errorf("invalid --as-of (expected RFC3339): %w", err)
				}
				asOf = parsed
			}

			var (
				provider       autodata.Provider
				accountState   *risk.AccountState
				exposureEvents []risk.ExposureEvent
				earningsProv   earnings.Provider
			)
			if strings.TrimSpace(replayDir) != "" {
				rp := replay.NewReplayProvider(replayDir, asOf)
				provider = rp
				if accountStatePath == "" {
					accountState, err = rp.AccountState()
					if err != nil {
						return fmt.Errorf("replay account state: %w", err)
					}
				}
				if ledgerPath == "" {
					exposureEvents, err = rp.ExposureEvents()
					if err != nil {
						return fmt.Errorf("replay exposure ledger: %w", err)
					}
				}
			} else if live {
				p, err := autodata.NewProvider(effCfg)
				if err != nil {
					return err
				}
				provider = p
				earningsProv = earnings.NewCachedFinnhubFromEnv()
			} else {
				return fmt.Errorf("specify --replay-dir for offline scan or --live for read-only live data")
			}

			if strings.TrimSpace(accountStatePath) != "" {
				st, err := risk.LoadAccountState(accountStatePath)
				if err != nil {
					return err
				}
				accountState = st
			}
			if strings.TrimSpace(ledgerPath) != "" {
				evs, err := risk.LoadExposureEvents(ledgerPath)
				if err != nil {
					return err
				}
				exposureEvents = evs
			}

			ctx, cancel := context.WithTimeout(cmd.Context(), time.Duration(max(timeoutSec, 5))*time.Second*time.Duration(max(len(symbols), 1)))
			defer cancel()

			res, err := scan.Run(ctx, scan.Options{
				Symbols:          symbols,
				SymbolMeta:       symbolMeta,
				Provider:         provider,
				Cfg:              effCfg,
				ProfileMeta:      meta,
				AsOf:             asOf,
				Direction:        direction,
				TopN:             topN,
				Concurrency:      concurrency,
				SymbolTimeout:    time.Duration(max(timeoutSec, 5)) * time.Second,
				StrictQuotes:     meta != nil || replayDir != "",
				Shortlist:        shortlist,
				AccountState:     accountState,
				ExposureEvents:   exposureEvents,
				AccountStatePath: accountStatePath,
				LedgerPath:       ledgerPath,
				Earnings:         earningsProv,
			})
			if err != nil {
				return err
			}

			_ = noJournal // Scan is read-only by default and does not mutate trade journals.

			var rendered string
			if jsonOut {
				b, err := json.MarshalIndent(res, "", "  ")
				if err != nil {
					return err
				}
				rendered = string(b) + "\n"
			} else {
				rendered = scan.RenderMarkdown(res)
			}
			fmt.Fprint(cmd.OutOrStdout(), rendered)

			if strings.TrimSpace(outPath) != "" {
				if jsonOut {
					if err := report.WriteJSON(outPath, res); err != nil {
						return err
					}
				} else {
					if err := report.WriteMarkdown(outPath, rendered); err != nil {
						return err
					}
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&watchlistPath, "watchlist", "", "Path to watchlist YAML")
	cmd.Flags().StringVar(&symbolsRaw, "symbols", "", "Comma-separated ticker symbols")
	cmd.Flags().StringVar(&profile, "profile", "", "Opt-in risk profile (e.g. small-account or YAML path)")
	cmd.Flags().StringVar(&asOfRaw, "as-of", "", "Injected RFC3339 as-of clock")
	cmd.Flags().StringVar(&replayDir, "replay-dir", "", "Path to offline replay directory")
	cmd.Flags().StringVar(&direction, "direction", "both", "Direction filter: both | call | put")
	cmd.Flags().IntVar(&topN, "top", 0, "Keep top N results per bucket after full evaluation (0 = all)")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit JSON output")
	cmd.Flags().StringVar(&outPath, "out", "", "Optional file path to save scan output")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")
	cmd.Flags().StringVar(&accountStatePath, "account-state", "", "Path to dated account_state.json or explicit paper starting state")
	cmd.Flags().StringVar(&ledgerPath, "ledger", "", "Path to confirmed manual exposure_ledger.jsonl")
	cmd.Flags().Float64Var(&maxRisk, "max-risk", 0, "Tighten max risk per trade (USD); cannot raise an active profile cap")
	cmd.Flags().IntVar(&concurrency, "concurrency", 4, "Bounded symbol worker concurrency (1-16)")
	cmd.Flags().IntVar(&timeoutSec, "timeout", 20, "Per-symbol timeout in seconds")
	cmd.Flags().BoolVar(&live, "live", false, "Enable read-only live market data provider")
	cmd.Flags().BoolVar(&shortlist, "shortlist", false, "Emit Stage 1 non-executable shortlist for indicative-only candidates (decision remains WAIT)")
	cmd.Flags().BoolVar(&noJournal, "no-journal", true, "Scan does not append to trade journals")
	return cmd
}

func collectCmd() *cobra.Command {
	var (
		watchlistPath string
		symbolsRaw    string
		outDir        string
		cfgPath       string
		asOfRaw       string
		replayDir     string
	)

	cmd := &cobra.Command{
		Use:   "collect",
		Short: "Capture timestamped read-only chains and underlying bars into a replay archive",
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(outDir) == "" {
				return fmt.Errorf("--out-dir is required")
			}
			wl, err := config.ResolveSymbolSource(watchlistPath, symbolsRaw)
			if err != nil {
				return err
			}
			symbols := wl.Symbols
			var asOf time.Time
			if strings.TrimSpace(asOfRaw) != "" {
				parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(asOfRaw))
				if err != nil {
					return fmt.Errorf("invalid --as-of: %w", err)
				}
				asOf = parsed
			}
			var provider autodata.Provider
			if strings.TrimSpace(replayDir) != "" {
				provider = replay.NewReplayProvider(replayDir, asOf)
			} else {
				cfg := loadCfg(cfgPath)
				p, err := autodata.NewProvider(cfg)
				if err != nil {
					return err
				}
				provider = p
			}
			res, err := replay.CollectSnapshot(cmd.Context(), provider, symbols, filepath.Clean(outDir), asOf)
			if err != nil {
				return err
			}
			b, err := json.MarshalIndent(res, "", "  ")
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), string(b))
			return nil
		},
	}

	cmd.Flags().StringVar(&watchlistPath, "watchlist", "", "Path to watchlist YAML")
	cmd.Flags().StringVar(&symbolsRaw, "symbols", "", "Comma-separated ticker symbols")
	cmd.Flags().StringVar(&outDir, "out-dir", "", "Output replay snapshot directory (required)")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")
	cmd.Flags().StringVar(&asOfRaw, "as-of", "", "Injected RFC3339 as-of clock")
	cmd.Flags().StringVar(&replayDir, "replay-dir", "", "Source replay directory for offline collect testing")
	return cmd
}
