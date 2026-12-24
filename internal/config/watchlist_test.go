package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestWatchlistParsesLegacyAndStructuredFormats(t *testing.T) {
	dir := t.TempDir()

	t.Run("legacy block and flow lists", func(t *testing.T) {
		p := filepath.Join(dir, "legacy.yaml")
		if err := os.WriteFile(p, []byte("symbols: [ spy, QQQ , spy ]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		wl, err := LoadWatchlist(p)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(wl.Symbols, []string{"SPY", "QQQ"}) {
			t.Fatalf("Symbols = %v, want [SPY QQQ]", wl.Symbols)
		}
		if len(wl.Entries) != 2 || wl.Entries[0].Symbol != "SPY" || wl.Entries[0].AssetClass != "" || wl.IsEarningsExempt("SPY") {
			t.Fatalf("unexpected legacy Entries: %+v", wl.Entries)
		}
	})

	t.Run("structured mapping and exemption rules", func(t *testing.T) {
		p := filepath.Join(dir, "structured.yaml")
		body := `symbols:
  - symbol: " spy "
    asset_class: " ETF "
  - symbol: QQQ
    asset_class: etf
    earnings_exempt: true
  - symbol: GLD
    asset_class: commodity_trust
    earnings_exempt: true
  - symbol: SOFI
    asset_class: EQUITY
    earnings_exempt: false
  - symbol: PFE
`
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		wl, err := LoadWatchlist(p)
		if err != nil {
			t.Fatal(err)
		}
		wantSyms := []string{"SPY", "QQQ", "GLD", "SOFI", "PFE"}
		if !reflect.DeepEqual(wl.Symbols, wantSyms) {
			t.Fatalf("Symbols = %v, want %v", wl.Symbols, wantSyms)
		}
		if len(wl.Entries) != len(wantSyms) {
			t.Fatalf("Entries len = %d, want %d", len(wl.Entries), len(wantSyms))
		}
		// ETF with omitted earnings_exempt is exempt with etf_asset_class reason.
		if !wl.IsEarningsExempt("spy") {
			t.Fatal("SPY (asset_class=etf, earnings_exempt omitted) must be earnings exempt")
		}
		if e, ok := wl.Entry("SPY"); !ok || e.AssetClass != "etf" || e.EarningsExemptReason() != "etf_asset_class" {
			t.Fatalf("unexpected SPY entry: %+v", e)
		}
		// Explicit earnings_exempt=true on custom asset_class is allowed and exempt.
		if !wl.IsEarningsExempt("GLD") {
			t.Fatal("GLD (earnings_exempt=true) must be earnings exempt")
		}
		if e, ok := wl.Entry("GLD"); !ok || e.AssetClass != "commodity_trust" || e.EarningsExemptReason() != "watchlist_earnings_exempt" {
			t.Fatalf("unexpected GLD entry: %+v", e)
		}
		// Explicit earnings_exempt=false on equity is not exempt.
		if wl.IsEarningsExempt("SOFI") {
			t.Fatal("SOFI must not be earnings exempt")
		}
		if e, ok := wl.Entry("SOFI"); !ok || e.AssetClass != "equity" {
			t.Fatalf("unexpected SOFI entry: %+v", e)
		}
		// Plain scalar inside mixed list is non-exempt.
		if wl.IsEarningsExempt("PFE") {
			t.Fatal("PFE must not be earnings exempt")
		}
		// Unknown symbol is not exempt.
		if wl.IsEarningsExempt("UNKNOWN") {
			t.Fatal("unknown symbol must not be earnings exempt")
		}
	})

	t.Run("rejects empty symbols", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			yaml string
		}{
			{"empty scalar", "symbols:\n  - \"  \"\n"},
			{"empty mapping", "symbols:\n  - symbol: \"\"\n    asset_class: etf\n"},
		} {
			p := filepath.Join(dir, tc.name+".yaml")
			if err := os.WriteFile(p, []byte(tc.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadWatchlist(p); err == nil {
				t.Fatalf("%s: expected error for empty symbol", tc.name)
			}
		}
	})
}

func TestRepoWatchlistFixturesAndDefaultWatchlist(t *testing.T) {
	core, err := LoadWatchlist(filepath.Join("..", "..", "configs", "watchlists", "liquid_core.yaml"))
	if err != nil {
		t.Fatalf("load liquid_core.yaml: %v", err)
	}
	for _, etf := range []string{"SPY", "QQQ", "IWM"} {
		if !core.IsEarningsExempt(etf) {
			t.Fatalf("liquid_core %s should be earnings exempt", etf)
		}
		if e, ok := core.Entry(etf); !ok || e.AssetClass != "etf" {
			t.Fatalf("liquid_core %s entry wrong: %+v", etf, e)
		}
	}
	for _, eq := range []string{"AAPL", "MSFT", "NVDA", "TSLA", "AMD", "META", "AMZN"} {
		if core.IsEarningsExempt(eq) {
			t.Fatalf("liquid_core %s should not be earnings exempt", eq)
		}
		if e, ok := core.Entry(eq); !ok || e.AssetClass != "equity" {
			t.Fatalf("liquid_core %s entry wrong: %+v", eq, e)
		}
	}

	pfe, err := LoadWatchlist(filepath.Join("..", "..", "configs", "watchlists", "pfe_fixture.yaml"))
	if err != nil {
		t.Fatalf("load pfe_fixture.yaml: %v", err)
	}
	if !reflect.DeepEqual(pfe.Symbols, []string{"PFE"}) || pfe.IsEarningsExempt("PFE") {
		t.Fatalf("unexpected pfe_fixture watchlist: %+v", pfe)
	}

	def := DefaultWatchlist()
	if len(def.Symbols) != 10 || len(def.Entries) != 10 || !def.IsEarningsExempt("SPY") || def.IsEarningsExempt("AAPL") {
		t.Fatalf("unexpected DefaultWatchlist: %+v", def)
	}
}

func TestParseSymbolCSVAndResolveSymbolSource(t *testing.T) {
	got := ParseSymbolCSV(" qqq, spy , QQQ, , iwm ")
	want := []string{"QQQ", "SPY", "IWM"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseSymbolCSV = %v, want %v", got, want)
	}

	// Both specified -> exact mutual exclusion error.
	if _, err := ResolveSymbolSource("configs/watchlists/pfe_fixture.yaml", "SPY"); err == nil || !strings.Contains(err.Error(), "--watchlist and --symbols are mutually exclusive") {
		t.Fatalf("expected mutual exclusion error, got %v", err)
	}

	// Neither specified -> prompt error.
	if _, err := ResolveSymbolSource("", ""); err == nil || !strings.Contains(err.Error(), "specify --watchlist or --symbols") {
		t.Fatalf("expected specify error, got %v", err)
	}

	// Symbols only -> non-exempt entries.
	wl, err := ResolveSymbolSource("", "spy, aapl, SPY")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(wl.Symbols, []string{"SPY", "AAPL"}) || len(wl.Entries) != 2 || wl.IsEarningsExempt("SPY") {
		t.Fatalf("unexpected symbols watchlist: %+v", wl)
	}

	// Watchlist only -> loads metadata.
	wl2, err := ResolveSymbolSource(filepath.Join("..", "..", "configs", "watchlists", "liquid_core.yaml"), "")
	if err != nil {
		t.Fatal(err)
	}
	if !wl2.IsEarningsExempt("SPY") || wl2.IsEarningsExempt("NVDA") {
		t.Fatalf("unexpected loaded watchlist metadata: %+v", wl2.Entries)
	}
}
