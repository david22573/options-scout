package scan

import (
	"bytes"
	"context"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/risk"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

func TestScanPFESyntheticFixtureIsolatedCases(t *testing.T) {
	fixtureDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	ny, _ := time.LoadLocation("America/New_York")
	asOf := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)

	rp := replay.NewReplayProvider(fixtureDir, asOf)
	acctState, err := rp.AccountState()
	if err != nil || acctState == nil {
		t.Fatalf("expected account state, err=%v", err)
	}
	cfg, meta, err := config.ResolveEffectiveConfig(config.Default(), "small-account", 0)
	if err != nil {
		t.Fatal(err)
	}

	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     rp,
		Cfg:          cfg,
		ProfileMeta:  meta,
		AsOf:         asOf,
		Direction:    "both",
		Concurrency:  2,
		StrictQuotes: true,
		AccountState: acctState,
	})
	if err != nil {
		t.Fatal(err)
	}

	if rep.Decision != strategies.DecisionWait {
		t.Fatalf("overall decision = %s, want WAIT (forecast unverified)", rep.Decision)
	}
	if !rep.Coverage.Complete {
		t.Fatalf("expected complete coverage, got %+v", rep.Coverage)
	}
	if rep.Counts.Qualified != 0 {
		t.Fatalf("expected 0 qualified without validated forecast, got %d", rep.Counts.Qualified)
	}
	if rep.Counts.ResearchOnly != 1 {
		t.Fatalf("expected 1 research_only candidate ($0.12 put vertical), got %d (rejected=%d)", rep.Counts.ResearchOnly, rep.Counts.Rejected)
	}

	// Verify Case B: 25P/24.50P at $0.12 debit reaches research_only with null unverified forecast.
	b := rep.ResearchOnly[0]
	if b.LongContractID != "PFE260717P00025000" || b.ShortContractID != "PFE260717P00024500" {
		t.Fatalf("Case B wrong pair: %s / %s", b.LongContractID, b.ShortContractID)
	}
	if b.ConservativeEntryDebit != 0.12 || b.GrossMaxRiskUSD != 12.00 || b.AllInRiskUSD != 14.16 {
		t.Fatalf("Case B wrong math: debit=%.2f gross=%.2f allIn=%.2f", b.ConservativeEntryDebit, b.GrossMaxRiskUSD, b.AllInRiskUSD)
	}
	if b.Forecast.Validated || b.Forecast.ProbPositiveNetPnL != nil || b.Forecast.ExpectedNetPnLUSD != nil || b.Forecast.ExpectedNetReturnOnRisk != nil {
		t.Fatalf("Case B forecast metrics must be null/unverified: %+v", b.Forecast)
	}

	// Verify Case A: 25.50P/25P at $0.16 debit exact math and rejected before fees.
	var caseA, caseC *ScanCandidate
	for i := range rep.Rejected {
		c := &rep.Rejected[i]
		if c.LongContractID == "PFE260717P00025500" && c.ShortContractID == "PFE260717P00025000" {
			caseA = c
		}
		if c.LongContractID == "PFE260724C00026500" && c.ShortContractID == "PFE260724C00027000" {
			caseC = c
		}
	}
	if caseA == nil {
		t.Fatal("Case A (25.50P/25P) missing from rejected list")
	}
	if caseA.SpreadLabel != "25.50P/25P 2026-07-17" {
		t.Fatalf("Case A spread label = %q, want 25.50P/25P 2026-07-17", caseA.SpreadLabel)
	}
	if caseA.GrossMaxRiskUSD != 16.00 || caseA.GrossMaxProfitUSD != 34.00 || caseA.ExpiryBreakeven != 25.34 {
		t.Fatalf("Case A math wrong: risk=%.2f gain=%.2f be=%.2f", caseA.GrossMaxRiskUSD, caseA.GrossMaxProfitUSD, caseA.ExpiryBreakeven)
	}
	if !hasStr(caseA.ReasonCodes, "MAX_RISK_EXCEEDED_GROSS") {
		t.Fatalf("Case A must be rejected before fees with MAX_RISK_EXCEEDED_GROSS, got %v", caseA.ReasonCodes)
	}
	pnl2525, _, err := risk.ExpiryPayoff(caseA.LongStrike, caseA.ShortStrike, caseA.ConservativeEntryDebit, 25.25, false)
	if err != nil || pnl2525 != 9.00 {
		t.Fatalf("Case A expiry payoff at 25.25 = %.2f (err=%v), want 9.00", pnl2525, err)
	}

	// Verify Case C: midpoint $0.125 ($14.66 all-in <= $15) affordable even after fees, conservative $0.16 rejected before fees.
	if caseC == nil {
		t.Fatal("Case C (26.50C/27C) missing from rejected list")
	}
	if caseC.MidpointDebit != 0.125 || caseC.ConservativeEntryDebit != 0.16 || caseC.ConservativeExitCredit != 0.09 {
		t.Fatalf("Case C pricing wrong: mid=%.3f cons=%.2f exit=%.2f", caseC.MidpointDebit, caseC.ConservativeEntryDebit, caseC.ConservativeExitCredit)
	}
	if midAllIn := caseC.MidpointDebit*100 + caseC.TotalCostsUSD; midAllIn > 15.00 {
		t.Fatalf("Case C midpoint all-in %.2f must be <= $15.00", midAllIn)
	}
	if !hasStr(caseC.ReasonCodes, "MAX_RISK_EXCEEDED_GROSS") {
		t.Fatalf("Case C must be rejected with MAX_RISK_EXCEEDED_GROSS, got %v", caseC.ReasonCodes)
	}
}

