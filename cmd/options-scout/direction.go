package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/davidmiguel22573/options-scout/internal/direction"
)

func directionResearchCmd() *cobra.Command {
	var (
		archiveDir   string
		outPath      string
		protocolPath string
		jsonOut      bool
	)
	cmd := &cobra.Command{
		Use:   "direction-research",
		Short: "Run pre-registered underlying directional walk-forward research (Phase C)",
		RunE: func(cmd *cobra.Command, args []string) error {
			if archiveDir == "" {
				archiveDir = "data/research"
			}
			archiveFile := archiveDir
			if st, err := os.Stat(archiveDir); err == nil && st.IsDir() {
				archiveFile = filepath.Join(archiveDir, "daily_bars.json")
			}
			arch, err := direction.LoadArchive(archiveFile)
			if err != nil {
				return err
			}
			protocolHash := ""
			if protocolPath != "" {
				if data, err := os.ReadFile(protocolPath); err == nil {
					sum := sha256.Sum256(data)
					protocolHash = hex.EncodeToString(sum[:])
				}
			}
			rep, err := direction.Evaluate(arch, direction.DefaultOptions(), protocolHash)
			if err != nil {
				return err
			}
			encoded, err := json.MarshalIndent(rep, "", "  ")
			if err != nil {
				return err
			}
			encoded = append(encoded, '\n')
			if outPath != "" && outPath != "-" {
				if dir := filepath.Dir(outPath); dir != "" && dir != "." {
					if err := os.MkdirAll(dir, 0o755); err != nil {
						return err
					}
				}
				if err := os.WriteFile(outPath, encoded, 0o644); err != nil {
					return err
				}
			}
			if jsonOut {
				fmt.Fprint(cmd.OutOrStdout(), string(encoded))
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "direction research complete | protocol_sha256=%s\n", protocolHash)
			for _, hr := range rep.Horizons {
				fmt.Fprintf(cmd.OutOrStdout(), "h=%d samples=%d dev=%d holdout=%d holdout_start=%s folds=%d\n",
					hr.Horizon, hr.SampleCount, hr.DevelopmentSamples, hr.HoldoutSamples, hr.HoldoutStartDate, hr.WalkForwardFolds)
				for _, mr := range hr.Models {
					fmt.Fprintf(cmd.OutOrStdout(), "  %-32s OOS Brier=%.4f skill=%+.4f (CI %.4f..%.4f, p=%.4g) | Holdout Brier=%.4f skill=%+.4f\n",
						mr.Model, mr.WalkForward.BrierScore, mr.WalkForward.BrierSkill,
						mr.WalkForward.ClusterBrierDiff.CI95Low, mr.WalkForward.ClusterBrierDiff.CI95High,
						mr.WalkForward.ClusterBrierDiff.PValue, mr.Holdout.BrierScore, mr.Holdout.BrierSkill)
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "research candidates: %v\n", rep.ResearchCandidates)
			if outPath != "" && outPath != "-" {
				fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\n", outPath)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&archiveDir, "archive-dir", "data/research", "Directory containing daily_bars.json (or direct JSON file path)")
	cmd.Flags().StringVar(&outPath, "out", "docs/directional_research_results.json", "Output JSON report path ('-' or '' for none)")
	cmd.Flags().StringVar(&protocolPath, "protocol", "docs/DIRECTIONAL_RESEARCH_PROTOCOL.md", "Frozen protocol file whose SHA-256 is recorded")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Print full JSON report to stdout")
	return cmd
}
