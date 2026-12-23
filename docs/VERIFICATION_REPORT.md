# Options-Scout — Verification Report

## 1. Baseline & Toolchain

- **Reviewed baseline commit:** `bc860d9a72feab7f62e1edef0b9cd7f2e10c101b` (branch `goal/small-account-scanner`, clean working tree at start)
- **Go toolchain:** `go version go1.27.5 android/arm64` (`>= 1.24.4`, `GOWORK=off`, `CGO_ENABLED=1`)
- **Dependencies:** Stdlib + existing `go.mod` dependencies (`github.com/shopspring/decimal v1.4.0`, `github.com/spf13/cobra v1.10.2`, `github.com/joho/godotenv v1.5.1`, `gopkg.in/yaml.v3 v3.0.1`)
- **Protected files untouched:** `examples/chain_QQQ.json` (SHA-256 verified by `internal/journal/journal_test.go`), `configs/config.yaml`, and pre-existing `runs/` data
- **Race detector note:** `GOWORK=off go test -race ./...` reports verbatim: `-race is not supported on android/arm64`. All packages pass `GOWORK=off go test -count=1 ./...` and `GOWORK=off go vet ./...`.
- **`.gitignore` fix:** Updated line 36 from `options-scout` to `/options-scout` so only the compiled root binary is ignored and `cmd/options-scout/*.go` sources remain properly tracked/visible (`cmd/options-scout/runs/` remains ignored on line 39).

## 2. Issue-to-Code-to-Regression-Test Traceability

