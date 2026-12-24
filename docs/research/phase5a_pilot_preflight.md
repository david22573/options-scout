# Phase 5A · $50 short-term feasibility preflight

**Verdict — BLOCKED** · WAIT · 2026-12-23 Pacific · baseline `d6b0d67`

The [fixed pilot](phase4_short_term_feasibility_pilot.md) has a verified schedule and passed an offline rehearsal. **Do not start collection.** Permission to archive the data for this use is unconfirmed. A separate collection authorization is also outstanding. The current feeds can support exploratory diagnostics only, and the current strict evaluator blocks every indicative pair and every pair with unknown earnings coverage.

No live pilot, purchase, agreement acceptance, account change, trading request, forecast, holdout or service deployment occurred. The only external data calls were calendar and bounded entitlement GETs. Frozen v1, its timing, the $50 profile, qualification gates and manual-only safety rules remain unchanged.

## Calendar and fixed denominator

The existing calendar command fetched Alpaca paper-host `GET /v2/calendar` for 2027-01-01 through 2027-12-31 at **2026-12-24 02:59:13 UTC**. The separate ignored cache `data/calendar/phase5a.json` has SHA-256 `5f421e5cb4f7858c030748087d630e9c7e0821dcda0f0cd35d935a8da5eb219b`. Refreshing changes its timestamp and digest. The original cache remains intact.

