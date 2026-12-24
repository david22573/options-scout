# Phase 3 verdict · 23 December 2026

**WAIT.** There is no validated positive expected value, live recommendation or basis for raising the $50 account's risk limits.

| Question | Verdict | Evidence |
|---|---|---|
| Engineering readiness | Ready for local review | New research commands reuse strict vertical pricing and rejection logic. Formatting, uncached tests, vet, clean build and `go test -race -count=1 ./...` on Penguin x86_64 passed (exit 0, no data races). |
| Historical data readiness | Blocked | [Six-provider review](options_provider_comparison.md) and [credential audit](../DATA_CAPABILITY_AUDIT.md) establish no authorized, verified historical option quote archive with paired entry and exit observations. Bars, trades and theoretical prices cannot repair it. |
| Forward collection readiness | Offline pilot verified, live coverage unverified | [Replay, recovery and capacity](forward_collection_readiness.md) passed locally. OPRA authorization, consolidated stock access, returned markers, metadata, calendar coverage and retention rights constrain live evidence. No unattended collection occurred. |
| Small-account economic feasibility | Narrow mechanical feasibility only | [Synthetic analysis](small_account_feasibility.md) found one of four PFE pairs inside $15, none at $5/$10 and none at $15 under one-cent stress. The single fit risks $14.16 and costs $5.16 to reverse immediately. Repeatable liquidity, frequency and EV are unknown. |
| Directional predictive skill | Rejected for all 15 tests | Every walk-forward Brier skill versus the unconditional baseline was negative. Some statistically significant differences favored the baseline. No isolated positive holdout result rescues a failed primary criterion. |
| Options-specific research feasibility | One credible measurement question, no demonstrated trading advantage | [Seven-family assessment](options_specific_research.md) ranks magnitude calibration first because it can use paired quotes and contemporaneous spot without fitting a surface or sourcing surprise vintages. |

The [ledger](rejection_ledger.json) projects the original [published metrics](../directional_research_results.json) under the [frozen protocol](../DIRECTIONAL_RESEARCH_PROTOCOL.md). The holdout beginning October 10, 2024 was consumed. Do not retune or reuse it. No new holdout was run. Forecast fields stay unverified. Unknown earnings, exposure, stale data, session, pricing and all other existing safety checks continue to apply.

## Single next research direction

**Test whether SPY’s 14-calendar-day at-the-money straddle price divided by spot improves absolute-move forecasts over a trailing, volatility-regime-matched historical median.** First freeze the measurement protocol, timestamps, training cutoffs, exclusions, uncertainty method and decision rule. Obtain rights-cleared synchronized quotes and genuinely independent observations before testing. Require lower mean absolute error with a date-block confidence interval entirely below zero for the paired loss difference. This tests a forecast of magnitude only. No straddle position or debit-spread profitability follows from the result.

## Reproduction

Run from repository root. These commands rebuild locally and read existing results and synthetic fixtures without rerunning Phase C. The dry-run uses the existing local calendar. The [collector guide](forward_collection_readiness.md) includes the bounded replay and restart commands.

```sh
gofmt -l cmd internal
GOWORK=off go test -count=1 ./...
GOWORK=off go vet ./...
GOWORK=off go build -buildvcs=false -o options-scout ./cmd/options-scout
python3 scripts/rejection_ledger.py | cmp - docs/research/rejection_ledger.json
./options-scout observe --dry-run --symbols PFE --replay-dir examples/replay/pfe_small_account
./options-scout feasibility | python3 -m json.tool
```

The CLI emits full machine-readable sensitivity tables without requiring a seventh report. The compact summary below uses caps in ascending order. Mechanical counts exclude the universal unknown-event rejection and do not represent qualifications.

```json
{
  "decision": "WAIT",
  "engineering": "local_checks_passed_race_passed_penguin",
  "historical_quotes": "blocked",
  "forward": "offline_pilot_only",
  "directional": {"rejected": 15, "accepted": 0, "holdout_consumed": true},
  "economics": {
    "evidence": "synthetic_exploratory",
    "caps_usd": [5, 10, 15],
    "pfe_pairs": 4,
    "pfe_mechanical_base": [0, 0, 1],
    "pfe_mechanical_stress": [0, 0, 0],
    "grid_cases_per_cell": 2880,
    "grid_mechanical_base": [0, 60, 150],
    "grid_mechanical_stress": [0, 0, 90],
    "market_opportunity_frequency": null,
    "expected_value_usd": null
  },
  "options_research": "protocol_and_independent_data_required",
  "next_study": "SPY_14_calendar_day_ATM_expected_move_vs_conditional_median"
}
```
