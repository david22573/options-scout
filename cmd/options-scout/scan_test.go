package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/journal"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/report"
	"github.com/davidmiguel22573/options-scout/internal/risk"
	"github.com/davidmiguel22573/options-scout/internal/scan"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

func TestScanCLIOfflinePFEJSONAndProfileCapProtection(t *testing.T) {
	wlPath := filepath.Join("..", "..", "configs", "watchlists", "pfe_fixture.yaml")
	replayDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{
		"scan",
		"--watchlist", wlPath,
		"--profile", "small-account",
		"--as-of", "2026-07-06T10:30:00-04:00",
		"--replay-dir", replayDir,
		"--direction", "both",
		"--top", "5",
		"--json",
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("scan failed: %v", err)
	}

	var rep scan.ScanReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid scan JSON: %v\noutput=%s", err, out.String())
	}
	// 4 valid-width pairs enumerated: 25.50P/25P ($0.16), 25P/24.50P ($0.12), 25.50P/24.50P ($0.26), 26.50C/27C ($0.17 conservative / $0.14 mid).
	if rep.Decision != "WAIT" || rep.Counts.CandidatesEvaluated != 4 || rep.Counts.ResearchOnly != 1 || rep.Counts.Qualified != 0 || rep.Counts.Rejected != 3 {
		t.Fatalf("unexpected scan summary: decision=%s counts=%+v", rep.Decision, rep.Counts)
	}
	if !rep.Coverage.Complete {
		t.Fatalf("expected complete coverage, got %+v", rep.Coverage)
	}

	// Ensure --max-risk cannot raise active profile cap.
	var errOut bytes.Buffer
	badCmd := newRootCmd()
	badCmd.SetOut(&errOut)
	badCmd.SetErr(&errOut)
	badCmd.SetArgs([]string{
		"scan",
		"--watchlist", wlPath,
		"--profile", "small-account",
		"--replay-dir", replayDir,
		"--max-risk", "150",
		"--json",
	})
	if err := badCmd.Execute(); err == nil || !strings.Contains(err.Error(), "cannot raise") {
		t.Fatalf("expected error preventing --max-risk from raising profile cap, got %v", err)
	}
}

func TestEvalForecastCLIMissingDataReturnsWaitWithNullMetrics(t *testing.T) {
	replayDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"eval-forecast", "--archive-dir", replayDir, "--json"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("eval-forecast failed: %v", err)
	}
	if !strings.Contains(out.String(), `"decision": "WAIT"`) || !strings.Contains(out.String(), `"unverified_metrics_null": true`) {
		t.Fatalf("unexpected eval-forecast output: %s", out.String())
	}
}

func TestCollectCLIOfflineSnapshotCapture(t *testing.T) {
	wlPath := filepath.Join("..", "..", "configs", "watchlists", "pfe_fixture.yaml")
	replayDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	outDir := filepath.Join(t.TempDir(), "captured")

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{
		"collect",
		"--watchlist", wlPath,
		"--replay-dir", replayDir,
		"--as-of", "2026-07-06T10:30:00-04:00",
		"--out-dir", outDir,
	})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("collect failed: %v", err)
	}

	for _, rel := range []string{
		"manifest.json",
		"clock.json",
		filepath.Join("underlying", "PFE.json"),
		filepath.Join("chains", "PFE.json"),
	} {
		p := filepath.Join(outDir, rel)
		if info, err := os.Stat(p); err != nil || info.Size() == 0 {
			t.Fatalf("expected non-empty collected file %s (err=%v)", p, err)
		}
	}

	// Verify captured archive is directly replayable offline.
	rp := replay.NewReplayProvider(outDir, time.Date(2026, 7, 6, 14, 30, 0, 0, time.UTC))
	ch, err := rp.Chain("PFE")
	if err != nil || len(ch.Contracts) == 0 {
		t.Fatalf("captured chain not replayable: err=%v len=%d", err, len(ch.Contracts))
	}
}

