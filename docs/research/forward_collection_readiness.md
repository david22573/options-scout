# Forward observation pilot

**Offline replay verified. Live observation untested. No verified consolidated archive.** The `observe` command records research diagnostics and always returns WAIT. It never invokes a recommendation, a trading host, an earnings API or an execution service. No daemon or automatic schedule was installed.

## Reproduce offline

Run from the repository root after building. The default session cache is the existing local `data/calendar/alpaca_calendar.json`, outside git. If absent, pass an authorized cache using `--calendar PATH`. The Go tests contain their own calendar and do not require credentials or the local cache.

```sh
GOWORK=off go test -count=1 -v ./internal/observe
./options-scout observe --dry-run
pilot=$(mktemp -d)
./options-scout observe --dry-run --replay-dir examples/replay/pfe_small_account --symbols PFE
for pass in 1 2
do
  ./options-scout observe --replay-dir examples/replay/pfe_small_account --symbols PFE \
    --out-dir "$pilot" --max-observations 1 --max-duration 30s --max-storage-bytes 100000000
done
gzip -t "$pilot"/*.jsonl.gz
gzip -dc "$pilot"/*.jsonl.gz | python3 -m json.tool
```

A replay reads the fixture clock for a single pass. Dry-run plans keys for the current session without fetching chains, creating a directory or mutating checkpoints. The second pass skips the committed key. Observed with the local 2026 calendar and Go build on Termux, first and second runs gave these values.

```json
{"schema_version":1,"source":"synthetic_pfe","contracts":5,"pairs":4,"compressed_bytes":2528,"reserved_bytes":4096,"first_written":1,"second_written":0,"second_duplicates":1,"decision":"WAIT"}
```

## Bounded market-data mode

The following is usage documentation only. No live requests were made for this implementation. Confirm raw data retention permission and calendar coverage before collecting. Use the same dedicated output directory for the whole pilot.

```sh
./options-scout observe --live --feed indicative --interval 30m --max-duration 32m \
  --max-observations 20 --max-storage-bytes 100000000 --out-dir data/observations
```

* Default universe is SPY, QQQ, IWM, F, PFE, SOFI, NU, T, BAC, INTC in sequence. A count is one new symbol snapshot. Defaults are ten snapshots, two minutes and 30-minute intervals, with a one-minute minimum interval. Use `--symbols PFE` to reduce scope. Time, count, close and storage independently bound collection. A failed request stops the pass and leaves prior records intact.
* An open session from the cached exchange calendar is mandatory. Live uses system time, replay uses the fixture. The process exits outside a cached session, including holidays and uncovered dates. Buckets begin at session open. The first snapshot uses the current bucket with actual observation time recorded separately. Missed buckets are never filled retrospectively. An incomplete or outdated cache can misidentify a prior session. Validate complete coverage through the furthest expiration. The local cache ends December 31, 2026.
* `--live` selects Alpaca market data explicitly. The adapter requests the underlying latest trade with its timestamp and a 1–21 calendar DTE chain, including near-expiry exit legs. It follows up to five 1,000-row pages with existing bounded retries. Check partial coverage and quote timestamps. No subscription fallback. `--feed` defaults to indicative even if the scanner configuration requests OPRA. Explicit OPRA requires entitlement and was denied in the [prior audit](../DATA_CAPABILITY_AUDIT.md). IEX is a single-venue stock feed.
* Version 1 stores underlying, chain, per-ID quote ages in seconds, requested and returned feed, entitlement, each leg's ID, expiry, type, strike, multiplier, deliverables, bid/ask and sizes, quote time, delta/gamma/theta/vega/rho, IV, dated volume and OI with known flags. The existing numeric parser cannot distinguish omitted Greeks from true zeros. Treat zero analytics as unknown for research. Missing timestamps produce null ages. Future leg timestamps or duplicate/missing IDs stop the snapshot.
* Dated OI and settlement details were absent from audited data-host snapshots. Unknown fields remain unavailable. Optional `--metadata-dir PATH` reads local `SYMBOL.json` in [chain format](../../internal/optionsdata/chain.go) with top-level `source`, RFC3339 `as_of`, `symbol` and `contracts`. Require same exchange day, no future timestamp, matching ID/expiry/type/strike, dated nonnegative known OI, and explicit `deliverable_details` for settlement enrichment. Quotes are never copied from that file. Source, timestamp and match count are recorded. No such live file was supplied.
* Files have separate `replay_`, `indicative_`, `unverified_` and `verified-opra_` prefixes. Replay stays replay even for the synthetic OPRA labels. Any indicative leg contaminates the live snapshot. Only a complete chain with matching explicit OPRA request, returned feed and provenance on every leg plus verified entitlement gets the latter label. This describes origin alone. Never pool these partitions or treat a label as executable liquidity.
* Pair diagnostics reuse strict small-account vertical enumeration, conservative pricing and rejection codes over 7–21 DTE. Unknown earnings remains a blocker. These records never qualify trades or update the account or journal. The archive is separate from the existing forecast harness. It has no implicit conversion to evaluated outcomes.

