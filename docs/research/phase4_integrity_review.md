# Phase 4 integrity review · 2026-12-23

**WAIT.** Reviewed the source at 3e770b3 and exercised counterexamples with synthetic inputs, local HTTP test doubles and existing replay fixtures. No market requests, historical outcome inspection, Phase C rerun, holdout evaluation or profile changes. The [15 rejections](rejection_ledger.json) stand. This review covers the visible work through protocol design. The source prompt stops at “Use contemporaneous midpoint prices”.

## Fixed findings

Paths below are under internal/. Tests are in the package named in each row.

| Area and source | Failure and correction | Regression evidence |
|---|---|---|
| Underlying alignment · autodata/alpaca.go Quote, auto.go BuildAutoPacket, market_session.go | A trade without a time borrowed the quote clock. Negative age counted as fresh. Future bars affected highs and benchmark direction, and a closed provider clock could become regular by wall time. Bind each fallback to its own timestamp, exclude future candles and benchmark quotes, and honor a closed clock. | TestPriceCannotBorrowFreshTimestamp, TestPacketIgnoresFutureBarsAndBenchmark |
| Option timing · autodata/auto.go evaluatePair | Taking the older age alone missed a future leg within allowed skew. Reject either future time, retain fractional seconds, reject supplied wrong-day volume and invalid or future OI dates in strict mode. | TestQuoteQualityGatesRejectStaleSkewedIndicativeAndMissingFields |
| Origin and contract inventory · autodata/alpaca.go snapshotChain, auto.go evaluatePair | One returned marker could confer verified entitlement on a partly unmarked response or label both legs. A missing nested side could borrow a top-level price without its own feed/time. Bad series disappeared from complete coverage. Require all markers for verification, reject inconsistent pairs, keep sides together and mark omitted malformed or foreign series partial. | Same two Alpaca test groups above |
| Corporate actions and spreads · optionsdata/provider.go, observe/metadata.go | A 100-share deliverable in a different named equity passed. Enrichment could erase an adjustment flag or ignore it without details. A cached midpoint of 1 hid a 40% width at .20/.30. Reject named mismatches, preserve positive adjustment evidence and recompute width from current sides. | Foreign-deliverable case, TestEnrichmentCannotClearAdjustment, TestSpreadUsesCurrentSides |
| Replay and observation cutoffs · optionsdata/chain.go ParseChainJSON, observe/record.go | Injected time hid a future file as_of. A future stock observation was merely tagged. Reject future source snapshots, underlying, leg quote/trade and future dated liquidity before storage. | TestObservationCutoff, TestReplayCannotRedateFutureChain, TestExitWindowDoesNotBackfillLateData |
| Calendar · marketcalendar/marketcalendar.go | A 15:75 close normalized to 16:15. RFC3339 timestamps could cross the declared day and duplicate sessions silently selected the first close. Reject these inputs and classify early only before 16:00. | TestInvalidSessionClocks and existing DST, cache and early-close cases |
| Quota and recovery · observe/store.go index, checkpoint, append | A truncated gzip with a matching name suppressed retry. The old quota shortcut skipped remaining entries in an already-full directory. Count rounded reservations across the directory, validate one decompressed record through EOF, match class, version, WAIT, symbol, feeds, key and filename, and fail closed on corruption or duplicate identity. Bound each decoded record to 100 MB on write and restart. Preserve earlier v1 replay feed conventions. | TestCheckpointRequiresValidatedRecord, TestFullArchiveValidatesEveryEntry, TestReplayCheckpointFeedCompatibility, TestResumeAndQuota |
| Fixed historical exits · research/exit_rule.go, walkforward.go | Two map entries alone could score even a post-target or crossed quote. Check snapshot identity, rule, exact computed target, leg IDs, OPRA markers, two-sided books and existing profile age/skew limits. Synthetic exits count toward disqualification. At .12 debit, $2.16 fees and .01 stress per transaction, reserve $18.16 instead of $16.16. Immediate .09 credit gives −$9.16 net. | TestFixedExitIntegrityAndFourLegCosts. Prior synthetic fold tests now supply matching times and feed fields. |
| Directional dates and windows · direction/data.go | Timestamp prefixes could give the wrong exchange day, duplicates overwrote indices, and a missing symbol bar could move t+h beyond the SPY purge. Normalize dates in New York, require unique increasing sessions and matching master endpoint. The volatility slice took 21 returns. Correct the inclusive start to obtain the frozen 20. | TestMasterSessionAlignment, TestVol20ExactlyTwentyReturns |
| Overlap · direction/walkforward.go and research/walkforward.go | Training purges alone allowed final development scores to use outcomes touching confirmation. Exclude crossing development endpoints from scoring and keep original entry-based confirmation boundary. A synthetic 320-session, three-step example had 30 such directional rows. | TestDevelopmentEndpoints, TestPurgedWalkForwardExcludesOverlappingLabelsAndBlocksSynthetic |

