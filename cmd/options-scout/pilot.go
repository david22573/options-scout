package main

import (
	"encoding/json"
	"os"

	"github.com/davidmiguel22573/options-scout/internal/observe"
	"github.com/spf13/cobra"
)

func pilotReportCmd() *cobra.Command {
	var synthetic bool
	var causes string
	cmd := &cobra.Command{Use: "pilot-report ARCHIVE", Short: "Offline Phase 5A indicative archive diagnostics (WAIT)", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var notes map[string]string
			if causes != "" {
				b, err := os.ReadFile(causes)
				if err != nil {
					return err
				}
				if err = json.Unmarshal(b, &notes); err != nil {
					return err
				}
			}
			report, err := observe.PilotReportFor(args[0], synthetic, notes)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(report)
		}}
	cmd.Flags().BoolVar(&synthetic, "synthetic", false, "Analyze only the synthetic rehearsal stream")
	cmd.Flags().StringVar(&causes, "gap-causes", "", "Optional JSON mapping missing YYYY-MM-DD/SYMBOL/HH:MM ET slots to documented causes")
	return cmd
}
