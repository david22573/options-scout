package config

import (
	"strings"
	"testing"
)

func TestSmallAccountProfileStrictAndFlagCannotRaiseCap(t *testing.T) {
	base := Default() // $150/trade
	eff, meta, err := ResolveEffectiveConfig(base, "small-account", 0)
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil || meta.Name != "small-account" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if eff.Account.MaxRiskPerTrade != 15 || eff.Account.MaxRiskPerDay != 15 || eff.Account.MaxOpenOptionRisk != 15 {
		t.Fatalf("expected $15 caps, got trade=%.2f day=%.2f open=%.2f", eff.Account.MaxRiskPerTrade, eff.Account.MaxRiskPerDay, eff.Account.MaxOpenOptionRisk)
	}
	if eff.Account.MaxOpenPositions != 1 || eff.Filters.MinDTEDebit != 7 || eff.Filters.MaxDTEDebit != 21 || eff.Filters.MaxBidAskSpreadPct != 0.10 {
		t.Fatalf("unexpected profile filters: acct=%+v filters=%+v", eff.Account, eff.Filters)
	}

	// Flag attempting to raise cap above $15 MUST fail explicitly.
	if _, _, err := ResolveEffectiveConfig(base, "small-account", 50); err == nil || !strings.Contains(err.Error(), "cannot raise") {
		t.Fatalf("expected error preventing flag from raising profile cap, got %v", err)
	}

	// Flag tightening cap below $15 MUST succeed.
	tight, _, err := ResolveEffectiveConfig(base, "small-account", 10)
	if err != nil {
		t.Fatal(err)
	}
	if tight.Account.MaxRiskPerTrade != 10 {
		t.Fatalf("expected tightened cap $10, got %.2f", tight.Account.MaxRiskPerTrade)
	}
}

func TestSmallAccountProfileYAMLFileLoadsAndEnforcesCaps(t *testing.T) {
	base := Default()
	eff, meta, err := ResolveEffectiveConfig(base, "../../configs/profiles/small_account_50.yaml", 0)
	if err != nil {
		t.Fatal(err)
	}
	if meta == nil || meta.Name != "small-account" {
		t.Fatalf("unexpected meta: %+v", meta)
	}
	if eff.Account.CapitalUSD != 50 || eff.Account.PreferredRiskPerTrade != 10 || eff.Account.MaxRiskPerTrade != 15 || eff.Account.MaxRiskPerDay != 15 || eff.Account.MaxOpenOptionRisk != 15 || eff.Account.MaxOpenPositions != 1 {
		t.Fatalf("unexpected YAML account caps: %+v", eff.Account)
	}
	if eff.Filters.MinDTEDebit != 7 || eff.Filters.MaxDTEDebit != 21 || eff.Filters.MaxBidAskSpreadPct != 0.10 || !eff.Filters.DisallowUnknownCosts || !eff.Filters.RejectUnmodeledEarnings {
		t.Fatalf("unexpected YAML filters: %+v", eff.Filters)
	}
	if _, _, err := ResolveEffectiveConfig(base, "../../configs/profiles/small_account_50.yaml", 25); err == nil || !strings.Contains(err.Error(), "cannot raise") {
		t.Fatalf("expected YAML profile to reject flag raising cap, got %v", err)
	}
}
