# Options Scout — Task Plan
Created: 2026-06-25
Updated: 2026-06-25

## Goal
Build `options-scout` Go CLI: liquid, defined-risk options spread recommender.
No live trading. Manual execution only. WAIT is default output.

## Status: V2 Small-Account Read-Only Scanner & Research Harness Implemented (Forecast Unverified — WAIT)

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