## Scheduled exits

Entry records map each in-range expiration to 30 minutes before the preceding cached session closes (15:30 ET normally, 12:30 ET for a 13:00 close). A missing target is flagged. A running process inserts this slot even off cadence. During its first five minutes at most, the record identifies next-session expiration contracts in `scheduled_exit.contract_ids`. Each ID references actual quote fields and sizes in the same chain. Match both original OCC IDs, source, expiration and target. Preserve actual quote times, check skew and freshness and reject a post-target quote for an exact-time study. Neither a later snapshot nor a missing leg supplies that historical price. Missing observations remain gaps. An absent next session or empty exit set is flagged.

The collector must be running with capacity at that time. It never schedules a later service. Tests cover an early close and a scheduled raw exit, unverified/indicative partitioning, local metadata, closed sessions, quotas, dry-run, interrupted staging and resume. Live completeness and exit coverage remain unverified.

## Storage and recovery

One gzip JSONL segment per key. The key includes version, source, stock and options feed labels, symbol and session bucket epoch. Committed filenames form the checkpoint. A directory lock serializes writers on Linux/Termux. Each record is compressed in memory, checked against remaining budget, staged privately, synced, renamed and directory-synced. A crash before publication leaves an ignored incomplete file counted toward quota. Restart with the same directory and cadence. No existing files are pruned or rotated. External corruption requires inspection with `gzip -t` because the checkpoint indexes filenames. Replay labels are shared, so isolate unrelated fixtures.

The ceiling is 100,000,000 bytes per pilot directory including existing regular files, rounded up separately to 4 KiB blocks. Larger settings fail. Subdirectories and symlinks inside the archive are rejected. Directory overhead, filesystem-specific allocation and other directories are outside the cap. Avoid concurrent external writers. Stop on `storage_limit` and retain the archive for review.

For ten names at 30 minutes there are 13 normal slots each, including the exit slot. A 21-session month gives 2,730 symbol snapshots. Other intervals can add an off-grid exit. Estimates below use decimal MB and the reserved size. Only the first row was measured, on a tiny fixture.

| Per observation | Daily | 21 sessions | Fits 100 MB? |
|---|---:|---:|---|
| 2,528 bytes compressed, 4,096 reserved | 0.532 MB | 11.18 MB | Yes for fixture-scale records |
| 32 KiB assumed | 4.26 MB | 89.46 MB | Barely |
| 256 KiB assumed | 34.08 MB | 715.65 MB | No |
| 1 MiB assumed | 136.31 MB | 2,862.61 MB | Less than one day |

A month at that cadence allows only about 36.6 kB reserved per observation. Full ETF chains may exceed this substantially. Measure actual per-symbol size before projecting coverage. No capacity for a full month is assumed.
