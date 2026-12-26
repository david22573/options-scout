package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/journal"
	"github.com/davidmiguel22573/options-scout/internal/marketdata"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
)

func TestEnvExampleExists(t *testing.T) {
	path := filepath.Join("..", "..", ".env.example")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf(".env.example missing: %v", err)
	}
}

func TestGitignoreExcludesDotEnv(t *testing.T) {
	path := filepath.Join("..", "..", ".gitignore")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{".env", ".env.*", "!.env.example"} {
		if !strings.Contains(content, want) {
			t.Fatalf(".gitignore missing %q", want)
		}
	}
}

func TestEnvCheckMasksCredentials(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Provider = "alpaca"
	cfg.Data.AlpacaAPIKey = "actual-key"
	cfg.Data.AlpacaAPISecret = "actual-secret"
	output := envCheckOutput(cfg)

	if strings.Contains(output, "actual-key") || strings.Contains(output, "actual-secret") {
		t.Fatalf("env-check leaked secret: %s", output)
	}
	for _, want := range []string{
		"ALPACA_API_KEY_ID: set",
		"ALPACA_API_SECRET_KEY: set",
		"ALPACA_STOCK_FEED: iex",
		"ALPACA_OPTIONS_FEED: indicative",
		"ALPACA_SIP_DELAY_MINUTES: 16",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("env-check missing %q in output:\n%s", want, output)
		}
	}
}

func TestAutoRecommendAppendsPaperJournalRowWithPacketSHA(t *testing.T) {
	tmp := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	rec, err := runAutoRecommendWithProvider(autodataTestProvider(), cfg, "QQQ", 50, 1, 7, false, true, "", exposurePaths{})
	if err != nil {
		t.Fatal(err)
	}
	if rec.PacketSHA256 == "" {
		t.Fatal("expected packet sha")
	}

	journalPath := filepath.Join("runs", "journal", "journal_"+time.Now().Format("2006")+".jsonl")
	entries, err := journal.LoadAll(journalPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("expected journal entry")
	}
	last := entries[len(entries)-1]
	if last.Mode != "paper" {
		t.Fatalf("mode = %q, want paper", last.Mode)
	}
	if last.PacketSHA256 == "" {
		t.Fatal("expected packet sha in journal entry")
	}
}

func TestAutoRecommendAfterHoursReturnsWaitForMarketOpen(t *testing.T) {
	tmp := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	provider := autodataTestProvider()
	now := time.Date(2026, 6, 25, 20, 30, 0, 0, time.UTC)
	provider.clock = &autodata.ClockInfo{
		Timestamp: now,
		IsOpen:    false,
		NextOpen:  now.Add(13 * time.Hour),
		NextClose: now.Add(-5 * time.Hour),
	}

	rec, err := runAutoRecommendWithProvider(provider, cfg, "QQQ", 50, 1, 7, false, true, "", exposurePaths{})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Decision != "WAIT" {
		t.Fatalf("decision = %s, want WAIT", rec.Decision)
	}
	if rec.WaitReason == "" || !strings.Contains(rec.WaitReason, "regular session") {
		t.Fatalf("wait reason = %q", rec.WaitReason)
	}
	if !contains(rec.ReasonCodes, "WAIT_FOR_MARKET_OPEN") {
		t.Fatalf("reason codes = %v", rec.ReasonCodes)
	}
}

func TestAutoRecommendRegularSessionStaleDataReturnsWait(t *testing.T) {
	tmp := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	provider := autodataTestProvider()
	now := time.Now()
	provider.quotes["QQQ"].Timestamp = now.Add(-30 * time.Minute)
	provider.quotes["SPY"].Timestamp = now.Add(-30 * time.Minute)
	provider.clock = &autodata.ClockInfo{
		Timestamp: now,
		IsOpen:    true,
		NextOpen:  now.Add(18 * time.Hour),
		NextClose: now.Add(2 * time.Hour),
	}

	rec, err := runAutoRecommendWithProvider(provider, cfg, "QQQ", 50, 1, 7, false, true, "", exposurePaths{})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Decision != "WAIT" {
		t.Fatalf("decision = %s, want WAIT", rec.Decision)
	}
	if !contains(rec.ReasonCodes, "STALE_DATA") {
		t.Fatalf("reason codes = %v", rec.ReasonCodes)
	}
}

