# Phase 4 review response · go/no-go memo

**Date:** 2026-12-23 · **Baseline reviewed:** `a76ebab` · **Decision: WAIT (frozen v1) · NO-GO on data purchase/collection now · GO on the offline short-term feasibility plan only.**

All six findings were independently verified against the repository and source. No holdout, Phase C rerun, new model, purchase, download, account change, order or gate change occurred. The frozen protocol hash is unchanged (`d01a54d05835994f2b73d15ab2e2d62c1136630a455e71019041a03a45efe95c`), and protocol files are untouched.

## Findings verified and closed

| # | Finding | Verification and action |
|---|---|---|
| 1 | Off-by-one session labels | `Signal.Session = i+1` with `[777,1281)` → evaluation sessions **778–1281**; `[1297,1549)` → confirmation **1298–1549**. Corrected in `phase4_data_readiness.md` only. First scoring is ~early 2032 and confirmation ~2033; the October 2026 pilot cannot accelerate v1. |
| 2 | One missing stock observation defeats the window | Added `TestGapPropagation` (`internal/expectedmove/gap_test.go`). With one absent SPY midpoint at session 850, regimes are missing **sessions 851–1123 (273)** and recover at **1124**; evaluation has 230 forecasts, **paired 229/504 = 45.4%**, 22 non-overlapping, and fails the ≥80% coverage gate → `INCONCLUSIVE`. An option-only gap at the same session loses no regimes: **paired 503/504 = 99.8%**, 46 non-overlapping, gates pass. No imputation or window change. |
| 3 | Source acceptance depends on external evidence | Added the source-record → normalized-archive mapping table in `phase4_data_readiness.md`, with unsupported items marked **BLOCKED** (OPRA `cmbp-1` clocks/conditions/sequence scope, CBBO interval feeds, definitions/deliverables, status/halt coverage, SIP NBBO availability clock and conditions, dated calendar revisions, OCC/action notices, licensing). Documented the external controls for pre-outcome `Record` capture, ledger timing and one-time confirmation; `verifyPrior` recomputation is not proof of authorization timing. |
| 4 | Reproducibility vs prospective timing | Documented in the same section: `Record` permits an already-elapsed prefix, `Run` matches canonical ledger bytes, and `--authorization` is an operational reference. True prospective capture and one-time confirmation require an external trusted clock/custodian/audit log. |
| 5 | Default pilot omits option quotes and dependencies | `phase4_pilot.py` now emits a `completeness` block separating inventory, stock/runoff, supplied/missing option-pair sessions, maturity expiry coverage, warnings, unpriced dependencies and priced-versus-estimated slice counts. `total_usd` is populated only when all planned slices price cleanly with all 20 pairs supplied and no warnings; `slice_estimate_complete` and `study_estimate_complete` are separate (study remains false because unpriced dependencies remain). Dry run confirms 100 slices, 20 missing pairs, incomplete estimate, acquisition disabled. Tests cover empty, partial and complete pair maps, mocked missing schemas and warnings. |
| 6 | Silent test skip | Added `unittest.main()` to `scripts/test_phase4_pilot.py`. Both `python3 scripts/test_phase4_pilot.py -v` and `python3 -m unittest discover -s scripts -p 'test_phase4_pilot.py' -v` now run the same **5 tests, OK**. |

Additional requested work: `TestSyntheticArchiveWithinLimit` measures a complete minimal 1,297-session normalized fixture at **1,888,812 bytes** (≈1,456 bytes/session), within the 100 MB import cap; and `phase4_short_term_feasibility_pilot.md` fixes a 20-session 2027 sample, the ten-symbol watchlist, 30-minute schedule (2,600 snapshots), $5/$10/$15 baseline vs one-cent-per-leg-per-side stress counting, complete versus incomplete coverage separation, unique-versus-repeated opportunity deduplication, and explicit exploratory-only limits for indicative data.

## Verification (actual results)

| Check | Result |
|---|---|
| `gofmt -l cmd internal` | clean |
| `GOWORK=off go test -count=1 ./...` (Go 1.27.5 android/arm64) | exit 0; 126 test runs passed (109 top-level + 17 subtests), 0 failed/skipped, 15 packages with tests ok |
| `GOWORK=off go vet ./...` | exit 0 |
| `GOWORK=off go build -buildvcs=false … ./cmd/options-scout` / `./cmd/spy-study` | both exit 0 |
| Python pilot tests (direct and discovery) | 5 tests each, OK (exit 0) |
| `python3 scripts/phase4_opra_budget.py \| cmp - …/databento_opra_acquisition_plan.json` | exit 0 |
| Protocol SHA-256 | matches `d01a54d0…efe95c`; protocol files unchanged |
| `python3 scripts/phase4_pilot.py --estimate` (no key) | exit 1, `DATA_ACCESS_BLOCKED`, `DATABENTO_API_KEY unavailable`, `total_usd` null |
| `GOWORK=off go test -race -count=1 ./...` on Penguin x86_64 | exit 0, 15 packages with tests ok, no race warnings |

## Changed files

* `scripts/phase4_pilot.py` — completeness summary and warning/error accounting.
* `scripts/test_phase4_pilot.py` — `unittest.main()`, completeness, missing-schema and warning tests.
* `internal/expectedmove/gap_test.go` — gap propagation and synthetic archive sizing tests.
* `docs/research/phase4_data_readiness.md` — session-number fix, gap impact, source mapping/BLOCKED table, external controls, archive size bound, pilot completeness.
* `docs/research/phase4_short_term_feasibility_pilot.md` — prespecified short-term $50 feasibility plan.
* `docs/research/phase4_go_no_go_memo.md` — this memo.

## Go/no-go

* **NO-GO** on buying or collecting v1 data now: no Databento credential, unverified costs and licensing, `cbbo-1m` cannot certify five-second dual clocks, stock availability clock unproven, 2027 start makes scoring ~2032–2033, and one missing stock midpoint can invalidate the window.
* **GO (offline/documentation only)** on the short-term $50 feasibility plan as the next useful evidence path, subject to separate authorization, verified 2027 calendar coverage, rights confirmation and the unchanged 100 MB cap. Indicative data stays exploratory and cannot establish positive EV.
* v1 stays frozen; WAIT and all safety gates remain in force. No holdout was opened or touched.
