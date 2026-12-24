# Short-term feasibility pilot · $50 profile (plan only)

**WAIT · no data collected, no counts yet.** This is a prespecified plan for the fastest useful question in the independent review: how often a debit spread clears the existing small-account risk and liquidity gates under verified quotes. A magnitude forecast cannot choose a bullish or bearish vertical; this pilot measures quote availability and mechanical fit only, not expected value. No live request, account change, download, order or gate change is authorized by this document. The frozen Phase 4 protocol and its 2027 prospective schedule are unchanged.

## Fixed inputs

* **Profile:** `configs/profiles/small_account_50.yaml` unchanged — $50 capital, $10 preferred / $15 hard risk per trade, day and open-risk caps, one position, `CALL_DEBIT_SPREAD` and `PUT_DEBIT_SPREAD` only, widths $0.50/$1.00/$2.00, DTE 7–21, per-leg spread ≤10%, OI ≥100, volume ≥10, positive sizes, quote age ≤300 s, leg skew ≤60 s, standard deliverable, known costs, unknown earnings blocks.
* **Watchlist (fixed ten):** `SPY,QQQ,IWM,F,PFE,SOFI,NU,T,BAC,INTC` — the existing `observe` default universe, frozen for the pilot; no mid-pilot additions or substitutions.
* **Sample:** the first **20 full joint SPY sessions of 2027**, by rule, using a verified dated exchange calendar. Tentative dates (subject to that calendar): 2027-01-04 through 2027-02-01, excluding 2027-01-18 (MLK). No discretionary shift; an unverified/missing session stays in the denominator as an incomplete session. The existing Alpaca calendar cache ends 2026-12-31 and must be refreshed separately (read-only metadata) before use.
* **Schedule:** session-relative every 30 minutes from session open, including the scheduled exit slot (13 slots per full session: 09:30 through 15:30 ET on a normal close), using `observe`'s existing cadence and scheduled-exit logic. Planned snapshots: 20 sessions × 10 symbols × 13 slots = **2,600 symbol-snapshots** (2,600 expected records if complete).
* **Feed:** `--live --feed indicative` only, exploratory. Indicative/unverified records are never pooled with verified OPRA provenance and never treated as executable liquidity. Explicit OPRA remains denied/untested; no subscription fallback.

## Planned bounded command (not run here)

Confirm calendar coverage and retention permission first; keep one archive directory for the whole pilot; stop on the 100 MB limit.

```sh
# Dry-run plan for one session (no requests or writes)
./options-scout observe --live --feed indicative --interval 30m --dry-run \
  --symbols SPY,QQQ,IWM,F,PFE,SOFI,NU,T,BAC,INTC

# One bounded process per session, same archive directory across all 20 sessions
./options-scout observe --live --feed indicative --interval 30m \
  --max-duration 6h35m --max-observations 130 --max-storage-bytes 100000000 \
  --out-dir data/observations \
  --symbols SPY,QQQ,IWM,F,PFE,SOFI,NU,T,BAC,INTC
```

One session has at most 130 symbol-snapshots (10 symbols × 13 slots); `--max-observations 130` bounds it, `--max-duration 6h35m` bounds the wall clock, and 100,000,000 bytes caps cumulative regular files rounded to 4 KiB blocks. A failed request stops the pass and keeps earlier records. Never restart to backfill missed slots; missed slots are coverage gaps.

**Storage bound.** 2,600 records at the cap means at most about 38.4 kB compressed per record on average (≈36.6 kB after 4 KiB rounding), before directory overhead. The measured two-symbol PFE replay was 2,528 bytes compressed / 4,096 reserved per record; full ten-symbol indicative chains will be larger. Measure the first session and project; if the cap would be exceeded, stop and report incomplete coverage rather than pruning or raising the cap.

## Counting rules (fixed before collection)

Every number below is a **planned definition**, not a result. No eligible quotes exist, so all counts are currently null.

1. **Coverage first.** For each of the 200 planned symbol-sessions (20 sessions × 10 symbols), mark complete only if every scheduled slot has a recorded snapshot labeled `indicative_*` (never `verified-opra_*`, never replay). Report separately: complete symbol-sessions, incomplete symbol-sessions by cause (missed slot, failed request, stopped pass, unknown timestamp, partial chain, storage stop), and sessions with complete coverage for all ten symbols. Incomplete coverage is **never** counted as zero opportunities and never enters the numerator or denominator for opportunity rates; show both the complete-only denominator and the planned 200 alongside.
2. **Eligible spread.** Use the existing strict pair diagnostics already written into each `observe` record (`pair_diagnostics` from the small-account vertical enumeration and conservative risk pricing) under the unchanged $50 profile gates, including positive displayed exit credit (long bid − short ask > 0). No new scoring, no relaxed gates.
3. **All-in risk.** For a two-leg vertical: reserve = 100 × entry debit per share + round-trip fees ($2.16 = four leg transactions at $0.50 + $0.04) + stress. Entry debit uses long ask minus short bid; exit credit uses long bid minus short ask. **Baseline** uses displayed quotes. **Stressed** applies one additional cent per share per leg each way (adds $4 for a two-leg package) and must still show positive stressed exit credit. Classify each snapshot against $5, $10 and $15 caps at baseline and at stress.
4. **Unique opportunity vs repeated snapshot.** A unique opportunity is the tuple (symbol, right, expiry, long strike, short strike) that meets a cap at least once during a symbol-session. Repeated eligible snapshots of the same tuple in the same symbol-session are reported as a separate snapshot count and never double-counted. Cross-session occurrences are separate symbol-session opportunities. Do not infer simultaneous fills or size beyond displayed depth.
5. **Reported counts.**
   * Per cap ($5/$10/$15) and arm (baseline / stressed): number of sessions (out of 20) with ≥1 eligible spread across the watchlist; number of complete symbol-sessions (out of ≤200) with ≥1 eligible spread; unique opportunities; total eligible snapshots.
   * Same counts split by right (call/put), width, and DTE band (7–13 / 14–21) as descriptive breakdowns only.
   * Diagnostics: rejection-reason histogram from `pair_diagnostics`, with unknown earnings coverage counted as blocked, not clear; incomplete-coverage table; storage used.
   * Explicit nulls until data exist: no market-opportunity rate, no expected value, no win probability, no fill assumption, no claim that an affordable display is executable or repeatable.

## Existing offline paths used

* `./options-scout feasibility` regenerates the synthetic 2,880-cell mechanical sensitivity grid (equal-weight cases, **not** market frequencies): at the $15 base cap 150 cells are mechanically clear; with the 1-cent stressed friction 90 clear; at $10 only 60 / 0; at $5 0 / 0. These bound arithmetic, not market frequency.
* `./options-scout observe` writes the bounded records (replay, indicative, unverified and verified partitions; strict pair diagnostics; scheduled exits; checkpoint/quota). Offline replay remains the only exercised mode; live collection is untested and requires separate authorization plus calendar/rights checks.
* Existing tests: `GOWORK=off go test -count=1 ./internal/observe ./internal/feasibility`.

## Stop and interpretation

Stop after 20 sessions or on storage/rights/calendar failure, whichever first. Report complete and incomplete coverage separately with the counts above; if incomplete coverage prevents a denominator of at least 20 complete sessions across the watchlist, report inconclusive feasibility, not zero opportunity. Indicative results stay exploratory. No outcome is a trading recommendation or positive-EV claim, and no order, gate or profile change follows.
