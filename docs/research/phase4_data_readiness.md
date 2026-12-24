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

`Run` requires the fixed window plus runoff only (evaluation: sessions 777–1281 plus ≤16 runoff; confirmation: 1297–1549 plus runoff and a separately authorized, internally verified prior evaluation ledger). Historical runs require the exact sealed signal ledger and refuse revised signals. Reports return `WAIT`, `DATA_ACCESS_BLOCKED` and null coverage/metrics until a genuine eligible archive exists.

## Reproducible preflight and cost estimation

`scripts/phase4_pilot.py` is dry-run by default. It plans a bounded 20-session pilot (weekdays 2026-10-01 through 2026-10-28, 100 slices: daily OPRA definitions/status, two-leg cmbp-1 [T−5s,T) when audited OSI pairs are supplied, and SIP definition/status/cmbp-1 windows including the runoff date). It reports the 100,000,000-byte cap, `acquisition_enabled: false`, and never calls `timeseries.get_range`. With `--estimate` it uses `DATABENTO_API_KEY` only for metadata endpoints (`list_schemas`, `get_dataset_range`, `list_unit_prices`, `get_billable_size`, `get_cost`) and stops with `DATA_ACCESS_BLOCKED` when the key is missing; no data is downloaded.

```sh
python3 scripts/test_phase4_pilot.py
python3 scripts/phase4_pilot.py                        # dry run, no key needed
python3 scripts/phase4_pilot.py --pairs pairs.json     # audited {"YYYY-MM-DD": ["SPY   ...C...", "SPY   ...P..."]}
python3 scripts/phase4_pilot.py --estimate             # metadata-only; needs separate authorization + key
python3 scripts/phase4_opra_budget.py | cmp - docs/research/databento_opra_acquisition_plan.json
```

Unverified items remain: real per-schema rates and entitlements, OPRA/stock license terms for retention and derived outputs, complete dated US calendar and closures, OCC adjustment/deliverable history, and the prospective 777-session warm-up/training history. The 20-session pilot is a format/timing check only and is not a validation sample. Any acquisition requires separate authorization; this document grants none.