All 251 dates, open/close times, New York offsets and early flags matched a weekday grid checked against [NYSE hours and holidays](https://www.nyse.com/trade/hours-calendars) and the [Cboe US options 2027 schedule](https://www.cboe.com/about/hours/us-options). Closed weekdays were Jan 1 and 18, Feb 15, Mar 26, May 31, Jun 18, Jul 5, Sep 6, Nov 25 and Dec 24. Nov 26 alone closed at 13:00 ET on the equity clock. The pilot uses the common regular window through 16:00 ET, even for options trading later. This verifies scheduled coverage, including Feb 2 and the 21-day expiry horizon through Feb 22. Future halts, emergency closures and calendar revisions remain unknown.

| Sessions | Full joint dates in 2027 |
|---|---|
| 1–5 | Jan 4, 5, 6, 7, 8 |
| 6–10 | Jan 11, 12, 13, 14, 15 |
| 11–14 | Jan 19, 20, 21, 22 |
| 15–19 | Jan 25, 26, 27, 28, 29 |
| 20 | Feb 1 |

Each date has **09:30, 10:00, 10:30, 11:00, 11:30, 12:00, 12:30, 13:00, 13:30, 14:00, 14:30, 15:00, 15:30 ET** (UTC−05). Observe SPY, QQQ, IWM, F, PFE, SOFI, NU, T, BAC and INTC in that order. The last slot includes the scheduled exit target. There are 130 records per session, 200 symbol-sessions and 2,600 scheduled records. No make-up dates or substituted symbols.

## Access and rights

### Verified at preflight

The loaded stock setting was IEX. The following authenticated GETs used the existing credentials at `data.alpaca.markets`, without redirects. Only status and structural checks were used. No market payload was saved. Each 200 returned one timestamped quote with **no explicit feed field** in the quote. The probes were outside regular hours and cannot establish freshness during the pilot.

| SPY endpoint | Requested feed | HTTP | Interpretation |
|---|---|---:|---|
| `/v2/stocks/SPY/snapshot` | iex | 200 | Accessible, single venue |
| same | sip | 403 | Current SIP access denied |
| `/v1beta1/options/snapshots/SPY?limit=1` | indicative | 200 | Accessible, modified quote |
| same | opra | 403 | Current OPRA access denied |
| `/v2/stocks/SPY/quotes`, 2026-12-22 15:00:00–15:00:05 UTC, limit 1 | sip | 200 | Historical request accepted, no independent returned marker |

[Alpaca plans](https://docs.alpaca.markets/us/docs/about-market-data-api) describe free Basic IEX and indicative access. [Option chain documentation](https://docs.alpaca.markets/us/reference/optionchain) and [option data sources](https://docs.alpaca.markets/us/docs/historical-option-data) distinguish modified indicative quotes and delayed trades from consolidated OPRA BBO. [Feed defaults](https://docs.alpaca.markets/us/changelog/2026-11-10-opra-feed-b3cd237) depend on subscription and agreement status. Neither the exact plan nor the cause of the denials was inferred.

**Zero-cost finding.** [Alpaca's FAQ](https://docs.alpaca.markets/us/docs/market-data-faq) documents historical consolidated stock access with an end time at least 15 minutes old. The successful historical probe supports that limited use. It cannot supply contemporaneous quotes for this pilot. No currently authorized, zero-cost source for fresh consolidated options and stock quotes with archive rights was verified. [Tradier](https://docs.tradier.com/brokerage-api/market-data/get-option-chains) describes consolidated data, delayed sandbox quotes and a brokerage trading-use restriction that excludes standalone research. No such account access was used. No configured Polygon key or Databento key in the environment or local dotenv file was found. This is a finding about available access, not a universal claim about providers.

`AlpacaProvider.Observe` reads stock snapshots and option chains for the next 1–21 calendar days, up to five 1,000-row pages. The stock timestamp is the **last trade** clock. The stock feed is a request label. The options classifier requires returned OPRA evidence throughout a complete chain and matching entitlement markers to label it `verified-opra`. Even that class alone cannot prove SIP, archival rights or executable liquidity. Indicative requests remain indicative without returned markers. There is no entitlement fallback.

### Unverified rights and operator prerequisites

[Alpaca terms, Content](https://files.alpaca.markets/disclosures/library/TermsAndConditions.pdf#page=2) limit use to personal, noncommercial purposes and restrict publication, distribution and commercial copying. [Customer Agreement §30](https://files.alpaca.markets/disclosures/library/AcctAppMarginAndCustAgmt.pdf#page=16) restricts reproduction and redistribution of market data without written consent. Public documents and successful GETs do not establish which terms bind this user or permit retaining this archive. No permission or retention period was inferred.

1. Obtain or locate written provider clearance applicable to this account, both feeds, automated non-display research, raw local snapshots, retention duration and deletion rules, metadata, and permitted derived summaries or sharing. Keep that evidence private. Stop if rights lapse or terms conflict with the pilot.
2. Obtain separate authorization for this exact indicative study, including whether the first session alone or the full schedule is authorized. Confirm the clock, current exchange notices, calendar and free storage before each session. A missed or unverified date remains missing.
3. For strict feasibility under verified quotes, independently establish consolidated feed access and provenance plus dated liquidity, standard deliverables and event coverage. The observation path skips trading-host enrichment. Its optional authorized same-day metadata can supply OI and deliverable evidence only. `ResearchVerticals` supplies no earnings-clear input. Even with better quotes, this code cannot establish strict eligibility while earnings remain unknown. There is no operator flag to clear this gate. Any future change needs separate review.

## Offline rehearsal and measured resources

The Go benchmark used the refreshed calendar, one synthetic source, virtual slot waits, 20 separate calls to the same run loop as `observe.Run`, and one dedicated archive. Each day reacquired the lock and revalidated existing gzip checkpoints. Real `record`, strict pair evaluation, compression, temporary writes, sync, rename and quota checks ran. Each snapshot contained nine artificial contracts, one next-session leg and four independent call/put pairs across two later expiries. All prices, sizes, IDs and clocks are fixtures. No HTTP provider participated.

| Android arm64, Go 1.27.5 | Measured |
|---|---:|
| New records / duplicate skips | 2,600 / 0 |
| Session 1 compressed / reserved bytes | 319,219 / 532,480 |
| Total gzip bytes, min–max per file | 6,406,174, range 2,444–2,510 |
| Regular file allocation / quota reservation | 10,649,600 / 10,649,600 bytes |
| Directory allocation / total filesystem allocation | 573,440 / 11,223,040 bytes |
| Timed benchmark / child process wall time | 56.294703157 s / 56.341 s |
| Child peak resident memory | 22,828 KiB |
| Cumulative Go allocations | 6,846,639,040 bytes in 11,300,506 allocations |
| Separate final report wall time / child peak RSS | 4.542 s / 23,388 KiB |

One iteration used Go benchmark timing and `-benchmem`. Wall time used Python monotonic time around each compiled process and peak RSS used `getrusage(RUSAGE_CHILDREN).ru_maxrss` in separate invocations. File sizes used `st_size`, allocation used `st_blocks × 512` including the directory (`du -sk` gave 10,960 KiB). Cumulative allocation includes daily rescans. It differs from peak resident memory. These timings exclude compilation and scheduled idle hours. An attempted concurrent report correctly failed on the writer lock. The final report ran after close.

**Capacity remains uncertain.** The fixed 100,000,000-byte limit permits an average of 38,461.54 reserved bytes per snapshot. Each regular file rounds up independently to 4 KiB, including abandoned temporary files. A separate dense synthetic test with 400 calls spaced $0.50 apart at one expiry yielded 1,193 pairs, 96,751 gzip bytes and 98,304 reserved bytes. Uniform records that size would fit only 1,017 snapshots. Neither fixture estimates a live chain distribution. No automatic pruning, cap increase or live sizing run occurred.

## Automated report output · synthetic only

`pilot-report --synthetic` returned `SYNTHETIC_EXPLORATORY_ONLY`, `WAIT`, and `COMPLETE_EXPLORATORY_ONLY`. Scheduled / recorded / completed were **2,600 / 2,600 / 2,600**. Complete symbol-sessions were **200/200**, 20 per symbol. All **20/20** watchlist days were complete. No gaps. The archive contained 2,600 synthetic records simulating indicative requests without returned feed proof, 0 actual indicative, 0 verified OPRA, 0 other unverified and 0 replay records. Real opportunity frequency and expected value remain null.

**Strict eligibility was zero in every cell**, including sessions, symbol-sessions, unique tuples and repeated pair observations, for every symbol. This is a known consequence of the fixture and gates. No inference about real opportunity frequency follows. Individual rejection counts over 10,400 recorded pair diagnostics overlap.

| Gate | Pair observations rejected |
|---|---:|
| UNKNOWN_EARNINGS_COVERAGE | 10,400 |
| INDICATIVE_QUOTE | 10,400 |
| MAX_RISK_EXCEEDED_ALL_IN | 2,600 |
| MAX_RISK_EXCEEDED (same generic risk failures) | 2,600 |

The following **price and exit diagnostics include rejected pairs**. They test arithmetic and counting only. Stored all-in dollars include 100 × (long ask − short bid) and $2.16 fees. Stress adds $4 per spread and requires long bid − short ask strictly above $0.02, versus strictly above zero at baseline. The fixture baseline reserves are $4.16, $7.16, $11.16 and $16.16. The cheapest pair loses its positive exit under stress.

| Arm | Cap | Strict unique | Price-only days / 20 | Symbol-sessions / 200 | Unique | Pair snapshots | Unique per symbol |
|---|---:|---:|---:|---:|---:|---:|---:|
| Baseline | $5 | 0 | 20 | 200 | 200 | 2,600 | 20 |
| Baseline | $10 | 0 | 20 | 200 | 400 | 5,200 | 40 |
| Baseline | $15 | 0 | 20 | 200 | 600 | 7,800 | 60 |
| Stress | $5 | 0 | 0 | 0 | 0 | 0 | 0 |
| Stress | $10 | 0 | 0 | 0 | 0 | 0 | 0 |
| Stress | $15 | 0 | 20 | 200 | 200 | 2,600 | 20 |

Each of SPY, QQQ, IWM, F, PFE, SOFI, NU, T, BAC and INTC has the same last-column counts by construction. JSON splits both measures by symbol, right, width and DTE band. For example, baseline $15 has 400 call and 200 put price-only tuples, 200 at each width, 400 at 7–13 DTE and 200 at 14–21 DTE. The ignored local output `.cache/phase5a/report.json` has SHA-256 `a0f69f41f2f0394658d64ccce0987ad856266698918e73d474842330c5196403`.

### Counting and failure evidence

* The report takes the archive lock, validates each v1 checkpoint through gzip EOF and selects only Alpaca IEX/indicative records by default. Synthetic selection is explicit. Other classes stay separate. Counts use actual observation times and the fixed grid. The exit target must match and be captured before 15:35. Missing next-expiry contracts are recorded as warnings. They do not imply an exit price.
* Partial chains, feed conflicts, missing timestamps, invalid clocks and late slots are incomplete. As a conservative reporting convention, a stock trade or chain snapshot older than 300 seconds makes the slot incomplete. Stale individual option quotes remain observed and fail the existing pair gate. This convention does not certify the stock quote clock.
* Only complete 13-slot symbol-days enter pair totals. Only complete ten-symbol days enter watchlist-day counts. A tuple uses symbol, right, expiry and both strikes once per day, and once per distinct slot for pair snapshots. Incomplete symbol-days have no opportunity denominator. With none complete, `complete_only` is null. Fewer than 20 full days yields `INCONCLUSIVE`. Rejection histograms include recorded failures even on incomplete days.
* `TestPilotDay` covers 130 records, 190 incomplete symbol-days, all six arms and synthetic isolation. `TestPilotPartitions` separates 13 indicative records from one verified-class fixture. `TestPilotStrictBoundaries` covers the inclusive cap, zero stressed exit, duplicate tuples and cross-day counting.
* `TestPilotFailureResume` injects provider failure on symbol two after one durable write. A same-slot retry skips one and writes nine. A full quota then writes zero. `TestPilotCoverage` checks partial and unknown-clock records, a late exit and four stale-pair rejections at 301 seconds. `TestPilotDenseStorage` measures the density case above.
* `TestResumeAndQuota`, `TestFullArchiveValidatesEveryEntry`, `TestCheckpointRequiresValidatedRecord` and `TestCancellationAndExclusiveArchive` exercise retained interrupted files, cancellation, lock contention, corruption, quota exhaustion and refusal above the cap. These simulate interruption and quota pressure. Physical disk exhaustion and device power loss were not induced.

## Reproduce offline

From the repo root, with the verified local cache present, use a fresh scratch directory. The benchmark refuses an existing archive.

```sh
scratch=$(mktemp -d)
export GOWORK=off
go build -buildvcs=false -o "$scratch/options-scout" ./cmd/options-scout
go test -c -o "$scratch/rehearse" ./internal/observe
PHASE5A_CALENDAR=data/calendar/phase5a.json PHASE5A_ARCHIVE="$scratch/synthetic" \
  "$scratch/rehearse" -test.run='^$' -test.bench='^BenchmarkPilotArchive$' -test.benchtime=1x -test.benchmem
"$scratch/options-scout" pilot-report --synthetic "$scratch/synthetic" > "$scratch/synthetic.json"
du -sk "$scratch/synthetic"
```

## Operator commands after clearance only

Use the scratch build above. To refresh the calendar separately with existing authorized credentials, run the following and verify the dates, clocks and notices again. Stop on disagreement or missing coverage.

```sh
calendar=data/calendar/phase5a.json
ALPACA_TRADING_BASE_URL=https://paper-api.alpaca.markets \
  "$scratch/options-scout" calendar --refresh --start 2027-01-01 --end 2027-12-31 --cache "$calendar"
```

For **one session**, use Jan 4 only. For **the 20-session study**, issue the same foreground command manually once at 09:30 ET on each listed date, counting Jan 4 only once. Keep the same dedicated archive across sessions. Recreate the scratch build and shell variables if needed. Never schedule a background loop. The dry run plans only the current slot. It returned `outside_cached_session` and zero writes during preflight.

```sh
calendar=data/calendar/phase5a.json
archive=data/phase5a-observations
symbols=SPY,QQQ,IWM,F,PFE,SOFI,NU,T,BAC,INTC
ALPACA_FEED=iex "$scratch/options-scout" observe --live --dry-run --calendar "$calendar" \
  --feed indicative --symbols "$symbols" --interval 30m --max-duration 6h35m \
  --max-observations 130 --max-storage-bytes 100000000 --out-dir "$archive"
```

Only after the prerequisites above and a correct ten-key opening plan, use this single bounded invocation. The observer itself accepts any cached session, so verify today's date against the list first.

```sh
ALPACA_FEED=iex "$scratch/options-scout" observe --live --calendar "$calendar" \
  --feed indicative --symbols "$symbols" --interval 30m --max-duration 6h35m \
  --max-observations 130 --max-storage-bytes 100000000 --out-dir "$archive"
```

After the process exits, retain the stop reason or failure time privately outside the flat archive. Inspect the offline report after each date and after session 20.

```sh
"$scratch/options-scout" pilot-report "$archive" > "$scratch/coverage.json"
du -sk "$archive"
```

For a complete first day, project `archive_reserved_bytes × 20`. Above 5,000,000 reserved bytes on day one, stop. For a partial pass, check the per-record projection against 2,600 before proceeding. Recheck capacity daily. Stop on storage, rights or calendar failure and never prune, raise the limit, backfill or shift dates. A failed first-page request can leave no summary. A later-page failure can leave a partial chain. The archive alone cannot explain absent slots. If independently documented, supply `--gap-causes "$scratch/gaps.json"` to the report with entries such as `{"2027-01-04/QQQ/09:30":"failed_request"}`. Other labels are `stopped_pass`, `storage_stop` and `missed_slot`. Unexplained absences remain `missing_slot`. Stop after the authorized scope ends.

## Verification

* `gofmt -l cmd internal` clean. `GOWORK=off go test -count=1 ./...` exit 0. A second uncached JSON run counted **132 passes** (115 top-level, 17 subtests), zero failed or skipped tests, 15 packages with tests and 8 without.
* `GOWORK=off go vet ./...` and the scratch build above exited 0. Direct `python3 scripts/test_phase4_pilot.py -v` and `python3 -m unittest discover -s scripts -p 'test*.py' -v` each passed 5 tests. The new reporter and rehearsal are Go.
* Penguin Linux x86_64, Go 1.24.4 over SSH, source copy excluding Git metadata, binaries, runs, data, caches and credentials. `GOWORK=off go test -race -count=1 ./...` exited 0, 15 packages ok, no race warnings.
* Frozen [protocol v1](phase4_spy_expected_move_protocol_v1.md) SHA-256 `d01a54d05835994f2b73d15ab2e2d62c1136630a455e71019041a03a45efe95c` unchanged. Changed-file credential scan clean.

All outputs remain exploratory. No fill, expected return, direction or trading recommendation follows.
