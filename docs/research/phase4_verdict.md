# Phase 4 verdict · 2026-12-23

**Overall: WAIT · DATA_ACCESS_BLOCKED.** Phase 4 offline engineering is complete and verified on synthetic fixtures. No genuine eligible observations exist, so every forecast metric is null and no economic claim is made. Protocol SHA-256 `d01a54d05835994f2b73d15ab2e2d62c1136630a455e71019041a03a45efe95c` is unchanged.

## Independent verdicts

| Area | Verdict | Basis |
|---|---|---|
| Engineering | **COMPLETE (offline, synthetic only)** | `internal/expectedmove` implements the frozen protocol with no network or order client: strict archive import (100 MB cap, duplicate-key and unknown-field rejection, protocol digest), point-in-time definition inventory and strike/expiry selection, dual-clock 5-second quote reconstruction with sequence/condition/width/skew checks, 20-return HV and trailing-median regime with a 252-session warm-up, walk-forward benchmark with purge, realized absolute-return labels, paired MAE/difference with 10,000-replicate circular moving-block bootstrap (NumPy PCG64(20261223)), sealed signal ledger, and fixed evaluation/confirmation windows. `cmd/spy-study` emits JSON or Markdown; with no archive it returns `DATA_ACCESS_BLOCKED · WAIT` and null metrics. |
| Data accessibility | **BLOCKED / UNVERIFIED** | No Databento credential exists in the environment; no estimate, sample or purchase was made. CBBO-1m cannot certify the five-second dual-clock requirement (interval end in `ts_recv`, last trade in `ts_event`, absent intervals); the narrow feasible route is OPRA `cmbp-1` [T−5s,T) for two raw OSI legs plus raw SIP NBBO updates with an independent availability clock, dated OPRA definitions, calendar/closure revisions, and OCC adjustment notices from 2023-03-28 onward. Stock NBBO availability and licensing remain unproven. |
| Forecasting | **NOT ESTIMATED** | Prospective sessions begin 2027; no session 1–1297 history exists, so no evaluation has run. Coverage, MAEs, paired difference, interval and calibration are all null in [the results](spy_expected_move_results.md). No numbers are fabricated. |
| Economics | **WAIT · UNPROVEN** | [Economic translation](economic_translation.md) gives conditional intrinsic-value bounds and $50/$100/$250/$500 reserve arithmetic only. Magnitude MAE says nothing about sign, tails, option repricing, fills, queue, assignment or volatility risk premium; even a successful test would not establish positive EV under the unchanged $50/-per-$10 cap profile. |

## Verification executed

| Check | Result |
|---|---|
| `gofmt -l cmd internal` | clean (no output) |
| `GOWORK=off go test -count=1 ./...` | exit 0, all packages ok (includes `internal/expectedmove`) |
| `GOWORK=off go vet ./...` | exit 0 |
| `GOWORK=off go build -buildvcs=false -o <scratch>/options-scout ./cmd/options-scout` | exit 0 |
| `GOWORK=off go build -buildvcs=false -o <scratch>/spy-study ./cmd/spy-study` | exit 0 |
| `python3 scripts/test_phase4_pilot.py -v` | exit 0 |
| `python3 scripts/phase4_opra_budget.py \| cmp - docs/research/databento_opra_acquisition_plan.json` | exit 0 |
| Protocol SHA-256 check against `.json` ledger | matches `d01a54d0…efe95c` |
| `spy-study --markdown` / `--record` with no archive | `DATA_ACCESS_BLOCKED · WAIT`; `archive required` exit 1 |
| `GOWORK=off go test -race -count=1 ./...` on Penguin x86_64 (Go 1.24.4) | exit 0 (expectedmove re-check exit 0); no data-race warnings |

Race is not supported on this Android/arm64 host; it was run on the x86_64 Penguin host from a tree copy without `.git`, binaries, `runs/`, `data/` or `.env`.

## Remaining blockers

1. No eligible normalized archive (sessions 1–1297+, proven raw SIP/OPRA clocks and conditions, complete inventory, audits, action history).
2. No Databento credentials or authenticated estimate; costs remain hypothetical (see [acquisition plan](databento_opra_acquisition_plan.md)) and the 252-session local estimate exceeds the 100 MB archive cap.
3. No 2027 forward history exists yet; the first prospective session is the first SPY session of 2027, and confirmation requires separate authorization after a passing evaluation.
4. No order placement, no gate weakening, no trading permission is added by this phase.
