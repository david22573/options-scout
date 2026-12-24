package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/marketcalendar"
	"github.com/davidmiguel22573/options-scout/internal/observe"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/spf13/cobra"
)

func observeCmd() *cobra.Command {
	var o observe.Options
	var watchlistPath, symbols, cache, fixture string
	var live bool
	cmd := &cobra.Command{Use: "observe", Short: "Bounded research observations from replay or the Alpaca data host", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if strings.TrimSpace(watchlistPath) != "" && cmd.Flags().Changed("symbols") {
				return fmt.Errorf("--watchlist and --symbols are mutually exclusive")
			}
			var resolvedSymbols []string
			if strings.TrimSpace(watchlistPath) != "" {
				wl, err := config.LoadWatchlist(strings.TrimSpace(watchlistPath))
				if err != nil {
					return err
				}
				resolvedSymbols = wl.Symbols
			} else {
				resolvedSymbols = config.ParseSymbolCSV(symbols)
			}
			if len(resolvedSymbols) == 0 {
				return fmt.Errorf("specify --watchlist or --symbols")
			}
			if live && fixture != "" || !live && fixture == "" && !o.DryRun {
				return fmt.Errorf("choose --replay-dir or explicit --live")
			}
			frame, err := marketcalendar.LoadFrame(cache)
			if err != nil {
				return err
			}
			o.Calendar = frame
			o.Symbols = resolvedSymbols
			if fixture != "" {
				rp := replay.NewReplayProvider(fixture, time.Time{})
				clock, err := rp.MarketClock()
				if err != nil {
					return err
				}
				if clock.Timestamp.IsZero() {
					return fmt.Errorf("missing replay timestamp")
				}
				o.Now = func() time.Time { return clock.Timestamp }
				o.Source = observe.Replay{ReplayProvider: rp}
				o.StockFeed, o.OptionsFeed = "fixture", "fixture"
			} else {
				cfg, err := config.Load("configs/config.yaml")
				if err != nil {
					return err
				}
				if !o.DryRun && (cfg.Data.AlpacaAPIKey == "" || cfg.Data.AlpacaAPISecret == "") {
					return autodata.ErrMissingAlpacaCredentials
				}
				if o.OptionsFeed != "indicative" && o.OptionsFeed != "opra" {
					return fmt.Errorf("expected indicative or opra")
				}
				cfg.Data.OptionsFeed = o.OptionsFeed
				o.StockFeed = cfg.Data.AlpacaFeed
				if o.StockFeed == "" {
					o.StockFeed = "iex"
				}
				client := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
				o.Source = autodata.NewAlpacaProviderWithOptions(cfg.Data, autodata.AlpacaOptions{HTTPClient: client, MaxPages: 5})
			}
			result, err := observe.Run(cmd.Context(), o)
			if err != nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		}}
	f := cmd.Flags()
	f.StringVar(&watchlistPath, "watchlist", "", "Path to watchlist YAML")
	f.StringVar(&symbols, "symbols", "SPY,QQQ,IWM,F,PFE,SOFI,NU,T,BAC,INTC", "Comma-separated underlyings")
	f.StringVar(&cache, "calendar", "data/calendar/alpaca_calendar.json", "Offline session cache")
	f.StringVar(&fixture, "replay-dir", "", "Single offline replay snapshot with clock.json")
	f.BoolVar(&live, "live", false, "Read Alpaca market data only")
	f.StringVar(&o.OptionsFeed, "feed", "indicative", "Explicit live options feed (indicative or opra)")
	f.StringVar(&o.MetadataDir, "metadata-dir", "", "Optional local same-session contract metadata directory")
	f.StringVar(&o.Dir, "out-dir", "data/observations", "Dedicated pilot archive")
	f.BoolVar(&o.DryRun, "dry-run", false, "Plan current session slot without requests or writes")
	f.DurationVar(&o.Interval, "interval", 30*time.Minute, "Session-relative interval (at least 1m)")
	f.DurationVar(&o.Duration, "max-duration", 2*time.Minute, "Overall time budget")
	f.IntVar(&o.MaxObservations, "max-observations", 10, "Maximum new symbol snapshots")
	f.Int64Var(&o.MaxBytes, "max-storage-bytes", observe.PilotBytes, "Cumulative archive cap, at most 100 MB")
	return cmd
}
