package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigRedactsSecretsInStringAndJSON(t *testing.T) {
	cfg := Default()
	cfg.Data.Provider = "alpaca"
	cfg.Data.AlpacaAPIKey = "secret-key"
	cfg.Data.AlpacaAPISecret = "secret-secret"

	rendered := cfg.String()
	if strings.Contains(rendered, "secret-key") || strings.Contains(rendered, "secret-secret") {
		t.Fatalf("config string leaked secret: %s", rendered)
	}

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	serialized := string(data)
	if strings.Contains(serialized, "secret-key") || strings.Contains(serialized, "secret-secret") {
		t.Fatalf("config json leaked secret: %s", serialized)
	}
	if !strings.Contains(serialized, "\"alpaca_api_key\":\"set\"") {
		t.Fatalf("expected redacted json, got %s", serialized)
	}
}

func TestDefaultUsesBasicTierFeeds(t *testing.T) {
	cfg := Default()
	if cfg.Data.AlpacaFeed != "iex" {
		t.Fatalf("AlpacaFeed = %q, want iex", cfg.Data.AlpacaFeed)
	}
	if cfg.Data.OptionsFeed != "indicative" {
		t.Fatalf("OptionsFeed = %q, want indicative", cfg.Data.OptionsFeed)
	}
	if cfg.Data.SIPDelayMinutes != 16 {
		t.Fatalf("SIPDelayMinutes = %d, want 16", cfg.Data.SIPDelayMinutes)
	}
}

func TestLoadFeedEnvPrecedenceAndDelay(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "cfg.yaml")
	baseYAML := `
account:
  max_risk_per_trade: 50
  max_risk_per_day: 100
data:
  provider: alpaca
  alpaca_feed: yaml_stock
  options_feed: yaml_opt
`
	if err := os.WriteFile(yamlPath, []byte(baseYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	clearEnv := func(t *testing.T) {
		for _, k := range []string{"ALPACA_STOCK_FEED", "ALPACA_FEED", "ALPACA_OPTIONS_FEED", "OPTIONS_FEED", "ALPACA_SIP_DELAY_MINUTES"} {
			t.Setenv(k, "")
		}
	}

	t.Run("legacy env overrides yaml", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("ALPACA_FEED", "sip")
		t.Setenv("OPTIONS_FEED", "opra")
		cfg, err := Load(yamlPath)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Data.AlpacaFeed != "sip" || cfg.Data.OptionsFeed != "opra" || cfg.Data.SIPDelayMinutes != 16 || cfg.Data.SIPDelaySet {
			t.Fatalf("unexpected data cfg: %+v", cfg.Data)
		}
	})

	t.Run("new env overrides legacy env and yaml", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("ALPACA_FEED", "legacy_stock")
		t.Setenv("ALPACA_STOCK_FEED", "iex")
		t.Setenv("OPTIONS_FEED", "opra")
		t.Setenv("ALPACA_OPTIONS_FEED", "indicative")
		t.Setenv("ALPACA_SIP_DELAY_MINUTES", "20")
		cfg, err := Load(yamlPath)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Data.AlpacaFeed != "iex" || cfg.Data.OptionsFeed != "indicative" || cfg.Data.SIPDelayMinutes != 20 || !cfg.Data.SIPDelaySet {
			t.Fatalf("unexpected data cfg: %+v", cfg.Data)
		}
	})

	t.Run("explicit zero delay preserved", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("ALPACA_SIP_DELAY_MINUTES", "0")
		cfg, err := Load(yamlPath)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Data.SIPDelayMinutes != 0 || !cfg.Data.SIPDelaySet {
			t.Fatalf("expected delay=0 SIPDelaySet=true, got %+v", cfg.Data)
		}
	})

	t.Run("empty yaml falls back to free tier defaults", func(t *testing.T) {
		clearEnv(t)
		emptyPath := filepath.Join(dir, "empty.yaml")
		emptyYAML := `
account:
  max_risk_per_trade: 50
  max_risk_per_day: 100
`
		if err := os.WriteFile(emptyPath, []byte(emptyYAML), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(emptyPath)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Data.AlpacaFeed != "iex" || cfg.Data.OptionsFeed != "indicative" || cfg.Data.SIPDelayMinutes != 16 {
			t.Fatalf("unexpected defaults: %+v", cfg.Data)
		}
	})

	t.Run("invalid delay returns error", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("ALPACA_SIP_DELAY_MINUTES", "-1")
		if _, err := Load(yamlPath); err == nil {
			t.Fatal("expected error for negative delay")
		}
		t.Setenv("ALPACA_SIP_DELAY_MINUTES", "abc")
		if _, err := Load(yamlPath); err == nil {
			t.Fatal("expected error for non-integer delay")
		}
	})
}