func TestScanPermutationInvariance(t *testing.T) {
	srcDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	tmp := t.TempDir()
	ny, _ := time.LoadLocation("America/New_York")
	asOf := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)

	cfg, meta, err := config.ResolveEffectiveConfig(config.Default(), "small-account", 0)
	if err != nil {
		t.Fatal(err)
	}

	runOnce := func(dir string, syms []string) []byte {
		rp := replay.NewReplayProvider(dir, asOf)
		acctState, _ := rp.AccountState()
		rep, err := Run(context.Background(), Options{
			Symbols:      syms,
			Provider:     rp,
			Cfg:          cfg,
			ProfileMeta:  meta,
			AsOf:         asOf,
			Direction:    "both",
			Concurrency:  1,
			StrictQuotes: true,
			AccountState: acctState,
		})
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(rep)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	baseline := runOnce(srcDir, []string{"PFE"})

	// Copy fixture into temp dir and permute contract order 3 times.
	copyFixtureDir(t, srcDir, tmp)
	chainPath := filepath.Join(tmp, "chains", "PFE.json")
	rawChain, err := os.ReadFile(chainPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(rawChain, &doc); err != nil {
		t.Fatal(err)
	}
	contracts := doc["contracts"].([]any)
	rng := rand.New(rand.NewSource(42))
	for iter := 0; iter < 3; iter++ {
		rng.Shuffle(len(contracts), func(i, j int) { contracts[i], contracts[j] = contracts[j], contracts[i] })
		doc["contracts"] = contracts
		encoded, _ := json.Marshal(doc)
		if err := os.WriteFile(chainPath, encoded, 0644); err != nil {
			t.Fatal(err)
		}
		got := runOnce(tmp, []string{"PFE"})
		if !bytes.Equal(got, baseline) {
			t.Fatalf("permutation %d changed scan JSON output!\nbaseline=%s\ngot=%s", iter, baseline, got)
		}
	}
}

func TestScanDisclosesPartialCoverage(t *testing.T) {
	srcDir := filepath.Join("..", "..", "examples", "replay", "pfe_small_account")
	tmp := t.TempDir()
	copyFixtureDir(t, srcDir, tmp)
	ny, _ := time.LoadLocation("America/New_York")
	asOf := time.Date(2026, 7, 6, 10, 30, 0, 0, ny)

	chainPath := filepath.Join(tmp, "chains", "PFE.json")
	rawChain, _ := os.ReadFile(chainPath)
	var doc map[string]any
	_ = json.Unmarshal(rawChain, &doc)
	doc["partial"] = true
	doc["partial_reason"] = "REPEATED_PAGE_TOKEN"
	doc["coverage_status"] = "PARTIAL"
	encoded, _ := json.Marshal(doc)
	_ = os.WriteFile(chainPath, encoded, 0644)

	rp := replay.NewReplayProvider(tmp, asOf)
	acctState, _ := rp.AccountState()
	cfg, meta, _ := config.ResolveEffectiveConfig(config.Default(), "small-account", 0)
	rep, err := Run(context.Background(), Options{
		Symbols:      []string{"PFE"},
		Provider:     rp,
		Cfg:          cfg,
		ProfileMeta:  meta,
		AsOf:         asOf,
		StrictQuotes: true,
		AccountState: acctState,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Coverage.Complete || rep.Counts.ResearchOnly != 0 || rep.Counts.Qualified != 0 {
		t.Fatalf("partial chain must disclose incomplete coverage and block promotion: cov=%+v counts=%+v", rep.Coverage, rep.Counts)
	}
}

func copyFixtureDir(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func hasStr(items []string, target string) bool {
	for _, s := range items {
		if s == target {
			return true
		}
	}
	return false
}