Changes to directional mechanics implement the existing definitions. Published numbers describe the old implementation and may differ under corrected code. No updated estimates, hypothesis changes, reinterpretation or recovery of the consumed holdout.

## Reviewed clean within the stated scope

* **Pricing and feasibility.** autodata/auto.go evaluateAllVerticals groups by expiry and type, checks signed millistrike widths and sorts before TopN. risk/pricing.go EvaluateDebitSpread crosses ask minus bid on entry and bid minus ask on reversal. The sum of leg widths is already in that difference. feasibility/grid.go Calculate and Cell.add use all-in cents and avoid counting detailed and generic cap failures twice. TestSyntheticOnly checks the $14.16 base fit, $3 displayed friction, stressed exclusion and WAIT. The stress reserve bug was in the separate historical evaluator.
* **Collection and calendar.** cmd/options-scout/observe.go requires explicit live selection or a fixture for writes. observe/run.go bounds requests by bucket and session close. observe/record.go separates replay, indicative and unverified origin and computes exits from adjacent cached sessions. optionsdata/dte.go compares civil dates without elapsed-hour DST drift. Unknown earnings remains blocking. The 100,000,000-byte limit, private staging, locking, sync, rename, interrupted-file reservations and dry-run behavior remain in place. No evidence that the previous early return admitted extra writes. Its defect concerned accounting and inspection.
* **Causality on aligned synthetic bars.** direction/data.go uses trailing indicators and same-day market/sector joins. direction/walkforward.go processSplit and direction/model.go fit preprocessing on training samples. TestBuildDatasetPointInTimeAndForwardLabel perturbs future observations. cmd/options-scout/direction.go reads a separate underlying archive. No path found joining that adjusted archive to option strikes.

## Price basis and remaining limitations

| Calculation | Appropriate basis |
|---|---|
| Phase C relative trends, volatility, RSI and adjusted close-to-close labels | Consistent split/dividend-adjusted bars for that frozen return convention only. A common multiplicative rebasing cancels in ratios. Cross-action intervals, rounding, volume adjustments, restatements and survivorship still need vintage checks. A present-day adjusted archive cannot prove availability at the historical decision. |
| Strike matching, spread width, debit, exercise and expiry payoff | Contemporaneous nominal prices in the same units as the dated contract and deliverable. Never join back-adjusted spot to historical nominal strikes. Unknown or changed settlement terms preclude study use. |
| SPY magnitude, HV, baseline and matched outcome | [Protocol v1](phase4_spy_expected_move_protocol_v1.md) uses only consistent unadjusted SIP midpoints, with ordinary cash distributions reflected in price and unit-changing events excluded. No adjusted return substitution. |

The old calendar fallback in optionsdata/dte.go and research.TargetExitTimestamp covers only selected holidays. A cached session gap can misidentify a preceding session. Validate full dated exchange calendars before relying on a target. Neither a start-stamped candle nor a daily liquidity date proves publication time. Identically unmarked option legs remain unverified even if mechanically priceable. A returned marker cannot independently prove rights. The collector records a stock trade clock, insufficient for synchronized stock midpoints. Live coverage, conditions, actual fills and historical completeness remain unknown.

Checkpoint validation detects structural corruption and mismatched identity, without authenticating the provider or defending against deliberate rewrites. Restart now reads compressed records. Use a dedicated archive and isolate fixtures. The cap measures rounded regular files, excluding directory overhead and memory. A corrupt checkpoint requires inspection before restart, superseding the filename-only recovery note in the [earlier pilot](forward_collection_readiness.md).

Date clustering within a day does not address serial dependence of overlapping multi-session returns. The legacy options evaluator pools out-of-sample predictions for its aggregate metrics and separately reports holdout metrics. It is unsuitable for the new study. V1 specifies paired session blocks, an embargo and separate confirmation. No [acquisition](databento_opra_acquisition_plan.md) or study is authorized by this report.

## Offline checks from repository root

```sh
gofmt -l cmd internal
GOWORK=off go test -count=1 ./...
GOWORK=off go vet ./...
GOWORK=off go build -buildvcs=false -o options-scout ./cmd/options-scout
python3 scripts/phase4_opra_budget.py | cmp - docs/research/databento_opra_acquisition_plan.json
python3 - <<'PY'
import hashlib, json, pathlib
root = pathlib.Path('docs/research')
entry = json.loads((root / 'phase4_spy_expected_move_protocol_v1.json').read_text())
digest = hashlib.sha256((root / entry['file']).read_bytes()).hexdigest()
assert digest == entry['sha256']
print(digest)
PY
```

Race verification (`GOWORK=off go test -race -count=1 ./...`) was additionally run on Penguin x86_64 after this review: exit 0, no data-race warnings. These checks require no study data or credentials.