func autodataTestProvider() localMockProvider {
	now := time.Now()
	expiration := now.Add(48 * time.Hour).Truncate(24 * time.Hour)
	return localMockProvider{
		quotes: map[string]*marketdata.Quote{
			"QQQ": {Symbol: "QQQ", Last: 500, Bid: 499.9, Ask: 500.1, Volume: 1000000, Timestamp: now},
			"SPY": {Symbol: "SPY", Last: 600, Bid: 599.9, Ask: 600.1, Volume: 1000000, Timestamp: now},
		},
		daily: []marketdata.Candle{
			{Time: now.AddDate(0, 0, -2), Open: 495, High: 499, Low: 492, Close: 498, Volume: 1000000},
			{Time: now.AddDate(0, 0, -1), Open: 498, High: 501, Low: 497, Close: 499, Volume: 1100000},
			{Time: now, Open: 499, High: 501, Low: 498, Close: 500, Volume: 1200000},
		},
		intraday: []marketdata.Candle{
			{Time: now.Add(-60 * time.Minute), Open: 499.0, High: 499.3, Low: 498.8, Close: 499.2, Volume: 10000},
			{Time: now.Add(-59 * time.Minute), Open: 499.2, High: 499.6, Low: 499.1, Close: 499.5, Volume: 11000},
			{Time: now.Add(-58 * time.Minute), Open: 499.5, High: 500.4, Low: 499.4, Close: 500.2, Volume: 12000},
			{Time: now.Add(-57 * time.Minute), Open: 500.2, High: 500.5, Low: 500.0, Close: 500.3, Volume: 11500},
		},
		chain: &optionsdata.Chain{
			Symbol:         "QQQ",
			UnderlyingLast: 500,
			Contracts: []optionsdata.Contract{
				{Symbol: "QQQCALL500", Expiration: expiration, Strike: 500, OptionType: "call", Bid: 2.20, Ask: 2.30, Mid: 2.25, Volume: 200, OpenInterest: 1200, DTE: 2},
				{Symbol: "QQQCALL501", Expiration: expiration, Strike: 501, OptionType: "call", Bid: 1.80, Ask: 1.90, Mid: 1.85, Volume: 190, OpenInterest: 1100, DTE: 2},
				{Symbol: "QQQPUT500", Expiration: expiration, Strike: 500, OptionType: "put", Bid: 2.30, Ask: 2.40, Mid: 2.35, Volume: 210, OpenInterest: 1250, DTE: 2},
				{Symbol: "QQQPUT499", Expiration: expiration, Strike: 499, OptionType: "put", Bid: 1.90, Ask: 2.00, Mid: 1.95, Volume: 205, OpenInterest: 1180, DTE: 2},
			},
		},
		clock: &autodata.ClockInfo{
			Timestamp: now,
			IsOpen:    true,
			NextClose: now.Add(2 * time.Hour),
			NextOpen:  now.Add(18 * time.Hour),
		},
	}
}

type localMockProvider struct {
	quotes   map[string]*marketdata.Quote
	daily    []marketdata.Candle
	intraday []marketdata.Candle
	chain    *optionsdata.Chain
	clock    *autodata.ClockInfo
}

func (m localMockProvider) Name() string { return "alpaca" }
func (m localMockProvider) Quote(symbol string) (*marketdata.Quote, error) {
	return m.quotes[strings.ToUpper(symbol)], nil
}
func (m localMockProvider) DailyCandles(symbol string, count int) ([]marketdata.Candle, error) {
	return m.daily, nil
}
func (m localMockProvider) IntradayCandles(symbol, resolution string, count int) ([]marketdata.Candle, error) {
	return m.intraday, nil
}
func (m localMockProvider) Chain(symbol string) (*optionsdata.Chain, error) {
	return m.chain, nil
}
func (m localMockProvider) MarketClock() (*autodata.ClockInfo, error) {
	return m.clock, nil
}

