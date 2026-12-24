package main

import (
	"encoding/json"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/feasibility"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/spf13/cobra"
)

func feasibilityCmd() *cobra.Command {
	return &cobra.Command{Use: "feasibility", Short: "Offline synthetic small-account mechanical sensitivity (WAIT)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			rp := replay.NewReplayProvider("examples/replay/pfe_small_account", time.Time{})
			ch, err := rp.Chain("PFE")
			if err != nil {
				return err
			}
			result, err := feasibility.Calculate(ch)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		}}
}
