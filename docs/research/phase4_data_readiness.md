# SPY expected move · data readiness

**DATA_ACCESS_BLOCKED · WAIT · 2026-12-23.** No eligible archive exists. No Databento credential is present (`DATABENTO_API_KEY` unset, absent from `.env`). No authenticated estimate, sample, download, agreement or purchase has occurred. The offline harness accepts a normalized archive only after external audits certify every field below; a request parameter or vendor file name alone certifies nothing. See the [frozen protocol](phase4_spy_expected_move_protocol_v1.md) and [acquisition plan](databento_opra_acquisition_plan.md).

## Schema timing verification

The protocol needs the **last** two-sided quote state strictly before T = 15:45:00 ET, with source event and trustworthy receipt/availability times both in [T−5s, T), contiguous sequence, and max−min ≤ 1 second across SPY, call and put on **each** clock.

* **CBBO-1m is not sufficient.** Per [Databento's interval schema](https://databento.com/docs/schemas/bbo), the row ends at T in `ts_recv` and `ts_event` carries the last **trade** time. An interval with no updates or trades can be absent, and trade activity alone cannot refresh an old quote. A minute boundary cannot prove quote age, sequence, condition or dual-clock receipt before T. The harness rejects `OptionSchema="cbbo-1m"` outright.
* **Required option feed:** `cmbp-1` (OPRA.PILLAR consolidated updates, published history from 2023-03-28) over the single window [T−5s, T) for exactly the two raw OSI legs. It must carry actual quote updates, OPRA block/capture timestamps and usable receipt flags. Missing or unverified update = gap; no wider search, no carry.
* **Required stock feed:** raw unadjusted US consolidated SIP SPY NBBO **updates** (`sip_nbbo_updates`, e.g. read-only Alpaca historical stock quotes with explicit SIP entitlement, condition and original timestamp). Adjusted bars, trade clocks, IEX, or a quote timestamp without an independent availability clock do not qualify. If the provider cannot prove publication time and condition, the study stays blocked.
* Pre-2023-03-28 data is subsampled with unreliable receipt time for this design. A historical origin additionally requires every decision cutoff to precede `now` at run time.

## Archive contract accepted by `cmd/spy-study`

Top-level provenance strings must all be non-empty and independently auditable: `Protocol` (= frozen SHA-256), `Vintage`, `Calendar`, `Rights`, `ClockAudit`, `CoverageAudit`, `ActionAudit`. `Origin` is `synthetic` (fixtures, never publishes metrics) or `historical`. `PriceBasis` must be `unadjusted_usd`; `StockSchema` `sip_nbbo_updates`; `OptionSchema` `opra_cbbo_updates`.

| Field | Requirement |
|---|---|
| `ClosedWeekdays` | Dated full-day closures from 2027 onward (no weekends), including 2027-01-01. Emergency closures and dated revisions belong here and in each session's `Revision`. |
| `Sessions` | Consecutive SPY sessions starting on the first open 2027 weekday. Each has `Date`, `Close` (HH:MM ET; full = 16:00, early close allowed but non-full), `Revision`, `Vintage`, `CalendarAvailable` (0 < value < cutoff), `FullJoint`, `Verified`, `Halted`, `InventoryComplete`, `Scheduled` (full future expiry dates known at the decision). Cutoffs and calendars are validated as one unbroken grid. |
| `Stock` | Updates with `Feed="SIP"`, `Kind="quote"`/`"trade"`, `Condition="firm_regular"`, `Instrument="SPY"`, `Verified`, `Sequence` contiguous from 1, `0 < Event ≤ Receipt < cutoff`, both clocks ≥ cutoff−5s. Trades may precede but never refresh the quote. Two-sided book, positive sizes, SPY spread/mid ≤ 0.001. |
| `Definitions` | Point-in-time inventory (`Sequence` contiguous, `Available < cutoff`, `Verified`, `Change` = add/replace/delete, `ID != "SPY"`). Standard terms only: underlying/root `SPY`, American, physical, deliverable `100 SPY`, multiplier 100, unadjusted, positive strike and valid expiry date. |
| `Options` | Per-instrument updates with `Feed="OPRA"`, `Kind="quote"`, `Condition="firm_regular"`, verified, contiguous sequence, both clocks ≥ cutoff−5s and < cutoff, two-sided, option spread/mid ≤ 0.10. |
| `Actions` | `Kind` in ordinary/split/special/reorganization/deliverable, `Effective` date, `Published` nanosecond clock. Future declarations are never used for selection; ordinary cash distributions remain in raw prices. |
| Synchronization | Min/max of event clocks and of receipt clocks across stock, call and put each ≤ 1 second. |

`Run` requires the fixed window plus runoff only (evaluation: sessions 778–1281 plus ≤16 runoff; confirmation: sessions 1298–1549 plus runoff and a separately authorized, internally verified prior evaluation ledger). Historical runs require the exact sealed signal ledger and refuse revised signals. Reports return `WAIT`, `DATA_ACCESS_BLOCKED` and null coverage/metrics until a genuine eligible archive exists.

## Impact of one missing stock observation (v1 unchanged)

A single absent SPY midpoint at session 850 defeats the evaluation window under otherwise clean synthetic inputs. `TestGapPropagation` measures the frozen mechanics:

| Case | Missing regimes | Evaluation forecasts | Paired / 504 | Paired coverage | Non-overlapping | Gates / status |
|---|---|---:|---:|---:|---:|---|
| Stock midpoint absent at session 850 | sessions 851–1123 (273), recover at 1124 | 230 | 229 | 45.4% | 22 | fails ≥80% paired coverage → `INCONCLUSIVE` |
| Option-only quote absent at session 850 | none | 503 | 503 | 99.8% | 46 | gates pass → `NO_DEMONSTRATED_IMPROVEMENT` (synthetic flat data) |

The stock gap kills HV for 21 subsequent sessions and regimes for the next 252 trailing-HV checks; one forecast also loses its maturity outcome because the 14-day expiry lands on the gap. Option gaps affect only their own forecast and label. This follows the freeze, which forbids imputation or window widening. Real collection must therefore demonstrate near-continuous SPY coverage before budgeting years of data.

## Source record → normalized archive mapping and blocked dependencies

`Import` accepts only the normalized shape; a raw vendor response is not an archive. Each mapping below must be audited externally and is **BLOCKED** until evidence exists.

| Source record/field | Normalized target | Requirement and current status |
|---|---|---|
| OPRA.PILLAR `cmbp-1` quote message: instrument id, bid/ask px and size, quote condition, source event and capture timestamps, source sequence | `Update`: `Feed="OPRA"`, `Kind="quote"`, `Instrument`, `Bid`, `Ask`, `BidSize`, `AskSize`, `Condition`, `Event`, `Receipt`, `Sequence`, `Verified` | Actual consolidated quote changes only; `Event` = OPRA block time, `Receipt` = capture/receipt time; both in [T−5s, T), `Event ≤ Receipt`; map venue quote conditions explicitly to `firm_regular`; unsupported/ambiguous condition → **BLOCKED**, reject row. |
| OPRA.PILLAR `cmbp-1` trades | `Kind="trade"` entries retained in sequence | Never refreshes a quote; still consumes sequence and must be verified. Dropped trades that leave a sequence gap reject the state → gap. Sequence scope mapping is **BLOCKED** pending vendor sequence documentation. |
| `cbbo-1m` / `cbbo-1s` / `tcbbo` interval snapshots | none | **BLOCKED**: interval end in `ts_recv`, last trade in `ts_event`; cannot prove last quote update, receipt before T, sequence continuity or conditions. Harness rejects `OptionSchema` other than `opra_cbbo_updates`. |
| OPRA.PILLAR daily `definition` / instrument reference: raw symbol, underlying, root, expiry, strike, right, style, settlement, deliverables, multiplier, adjustment flags, change type, availability timestamp, sequence | `Definition`: `ID`, `Expiry`, `StrikeMilli`, `Right`, `Underlying`, `Root`, `Style`, `Settlement`, `Deliverable`, `Multiplier`, `Change`, `Available`, `Sequence`, `Verified`, `Adjusted` | Point-in-time daily inventory (`InventoryComplete`). Expiry from printed civil date, not UTC midnight interpretation; strike from exact decimal; only standard `100 SPY` American physical unadjusted terms; add/replace/delete sequence complete. Missing deliverables, ambiguous identity, adjusted terms or incomplete history → **BLOCKED**; affected series excluded. |
| OPRA status/halt feed | `Session.Halted`, `Session.Verified`, `Session.FullJoint` | Full joint scheduled session only; unscheduled closures/halts must be demonstrated per date. Missing status coverage → **BLOCKED** (session marked a gap, not silently accepted). |
| SIP/NBBO stock updates (e.g. Alpaca historical stock quotes): quote timestamp, availability clock, bid/ask/size, condition, sequence, entitlement | `Stock`: `Feed="SIP"`, `Kind="quote"`, `Instrument="SPY"`, prices/sizes, `Condition`, `Event`, `Receipt`, `Sequence`, `Verified` | Raw unadjusted consolidated SIP midpoint with explicit entitlement and firm-regular condition. Independent availability/receipt clock and full quote-condition mapping are **BLOCKED**; a trade or bar timestamp, IEX, or adjusted close is unsupported. |
| Exchange calendar: session dates, early closes, full-day closures, DST, dated revisions | `Session.Date`, `Close`, `Revision`, `FullJoint`, `CalendarAvailable`; `Archive.ClosedWeekdays`, `Archive.Calendar` | Versioned America/New_York calendar, revision availability strictly before decision cutoff. Cached Alpaca calendar ends 2026-12-31 and is insufficient for 2027+; dated 2027 revision coverage → **BLOCKED**. |
| OCC notices, issuer dividends/splits/special distributions/deliverable changes | `Action`: `Effective`, `Kind`, `Published`; `Archive.Actions`, `ActionAudit` | Only declarations with `Published < cutoff` may affect eligibility; unit-changing events exclude affected horizons; ordinary cash distributions remain in raw prices. Dated complete notice history → **BLOCKED**. |
| Provider/vendor sequence and capture completeness | `Update.Sequence`, `ClockAudit`, `CoverageAudit` | Code requires per-instrument contiguous `+1` sequence in the normalized stream (first positive, no gaps), but a local counter alone cannot prove no provider updates were omitted or filtered. Provider sequence scope, gap policy and capture completeness audit → **BLOCKED**; unproven mappings reject the archive. |
| Rights/licensing, price basis, schema names, vintage and audit references | `Rights`, `PriceBasis`, `StockSchema`, `OptionSchema`, `Vintage`, `Origin`, `*Audit` strings | Non-empty audit strings are only declarations, not authentication. OPRA/SIP retention, derived-output and non-display rights → **BLOCKED** pending written confirmation. |

### External controls for pre-outcome recording and one-time confirmation

* `Record` emits the last decision signal for a prefix ending on a grid session; `prepare` rejects historical sessions whose cutoff is not yet past `now`. It proves the signal derives from the supplied prefix, but a prefix that already elapsed can be replayed later. True pre-outcome capture therefore depends on an externally trusted clock or an independently retained, timestamped ledger; local file times are not sufficient proof.
* `Run` for historical archives requires the exact canonical JSON-lines forecast ledger and fails on any byte difference. That proves reproducibility against the retained forecast, not when the file was created.
* Confirmation requires `--confirmation`, a non-empty `--authorization` reference, and a prior evaluation report that passes structural checks and is recomputed from the archive's evaluation prefix (`verifyPrior`). The authorization string is an operational record, not a cryptographic grant; one-time use, embargo compliance and no peeking remain procedural controls backed by an independent custodian and audit log.
* Synthetic runs never publish metrics; historical archives must carry the frozen protocol digest and source audits. `Run` refuses shortened or extended study windows beyond the fixed window plus runoff.

## Archive size bound and import ceiling

`TestSyntheticArchiveWithinLimit` encodes the minimal complete 1,297-session synthetic fixture (three instruments/updates per session, two standard definitions) and measures **1,888,812 bytes**, about **1,456 bytes per session**. At that fixture density the 100,000,000-byte import limit holds roughly 68,000 sessions; real OPRA/SIP updates, audit metadata and multiple updates per clock will be larger. `Import` enforces the cap before decoding, rejects duplicate keys (case-insensitive) and unknown fields, and rejects trailing content. Normalized archive size must be measured on the actual acquisition before assuming it fits; the pilot's separate planner archive is not the archive format.

## Reproducible preflight and cost estimation

`scripts/phase4_pilot.py` is dry-run by default. It plans a bounded 20-session pilot (weekdays 2026-10-01 through 2026-10-28, 100 slices: daily OPRA definitions/status, two-leg cmbp-1 [T−5s,T) when audited OSI pairs are supplied, and SIP definition/status/cmbp-1 windows including the runoff date). It reports the 100,000,000-byte cap, `acquisition_enabled: false`, and never calls `timeseries.get_range`. With `--estimate` it uses `DATABENTO_API_KEY` only for metadata endpoints (`list_schemas`, `get_dataset_range`, `list_unit_prices`, `get_billable_size`, `get_cost`) and stops with `DATA_ACCESS_BLOCKED` when the key is missing; no data is downloaded.

The report's `completeness` block separates inventory slices, stock slices and runoff dates, supplied/missing option-pair sessions, maturity expiry coverage, warnings, unpriced dependencies and priced-versus-estimated slice counts. `slice_estimate_complete` is true only when every planned slice is priced error-free, no warning was returned, and all 20 option pairs were supplied; `total_usd` is populated only then. Even a complete slice estimate sets `study_estimate_complete: false` because unpriced dependencies remain (calendar revisions, OCC actions, clock/sequence audit, licensing, prospective history). Partial subtotals are reported as `priced_slices_usd` and never as a complete estimate.

```sh
python3 -m unittest discover -s scripts -p 'test_phase4_pilot.py' -v
python3 scripts/phase4_pilot.py                        # dry run, no key needed
python3 scripts/phase4_pilot.py --pairs pairs.json     # audited {"YYYY-MM-DD": ["SPY   ...C...", "SPY   ...P..."]}
python3 scripts/phase4_pilot.py --estimate             # metadata-only; needs separate authorization + key
python3 scripts/phase4_opra_budget.py | cmp - docs/research/databento_opra_acquisition_plan.json
```

Unverified items remain: real per-schema rates and entitlements, OPRA/stock license terms for retention and derived outputs, complete dated US calendar and closures, OCC adjustment/deliverable history, and the prospective 777-session warm-up/training history. The 20-session pilot is a format/timing check only and is not a validation sample. Any acquisition requires separate authorization; this document grants none.
