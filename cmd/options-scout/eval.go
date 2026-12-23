package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/report"
	"github.com/davidmiguel22573/options-scout/internal/research"
)

func evalForecastCmd() *cobra.Command {
	var (
		archiveDir string
		jsonOut    bool
		outPath    string
	)

	cmd := &cobra.Command{
		Use:   "eval-forecast",
		Short: "Run purged walk-forward forecast research evaluation on a replay archive",
		RunE: func(cmd *cobra.Command, args []string) error {
			var observations []research.TradeObservation
			var extraGaps []string

			if strings.TrimSpace(archiveDir) != "" {
				obsPath := filepath.Join(archiveDir, "observations.jsonl")
				data, err := os.ReadFile(obsPath)
				if err != nil {
					if os.IsNotExist(err) {
						extraGaps = append(extraGaps, fmt.Sprintf("No %s found in archive — historical option chains with paired exit quotes are required before forecast validation.", obsPath))
					} else {
						return fmt.Errorf("eval-forecast: read %s: %w", obsPath, err)
					}
				} else {
					rp := replay.NewReplayProvider(archiveDir, time.Time{})
					for i, line := range strings.Split(string(data), "\n") {
						line = strings.TrimSpace(line)
						if line == "" {
							continue
						}
						var obs research.TradeObservation
						if err := json.Unmarshal([]byte(line), &obs); err != nil {
							return fmt.Errorf("eval-forecast: parse %s line %d: %w", obsPath, i+1, err)
						}
						// Attach exit_quotes/<OBS_ID>.json, <SYMBOL>_<EXIT_DATE>.json, or <SYMBOL>.json if not inline.
						if obs.ExitQuotes == nil {
							if eq, eqErr := rp.LoadExitQuotesFor(obs.ObservationID, obs.Symbol, obs.ExitDate); eqErr == nil && eq != nil {
								obs.ExitQuotes = eq
							}
						}
						observations = append(observations, obs)
					}
				}
			} else {
				extraGaps = append(extraGaps, "No --archive-dir supplied; defaulting to WAIT with unverified null metrics.")
			}

			rep := research.RunPurgedWalkForward(observations, research.DefaultEvalConfig())
			rep.DataGaps = append(extraGaps, rep.DataGaps...)

			var rendered string
			if jsonOut {
				b, err := json.MarshalIndent(rep, "", "  ")
				if err != nil {
					return err
				}
				rendered = string(b) + "\n"
			} else {
				var sb strings.Builder
				sb.WriteString("# Options Scout — Forecast Research Evaluation\n\n")
				sb.WriteString(fmt.Sprintf("- **Fixed exit rule:** `%s` (%d session(s) before expiry at `%s %s`)\n",
					rep.ExitRule.Name, rep.ExitRule.SessionsBeforeExpiry, rep.ExitRule.ExchangeLocalTime, rep.ExitRule.Timezone))
				sb.WriteString(fmt.Sprintf("- **Decision:** `%s` | **Qualified:** `%t` | **Unverified metrics null:** `%t`\n",
					rep.Decision, rep.Qualified, rep.UnverifiedMetricsNull))
				sb.WriteString(fmt.Sprintf("- **Sample:** %d total | %d with exit quotes | %d missing exit quotes | %d synthetic | %d unique dates | %d purged\n",
					rep.SampleSize, rep.EvaluatedWithExitQuotes, rep.MissingExitQuotes, rep.SyntheticObservations, rep.UniqueTradeDates, rep.PurgedObservations))
				if len(rep.DataGaps) > 0 {
					sb.WriteString("\n## Data Gaps\n\n")
					for _, g := range rep.DataGaps {
						sb.WriteString(fmt.Sprintf("- %s\n", g))
					}
				}
				rendered = sb.String()
			}
			fmt.Fprint(cmd.OutOrStdout(), rendered)

			if strings.TrimSpace(outPath) != "" {
				if jsonOut {
					if err := report.WriteJSON(outPath, rep); err != nil {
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

	cmd.Flags().StringVar(&archiveDir, "archive-dir", "", "Path to historical replay archive containing observations.jsonl and exit_quotes/")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit JSON output")
	cmd.Flags().StringVar(&outPath, "out", "", "Optional output path")
	return cmd
}
