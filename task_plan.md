# Options Scout — Task Plan
Created: 2026-06-25
Updated: 2026-12-23

## Goal
Build `options-scout` Go CLI: liquid, defined-risk options spread recommender.
No live trading. Manual execution only. WAIT is default output.

## Status: V3 Feed Provenance, Calendar/Earnings & Directional Research Baseline Complete — Directional Forecast Unverified (WAIT; 0 research candidates)

## Milestones
| # | Name | Status |
|---|------|--------|
| M1 | Repo scaffold + planning files | complete |
| M2 | Core types, config, watchlist loader | complete |
| M3 | Spread math + scoring engine | complete |
| M4 | Strategies (call/put debit, credit, wait) | complete |
| M5 | Journal + report writers | complete |
| M6 | CLI commands (nightly, morning, recommend, journal, grade, review) | complete |
| M7 | Example chain + build verified | complete |
| M8 | Exact money/strike precision, contract IDs, calendar DTE/DST/early closes | complete |
| M9 | Conservative debit/exit pricing, fee schedule, uncloseable quote rejection | complete |
| M10 | Exhaustive vertical enumeration, deliverable checks, Alpaca pagination & retries | complete |
| M11 | Opt-in `small-account` profile (`$50` / `$15` cap) + independent exposure ledger | complete |
| M12 | Offline replay, `collect`, `scan` CLI, synthetic PFE fixture & permutation tests | complete |
| M13 | Purged walk-forward forecast harness (`eval-forecast`) + data-gap disclosure | complete |
| M14 | Real multi-month historical OPRA option-quote archive collection | pending (external data needed) |
| M15 | Options feed provenance + deliverables/multiplier/OI metadata remediation | complete |
| M16 | Alpaca `/v2/calendar` cache + deterministic calendar replay | complete |
| M17 | Earnings provider interface + Finnhub adapter + explicit unavailable state | complete (no FINNHUB_API_KEY configured; unknown coverage still blocks) |
| M18 | Phase C underlying directional research (SIP daily bars, HIP pre-registered protocol, walk-forward, holdout) | complete (0 research candidates; no directional skill; options execution unverified) |
| M19 | Historical OPRA option bid/ask archive for options forecast validation | pending (external data needed) |
| M20 | Phase D provider comparison + Phase E bounded/resumable observation collector | complete (offline pilot verified; live unverified) |
| M21 | Phase F small-account mechanical feasibility sensitivity | complete (synthetic exploratory; WAIT) |
| M22 | Phase F2 options-specific research assessment (7 families ranked) | complete |
| M23 | Phase G research docs, rejection ledger, final verdict | complete (race passed on Penguin) |

## Build & Verify Commands
```bash
cd ~/Github/options-scout
GOWORK=off go build -buildvcs=false -o options-scout ./cmd/options-scout
GOWORK=off go test -count=1 ./...
GOWORK=off go vet ./...
```

## Quick Test
```bash
./options-scout recommend --symbol QQQ --manual-chain examples/chain_QQQ.json --max-risk 150 --dte-min 7
./options-scout review
```

## Next Steps (V2)
- Connect Polygon/Alpaca live data providers
- Improve morning scanner with real SPY intraday comparison
- Add `options-scout grade` interactive TUI
- Build 30-decision journal baseline

## Decisions Log
| Date | Decision | Reason |
|------|----------|--------|
| 2026-06-25 | Manual chain first (no live API) | Proves spread math before API complexity |
| 2026-06-25 | shopspring/decimal for money math | Avoids float rounding on options pricing |
| 2026-06-25 | GOWORK=off for builds | Parent go.work at ~/Github doesn't include this module yet |

| 2026-12-23 | Calendar via read-only Alpaca /v2/calendar cache; earnings via Finnhub adapter with explicit unavailable state | Avoid fabricated calendar/earnings coverage; preserve WAIT blocker |
| 2026-12-23 | Directional research protocol frozen before holdout (SHA-256 c83e1793...) | Prevent holdout tuning / lookahead bias |
| 2026-12-23 | Directional models: L2 logistic + empirical decile exceedance/quantiles | Small-sample robust directional probabilities; no directional candidates passed |
