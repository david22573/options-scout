package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWatchlistAndSymbolsMutualExclusionAcrossCommands(t *testing.T) {
	wlPath := filepath.Join("..", "..", "configs", "watchlists", "pfe_fixture.yaml")
	replayDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	outDir := filepath.Join(t.TempDir(), "collect_out")

	cases := []struct {
		name string
		args []string
	}{
		{"scan", []string{"scan", "--watchlist", wlPath, "--symbols", "PFE", "--replay-dir", replayDir}},
		{"collect", []string{"collect", "--watchlist", wlPath, "--symbols", "PFE", "--replay-dir", replayDir, "--out-dir", outDir}},
		{"morning-ready", []string{"morning-ready", "--watchlist", wlPath, "--symbols", "PFE"}},
		{"observe", []string{"observe", "--watchlist", wlPath, "--symbols", "PFE", "--dry-run", "--replay-dir", replayDir}},
		{"earnings", []string{"earnings", "--watchlist", wlPath, "--symbols", "PFE"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			cmd := newRootCmd()
			cmd.SetOut(&buf)
			cmd.SetErr(&buf)
			cmd.SetArgs(tc.args)
			err := cmd.Execute()
			if err == nil || !strings.Contains(err.Error(), "--watchlist and --symbols are mutually exclusive") {
				t.Fatalf("%s: expected mutual-exclusion error, got %v", tc.name, err)
			}
		})
	}
}

