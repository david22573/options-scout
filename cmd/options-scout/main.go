// options-scout — options spread recommendation CLI.
//
// Usage:
//
//	options-scout nightly   [flags]   — build tomorrow's watchlist
//	options-scout morning   [flags]   — confirm entries or WAIT
//	options-scout recommend [flags]   — single-symbol recommendation
//	options-scout packet-template [flags] — generate blank manual intake packet
//	options-scout packet-validate [flags] — validate filled manual intake packet
//	options-scout recommend-packet [flags] — recommend from a filled packet
//	options-scout snapshot  [flags]   — save market snapshot (placeholder)
//	options-scout journal   [flags]   — append a decision record
//	options-scout grade     [flags]   — set outcome on a journal entry
//	options-scout review              — print journal stats
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"github.com/spf13/cobra"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/journal"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/packet"
	"github.com/davidmiguel22573/options-scout/internal/report"
	"github.com/davidmiguel22573/options-scout/internal/scanner"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

func main() {
	_ = godotenv.Load()

	if err := newRootCmd().Execute(); err != nil {
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "options-scout",
		Short: "Liquid, defined-risk options spread recommender",
		Long: `options-scout recommends CALL_DEBIT_SPREAD, PUT_DEBIT_SPREAD,
BEAR_CALL_CREDIT_SPREAD, BULL_PUT_CREDIT_SPREAD, or WAIT.

Default behavior is WAIT unless the setup is clean.
All execution is manual — no orders are placed automatically.
No broker execution or live order placement is included.`,
	}

	root.AddCommand(
		scanCmd(),
		collectCmd(),
		earningsCmd(),
		observeCmd(),
		pilotReportCmd(),
		feasibilityCmd(),
		evalForecastCmd(),
		calendarCmd(),
		directionResearchCmd(),
		nightlyCmd(),
		morningCmd(),
		marketClockCmd(),
		morningReadyCmd(),
		recommendCmd(),
		packetTemplateCmd(),
		packetValidateCmd(),
		recommendPacketCmd(),
		autoPacketCmd(),
		autoPlanCmd(),
		autoRecommendCmd(),
		autoWatchlistCmd(),
		snapshotCmd(),
		envCheckCmd(),
		journalCmd(),
		gradeCmd(),
		reviewCmd(),
	)
	return root
}

// ─── Helpers ───────────────────────────────────────────────────────────────

func loadCfg(cfgPath string) *config.Config {
	if cfgPath == "" {
		cfgPath = "configs/config.yaml"
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "warn: could not load config (%v), using defaults\n", err)
		return config.Default()
	}
	return cfg
}

