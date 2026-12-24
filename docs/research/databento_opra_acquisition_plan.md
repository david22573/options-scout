# Databento OPRA.PILLAR · SPY acquisition feasibility

**2026-12-23 · WAIT · public documentation only.** No Databento credential found in the environment, repository dotenv/config or standard local Databento config locations. No authentication, estimate calls, samples, downloads, agreement, payment or account changes. Verified request cost **unknown**. [Machine-readable assumptions and estimates](databento_opra_acquisition_plan.json) are hypothetical budgets. They confer no spending authority.

**Conclusion.** A minute snapshot is a cheap format check, but cannot certify the [frozen study](phase4_spy_expected_move_protocol_v1.md). The plausible narrow route requires a daily SPY definition inventory and only five seconds of update data for two contracts. No entire quote chain, continuous tick archive or option exit is needed. Feasibility still depends on historical stock NBBO, original receipt clocks, quote conditions, complete contract terms, calendar coverage and rights. If those cannot be proved, stop. None of these windows designates a validation sample.

## Verified public product facts

The [dataset catalog](https://databento.com/datasets/OPRA.PILLAR), [dated rollout](https://databento.com/blog/opra-improvements-coming-soon) and [OPRA specification](https://databento.com/docs/datasets/opra-pillar) distinguish the following coverage. Recheck ranges, outages and entitlements per date before any future acquisition.

| Schema | Published history and study role |
|---|---|
| definition | From 2013-04-01. [Point-in-time reference](https://databento.com/docs/schemas/instrument-definitions) includes listing fields, expiration, strike and series identifiers. Verify each field and supplement with dated OCC adjustment and deliverable evidence. |
| cbbo-1m | From 2013-04-01. [Interval schema](https://databento.com/docs/schemas/bbo) reports interval end in ts_recv and last **trade** time in ts_event. An interval without updates or trades can be absent. Trade activity alone cannot refresh an old quote. |
| cmbp-1 | From 2023-03-28. [Consolidated updates](https://databento.com/docs/schemas/whats-a-schema) include trades. Require actual quote changes and usable OPRA block and capture timestamps. Reject bad receipt flags or incomplete reconstruction. |
| cbbo-1s, tcbbo | From 2023-03-28. Interval and trade-conditioned snapshots respectively. Neither proves last quote update age. |
| trades, OHLCV, statistics | From 2013-04-01. Early statistics limited to aggregate OI. No midpoint substitution. Status appears in catalog, historical range and halt completeness require checking. |
| MBO, MBP-1, MBP-10 | No order-level or regional depth product established here. CMBP-1 superseded MBP-1 on OPRA. Do not budget an unrelated depth schema. |

Pre-2023-03-28 coverage is subsampled with unreliable receipt time. Five trailing years ending at this review cannot support the strict update design. A shorter span after that date only clears the schema-start constraint. Date ranges are UTC. Use historical raw symbols with their day-specific mappings. IDs can change. OPRA expiration UTC midnight encodes a civil date.

## Minimal request design for a future authorized pilot

1. **Check access without downloading.** With a separately authorized key, use [historical metadata](https://databento.com/docs/api-historical/metadata?lang=python) list_schemas, get_dataset_range and list_unit_prices for OPRA.PILLAR. For every proposed slice pass the same dataset, schema, symbols, stype_in, start and end to get_billable_size and [get_cost](https://databento.com/docs/api-historical/metadata/metadata-get-cost?lang=python). Save inputs, entitlement, UTC time, bytes, prices, warnings and estimate separately. Sub-ten-minute ranges may be overestimated, as can definitions away from UTC midnight. Do not expand paid requests to match estimator bins. Optional condition/record-count checks and retries are extra calls. No data request is part of this preflight.
2. **Find the actual ATM pair.** For each full session d, convert T = 15:45 ET with IANA timezone rules (19:45 UTC in EDT, 20:45 UTC in EST). Plan one definition request for [d 00:00 UTC, d+1 00:00 UTC), stype_in=parent, [SPY.OPT](https://databento.com/blog/real-time-tick-data). This covers daily definitions and updates. Isolate all messages unavailable before T, including later listings. Require complete as-of inventory, expiration/strike/type, ordinary deliverables, action history, active status and unambiguous underlying. Use contemporaneous raw SIP spot. Minimize distance to 14 civil days in 12–16, earlier first, then distance to spot, lower first. Include weekly listings. Never guess a Friday, infer a strike grid or select retrospectively by quote survival.
3. **One alternative per day.** Use stype_in=raw_symbol with both exact returned 21-character padded OSI symbols together. For a CBBO format pilot request the single interval closing at T, indexed by its end, e.g. [T,T+1 second) under inclusive-start/exclusive-end semantics. Verify filter semantics and keep only the exact boundary. Never use that row to infer receipt before T. For the study instead request cmbp-1 [T−5 seconds,T). Require the complete two-sided updates and synchronization in the protocol. If no valid update, record a gap. No wider search. At 10,000 series a single full-chain minute could contain 10,000 rows versus two. A 390-minute chain could contain 3.9 million. The parent query is for metadata only.
4. **Separate inputs.** Budget [SPY SIP quotes](https://docs.alpaca.markets/us/v1.4.2/reference/stockquotes-1) for the same five seconds at entry and matched maturity, no more than 2N logical windows before pagination for N pairs. Reuse identical windows. For the baseline also need every training and warm-up session's close-minus-15-minute stock window (777 sessions before evaluation) and intervening sessions. Existing adjusted bars and a SIP request flag cannot prove raw NBBO availability. In particular a historical stock quote timestamp may lack an independent availability clock. Unknown timing blocks v1. Price stock rights, session/status data and OCC notices separately.

## ESTIMATE / UNVERIFIED · no authenticated rate or volume

[Databento's options page](https://databento.com/options) advertises OPRA **from $0.04/GB**. That is not a schema quote. The [public pricing page](https://databento.com/pricing) and public estimator did not establish prices for these exact requests. The [usage FAQ](https://databento.com/docs/faqs/usage-pricing-and-data-credits) describes byte metering on uncompressed binary data. Exclude credits from all calculations. All dollar columns below use explicitly assumed rates to illustrate sensitivity. No minimum invoice, tax, license or other-feed cost is modeled.

* Assume N sessions, 252/year. Plan 3 catalog calls + 2 estimates × 2 slices × N, then 2N potential historical requests. Total 3+6N Databento calls, with no pagination, retries or batch polling. A metadata-only pilot with symbols already known needs seven calls to estimate both slices. Without authorized inventory and spot, only the definition slice can initially be scoped exactly.
* Assume 10,000 definition rows/day including updates at 520 bytes each. D = 5,200,000N bytes. For cbbo-1m assume 2 × 80N = 160N bytes (M). For cmbp-1 assume 20 messages/second/leg × 5 seconds × 2 × 80N = 16,000N bytes (U). Sizes are planning inputs based on [DBN record layouts](https://github.com/databento/dbn/blob/main/rust/dbn/src/record.rs), subject to format/version and metering. Row counts are scenarios, never measured here. Halving definition count halves D. A tenfold update burst multiplies U by ten.
* For Q = M or U, assumed cost in USD = (D × definition rate + Q × quote rate)/1e9. Use $10/GB definitions and $1/GB for either quote schema purely as budget examples. Stress definitions at $100/GB. These are independent placeholders, neither a tariff nor a price bound. Replace each with its actual schema estimate. Local bytes = ceil((D+Q)/4) + 8,192N assuming 4:1 compression and modest indexing. Allow extra space for headers, mappings, working copies and stock records. Decimal MB below.

| Sessions | Metadata + data = calls | MB D+M / D+U | Local MB minute / updates | USD minute / updates | USD updates with $100 definitions |
|---:|---:|---:|---:|---:|---:|
| 1 pilot | 7 + 2 = 9 | 5.20016 / 5.216 | 1.308 / 1.312 | 0.05200016 / 0.052016 | 0.520016 |
| 20 | 83 + 40 = 123 | 104.0032 / 104.32 | 26.16 / 26.24 | 1.0400 / 1.0403 | 10.4003 |
| 60 | 243 + 120 = 363 | 312.0096 / 312.96 | 78.49 / 78.73 | 3.1200 / 3.1210 | 31.2010 |
| 252 | 1,011 + 504 = 1,515 | 1,310.44032 / 1,314.432 | 329.67 / 330.67 | 13.1040 / 13.1080 | 131.0440 |
| 756 (3 years) | 3,027 + 1,512 = 4,539 | 3,931.32096 / 3,943.296 | 989.02 / 992.02 | 39.3121 / 39.3241 | 393.1321 |
| 1,260 (5 years) | 5,043 + 2,520 = 7,563 | 6,552.2016 / 6,572.16 | 1,648.37 / 1,653.36 | 65.5202 / 65.5402 | 655.2202 |

Cheapest modeled data pilot with independently verified IDs already in hand is one two-symbol minute request, 160 bytes of records and $0.00000016 at the placeholder rate, before overhead or minimums. This cannot validate selection or synchronization. The first defensible timing pilot includes definitions and five seconds of updates (row one). Actual cheapest route remains unknown. Keep planning separate from the 100,000,000-byte observation archive. Even the 252-session local scenario exceeds that cap. No cap change, automatic pruning or archive creation.

## Access and retention gates

* Historical usage pricing has no monthly subscription per the FAQ. Expect a Databento account in good standing, API key, [payment verification](https://databento.com/blog/why-payment-information-required/), applicable terms, subscriber classification and historical entitlements. No broker or live plan identified as a prerequisite. Confirm any minimum, license fees, eligibility and delay for this user. The FAQ describes $125 in new-team credits expiring after six months. No eligibility assumed.
* [User agreement §§1.1 and 1.5](https://databento.com/legal/user-agreement) makes internal use conditional on account and third-party terms. Confirm personal research, automated non-display use, storage period, backup, derived outputs and deletion duties with the applicable OPRA and stock licenses before access. No redistribution, publication of raw records or sharing assumed. A 30-day batch re-download period confers no archive right. [§9.3](https://databento.com/legal/user-agreement/terms-and-termination) ends access and use on termination. No perpetual retention or post-termination research assumed.

Reproduce all arithmetic offline from the repository root.

```sh
python3 scripts/phase4_opra_budget.py | cmp - docs/research/databento_opra_acquisition_plan.json
```