| Issue / Requirement | Code Location(s) | Regression Test(s) |
|---|---|---|
| `%.0f` strike truncation & missing contract IDs | `internal/risk/money.go`, `internal/packet/packet.go`, `internal/packet/recommend.go`, `internal/report/markdown.go`, `internal/journal/journal.go`, `internal/strategies/*.go` | `TestStrikeAndSpreadLabelPrecision`, `TestFractionalStrikePrecisionPreserved`, `TestStrikePrecisionThroughJSONCLIMarkdownAndJournal` |
| `matchingShort` excluding `<0.99` widths & premature 2-per-side truncation | `internal/autodata/auto.go` (`evaluateAllVerticals`, `evaluatePair`, `allowedWidthMillis`, `candidateEvalLess`) | `TestEnumerationDoesNotHideValidAlternativeOrCheaperThirdTrade`, `TestScanPFESyntheticFixtureIsolatedCases` |
| Adjusted / non-standard / unknown deliverable rejection | `internal/optionsdata/provider.go` (`IsStandard100ShareContract`, `ExtractOCCRoot`), `internal/autodata/auto.go` | `TestIsStandard100ShareContract`, `TestEnumerationDoesNotHideValidAlternativeOrCheaperThirdTrade` |
| Alpaca single-page fetch & `latestTrade.s` substituted for daily volume; `/v2/clock` endpoint | `internal/autodata/alpaca.go` (`ChainWithContext`, `extractDailyVolume`, `fetchContractMetadata`, `getWithRetry`, `MarketClock`) | `TestAlpacaChainPaginationSplitPairAndNoLastSizeSubstitution` (incl. dedup & split-page `$0.12` pair through `BuildAutoPacket`), `TestAlpacaRepeatedPageTokenFlagsPartial`, `TestAlpacaMarketClockUsesTradingBaseURL` |
| Quote quality gates (missing, crossed, NaN/Inf, indicative, size, stale, leg skew) | `internal/autodata/auto.go`, `internal/risk/pricing.go`, `internal/packet/recommend.go` | `TestQuoteQualityGatesRejectStaleSkewedIndicativeAndMissingFields`, `TestCrossedAndNaNQuotesRejected`, `TestUncloseableExitQuoteRejected`, `TestEvaluateDebitSpreadRejectsOptimisticAndFlagsUncloseable` |
| Elapsed-hours DTE, `chooseTradeWindow` mapping `>7` to `14-45`, DST, observed holidays & early closes | `internal/optionsdata/dte.go` (`CalendarDTE`, `EarlyCloseTime`, `IsMarketHoliday`), `internal/optionsdata/chain.go`, `internal/autodata/market_session.go`, `internal/autodata/auto.go`, `internal/packet/validate.go`, `internal/packet/recommend.go` | `TestCalendarDTEDSTAndBounds` (covers 7, 8, 13, 14, 21 days + spring/fall DST), `TestEarlyCloseExpiration` (13:00 ET close) |
| Optimistic `EstimatedDebit` bypassing risk checks & missing exit/cost modeling | `internal/risk/pricing.go`, `internal/risk/spread_math.go`, `internal/packet/recommend.go`, `internal/packet/report.go` | `TestOptimisticEstimatedDebitCannotBypassRiskCheck`, `TestEvaluateDebitSpreadRejectsOptimisticAndFlagsUncloseable`, `TestPFEPutVerticalExactMath` |
| Opt-in `$50` / `$15` small-account profile (proposed simulation settings) & flag cap protection | `configs/profiles/small_account_50.yaml`, `internal/config/config.go`, `internal/config/profiles.go` | `TestSmallAccountProfileStrictAndFlagCannotRaiseCap`, `TestSmallAccountProfileYAMLFileLoadsAndEnforcesCaps`, `TestScanCLIOfflinePFEJSONAndProfileCapProtection` |
| Unused `DailyLimitCheck`, independent exposure ledger, duplicates, pending→fill, rollover, fees over budget, causal replay | `internal/risk/limits.go`, `internal/risk/exposure.go`, `internal/scan/scan.go`, `cmd/options-scout/main.go` | `TestExposureMissingAndStaleStateBlockTrading`, `TestExposureCumulativeDailyOpenDuplicateRolloverAndFees`, `TestExposurePendingTransitionCrossDayCancelAndFutureCausalGuards`, `TestScanRejectsMissingOrStaleAccountState` |
| Legacy heuristic isolation (`recommend` / `morning`) | `cmd/options-scout/main.go`, `internal/report/markdown.go`, `README.md` | `TestStrikePrecisionThroughJSONCLIMarkdownAndJournal` (asserts `[LEGACY HEURISTIC]` banner) |
| End-to-end offline `scan` & `collect`, packet hash, per-symbol timeout, permutation invariance, partial coverage | `internal/replay/`, `internal/scan/scan.go`, `cmd/options-scout/scan.go` | `TestScanPFESyntheticFixtureIsolatedCases`, `TestScanPermutationInvariance`, `TestScanDisclosesPartialCoverage`, `TestCollectCLIOfflineSnapshotCapture` |
| Purged walk-forward forecast research, fixed exit rule, observed holidays, separate holdout metrics, OOS-only stress, missing exit quote handling, news non-override | `internal/research/exit_rule.go`, `internal/research/model.go`, `internal/research/walkforward.go`, `internal/replay/provider.go`, `cmd/options-scout/eval.go` | `TestMissingExitQuoteNeverUsesExpirationPayoff`, `TestTargetExitTimestampRespectsWeekendsAndEarlyClose`, `TestPurgedWalkForwardExcludesOverlappingLabelsAndBlocksSynthetic`, `TestPointInTimeFeaturesStrictlyCausal`, `TestEmptyArchiveReturnsWaitWithNullMetrics`, `TestStressSensitivityDisqualifiesMarginalStrategy`, `TestNewsAnnotationsCannotOverrideHardGates` |

## 3. Verification Commands & Results

```bash
# Formatting check
find cmd internal -name '*.go' -print | xargs gofmt -w
test -z "$(find cmd internal -name '*.go' -print | xargs gofmt -l)"   # exit 0 (clean)

# Unit and integration tests (uncached)
GOWORK=off go test -count=1 ./...                                      # exit 0 (all 9 test packages PASS; tests write to t.TempDir())

# Race detector check
GOWORK=off go test -race ./...                                         # "-race is not supported on android/arm64"

# Static analysis
GOWORK=off go vet ./...                                                # exit 0 (clean)

# Clean build from source
GOWORK=off go build -buildvcs=false -o options-scout ./cmd/options-scout  # exit 0

# Redacted environment check (zero secrets leaked)
./options-scout env-check
# Output:
# MARKETDATA_PROVIDER: alpaca
# ALPACA_API_KEY_ID: set
# ALPACA_API_SECRET_KEY: set
# ALPACA_FEED: iex
# OPTIONS_FEED: opra

# Existing packet check (run in temp dir; conservative debit $0.54 > $50 now properly returns WAIT)
(cd "$(mktemp -d)" && "$OLDPWD/options-scout" recommend-packet --packet "$OLDPWD/examples/packets/qqq_good_call_packet.json" --config "$OLDPWD/configs/config.yaml" --max-risk 50 --no-journal)
# Decision: WAIT | Reason codes: MAX_RISK_EXCEEDED_GROSS, MAX_RISK_EXCEEDED
```