func loadWatchlist(path string) []string {
	wl, err := config.LoadWatchlist(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
	return wl.Symbols
}

func defaultJournalPath() string {
	return fmt.Sprintf("runs/journal/journal_%s.jsonl", time.Now().Format("2006"))
}

func resolveJournalPath(override string) string {
	if override != "" {
		return override
	}
	if envPath := os.Getenv("JOURNAL_PATH"); envPath != "" {
		return envPath
	}
	return defaultJournalPath()
}

func appendJournalEntry(enabled bool, pathOverride string, entry journal.Entry) (string, error) {
	if !enabled {
		return "", nil
	}
	journalPath := resolveJournalPath(pathOverride)
	if err := journal.Append(journalPath, entry); err != nil {
		return journalPath, err
	}
	return journalPath, nil
}

// manualProvider is used for V1 offline mode.
// When no live provider is configured, a stub is returned.
func manualMarketProvider() marketdata.Provider {
	return marketdata.NewManualProvider("", "")
}

// ─── nightly ───────────────────────────────────────────────────────────────

func nightlyCmd() *cobra.Command {
	var (
		watchlistPath string
		maxCandidates int
		out           string
		cfgPath       string
	)

	cmd := &cobra.Command{
		Use:   "nightly",
		Short: "Build tomorrow's watchlist and conditional trade plans",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg(cfgPath)
			symbols := loadWatchlist(watchlistPath)
			provider := manualMarketProvider()

			r, err := scanner.RunNightly(symbols, provider, cfg, maxCandidates)
			if err != nil {
				return err
			}

			date := time.Now()
			md := report.RenderNightly(r, date)
			fmt.Println(md)

			if out != "" {
				if err := report.WriteMarkdown(out, md); err != nil {
					fmt.Fprintf(os.Stderr, "warn: could not write report: %v\n", err)
				} else {
					fmt.Fprintf(os.Stderr, "report saved → %s\n", out)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&watchlistPath, "watchlist", "configs/watchlists/liquid_core.yaml", "Path to watchlist YAML")
	cmd.Flags().IntVar(&maxCandidates, "max-candidates", 10, "Maximum candidates to include")
	cmd.Flags().StringVar(&out, "out", "", "Path to write markdown report (optional)")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")

	return cmd
}

// ─── morning ───────────────────────────────────────────────────────────────

func morningCmd() *cobra.Command {
	var (
		watchlistPath string
		maxRisk       float64
		dteMin        int
		dteMax        int
		out           string
		chainDir      string
		cfgPath       string
	)

	cmd := &cobra.Command{
		Use:   "morning",
		Short: "[LEGACY HEURISTIC] Confirm yesterday's watchlist into trade or WAIT decisions (excluded from validated rankings)",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg(cfgPath)
			if maxRisk > 0 {
				cfg.Account.MaxRiskPerTrade = maxRisk
			}
			symbols := loadWatchlist(watchlistPath)

			var recs []strategies.Recommendation
			var notes []string

			for _, sym := range symbols {
				chainPath := chainDir + "/chain_" + sym + ".json"
				chainProvider := optionsdata.NewFileProvider(chainPath)
				marketProvider := manualMarketProvider()

				in := scanner.MorningInput{
					Symbol:        sym,
					Provider:      marketProvider,
					ChainProvider: chainProvider,
					NightlyLabel:  strategies.NightlyIgnore, // V1: use IGNORE as default
					DTE:           dteMin,
					Cfg:           cfg,
				}
				result := scanner.RunMorning(in)
				recs = append(recs, result.Rec)
				notes = append(notes, result.Note)
			}

			date := time.Now()
			md := report.RenderMorning(recs, notes, date)
			fmt.Println(md)

			if out != "" {
				if err := report.WriteMarkdown(out, md); err != nil {
					fmt.Fprintf(os.Stderr, "warn: %v\n", err)
				} else {
					fmt.Fprintf(os.Stderr, "report saved → %s\n", out)
				}
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&watchlistPath, "watchlist", "configs/watchlists/liquid_core.yaml", "Path to watchlist YAML")
	cmd.Flags().Float64Var(&maxRisk, "max-risk", 0, "Override max risk per trade (USD)")
	cmd.Flags().IntVar(&dteMin, "dte-min", 1, "Minimum DTE")
	cmd.Flags().IntVar(&dteMax, "dte-max", 7, "Maximum DTE")
	cmd.Flags().StringVar(&out, "out", "", "Path to write markdown report")
	cmd.Flags().StringVar(&chainDir, "chain-dir", "examples", "Directory containing chain_SYMBOL.json files")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")

	return cmd
}

// ─── recommend ─────────────────────────────────────────────────────────────

func recommendCmd() *cobra.Command {
	var (
		symbol    string
		maxRisk   float64
		dteMin    int
		dteMax    int
		chainPath string
		cfgPath   string
	)

	cmd := &cobra.Command{
		Use:   "recommend",
		Short: "[LEGACY HEURISTIC] Return diagnostic scores and WAIT for a single symbol (excluded from validated rankings)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if symbol == "" {
				return fmt.Errorf("--symbol is required")
			}
			cfg := loadCfg(cfgPath)
			if maxRisk > 0 {
				cfg.Account.MaxRiskPerTrade = maxRisk
			}

			if chainPath == "" {
				chainPath = fmt.Sprintf("examples/chain_%s.json", symbol)
			}
			chainProvider := optionsdata.NewFileProvider(chainPath)
			chain, err := chainProvider.Chain(symbol)
			if err != nil {
				return fmt.Errorf("recommend: %w", err)
			}

			// V1: simple bias detection from chain IV skew.
			// TODO: replace with full feature pipeline after V1.
			dte := dteMin
			if dte < 1 {
				dte = 1
			}

			// Try put spread first (bearish default for safety), then call.
			// In V1 a rough score is built from option chain quality alone.
			liqScore := chainLiqScore(chain, cfg)
			sc := buildMinimalScore(liqScore)

			var rec strategies.Recommendation
			if liqScore >= 15 {
				// Try both directions; return the one with better R/R.
				putRec := strategies.PutDebitSpread(chain, dte, sc, cfg)
				callRec := strategies.CallDebitSpread(chain, dte, sc, cfg)

				switch {
				case putRec.Decision != strategies.DecisionWait && callRec.Decision != strategies.DecisionWait:
					// Both valid — prefer higher R/R.
					if putRec.MaxProfit/putRec.MaxRisk >= callRec.MaxProfit/callRec.MaxRisk {
						rec = putRec
					} else {
						rec = callRec
					}
				case putRec.Decision != strategies.DecisionWait:
					rec = putRec
				case callRec.Decision != strategies.DecisionWait:
					rec = callRec
				default:
					rec = putRec // both WAIT — return put WAIT reason
				}
			} else {
				rec = strategies.Recommendation{
					Symbol:      symbol,
					Decision:    strategies.DecisionWait,
					WaitReason:  fmt.Sprintf("chain liquidity score %d/25 — too illiquid for defined-risk spread", liqScore),
					ScoreTotal:  sc.Total,
					ScoreDetail: report.SpreadScoreDetail(sc),
				}
			}

			rec = legacyDiagnostic(rec)
			fmt.Println(report.RenderRecommendation(rec))

			// Auto-journal the recommendation.
			journalPath := fmt.Sprintf("runs/journal/journal_%s.jsonl", time.Now().Format("2006"))
			e := journal.FromRecommendation(rec, chainPath)
			if err := journal.Append(journalPath, e); err != nil {
				fmt.Fprintf(os.Stderr, "warn: journal append failed: %v\n", err)
			} else {
				fmt.Fprintf(os.Stderr, "journaled → %s (id: %s)\n", journalPath, e.ID)
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&symbol, "symbol", "", "Ticker symbol (required)")
	cmd.Flags().Float64Var(&maxRisk, "max-risk", 0, "Override max risk per trade (USD)")
	cmd.Flags().IntVar(&dteMin, "dte-min", 1, "Minimum DTE")
	cmd.Flags().IntVar(&dteMax, "dte-max", 7, "Maximum DTE (unused in V1)")
	cmd.Flags().StringVar(&chainPath, "manual-chain", "", "Path to manual chain JSON (default: examples/chain_SYMBOL.json)")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")

	return cmd
}

func packetTemplateCmd() *cobra.Command {
	var (
		symbol string
		out    string
	)

	cmd := &cobra.Command{
		Use:   "packet-template",
		Short: "Generate a blank manual recommendation packet",
		RunE: func(cmd *cobra.Command, args []string) error {
			if symbol == "" {
				return fmt.Errorf("--symbol is required")
			}
			if out == "" {
				return fmt.Errorf("--out is required")
			}
			if err := packet.Write(out, packet.Template(symbol)); err != nil {
				return err
			}
			fmt.Println("packet template saved →", out)
			return nil
		},
	}

	cmd.Flags().StringVar(&symbol, "symbol", "", "Ticker symbol (required)")
	cmd.Flags().StringVar(&out, "out", "", "Path to write packet JSON (required)")
	return cmd
}

func packetValidateCmd() *cobra.Command {
	var packetPath string

	cmd := &cobra.Command{
		Use:   "packet-validate",
		Short: "Validate a filled manual recommendation packet",
		RunE: func(cmd *cobra.Command, args []string) error {
			if packetPath == "" {
				return fmt.Errorf("--packet is required")
			}
			p, _, err := packet.Load(packetPath)
			if err != nil {
				return err
			}
			v := packet.Validate(p)
			data, err := json.MarshalIndent(v, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(data))
			switch {
			case v.TemplateMode:
				fmt.Println("\npacket status: template mode")
			case len(v.MissingFields) > 0:
				fmt.Printf("\npacket status: missing required values (%d)\n", len(v.MissingFields))
			case len(v.Errors) > 0:
				fmt.Println("\npacket status: invalid values")
			default:
				fmt.Println("\npacket status: valid")
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&packetPath, "packet", "", "Path to packet JSON (required)")
	return cmd
}

func recommendPacketCmd() *cobra.Command {
	var asOfRaw string
	var paths exposurePaths
	var (
		packetPath string
		maxRisk    float64
		cfgPath    string
		noJournal  bool
	)

	cmd := &cobra.Command{
		Use:   "recommend-packet",
		Short: "Recommend from a filled manual recommendation packet",
		RunE: func(cmd *cobra.Command, args []string) error {
			if packetPath == "" {
				return fmt.Errorf("--packet is required")
			}
			cfg := loadCfg(cfgPath)
			p, data, err := packet.Load(packetPath)
			if err != nil {
				return err
			}

			var provider autodata.Provider
			var asOf time.Time
			if asOfRaw != "" {
				asOf, err = packet.ParseTimestamp(asOfRaw)
				if err != nil || asOf.IsZero() {
					return fmt.Errorf("invalid --as-of, expected RFC3339")
				}
			} else if p.Evidence != nil {
				provider, _ = autodata.NewProvider(cfg)
			}
			rec := reopenPacket(p, packetPath, packet.SHA256(data), maxRisk, cfg, provider, asOf)
			rec = paths.enforce(rec, cfg, rec.Timestamp)
			rendered := packet.RenderRecommendation(rec)
			fmt.Println(rendered)

			stamp := rec.Timestamp.Format("20060102_150405")
			jsonPath := fmt.Sprintf("runs/reports/recommend_packet_%s_%s.json", p.Symbol, stamp)
			mdPath := fmt.Sprintf("runs/reports/recommend_packet_%s_%s.md", p.Symbol, stamp)
			if err := report.WriteJSON(jsonPath, rec); err != nil {
				return err
			}
			if err := report.WriteMarkdown(mdPath, rendered); err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "report saved → %s\n", jsonPath)
			fmt.Fprintf(os.Stderr, "report saved → %s\n", mdPath)

			entry := journal.Entry{
				ID:              fmt.Sprintf("%s_%s_%s", p.Symbol, rec.Decision, stamp),
				Timestamp:       rec.Timestamp,
				Symbol:          p.Symbol,
				SnapshotRef:     packetPath,
				PacketSHA256:    rec.PacketSHA256,
				Decision:        rec.Decision,
				Setup:           rec.Setup,
				Mode:            "paper",
				EntryTrigger:    rec.EntryTrigger,
				Invalidation:    rec.Invalidation,
				Spread:          rec.Spread,
				LongContractID:  rec.LongContractID,
				ShortContractID: rec.ShortContractID,
				MaxRisk:         rec.MaxRisk,
				MaxProfit:       rec.MaxProfit,
				Breakeven:       rec.Breakeven,
				Outcome:         journal.OutcomePending,
				Notes:           filepath.Base(packetPath),
				ScoreTotal:      rec.Score,
				ScoreBand:       rec.Grade,
				ReasonCodes:     rec.ReasonCodes,
			}
			entry.Debit = signedPremium(rec.DebitOrCredit)
			journalPath, err := appendJournalEntry(!noJournal && asOf.IsZero(), "", entry)
			if err != nil {
				return err
			}
			if journalPath != "" {
				fmt.Fprintf(os.Stderr, "journaled → %s (id: %s)\n", journalPath, entry.ID)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&packetPath, "packet", "", "Path to packet JSON (required)")
	cmd.Flags().Float64Var(&maxRisk, "max-risk", 0, "Override max risk per trade (USD)")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")
	cmd.Flags().BoolVar(&noJournal, "no-journal", false, "Skip journaling for this run")
	cmd.Flags().StringVar(&asOfRaw, "as-of", "", "Historical RFC3339 evaluation, research only (WAIT, no journal)")
	paths.flags(cmd)
	return cmd
}

// ─── snapshot ──────────────────────────────────────────────────────────────

func snapshotCmd() *cobra.Command {
	var symbol string

	cmd := &cobra.Command{
		Use:   "snapshot",
		Short: "Save a market snapshot JSON (placeholder for V1)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if symbol == "" {
				return fmt.Errorf("--symbol is required")
			}
			path := fmt.Sprintf("runs/snapshots/snapshot_%s_%s.json",
				time.Now().Format("20060102_150405"), symbol)
			snap := map[string]any{
				"symbol":    symbol,
				"timestamp": time.Now(),
				"note":      "V1 placeholder — connect live provider to populate",
			}
			if err := report.WriteJSON(path, snap); err != nil {
				return err
			}
			fmt.Println("snapshot saved →", path)
			return nil
		},
	}
	cmd.Flags().StringVar(&symbol, "symbol", "", "Ticker symbol (required)")
	return cmd
}

// ─── journal ───────────────────────────────────────────────────────────────

func journalCmd() *cobra.Command {
	var (
		snapshotRef string
		decision    string
		outcome     string
		symbol      string
		notes       string
	)

	cmd := &cobra.Command{
		Use:   "journal",
		Short: "Append a decision record to the journal",
		RunE: func(cmd *cobra.Command, args []string) error {
			if symbol == "" || decision == "" {
				return fmt.Errorf("--symbol and --decision are required")
			}
			e := journal.Entry{
				ID:          fmt.Sprintf("%s_%s_%s", symbol, decision, time.Now().Format("20060102_150405")),
				Timestamp:   time.Now(),
				Symbol:      symbol,
				SnapshotRef: snapshotRef,
				Decision:    strategies.Decision(decision),
				Outcome:     journal.Outcome(outcome),
				Notes:       notes,
			}
			path := fmt.Sprintf("runs/journal/journal_%s.jsonl", time.Now().Format("2006"))
			if err := journal.Append(path, e); err != nil {
				return err
			}
			fmt.Printf("journaled %s → %s (id: %s)\n", symbol, path, e.ID)
			return nil
		},
	}

	cmd.Flags().StringVar(&symbol, "symbol", "", "Ticker symbol (required)")
	cmd.Flags().StringVar(&decision, "decision", "", "Decision label (required)")
	cmd.Flags().StringVar(&outcome, "outcome", "PENDING", "Outcome label")
	cmd.Flags().StringVar(&snapshotRef, "snapshot", "", "Path to snapshot JSON")
	cmd.Flags().StringVar(&notes, "notes", "", "Free-text notes")
	return cmd
}

// ─── grade ─────────────────────────────────────────────────────────────────

func gradeCmd() *cobra.Command {
	var (
		decisionID string
		outcome    string
		journalDir string
	)

	cmd := &cobra.Command{
		Use:   "grade",
		Short: "Update the outcome on an existing journal entry",
		RunE: func(cmd *cobra.Command, args []string) error {
			if decisionID == "" || outcome == "" {
				return fmt.Errorf("--decision-id and --outcome are required")
			}
			if journalDir == "" {
				journalDir = "runs/journal"
			}
			path := fmt.Sprintf("%s/journal_%s.jsonl", journalDir, time.Now().Format("2006"))
			entries, err := journal.LoadAll(path)
			if err != nil {
				return fmt.Errorf("grade: %w", err)
			}

			found := false
			for i := range entries {
				if entries[i].ID == decisionID {
					entries[i].Outcome = journal.Outcome(outcome)
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("grade: decision ID %q not found in %s", decisionID, path)
			}

			// Rewrite the whole file.
			tmp := path + ".tmp"
			for _, e := range entries {
				if err := journal.Append(tmp, e); err != nil {
					return err
				}
			}
			return os.Rename(tmp, path)
		},
	}

	cmd.Flags().StringVar(&decisionID, "decision-id", "", "Journal entry ID (required)")
	cmd.Flags().StringVar(&outcome, "outcome", "", "New outcome label (required)")
	cmd.Flags().StringVar(&journalDir, "journal-dir", "", "Journal directory")
	return cmd
}

// ─── review ────────────────────────────────────────────────────────────────

func reviewCmd() *cobra.Command {
	var journalDir string

	cmd := &cobra.Command{
		Use:   "review",
		Short: "Print journal performance stats",
		RunE: func(cmd *cobra.Command, args []string) error {
			if journalDir == "" {
				journalDir = "runs/journal"
			}
			path := fmt.Sprintf("%s/journal_%s.jsonl", journalDir, time.Now().Format("2006"))
			entries, err := journal.LoadAll(path)
			if err != nil {
				return fmt.Errorf("review: %w", err)
			}
			if len(entries) == 0 {
				fmt.Println("No journal entries found.")
				return nil
			}
			stats := journal.ComputeStats(entries)
			fmt.Println(journal.FormatStats(stats))
			return nil
		},
	}

	cmd.Flags().StringVar(&journalDir, "journal-dir", "", "Journal directory")
	return cmd
}

func autoPacketCmd() *cobra.Command {
	var (
		symbol  string
		maxRisk float64
		dteMin  int
		dteMax  int
		out     string
		cfgPath string
	)

	cmd := &cobra.Command{
		Use:   "auto-packet",
		Short: "Auto-fill a recommendation packet from market data",
		RunE: func(cmd *cobra.Command, args []string) error {
			if symbol == "" {
				return fmt.Errorf("--symbol is required")
			}
			if out == "" {
				return fmt.Errorf("--out is required")
			}
			cfg := loadCfg(cfgPath)
			if maxRisk <= 0 {
				maxRisk = cfg.Account.MaxRiskPerTrade
			}
			provider, err := autodata.NewProvider(cfg)
			if err != nil {
				return err
			}
			built, err := autodata.BuildAutoPacket(provider, cfg, autodata.BuildInput{
				Symbol:  symbol,
				MaxRisk: maxRisk,
				DTEMin:  dteMin,
				DTEMax:  dteMax,
			})
			if err != nil {
				return err
			}
			if err := packet.Write(out, built.Packet); err != nil {
				return err
			}
			fmt.Println("packet saved →", out)
			return nil
		},
	}

	cmd.Flags().StringVar(&symbol, "symbol", "", "Ticker symbol (required)")
	cmd.Flags().Float64Var(&maxRisk, "max-risk", 0, "Max risk per trade (USD)")
	cmd.Flags().IntVar(&dteMin, "dte-min", 1, "Minimum DTE")
	cmd.Flags().IntVar(&dteMax, "dte-max", 7, "Maximum DTE")
	cmd.Flags().StringVar(&out, "out", "", "Path to write packet JSON (required)")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")
	return cmd
}

func marketClockCmd() *cobra.Command {
	var (
		symbol  string
		cfgPath string
	)

	cmd := &cobra.Command{
		Use:   "market-clock",
		Short: "Print market session and data freshness status",
		RunE: func(cmd *cobra.Command, args []string) error {
			if symbol == "" {
				return fmt.Errorf("--symbol is required")
			}
			cfg := loadCfg(cfgPath)
			provider, err := autodata.NewProvider(cfg)
			if err != nil {
				return err
			}
			readiness, err := loadReadiness(provider, cfg, symbol, cfg.Account.MaxRiskPerTrade, 1, 7)
			if err != nil {
				return err
			}
			fmt.Print(renderMarketClock(readiness.Clock))
			return nil
		},
	}

	cmd.Flags().StringVar(&symbol, "symbol", "", "Ticker symbol (required)")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")
	return cmd
}

func autoRecommendCmd() *cobra.Command {
	var paths exposurePaths
	var (
		symbol        string
		maxRisk       float64
		dteMin        int
		dteMax        int
		cfgPath       string
		premarketPlan bool
		noJournal     bool
	)

	cmd := &cobra.Command{
		Use:   "auto-recommend",
		Short: "Auto-fill a packet and return a recommendation",
		RunE: func(cmd *cobra.Command, args []string) error {
			if symbol == "" {
				return fmt.Errorf("--symbol is required")
			}
			_, err := runAutoRecommend(symbol, maxRisk, dteMin, dteMax, cfgPath, premarketPlan, !noJournal, "", paths)
			return err
		},
	}

	cmd.Flags().StringVar(&symbol, "symbol", "", "Ticker symbol (required)")
	cmd.Flags().Float64Var(&maxRisk, "max-risk", 0, "Max risk per trade (USD)")
	cmd.Flags().IntVar(&dteMin, "dte-min", 1, "Minimum DTE")
	cmd.Flags().IntVar(&dteMax, "dte-max", 7, "Maximum DTE")
	cmd.Flags().BoolVar(&premarketPlan, "premarket-plan", false, "Allow premarket packet generation while still blocking live entries")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")
	cmd.Flags().BoolVar(&noJournal, "no-journal", false, "Skip journaling for this run")
	paths.flags(cmd)
	return cmd
}

func autoPlanCmd() *cobra.Command {
	var (
		symbol  string
		maxRisk float64
		dteMin  int
		dteMax  int
		cfgPath string
	)

	cmd := &cobra.Command{
		Use:   "auto-plan",
		Short: "Night-before plan only; never outputs a live entry",
		RunE: func(cmd *cobra.Command, args []string) error {
			if symbol == "" {
				return fmt.Errorf("--symbol is required")
			}
			cfg := loadCfg(cfgPath)
			if maxRisk <= 0 {
				maxRisk = cfg.Account.MaxRiskPerTrade
			}
			provider, err := autodata.NewProvider(cfg)
			if err != nil {
				return err
			}
			plan, err := runAutoPlanWithProvider(provider, cfg, symbol, maxRisk, dteMin, dteMax)
			if err != nil {
				return err
			}
			fmt.Print(plan)
			return nil
		},
	}

	cmd.Flags().StringVar(&symbol, "symbol", "", "Ticker symbol (required)")
	cmd.Flags().Float64Var(&maxRisk, "max-risk", 0, "Max risk per trade (USD)")
	cmd.Flags().IntVar(&dteMin, "dte-min", 1, "Minimum DTE")
	cmd.Flags().IntVar(&dteMax, "dte-max", 7, "Maximum DTE")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")
	return cmd
}

func morningReadyCmd() *cobra.Command {
	var (
		watchlistPath string
		symbols       string
		maxRisk       float64
		dteMin        int
		dteMax        int
		cfgPath       string
	)

	cmd := &cobra.Command{
		Use:   "morning-ready",
		Short: "Print readiness diagnostics for live recommendations",
		RunE: func(cmd *cobra.Command, args []string) error {
			wl, err := config.ResolveSymbolSource(watchlistPath, symbols)
			if err != nil {
				return err
			}
			parsed := wl.Symbols
			cfg := loadCfg(cfgPath)
			if maxRisk <= 0 {
				maxRisk = cfg.Account.MaxRiskPerTrade
			}
			provider, err := autodata.NewProvider(cfg)
			if err != nil {
				return err
			}
			for i, symbol := range parsed {
				readiness, err := loadReadiness(provider, cfg, symbol, maxRisk, dteMin, dteMax)
				if err != nil {
					return err
				}
				if i > 0 {
					fmt.Println()
				}
				fmt.Print(renderMorningReady(symbol, readiness))
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&watchlistPath, "watchlist", "", "Path to watchlist YAML")
	cmd.Flags().StringVar(&symbols, "symbols", "", "Comma-separated ticker symbols")
	cmd.Flags().Float64Var(&maxRisk, "max-risk", 0, "Max risk per trade (USD)")
	cmd.Flags().IntVar(&dteMin, "dte-min", 1, "Minimum DTE")
	cmd.Flags().IntVar(&dteMax, "dte-max", 3, "Maximum DTE")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")
	return cmd
}

func autoWatchlistCmd() *cobra.Command {
	var paths exposurePaths
	var (
		symbols string
		maxRisk float64
		dteMin  int
		dteMax  int
		cfgPath string
	)

	cmd := &cobra.Command{
		Use:   "auto-watchlist",
		Short: "Auto-fill and recommend across a comma-separated watchlist",
		RunE: func(cmd *cobra.Command, args []string) error {
			parsed := parseSymbols(symbols)
			if len(parsed) == 0 {
				return fmt.Errorf("--symbols is required")
			}
			fmt.Println("Independent alternatives evaluated against confirmed exposure. Recommendations do not reserve risk.")
			for _, symbol := range parsed {
				rec, err := runAutoRecommend(symbol, maxRisk, dteMin, dteMax, cfgPath, false, true, "", paths)
				if err != nil {
					return err
				}
				fmt.Printf("%s: %s\n", symbol, rec.Decision)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&symbols, "symbols", "", "Comma-separated ticker symbols")
	cmd.Flags().Float64Var(&maxRisk, "max-risk", 0, "Max risk per trade (USD)")
	cmd.Flags().IntVar(&dteMin, "dte-min", 1, "Minimum DTE")
	cmd.Flags().IntVar(&dteMax, "dte-max", 7, "Maximum DTE")
	cmd.Flags().StringVar(&cfgPath, "config", "", "Path to config YAML")
	paths.flags(cmd)
	return cmd
}

func envCheckCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "env-check",
		Short: "Print redacted market data environment status",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := loadCfg("")
			fmt.Print(envCheckOutput(cfg))
			return nil
		},
	}
}

// ─── Internal helpers ──────────────────────────────────────────────────────

func runAutoRecommend(symbol string, maxRisk float64, dteMin, dteMax int, cfgPath string, premarketPlan, journalEnabled bool, journalPath string, paths exposurePaths) (packet.RecommendationResult, error) {
	cfg := loadCfg(cfgPath)
	if maxRisk <= 0 {
		maxRisk = cfg.Account.MaxRiskPerTrade
	}
	provider, err := autodata.NewProvider(cfg)
	if err != nil {
		return packet.RecommendationResult{}, err
	}
	return runAutoRecommendWithProvider(provider, cfg, symbol, maxRisk, dteMin, dteMax, premarketPlan, journalEnabled, journalPath, paths)
}

func runAutoRecommendWithProvider(provider autodata.Provider, cfg *config.Config, symbol string, maxRisk float64, dteMin, dteMax int, premarketPlan, journalEnabled bool, journalPath string, paths exposurePaths) (packet.RecommendationResult, error) {
	built, err := autodata.BuildAutoPacket(provider, cfg, autodata.BuildInput{
		Symbol:  symbol,
		MaxRisk: maxRisk,
		DTEMin:  dteMin,
		DTEMax:  dteMax,
	})
	if err != nil {
		return packet.RecommendationResult{}, err
	}

	stamp := time.Now().Format("20060102_150405")
	packetPath := fmt.Sprintf("runs/packets/%s_auto_%s.json", strings.ToUpper(symbol), stamp)
	if err := packet.Write(packetPath, built.Packet); err != nil {
		return packet.RecommendationResult{}, err
	}
	data, err := os.ReadFile(packetPath)
	if err != nil {
		return packet.RecommendationResult{}, err
	}
	packetSHA := packet.SHA256(data)

	var rec packet.RecommendationResult
	if built.Fatal {
		rec = autodata.BuildWaitRecommendation(built, packetPath, packetSHA)
	} else {
		rec = packet.RecommendWithClock(built.Packet, packetPath, packetSHA, maxRisk, cfg, built.Readiness.Clock.Now)
	}
	rec = enforceSessionPolicy(rec, built, premarketPlan)
	rec.ReasonCodes = mergeReasonCodes(built.ReasonCodes, rec.ReasonCodes)
	if built.Packet.Setup.SetupType == packet.SetupChop || built.Packet.Bias == packet.BiasUnknown {
		rec.ReasonCodes = mergeReasonCodes(rec.ReasonCodes, []string{"MARKET_CONTEXT_MIXED", "WAIT_FOR_MORNING_CONFIRMATION"})
		if rec.Decision != strategies.DecisionWait {
			rec.Decision = strategies.DecisionWait
			rec.Grade = "WAIT"
			rec.WaitReason = "market context mixed"
		}
	}
	rec = paths.enforce(rec, cfg, built.Readiness.Clock.Now)

	rendered := packet.RenderRecommendation(rec)
	fmt.Println(rendered)

	jsonPath := fmt.Sprintf("runs/reports/recommend_packet_%s_%s.json", strings.ToUpper(symbol), stamp)
	mdPath := fmt.Sprintf("runs/reports/recommend_packet_%s_%s.md", strings.ToUpper(symbol), stamp)
	if err := report.WriteJSON(jsonPath, rec); err != nil {
		return packet.RecommendationResult{}, err
	}
	if err := report.WriteMarkdown(mdPath, rendered); err != nil {
		return packet.RecommendationResult{}, err
	}

	entry := journal.Entry{
		ID:              fmt.Sprintf("%s_%s_%s", strings.ToUpper(symbol), rec.Decision, stamp),
		Timestamp:       rec.Timestamp,
		Symbol:          strings.ToUpper(symbol),
		SnapshotRef:     packetPath,
		PacketSHA256:    rec.PacketSHA256,
		Decision:        rec.Decision,
		Setup:           rec.Setup,
		Mode:            "paper",
		EntryTrigger:    rec.EntryTrigger,
		Invalidation:    rec.Invalidation,
		Spread:          rec.Spread,
		LongContractID:  rec.LongContractID,
		ShortContractID: rec.ShortContractID,
		MaxRisk:         rec.MaxRisk,
		MaxProfit:       rec.MaxProfit,
		Breakeven:       rec.Breakeven,
		Outcome:         journal.OutcomePending,
		Notes:           filepath.Base(packetPath),
		ScoreTotal:      rec.Score,
		ScoreBand:       rec.Grade,
		ReasonCodes:     rec.ReasonCodes,
	}
	entry.Debit = signedPremium(rec.DebitOrCredit)
	resolvedJournalPath, err := appendJournalEntry(journalEnabled, journalPath, entry)
	if err != nil {
		return packet.RecommendationResult{}, err
	}
	fmt.Fprintf(os.Stderr, "packet saved → %s\n", packetPath)
	fmt.Fprintf(os.Stderr, "report saved → %s\n", jsonPath)
	fmt.Fprintf(os.Stderr, "report saved → %s\n", mdPath)
	if resolvedJournalPath != "" {
		fmt.Fprintf(os.Stderr, "journaled → %s (id: %s)\n", resolvedJournalPath, entry.ID)
	}
	return rec, nil
}

func loadReadiness(provider autodata.Provider, cfg *config.Config, symbol string, maxRisk float64, dteMin, dteMax int) (autodata.Readiness, error) {
	built, err := autodata.BuildAutoPacket(provider, cfg, autodata.BuildInput{
		Symbol:  symbol,
		MaxRisk: maxRisk,
		DTEMin:  dteMin,
		DTEMax:  dteMax,
	})
	if err != nil {
		return autodata.Readiness{}, err
	}
	return built.Readiness, nil
}

func enforceSessionPolicy(rec packet.RecommendationResult, built autodata.BuildResult, premarketPlan bool) packet.RecommendationResult {
	return autodata.EvaluateSessionPolicy(rec, built, premarketPlan)
}

func chainLiqScore(chain *optionsdata.Chain, cfg *config.Config) int {
	liquid := 0
	for _, c := range chain.Contracts {
		r := optionsdata.CheckLiquidity(&c, cfg.Filters.MaxBidAskSpreadPct,
			cfg.Filters.MinOpenInterest, cfg.Filters.MinVolume)
		if r.Pass {
			liquid++
		}
	}
	if liquid >= 20 {
		return 25
	}
	if liquid >= 10 {
		return 18
	}
	if liquid >= 5 {
		return 12
	}
	return 5
}

func buildMinimalScore(liquidScore int) strategies.ScoreValue {
	return strategies.ScoreValue{
		LiquidityScore:     liquidScore,
		SetupScore:         15, // V1: medium setup assumed if chain is liquid
		MarketContextScore: 10, // V1: fixed
		OptionQualityScore: 12, // V1: fixed
		RiskRewardScore:    5,  // V1: fixed
		Total:              liquidScore + 15 + 10 + 12 + 5,
	}
}

func signedPremium(label string) float64 {
	var kind string
	var value float64
	if _, err := fmt.Sscanf(label, "%s %f", &kind, &value); err != nil {
		return 0
	}
	if kind == "CREDIT" {
		return -value
	}
	if kind == "DEBIT" {
		return value
	}
	return 0
}

func redactedStatus(v string) string {
	if strings.TrimSpace(v) == "" {
		return "missing"
	}
	return "set"
}

func envCheckOutput(cfg *config.Config) string {
	return fmt.Sprintf(
		"MARKETDATA_PROVIDER: %s\nALPACA_API_KEY_ID: %s\nALPACA_API_SECRET_KEY: %s\nALPACA_STOCK_FEED: %s\nALPACA_OPTIONS_FEED: %s\nALPACA_SIP_DELAY_MINUTES: %d\n",
		cfg.Data.Provider,
		redactedStatus(cfg.Data.AlpacaAPIKey),
		redactedStatus(cfg.Data.AlpacaAPISecret),
		cfg.Data.AlpacaFeed,
		cfg.Data.OptionsFeed,
		cfg.Data.SIPDelayMinutes,
	)
}

func parseSymbols(raw string) []string {
	return config.ParseSymbolCSV(raw)
}

func renderMarketClock(clock autodata.MarketClock) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("session: %s\n", clock.Session))
	sb.WriteString(fmt.Sprintf("is_market_open: %t\n", clock.IsMarketOpen))
	if clock.NextOpenTime != nil {
		sb.WriteString(fmt.Sprintf("next_open_time: %s\n", clock.NextOpenTime.Format(time.RFC3339)))
	}
	if clock.NextCloseTime != nil {
		sb.WriteString(fmt.Sprintf("next_close_time: %s\n", clock.NextCloseTime.Format(time.RFC3339)))
	}
	sb.WriteString(fmt.Sprintf("data_freshness_status: %s\n", clock.DataFreshness))
	return sb.String()
}

func renderMorningReady(symbol string, readiness autodata.Readiness) string {
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("%s\n", strings.ToUpper(symbol)))
	sb.WriteString(fmt.Sprintf("  session: %s\n", readiness.Clock.Session))
	sb.WriteString(fmt.Sprintf("  data_fresh: %t\n", readiness.Clock.DataFreshness == autodata.FreshnessFresh))
	sb.WriteString(fmt.Sprintf("  option_chains_loaded: %t\n", readiness.OptionChainsLoaded))
	sb.WriteString(fmt.Sprintf("  opening_range_available: %t\n", readiness.OpeningRangeAvailable))
	sb.WriteString(fmt.Sprintf("  vwap_available: %t\n", readiness.VWAPAvailable))
	sb.WriteString(fmt.Sprintf("  recommendation_allowed: %t\n", readiness.RecommendationAllowed))
	if readiness.RecommendationAllowed {
		sb.WriteString("  why_not_allowed: READY\n")
	} else {
		sb.WriteString(fmt.Sprintf("  why_not_allowed: %s\n", strings.Join(readiness.Reasons, ", ")))
	}
	return sb.String()
}

func runAutoPlanWithProvider(provider autodata.Provider, cfg *config.Config, symbol string, maxRisk float64, dteMin, dteMax int) (string, error) {
	built, err := autodata.BuildAutoPacket(provider, cfg, autodata.BuildInput{
		Symbol:  symbol,
		MaxRisk: maxRisk,
		DTEMin:  dteMin,
		DTEMax:  dteMax,
	})
	if err != nil {
		return "", err
	}
	decision := "IGNORE"
	reason := "no clear night-before directional watch"
	switch {
	case built.Readiness.Clock.Session == autodata.SessionUnknown:
		decision = "WAIT_FOR_MARKET_OPEN"
		reason = "market clock unavailable or inconsistent; session unknown"
	case built.Readiness.Clock.Session == autodata.SessionClosed || built.Readiness.Clock.Session == autodata.SessionAfterHours:
		reason = "night-before planning window"
	case built.Readiness.Clock.Session == autodata.SessionPremarket:
		decision = "WAIT_FOR_MARKET_OPEN"
		reason = "premarket is not a live entry window"
	}
	untrusted := built.Fatal ||
		built.Readiness.Clock.Session == autodata.SessionUnknown ||
		built.Readiness.Clock.DataFreshness != autodata.FreshnessFresh ||
		!built.Readiness.OpeningRangeAvailable ||
		!built.Readiness.VWAPAvailable ||
		built.ChainPartial
	if built.Readiness.Clock.DataFreshness == autodata.FreshnessIncomplete {
		decision = "WAIT_FOR_MARKET_OPEN"
		reason = "underlying snapshot incomplete"
	}
	if untrusted {
		// Incomplete or untrusted inputs take terminal precedence: never emit a
		// directional watch plan (especially WATCH_BOTH) from missing evidence.
		sess := built.Readiness.Clock.Session
		if decision != "IGNORE" || sess == autodata.SessionRegular || sess == autodata.SessionPremarket || sess == autodata.SessionUnknown {
			decision = "WAIT_FOR_MARKET_OPEN"
			if sess == autodata.SessionUnknown {
				reason = "market clock unavailable or inconsistent: " + strings.Join(built.Readiness.Reasons, ",")
			} else {
				reason = "data incomplete or untrusted: " + strings.Join(built.Readiness.Reasons, ",")
			}
		}
	} else {
		if built.Packet.Bias == packet.BiasBullish {
			decision = "WATCH_CALL"
			reason = "bullish plan only; confirm at the open"
		}
		if built.Packet.Bias == packet.BiasBearish {
			decision = "WATCH_PUT"
			reason = "bearish plan only; confirm at the open"
		}
		hasCall := false
		hasPut := false
		for _, candidate := range built.Packet.OptionCandidates {
			if candidate.StrategyHint == packet.StrategyCallDebit {
				hasCall = true
			}
			if candidate.StrategyHint == packet.StrategyPutDebit {
				hasPut = true
			}
		}
		if hasCall && hasPut && built.Packet.Bias == packet.BiasUnknown {
			decision = "WATCH_BOTH"
			reason = "both call and put structures are available; wait for opening confirmation"
		}
	}
	if built.Readiness.Clock.Session == autodata.SessionPremarket && decision != "IGNORE" {
		decision = "WAIT_FOR_MARKET_OPEN"
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("symbol: %s\n", strings.ToUpper(symbol)))
	sb.WriteString(fmt.Sprintf("decision: %s\n", decision))
	sb.WriteString(fmt.Sprintf("session: %s\n", built.Readiness.Clock.Session))
	sb.WriteString(fmt.Sprintf("reason: %s\n", reason))
	if len(built.ReasonCodes) > 0 {
		sb.WriteString(fmt.Sprintf("reason_codes: %s\n", strings.Join(built.ReasonCodes, ",")))
	}
	return sb.String(), nil
}

func mergeReasonCodes(groups ...[]string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, group := range groups {
		for _, code := range group {
			if _, ok := seen[code]; ok {
				continue
			}
			seen[code] = struct{}{}
			out = append(out, code)
		}
	}
	return out
}

func reopenPacket(p packet.Packet, path, sha string, maxRisk float64, cfg *config.Config, provider autodata.Provider, asOf time.Time) packet.RecommendationResult {
	if !asOf.IsZero() {
		r := packet.RecommendWithClock(p, path, sha, maxRisk, cfg, asOf)
		research := blockedRecommendation(r, "RESEARCH_ONLY")
		research.Score = r.Score
		research.MissingFields = r.MissingFields
		return research
	}
	wait := func(code string) packet.RecommendationResult {
		return blockedRecommendation(packet.RecommendationResult{Symbol: p.Symbol, PacketPath: path, PacketSHA256: sha, Timestamp: time.Now(), Validation: packet.Validate(p)}, code)
	}
	if p.Evidence == nil {
		return wait("MISSING_SESSION_EVIDENCE")
	}
	if provider == nil {
		return wait("MARKET_CLOCK_UNAVAILABLE")
	}
	clock, err := provider.MarketClock()
	if err != nil || clock == nil || clock.Timestamp.IsZero() {
		return wait("MARKET_CLOCK_UNAVAILABLE")
	}
	if !clock.IsOpen || !clock.Timestamp.Before(clock.NextClose) {
		return wait("WAIT_FOR_MARKET_OPEN")
	}
	return packet.RecommendWithClock(p, path, sha, maxRisk, cfg, clock.Timestamp)
}
