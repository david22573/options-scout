package scan

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/davidmiguel22573/options-scout/internal/autodata"
	"github.com/davidmiguel22573/options-scout/internal/config"
	"github.com/davidmiguel22573/options-scout/internal/earnings"
	"github.com/davidmiguel22573/options-scout/internal/optionsdata"
	"github.com/davidmiguel22573/options-scout/internal/replay"
	"github.com/davidmiguel22573/options-scout/internal/strategies"
)

// Replay the session, stock and account, but send option payloads through
// Alpaca's actual filtered HTTP path. Indicative quotes have no feed marker.
type indicativeFixture struct {
	*replay.ReplayProvider
	alpaca *autodata.AlpacaProvider
}

func (p indicativeFixture) Name() string { return "alpaca" }
func (p indicativeFixture) ChainFiltered(symbol string, filter autodata.ChainFilter) (*optionsdata.Chain, error) {
	return p.alpaca.ChainFiltered(symbol, filter)
}

func TestStageOneSmallAccountDebitBoundary(t *testing.T) {
	rp := replay.NewReplayProvider("../../examples/replay/pfe_small_account", time.Time{})
	account, err := rp.AccountState()
	if err != nil || account == nil || account.CapitalUSD != 50 {
		t.Fatalf("account: %v", err)
	}
	cfg, meta, err := config.ResolveEffectiveConfig(config.Default(), "small-account", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{500, 1000, 2000} {
		for _, ask := range []float64{0.22, 0.23} {
			t.Run(fmt.Sprintf("width_%d_ask_%.2f", width, ask), func(t *testing.T) {
				long, short := "PFE260717P00025000", fmt.Sprintf("PFE260717P%08d", 25000-width)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/v1beta1/options/snapshots/PFE":
						if r.URL.Query().Get("feed") != "indicative" {
							t.Error("wrong feed")
						}
						snapshot := func(bid, ask float64) any {
							return map[string]any{
								"latestQuote": map[string]any{"t": "2026-07-06T14:29:55Z", "bs": 20, "as": 25, "bp": bid, "ap": ask},
								"dailyBar":    map[string]any{"t": "2026-07-06T04:00:00Z", "v": 150},
							}
						}
						json.NewEncoder(w).Encode(map[string]any{"snapshots": map[string]any{long: snapshot(0.21, ask), short: snapshot(0.10, 0.11)}})
					case "/v2/options/contracts":
						var rows []any
						for _, id := range []string{long, short} {
							rows = append(rows, map[string]any{
								"symbol": id, "multiplier": "100", "size": "100", "tradable": true, "status": "active",
								"open_interest": "1200", "open_interest_date": "2026-07-02",
								"deliverables": []optionsdata.Deliverable{{Symbol: "PFE", Type: "equity", Amount: "100"}},
							})
						}
						json.NewEncoder(w).Encode(map[string]any{"option_contracts": rows})
					default:
						http.NotFound(w, r)
					}
				}))
				defer srv.Close()
				provider := indicativeFixture{rp, autodata.NewAlpacaProviderWithOptions(config.DataConfig{OptionsFeed: "indicative"}, autodata.AlpacaOptions{DataBaseURL: srv.URL, TradingBaseURL: srv.URL})}
				r, err := Run(context.Background(), Options{
					Symbols: []string{"PFE"}, Provider: provider, Cfg: cfg, ProfileMeta: meta,
					StrictQuotes: true, Shortlist: true, AccountState: account,
					Earnings: fakeEarningsProvider{cov: earnings.Coverage{Known: true}},
				})
				if err != nil {
					t.Fatal(err)
				}
				if r.Decision != strategies.DecisionWait || r.Counts.Qualified != 0 || len(r.Rejected) != 1 ||
					r.MaxRiskPerTrade != 15 || r.Rejected[0].TotalCostsUSD != 2.16 || r.Rejected[0].WidthUSD != float64(width)/1000 {
					t.Fatalf("unexpected report %+v", r)
				}
				c := r.Rejected[0]
				if ask == 0.22 {
					if len(r.Shortlist) != 1 || c.AllInRiskCents != 1416 || c.ConservativeEntryDebit != 0.12 ||
						!slices.Equal(c.ReasonCodes, []string{"INDICATIVE_QUOTE"}) ||
						r.Shortlist[0].Executable || r.Shortlist[0].LiveReady || r.Shortlist[0].QuoteFeedProvenance != "UNVERIFIED" {
						t.Fatalf("12 cents should shortlist only: %+v %+v", c, r.Shortlist)
					}
				} else if len(r.Shortlist) != 0 || c.AllInRiskCents != 1516 || !slices.Contains(c.ReasonCodes, "MAX_RISK_EXCEEDED_ALL_IN") {
					t.Fatalf("13 cents must fail all-in cap: %+v", c)
				}
			})
		}
	}
}