func contains(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func TestRecommendPacketNoJournalDoesNotCreateJournalFile(t *testing.T) {
	tmp := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}

	packetPath := filepath.Join(oldWD, "..", "..", "examples", "packets", "qqq_good_call_packet.json")
	cmd := newRootCmd()
	cmd.SetArgs([]string{
		"recommend-packet",
		"--packet", packetPath,
		"--max-risk", "50",
		"--no-journal",
	})

	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	journalPath := filepath.Join("runs", "journal", "journal_"+time.Now().Format("2006")+".jsonl")
	if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
		t.Fatalf("expected no journal file, stat err = %v", err)
	}
}

func TestAutoRecommendNoJournalDoesNotCreateJournalFile(t *testing.T) {
	tmp := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(oldWD) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	rec, err := runAutoRecommendWithProvider(autodataTestProvider(), cfg, "QQQ", 50, 1, 7, false, false, "", exposurePaths{})
	if err != nil {
		t.Fatal(err)
	}
	if rec.PacketSHA256 == "" {
		t.Fatal("expected packet sha")
	}

	journalPath := filepath.Join("runs", "journal", "journal_"+time.Now().Format("2006")+".jsonl")
	if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
		t.Fatalf("expected no journal file, stat err = %v", err)
	}
}

func TestAutoPlanUnknownSessionEmitsClockWait(t *testing.T) {
	ny, _ := time.LoadLocation("America/New_York")
	ts := time.Date(2026, 7, 7, 16, 5, 0, 0, ny)
	closeAt := time.Date(2026, 7, 7, 16, 0, 0, 0, ny)
	p := autodataTestProvider()
	// Stuck open flag after the regular close: session classifies UNKNOWN even
	// though quotes, 35 regular-session bars and a complete chain are present.
	p.clock = &autodata.ClockInfo{Timestamp: ts, IsOpen: true, NextClose: closeAt, NextOpen: closeAt.Add(17 * time.Hour)}
	for _, sym := range []string{"QQQ", "SPY"} {
		q := p.quotes[sym]
		q.Timestamp = ts.Add(-time.Minute)
		q.Last = 505
		p.quotes[sym] = q
	}
	p.daily = []marketdata.Candle{
		{Time: time.Date(2026, 7, 2, 0, 0, 0, 0, ny), Open: 497, High: 500, Low: 496, Close: 498, Volume: 1000000},
		{Time: time.Date(2026, 7, 6, 0, 0, 0, 0, ny), Open: 498, High: 502, Low: 497, Close: 500, Volume: 1100000},
		{Time: time.Date(2026, 7, 7, 0, 0, 0, 0, ny), Open: 501, High: 506, Low: 500, Close: 505, Volume: 1200000},
	}
	intra := make([]marketdata.Candle, 0, 35)
	for i := 0; i < 35; i++ {
		tm := time.Date(2026, 7, 7, 9, 30, 0, 0, ny).Add(time.Duration(i) * time.Minute)
		px := 500.0 + float64(i)*0.1
		intra = append(intra, marketdata.Candle{Time: tm, Open: px, High: px + 0.2, Low: px - 0.1, Close: px + 0.1, Volume: 10000})
	}
	p.intraday = intra
	exp := time.Date(2026, 7, 17, 0, 0, 0, 0, ny)
	for i := range p.chain.Contracts {
		p.chain.Contracts[i].Expiration = exp
		p.chain.Contracts[i].QuoteTimestamp = ts.Add(-time.Minute)
		p.chain.Contracts[i].VolumeDate = "2026-07-06"
		p.chain.Contracts[i].OpenInterestDate = "2026-07-06"
	}
	out, err := runAutoPlanWithProvider(p, config.Default(), "QQQ", 50, 1, 21)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "session: UNKNOWN") || !strings.Contains(out, "decision: WAIT_FOR_MARKET_OPEN") || !strings.Contains(out, "clock") {
		t.Fatalf("unknown session must emit a clock wait plan:\n%s", out)
	}
	if strings.Contains(out, "no clear night-before directional watch") || strings.Contains(out, "WATCH_CALL") || strings.Contains(out, "WATCH_PUT") || strings.Contains(out, "WATCH_BOTH") {
		t.Fatalf("unknown session must never emit a directional watch plan:\n%s", out)
	}
}