func TestObserveAcceptsWatchlistWithDefaultSymbolsFlag(t *testing.T) {
	wlPath := filepath.Join("..", "..", "configs", "watchlists", "pfe_fixture.yaml")
	replayDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	// Always use a self-contained valid calendar frame so tests do not depend on
	// untracked runtime data under data/calendar/.
	calPath := filepath.Join(t.TempDir(), "cal.json")
	calJSON := `{"source":"test","fetched_at":"2026-07-06T00:00:00Z","timezone":"America/New_York","sessions":[{"date":"2026-07-06","open":"2026-07-06T09:30:00-04:00","close":"2026-07-06T16:00:00-04:00"}]}`
	if err := os.WriteFile(calPath, []byte(calJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{
		"observe",
		"--watchlist", wlPath,
		"--dry-run",
		"--replay-dir", replayDir,
		"--calendar", calPath,
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("observe --watchlist failed: %v\noutput=%s", err, out.String())
	}
}

func TestEarningsCLIStructuredWatchlistAndCacheHit(t *testing.T) {
	t.Setenv("FINNHUB_API_KEY", "")
	tmp := t.TempDir()

	wlPath := filepath.Join(tmp, "wl.yaml")
	wlYAML := `symbols:
  - symbol: SPY
    asset_class: etf
    earnings_exempt: true
  - symbol: AAPL
    asset_class: equity
  - symbol: PFE
    asset_class: equity
`
	if err := os.WriteFile(wlPath, []byte(wlYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	// Pre-seed fresh cache entry for AAPL only (PFE missing -> UNAVAILABLE with empty token).
	cachePath := filepath.Join(tmp, "earnings_cache.json")
	cacheJSON := `{
  "version": 1,
  "source": "finnhub",
  "entries": {
    "AAPL": {
      "fetched_at": "2026-07-06T14:00:00Z",
      "coverage": {
        "symbol": "AAPL",
        "as_of": "2026-07-06T14:00:00Z",
        "source": "finnhub",
        "known": true,
        "unavailable": false,
        "next_earnings_date": "2026-07-30",
        "earnings_soon": false
      }
    }
  }
}`
	if err := os.WriteFile(cachePath, []byte(cacheJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	// Use a generous TTL so fetched_at in 2026-07-06 is fresh relative to system clock, OR write fetched_at=now.
	nowStr := time.Now().UTC().Format(time.RFC3339)
	cacheJSON = strings.ReplaceAll(cacheJSON, "2026-07-06T14:00:00Z", nowStr)
	if err := os.WriteFile(cachePath, []byte(cacheJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{
		"earnings",
		"--watchlist", wlPath,
		"--cache", cachePath,
		"--ttl-minutes", "720",
		"--as-of", "2026-07-06T10:30:00-04:00",
		"--json",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("earnings command failed: %v", err)
	}

	var rep earningsReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid earnings JSON: %v\n%s", err, out.String())
	}
	if len(rep.Symbols) != 3 {
		t.Fatalf("len(Symbols) = %d, want 3", len(rep.Symbols))
	}
	if rep.Symbols[0].Symbol != "SPY" || rep.Symbols[0].Status != "EXEMPT" || !rep.Symbols[0].EarningsExempt || rep.Symbols[0].AssetClass != "etf" || rep.Symbols[0].EarningsExemptReason != "etf_asset_class" {
		t.Fatalf("SPY status wrong: %+v", rep.Symbols[0])
	}
	if rep.Symbols[1].Symbol != "AAPL" || rep.Symbols[1].Status != "KNOWN" || !rep.Symbols[1].Cached || rep.Symbols[1].NextEarningsDate != "2026-07-30" {
		t.Fatalf("AAPL status wrong: %+v", rep.Symbols[1])
	}
	if rep.Symbols[2].Symbol != "PFE" || rep.Symbols[2].Status != "UNAVAILABLE" || rep.Symbols[2].Cached || rep.Symbols[2].Reason != "FINNHUB_API_KEY_MISSING" {
		t.Fatalf("PFE status wrong: %+v", rep.Symbols[2])
	}

	// Human output check.
	var humanOut bytes.Buffer
	hCmd := newRootCmd()
	hCmd.SetOut(&humanOut)
	hCmd.SetArgs([]string{
		"earnings",
		"--watchlist", wlPath,
		"--cache", cachePath,
		"--ttl-minutes", "720",
	})
	if err := hCmd.Execute(); err != nil {
		t.Fatalf("earnings human output failed: %v", err)
	}
	for _, want := range []string{"SPY\tEXEMPT", "AAPL\tKNOWN", "PFE\tUNAVAILABLE"} {
		if !strings.Contains(humanOut.String(), want) {
			t.Fatalf("human output missing %q:\n%s", want, humanOut.String())
		}
	}
}

func TestScanCLIShortlistFlagOnIndicativeReplayFixture(t *testing.T) {
	srcDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	tmp := t.TempDir()
	// Copy fixture and mark contracts indicative.
	if err := filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(srcDir, path)
		dst := filepath.Join(tmp, rel)
		if info.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	}); err != nil {
		t.Fatal(err)
	}

	chainPath := filepath.Join(tmp, "chains", "PFE.json")
	rawChain, err := os.ReadFile(chainPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(rawChain, &doc); err != nil {
		t.Fatal(err)
	}
	doc["feed"] = "indicative"
	doc["requested_feed"] = "indicative"
	doc["returned_feed"] = "indicative"
	for _, item := range doc["contracts"].([]any) {
		m := item.(map[string]any)
		m["indicative"] = true
		m["quote_feed"] = "indicative"
		m["requested_feed"] = "indicative"
		m["quote_feed_provenance"] = "RETURNED"
	}
	encoded, _ := json.Marshal(doc)
	if err := os.WriteFile(chainPath, encoded, 0o600); err != nil {
		t.Fatal(err)
	}

	wlPath := filepath.Join("..", "..", "configs", "watchlists", "pfe_fixture.yaml")
	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{
		"scan",
		"--watchlist", wlPath,
		"--profile", "small-account",
		"--as-of", "2026-07-06T10:30:00-04:00",
		"--replay-dir", tmp,
		"--direction", "both",
		"--top", "5",
		"--shortlist",
		"--json",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("scan --shortlist failed: %v", err)
	}

	var parsed map[string]any
	if err := json.Unmarshal(out.Bytes(), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, out.String())
	}
	if parsed["decision"] != "WAIT" || parsed["shortlist_mode"] != true || parsed["stage"] != "STAGE1_SHORTLIST" || parsed["executable"] != false || parsed["live_ready"] != false {
		t.Fatalf("unexpected shortlist CLI JSON top-level: %+v", parsed)
	}
	sl, ok := parsed["shortlist"].([]any)
	if !ok || len(sl) != 1 {
		t.Fatalf("expected 1 shortlist item, got %+v", parsed["shortlist"])
	}
}