func TestStrikePrecisionThroughJSONCLIMarkdownAndJournal(t *testing.T) {
	tmp := t.TempDir()
	exp := time.Date(2026, 7, 17, 0, 0, 0, 0, time.UTC)

	putRec := strategies.Recommendation{
		Symbol:          "PFE",
		Decision:        strategies.DecisionPutDebitSpread,
		Setup:           "PUT_DEBIT_SPREAD",
		Underlying:      25.40,
		Expiration:      exp,
		LongContractID:  "PFE260717P00025500",
		ShortContractID: "PFE260717P00025000",
		LongStrike:      25.50,
		ShortStrike:     25.00,
		Debit:           0.16,
		MaxRisk:         16.00,
		MaxProfit:       34.00,
		Breakeven:       25.34,
		TakeProfitPct:   [2]float64{0.30, 0.70},
		StopLossPct:     [2]float64{0.25, 0.40},
	}
	callRec := strategies.Recommendation{
		Symbol:          "XYZ",
		Decision:        strategies.DecisionCallDebitSpread,
		Setup:           "CALL_DEBIT_SPREAD",
		Underlying:      25.30,
		Expiration:      exp,
		LongContractID:  "XYZ260717C00025250",
		ShortContractID: "XYZ260717C00025750",
		LongStrike:      25.25,
		ShortStrike:     25.75,
		Debit:           0.15,
		MaxRisk:         15.00,
		MaxProfit:       35.00,
		Breakeven:       25.40,
		TakeProfitPct:   [2]float64{0.30, 0.70},
		StopLossPct:     [2]float64{0.25, 0.40},
	}

	// Markdown check (legacy heuristic banner + exact fractional strikes + contract IDs).
	putMD := report.RenderRecommendation(putRec)
	for _, want := range []string{"[LEGACY HEURISTIC]", "25.50", "25", "PFE260717P00025500", "PFE260717P00025000"} {
		if !strings.Contains(putMD, want) {
			t.Fatalf("put markdown missing %q:\n%s", want, putMD)
		}
	}
	callMD := report.RenderRecommendation(callRec)
	for _, want := range []string{"25.25", "25.75", "XYZ260717C00025250", "XYZ260717C00025750"} {
		if !strings.Contains(callMD, want) {
			t.Fatalf("call markdown missing %q:\n%s", want, callMD)
		}
	}

	// Journal round-trip check in temp dir.
	jPath := filepath.Join(tmp, "journal_test.jsonl")
	putEntry := journal.FromRecommendation(putRec, "")
	callEntry := journal.FromRecommendation(callRec, "")
	if err := journal.Append(jPath, putEntry); err != nil {
		t.Fatal(err)
	}
	if err := journal.Append(jPath, callEntry); err != nil {
		t.Fatal(err)
	}
	loaded, err := journal.LoadAll(jPath)
	if err != nil || len(loaded) != 2 {
		t.Fatalf("journal load failed: err=%v len=%d", err, len(loaded))
	}
	if loaded[0].Spread != "25.50P/25P 2026-07-17" || loaded[0].LongContractID != "PFE260717P00025500" {
		t.Fatalf("put journal entry lost precision/id: %+v", loaded[0])
	}
	if loaded[1].Spread != "25.25C/25.75C 2026-07-17" || loaded[1].LongContractID != "XYZ260717C00025250" {
		t.Fatalf("call journal entry lost precision/id: %+v", loaded[1])
	}

	// Scan JSON & Markdown check on PFE fixture.
	wlPath := filepath.Join("..", "..", "configs", "watchlists", "pfe_fixture.yaml")
	replayDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	var jsonBuf bytes.Buffer
	jCmd := newRootCmd()
	jCmd.SetOut(&jsonBuf)
	jCmd.SetArgs([]string{
		"scan", "--watchlist", wlPath, "--profile", "small-account",
		"--as-of", "2026-07-06T10:30:00-04:00", "--replay-dir", replayDir, "--json",
	})
	if err := jCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(jsonBuf.String(), `"spread_label": "25.50P/25P 2026-07-17"`) {
		t.Fatalf("scan JSON lost exact 25.50P/25P label:\n%s", jsonBuf.String())
	}
	if !strings.Contains(jsonBuf.String(), `"qualified": []`) {
		t.Fatalf("expected non-null empty qualified slice in JSON:\n%s", jsonBuf.String())
	}
	if !strings.Contains(jsonBuf.String(), `"packet_sha256":`) {
		t.Fatalf("expected packet_sha256 in scan coverage JSON:\n%s", jsonBuf.String())
	}
}