## 4. Reproducible Offline Replay Commands & Sample Output

```bash
# Offline small-account scan against synthetic PFE fixture
./options-scout scan \
  --watchlist configs/watchlists/pfe_fixture.yaml \
  --profile small-account \
  --as-of 2026-07-06T10:30:00-04:00 \
  --replay-dir examples/replay/pfe_small_account \
  --direction both \
  --top 5 \
  --json

# Purged walk-forward forecast research evaluation
./options-scout eval-forecast --archive-dir examples/replay/pfe_small_account --json
```

### Sample `scan --json` Summary (`examples/replay/pfe_small_account`)

```json
{
  "as_of": "2026-07-06T10:30:00-04:00",
  "profile": "small-account",
  "profile_disclaimer": "Proposed simulation settings — not proven trading rules.",
  "decision": "WAIT",
  "wait_reason": "research-only candidates available; out-of-sample forecast validation is UNVERIFIED — defaulting to WAIT",
  "direction": "both",
  "dte_min": 7,
  "dte_max": 21,
  "max_risk_per_trade_usd": 15,
  "preferred_risk_usd": 10,
  "coverage": {
    "symbols_requested": 1,
    "symbols_complete": 1,
    "symbols_incomplete": 0,
    "complete": true,
    "per_symbol_status": [
      {
        "symbol": "PFE",
        "complete": true,
        "chain_coverage": "COMPLETE",
        "packet_sha256": "dcf2b308c3656c6e8cbbb5e60db2619240d71a9b29cbf5d6923c2705d9e1a161",
        "session": "REGULAR",
        "data_freshness": "FRESH",
        "earnings_known": true,
        "earnings_soon": false
      }
    ]
  },
  "counts": {
    "candidates_evaluated": 4,
    "qualified": 0,
    "research_only": 1,
    "rejected": 3
  },
  "qualified": []
}
```

Key PFE fixture cases verified:
- **Case A (`25.50P/25P 2026-07-17`, 11 DTE):** conservative debit `$0.16`, gross max risk `$16.00`, gross max profit `$34.00`, expiry breakeven `$25.34`, expiry payoff at `$25.25` = `+$9.00` gross. Rejected **before fees** with `MAX_RISK_EXCEEDED_GROSS`.
- **Case B (`25P/24.50P 2026-07-17`, 11 DTE):** conservative debit `$0.12`, gross max risk `$12.00`, total round-trip fees `$2.16`, all-in risk `$14.16 <= $15.00`, conservative exit `$0.09 > 0`. Reaches `RESEARCH_ONLY`; forecast remains `UNVERIFIED` with `null` metrics; overall decision stays `WAIT`.
- **Case C (`26.50C/27C 2026-07-24`, 18 DTE):** midpoint debit `$0.125` (`$12.50` gross / `$14.66` all-in `<= $15.00`, affordable even after `$2.16` fees), conservative debit `$0.16` (`$16.00 > $15.00`), conservative exit `$0.09 > 0`, combined spread friction `$7.00` (`43.75%`). Rejected **before fees** with `MAX_RISK_EXCEEDED_GROSS`.
- **Fourth enumerated pair (`25.50P/24.50P 2026-07-17`, `$1.00`-wide):** automatically enumerated and rejected for exceeding `$15.00` cap (`$0.26` conservative debit, `$28.16` all-in), proving exhaustive enumeration works across all configured widths (`$0.50`, `$1.00`, `$2.00`).

### Sample `eval-forecast --json` Output

