package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/davidmiguel22573/options-scout/internal/marketcalendar"
)

func calendarCmd() *cobra.Command {
	var (
		startRaw string
		endRaw   string
		cache    string
		refresh  bool
		jsonOut  bool
	)
	cmd := &cobra.Command{
		Use:   "calendar",
		Short: "Cache or replay the official Alpaca trading calendar (/v2/calendar)",
		RunE: func(cmd *cobra.Command, args []string) error {
			now := time.Now().In(marketcalendar.ExchangeLocation())
			start := strings.TrimSpace(startRaw)
			end := strings.TrimSpace(endRaw)
			if start == "" {
				start = fmt.Sprintf("%d-01-01", now.Year())
			}
			if end == "" {
				end = fmt.Sprintf("%d-12-31", now.Year())
			}
			if cache == "" {
				cache = "data/calendar/alpaca_calendar.json"
			}
			var frame *marketcalendar.Frame
			var err error
			if !refresh {
				frame, err = marketcalendar.LoadFrame(cache)
				if err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			if frame == nil {
				cfg := loadCfg("")
				base := os.Getenv("ALPACA_TRADING_BASE_URL")
				if base == "" {
					base = marketcalendar.DefaultBaseURL
				}
				client := &marketcalendar.AlpacaClient{
					APIKey:    cfg.Data.AlpacaAPIKey,
					APISecret: cfg.Data.AlpacaAPISecret,
					BaseURL:   base,
					NowFn:     time.Now,
				}
				if client.APIKey == "" || client.APISecret == "" {
					return fmt.Errorf("calendar cache %s not found and Alpaca credentials are missing; cannot call /v2/calendar", cache)
				}
				ctx, cancel := context.WithTimeout(cmd.Context(), 60*time.Second)
				defer cancel()
				frame, err = client.FetchAndCache(ctx, cache, start, end)
				if err != nil {
					return err
				}
			}
			if jsonOut {
				b, err := json.MarshalIndent(frame, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(b))
				return nil
			}
			early := 0
			for _, s := range frame.Sessions {
				if s.EarlyClose {
					early++
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "calendar sessions: %d | early_closes: %d | timezone: %s\ncache: %s\nsource: %s\nfetched_at: %s\n",
				len(frame.Sessions), early, frame.Timezone, cache, frame.Source, frame.FetchedAt.Format(time.RFC3339))
			return nil
		},
	}
	cmd.Flags().StringVar(&startRaw, "start", "", "Calendar start date YYYY-MM-DD (default current year start)")
	cmd.Flags().StringVar(&endRaw, "end", "", "Calendar end date YYYY-MM-DD (default current year end)")
	cmd.Flags().StringVar(&cache, "cache", "", "Calendar cache file path (default data/calendar/alpaca_calendar.json)")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Force a read-only /v2/calendar fetch even when cache exists")
	cmd.Flags().BoolVar(&jsonOut, "json", false, "Emit cached/fetched calendar JSON")
	return cmd
}