func TestScanRejectsMissingOrStaleAccountState(t *testing.T) {
	replayDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	ny, _ := time.LoadLocation("America/New_York")
	asOf := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)
	rp := replay.NewReplayProvider(replayDir, asOf)
	cfg, meta, err := config.ResolveEffectiveConfig(config.Default(), "small-account", 0)
	if err != nil {
		t.Fatal(err)
	}

	// Missing account state -> WAIT, ACCOUNT_STATE_MISSING, 0 research_only/qualified.
	missingRep, err := scan.Run(context.Background(), scan.Options{
		Symbols:      []string{"PFE"},
		Provider:     rp,
		Cfg:          cfg,
		ProfileMeta:  meta,
		AsOf:         asOf,
		StrictQuotes: true,
		AccountState: nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if missingRep.Decision != strategies.DecisionWait || missingRep.Exposure.ReasonCode != "ACCOUNT_STATE_MISSING" || missingRep.Counts.ResearchOnly != 0 || missingRep.Counts.Qualified != 0 {
		t.Fatalf("missing account state must block: decision=%s exposure=%+v counts=%+v", missingRep.Decision, missingRep.Exposure, missingRep.Counts)
	}

	// Stale account state -> WAIT, ACCOUNT_STATE_STALE, 0 research_only/qualified.
	staleRep, err := scan.Run(context.Background(), scan.Options{
		Symbols:      []string{"PFE"},
		Provider:     rp,
		Cfg:          cfg,
		ProfileMeta:  meta,
		AsOf:         asOf,
		StrictQuotes: true,
		AccountState: &risk.AccountState{
			Mode:          "paper_starting_state",
			AsOfDate:      "2026-07-01",
			UpdatedAt:     asOf.Add(-96 * time.Hour),
			CapitalUSD:    50,
			ExplicitPaper: true,
			MaxStaleHours: 24,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if staleRep.Decision != strategies.DecisionWait || staleRep.Exposure.ReasonCode != "ACCOUNT_STATE_STALE" || staleRep.Counts.ResearchOnly != 0 || staleRep.Counts.Qualified != 0 {
		t.Fatalf("stale account state must block: decision=%s exposure=%+v counts=%+v", staleRep.Decision, staleRep.Exposure, staleRep.Counts)
	}
}

func TestScanRejectsUnreadableExposureInputs(t *testing.T) {
	for _, name := range []string{"explicit missing", "corrupt default ledger", "corrupt default account"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			args := []string{"scan", "--replay-dir", dir, "--symbols", "PFE", "--json", "--profile", "small-account", "--shortlist"}
			ledger := filepath.Join(dir, "exposure_ledger.jsonl")
			switch name {
			case "explicit missing":
				args = append(args, "--ledger", ledger)
			case "corrupt default ledger":
				if err := os.WriteFile(ledger, []byte("{\"event_id\":\"filled\"}\n{bad\n"), 0600); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.WriteFile(filepath.Join(dir, "account_state.json"), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var out bytes.Buffer
			cmd := newRootCmd()
			cmd.SetOut(&out)
			cmd.SetErr(&out)
			cmd.SetArgs(args)
			if err := cmd.Execute(); err == nil {
				t.Fatal("exposure input error ignored")
			}
		})
	}
}