```json
{
  "exit_rule": {
    "name": "1_session_before_expiry_1530_ET",
    "sessions_before_expiry": 1,
    "exchange_local_time": "15:30",
    "timezone": "America/New_York"
  },
  "decision": "WAIT",
  "qualified": false,
  "unverified_metrics_null": true,
  "sample_size": 0,
  "evaluated_with_exit_quotes": 0,
  "missing_exit_quotes": 0,
  "synthetic_observations": 0,
  "unique_trade_dates": 0,
  "purged_observations": 0,
  "holdout_sample_size": 0,
  "coverage": 0,
  "metrics": {
    "brier_score_baseline": null,
    "brier_score_conditional": null,
    "prob_positive_net_pnl": null,
    "expected_net_pnl_usd": null,
    "expected_net_return_on_risk": null,
    "average_net_pnl_usd": null,
    "max_drawdown_usd": null,
    "date_clustered_se_net_pnl": null,
    "baseline_avg_net_pnl_usd": null,
    "no_trade_avg_net_pnl_usd": 0
  },
  "data_gaps": [
    "No examples/replay/pfe_small_account/observations.jsonl found in archive — historical option chains with paired exit quotes are required before forecast validation.",
    "No historical option-quote observations found in archive.",
    "Insufficient out-of-sample evidence: 0/30 evaluated observations across 0/15 unique trade dates."
  ]
}
```

## 5. Status Breakdown

### Verified Fixes
- Exact integer/decimal money and strike units, fractional/quarter strike labels, leg ordering, and contract IDs across JSON, CLI, Markdown, and journal.
- Exhaustive same-expiry/same-type vertical enumeration within configured widths, deterministic sorting/tie-breaks, top-N applied last, standard 100-share deliverable verification, and adjusted/unknown deliverable rejection.
- Full Alpaca options chain pagination with bounded retries, repeated-token protection, deduplication, explicit partial-data status, strict separation of daily volume vs `latestTrade.s`, `/v2/options/contracts` metadata enrichment, and quote timestamp/size/feed/indicative retention.
- Exchange-local calendar DTE with injected clock, exact trade-window bounds (`7, 8, 13, 14, 21` days), DST safety, and 13:00 ET early-close expiration awareness.
- Conservative debit entry (`long ask - short bid`), separate informational midpoint, conservative exit (`long bid - short ask`), uncloseable quote flagging, explicit fee/slippage schedule, and refusal to let optimistic `EstimatedDebit` bypass risk checks.
- Opt-in `small-account` simulation profile (`$50` capital, `$10` preferred, `$15` hard all-in cap, 1 position, 7–21 DTE, 10% leg spread cap, unknown costs & earnings coverage rejected), CLI cap tightening only (cannot raise cap), and independent exposure ledger with `DailyLimitCheck` enforced pre-ranking and pre-output.
- End-to-end offline `collect`, `scan`, and `eval-forecast` commands, synthetic PFE fixture, permutation invariance, partial coverage disclosure, and purged walk-forward research harness.
- Read-only enforcement: zero order placement, zero broker UI automation, zero secrets leaked.

### Unavailable Data & Exact Data Gaps
- **No multi-month historical OPRA option-quote archive** exists in this repository (`examples/replay/pfe_small_account/` is a single-timestamp synthetic fixture with no `observations.jsonl` or real historical `exit_quotes/`).
- **No live earnings calendar feed** is wired into the default Alpaca provider; live scans with `reject_unmodeled_earnings: true` report unknown event coverage and default to `WAIT`.
- **No full multi-year NYSE holiday calendar table** is bundled; `optionsdata.IsMarketHoliday` covers observed fixed holidays (New Year's Day, Juneteenth, Independence Day, Christmas Day) and Thanksgiving, plus standard NYSE early closes (July 3 Mon–Thu, day after Thanksgiving, weekday Dec 24). Floating holidays such as MLK Day, Presidents' Day, Memorial Day, Labor Day, and Good Friday are not yet encoded for `TargetExitTimestamp`.
- Because real historical entry + paired exit quotes (`>= 30` observations across `>= 15` unique trade dates plus an untouched chronological holdout) are absent, **no forecast model is validated**, all unverified forecast metrics remain `null`/`UNVERIFIED`, and qualified trade count is **0** (`WAIT`).

### Unresolved / Deferred Items
- **Race detector on a supported host:** Re-run `go test -race ./...` on `linux/amd64` or `darwin/arm64` (unsupported on `android/arm64`).
- **Real historical quote accumulation:** Run `options-scout collect` read-only over time to accumulate timestamped chains, underlying bars, event snapshots, and paired fixed-exit-rule quotes before running `eval-forecast`.
- **Deferred per scope:** LLM ranking and additional market data providers remain deferred until deterministic replay data and out-of-sample baseline evaluation exist.
