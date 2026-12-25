package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/packet"
	"github.com/davidmiguel22573/options-scout/internal/risk"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

func TestRecommendationExposureInputs(t *testing.T) {
	for _, cmd := range []string{"auto-recommend", "auto-watchlist", "recommend-packet"} {
		c, _, err := newRootCmd().Find([]string{cmd})
		if err != nil || c.Flags().Lookup("account-state") == nil || c.Flags().Lookup("ledger") == nil {
			t.Errorf("%s cannot load actual exposure", cmd)
		}
	}
}

func TestRecommendationExposurePolicy(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 7, 6, 16, 0, 0, 0, time.UTC)
	paths := exposurePaths{account: filepath.Join(dir, "account"), ledger: filepath.Join(dir, "ledger")}
	if err := os.WriteFile(paths.account, []byte(`{"mode":"paper_starting_state","explicit_paper":true,"as_of_date":"2026-07-06","capital_usd":50}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.ledger, []byte(`{"event_id":"f","position_id":"p","direction":"PUT","symbol":"PFE","timestamp":"2026-07-06T15:59:00Z","type":"FILL","risk_cents":1400}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config.SmallAccountProfile()
	rec := packet.RecommendationResult{Decision: strategies.DecisionPutDebitSpread, Spread: "test", MaxRisk: 12, AllInMaxRisk: 14.16, FeeBreakdown: &risk.FeeBreakdown{Known: true}}
	check := func(p exposurePaths, now time.Time, want string) {
		t.Helper()
		got := p.enforce(rec, cfg, now)
		if want == "" {
			if got.Decision != rec.Decision {
				t.Fatal(got.ReasonCodes)
			}
			return
		}
		if got.Decision != "WAIT" || !contains(got.ReasonCodes, want) || got.Spread != "" {
			t.Fatalf("want %s got %+v", want, got)
		}
	}
	check(exposurePaths{}, at, "ACCOUNT_STATE_MISSING")
	check(paths, at.AddDate(0, 0, 1), "ACCOUNT_STATE_STALE")
	cfg.Account.MaxRiskPerDay = 27
	check(paths, at, "DAILY_LIMIT_EXCEEDED")
	cfg.Account.MaxRiskPerDay = 50
	check(paths, at, "OPEN_RISK_LIMIT_EXCEEDED")
	cfg.Account.MaxOpenOptionRisk = 50
	check(paths, at, "MAX_OPEN_POSITIONS_EXCEEDED")
	cfg.Account.MaxOpenPositions = 2
	check(paths, at, "MAX_SAME_DIRECTION_EXCEEDED")
	rec.Decision = strategies.DecisionCallDebitSpread
	check(paths, at, "")
	rec.FeeBreakdown = nil
	check(paths, at, "UNKNOWN_COSTS")
}

func TestLegacyGrossOnlyCannotClearExposure(t *testing.T) {
	r := legacyDiagnostic(strategies.Recommendation{Symbol: "PFE", Decision: strategies.DecisionCallDebitSpread, MaxRisk: 12, LongContractID: "long"})
	if r.Decision != "WAIT" || r.WaitReason != "ALL_IN_EXPOSURE_UNVERIFIED" || r.LongContractID != "" {
		t.Fatal(r)
	}
}

func TestSavedPacketRequiresProviderOpenAndResearchIsWait(t *testing.T) {
	p := packet.Packet{Symbol: "PFE", Evidence: &packet.SessionEvidence{Regular: true}}
	cfg := config.Default()
	at := time.Date(2026, 7, 6, 16, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		provider autodata.Provider
		asOf     time.Time
		reason   string
	}{
		{nil, time.Time{}, "MARKET_CLOCK_UNAVAILABLE"},
		{localMockProvider{clock: &autodata.ClockInfo{Timestamp: at}}, time.Time{}, "WAIT_FOR_MARKET_OPEN"},
		{nil, at, "RESEARCH_ONLY"},
	} {
		r := reopenPacket(p, "", "", 15, cfg, tc.provider, tc.asOf)
		if r.Decision != "WAIT" || !contains(r.ReasonCodes, tc.reason) {
			t.Fatalf("%s: %+v", tc.reason, r)
		}
	}
}
