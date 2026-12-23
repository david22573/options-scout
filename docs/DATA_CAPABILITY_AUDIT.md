# Options-Scout — Data Capability Audit

## 1. Audit Metadata & Environment

| Field | Value |
|---|---|
| **Audit run (UTC)** | `2026-12-23T06:46:39Z` |
| **Audit run (local, PST)** | `2026-12-22T22:46:39-08:00` |
| **Alpaca HTTP `Date` header** | `Wed, 23 Dec 2026 06:46:40 GMT` |
| **Repository / Branch / HEAD** | `options-scout` / `goal/small-account-scanner` / `cffc5eb` (Phase 1 baseline committed locally) |
| **Host / OS / Arch** | `Linux localhost 5.10.240-android12-9-00038-gd39eb19e2e28-ab15938401 aarch64 Android` (Termux) |
| **Toolchain** | `Python 3.14.10` (probe script), `curl 8.24.0`, `go version go1.27.5 android/arm64` |
| **Probe script** | [scripts/audit_data_capabilities.py](file:///data/data/com.termux/files/home/Github/options-scout/scripts/audit_data_capabilities.py) |
| **Total HTTP requests** | `104` read-only `GET` requests to `https://data.alpaca.markets` |
| **Rate limit headers observed** | `X-RateLimit-Limit: 200`, `X-RateLimit-Remaining: 199` (per-request window, no `429` observed) |

### Configured `.env` Summary (Redacted)

| Variable | Configured Value in `.env` | Effective Go Default (`internal/autodata/alpaca.go`) |
|---|---|---|
| `MARKETDATA_PROVIDER` | `alpaca` | `manual` (YAML default in `configs/config.yaml`) |
| `ALPACA_API_KEY_ID` | `set` (`<REDACTED>`, len 28) | Required for Alpaca auth header `APCA-API-KEY-ID` |
| `ALPACA_API_SECRET_KEY` | `set` (`<REDACTED>`, len 46) | Required for Alpaca auth header `APCA-API-SECRET-KEY` |
| `ALPACA_FEED` | *(unset in `.env`)* | `iex` |
| `OPTIONS_FEED` | *(unset in `.env`)* | `opra` |

> [!NOTE]
> `options-scout env-check` reports `ALPACA_FEED: iex` and `OPTIONS_FEED: opra` because those are the Go defaults when `.env` omits them. No secret values were printed, logged, or written during this audit.

## 2. Scope & Read-Only Safety Boundary

- The main audit sweep issued only read-only `GET` requests to `https://data.alpaca.markets` (104 requests).
- **No order endpoints were called and no orders were placed.** A small follow-up verification pass issued read-only `GET` requests to the documented Trading API host `https://paper-api.alpaca.markets` for contract metadata (`/v2/options/contracts`) and `/v2/clock`; these are the only non-data-host requests, and their results are recorded in §4.5/§4.6. Account, position, and order endpoints were not called.
- No existing Go source files, fixtures, or git history were modified by this audit; only `docs/DATA_CAPABILITY_AUDIT.md` and `scripts/` are new untracked files.

## 3. Summary Capability Table

| # | Capability | Status | Strongest Observed Evidence | Primary Limitation / Blocker |
|---|---|---|---|---|
| 1 | **Historical underlying OHLCV** | **Available** | `GET /v2/stocks/bars` returns `200` for `feed=iex` (back to `2018-11-01`) and `feed=sip` (back to `2016-01-04`, with split/dividend `adjustment=all` verified on `AAPL` Aug 2020), plus `390`/`391` intraday `1Min` bars and working `next_page_token` pagination. | Real-time/recent `feed=sip` (within **15 minutes** of now, including `/v2/stocks/{symbol}/snapshot?feed=sip`) returns `403`: `"subscription does not permit querying recent SIP data"`. `feed=iex` is single-exchange volume (`~1.6–2.0%` of SIP volume in sampled `SPY` bars). |
| 2 | **Historical option bid/ask quotes** | **Not available** | `GET /v1beta1/options/quotes` returns `404 {"message": "Not Found"}` across `feed=opra`, `feed=indicative`, and omitted `feed` (for both active and expired contracts). | No historical option bid/ask quote endpoint exists on `data.alpaca.markets`. Only historical **bars** (`/v1beta1/options/bars`, OHLCV/`n`/`vw`) and **trades** (`/v1beta1/options/trades`, `p`/`s`/`x`/`c`) exist — neither contains bid/ask quotes. |
| 3 | **Historical expired option contracts** | **Partial** | `GET /v1beta1/options/bars` (`1Day`/`1Min`) and `/v1beta1/options/trades` return `200` with data for expired `SPY` contracts back to `2024-01-18` (`SPY240119C00480000`, 2 bars; `SPY240216C00500000`, 10 bars; `SPY240621C00545000`, 10 bars + trades; `SPY250815C00645000`, 11 bars + trades; `SPY260618C00745000`, 11 bars + trades; `SPY261016C00765000`, 11 bars + trades; `SPY261120C00690000`, 10 bars + trades). | **No historical bid/ask quotes** (`404`), **no expired snapshots** (`/v1beta1/options/snapshots` and `/snapshots/SPY?expiration_date=...` return empty `{}`), **no expired contract discovery endpoint** on `data.alpaca.markets` (`404`), **no bars prior to Jan 2024** (`SPY231215C00470000` returned 0 bars). |
| 4 | **OPRA vs indicative options data** | **Partial** | `feed=opra` returns `403 {"message": "OPRA agreement is not signed"}` on snapshots and latest quotes. `feed=indicative` (and omitted `feed`) returns `200` with quotes, trades, bars, Greeks, and `impliedVolatility` on active future-dated contracts. Historical `/v1beta1/options/bars` and `/trades` reject `feed=` (`400`) and return `403` when `end` is too recent, `200` when `end` is delayed (`now - 25m`). | **OPRA is denied** (`OPRA agreement is not signed`). The `indicative` feed returns **no `feed` or `indicative` key** in the JSON payload, so callers cannot detect indicative data from payload keys alone if `feed` is omitted. |
| 5 | **Contract metadata and deliverables** | **Available** *(read-only Trading API GET)* | `GET https://paper-api.alpaca.markets/v2/options/contracts?underlying_symbols=PFE&status=active&limit=1` → `200` with `id, symbol, status, tradable, expiration_date, root_symbol, underlying_symbol, type, style, strike_price, multiplier, size, open_interest, open_interest_date, close_price, close_price_date, ppind`. `GET /v2/options/contracts/PFE260717P00025000` → `200` with `status: inactive`, `multiplier: 100`, `size: 100`, `open_interest: 22460` (`2026-07-16`), and full `deliverables` (`equity`, `PFE`, `amount: 100`, `allocation_percentage: 100`). | Not on `data.alpaca.markets` (`404`). Live OI/expired lookups require the Trading API host. List filter `status=expired` returns `[]`; use `status=inactive` or per-symbol `GET /v2/options/contracts/{symbol}`. Old inactive contracts may show `multiplier: 0`, `ppind: false`. |
| 6 | **Open interest and daily volume** | **Available** *(split across hosts)* | **Daily volume:** `dailyBar.v` / `dailyBar.n` in snapshot and `v` / `n` in `/v1beta1/options/bars?timeframe=1Day` (data host). **Open interest:** `open_interest` + `open_interest_date` on read-only Trading API GET `/v2/options/contracts` and `/v2/options/contracts/{symbol}` (e.g. `PFE260717P00025000`: `open_interest: 22460`, `open_interest_date: 2026-07-16`, historical final OI). | OI is not in any data-host snapshot/bar payload; fetch per contract from Trading API. OI is a point-in-time daily figure (current contract record; historical series requires dated snapshots). Daily volume is delayed when `end` approaches now and recent option bars return `403 OPRA agreement is not signed`. |
| 7 | **Historical and upcoming earnings** | **Not available** | `/v1/earnings` (`404`), `/v1beta1/earnings` (`404`), `/v2/stocks/earnings` (`404`). `/v1/corporate-actions?types=earnings` returns `400` enumerating all 17 valid types (none is `earnings`). | No structured historical or upcoming earnings calendar exists on `data.alpaca.markets`. Only unstructured **news** (`/v1beta1/news`, `200`, historical + paginated) is available, which cannot satisfy deterministic earnings-date gating. |

---

## 4. Detailed Per-Capability Probe Results

### 4.1 Historical Underlying OHLCV

**Status: Available** (with 15-minute delay on `sip` and IEX single-venue caveat on real-time `iex`).

| Endpoint | Query Parameters | HTTP | Key Observation / Evidence |
|---|---|---|---|
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Day&start=2026-12-13&end=2026-12-23&feed=iex&limit=10` | `200` | `7` bars (`2026-12-14`..`2026-12-22`). Last bar: `o=728.86, h=729.05, l=724.58, c=728.62, v=855463, n=16868, vw=727.343249`. Keys: `c,h,l,n,o,t,v,vw`. |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Day&start=2026-12-13&end=2026-12-23T06:46:40Z&feed=sip&limit=10` | `403` | Error: `{"message": "subscription does not permit querying recent SIP data"}`. |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Day&start=2026-12-13&end=2026-12-23T06:32:40Z&feed=sip&limit=5` *(now − 14m)* | `403` | Error: `{"message": "subscription does not permit querying recent SIP data"}`. |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Day&start=2026-12-13&end=2026-12-23T06:30:40Z&feed=sip&limit=5` *(now − 16m)* | `200` | `5` bars (`2026-12-14`..`2026-12-18`), `next_page_token` present. Confirms **15-minute SIP delay boundary**. |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Day&start=2026-12-13&end=2026-12-23T06:21:40Z&feed=sip&limit=10` *(now − 25m)* | `200` | `7` bars. Last bar: `o=728.9, h=729.06, l=724.55, c=728.7, v=42735359, n=569470, vw=727.370003` (~50× IEX volume). |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Day&start=2026-12-13&end=2026-12-23T06:21:40Z&limit=10` *(feed omitted)* | `200` | Identical consolidated SIP numbers (`v=42735359, n=569470`), confirming omitted `feed` defaults to `sip` on stock bars. |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Min&start=2026-12-22T14:30:00Z&end=2026-12-22T21:00:00Z&feed=iex&limit=1000` | `200` | `390` bars (`14:30Z`..`20:59Z`). |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Min&start=2026-12-22T14:30:00Z&end=2026-12-22T21:00:00Z&feed=sip&limit=1000` | `200` | `391` bars (`14:30Z`..`21:00Z`, includes closing print bar `v=2517375`). |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=5Min&...` (`feed=iex` / `feed=sip`) | `200` | `78` bars (`iex`), `79` bars (`sip`). |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Day&start=2015-01-01&end=2022-01-01&feed=iex&limit=3&sort=asc` | `200` | Earliest IEX bar: `2018-11-01T04:00:00Z` (`v=200`); `2016-01` and `2020-01-02..10` returned `0` bars on `iex`. |
| `/v2/stocks/bars` | `symbols=SPY&timeframe=1Day&start=2015-01-01&end=2022-01-01&feed=sip&limit=3&sort=asc` | `200` | Earliest SIP bar: `2016-01-04T05:00:00Z` (`v=225903783`). Depth verified for `2016-01`, `2020-01`, `2023-12`, `2025-12`, and `2026-12`. |
| `/v2/stocks/bars` | `symbols=AAPL&timeframe=1Day&start=2020-08-27&end=2020-09-02&feed=sip&adjustment=raw\|all` | `200` | `raw`: `2020-08-27 c=500.04, v=40425833` → `2020-09-02 c=131.4`. `all`: `2020-08-27 c=121.06, v=161703332` → `2020-09-02 c=127.25`. |
| `/v2/stocks/bars` | Pagination (`start=2026-11-23&end=2026-12-23&limit=2&feed=iex`) | `200` | Page 1: `2026-11-23`, `2026-11-24`, `next_page_token` len `36`. Page 2 (with `page_token`): `2026-11-25`, `2026-11-27`, `next_page_token` len `36`. Non-overlapping progression confirmed. |
| `/v2/stocks/SPY/snapshot` | `feed=iex` / `feed=sip` | `200` / `403` | `iex`: returns `dailyBar, latestQuote, latestTrade, minuteBar, prevDailyBar, symbol` (note: post-close IEX quote is wide: `bp=707.01 / ap=750.78`). `sip`: `403` `"subscription does not permit querying recent SIP data"`. |
| `/v2/stocks/PFE/snapshot` | `feed=iex` / `feed=sip` | `200` / `403` | Same pattern (`iex` `200`, `bp=25 / ap=27.71` post-close; `sip` `403`). |

---

### 4.2 OPRA vs Indicative Options Data

**Status: Partial** (OPRA denied; `indicative` available for snapshots and latest quotes/trades; delayed historical option bars/trades work without a `feed` parameter).

| Endpoint | Query Parameters | HTTP | Key Observation / Evidence |
|---|---|---|---|
| `/v1beta1/options/snapshots/SPY` | `feed=opra&limit=10` | `403` | Error: `{"message": "OPRA agreement is not signed"}`. |
| `/v1beta1/options/snapshots/PFE` | `feed=opra&limit=10` | `403` | Error: `{"message": "OPRA agreement is not signed"}`. |
| `/v1beta1/options/snapshots/SPY` | `feed=indicative&limit=10` | `200` | `10` snapshots returned; `next_page_token` present (len `24`). |
| `/v1beta1/options/snapshots/SPY` | `limit=10` *(feed omitted)* | `200` | Identical payload to `feed=indicative` — omitted `feed` defaults to `indicative` when OPRA is unsigned. |
| `/v1beta1/options/snapshots/SPY` | `feed=indicative&type=call&expiration_date_gte=2026-12-28&expiration_date_lte=2027-01-27&strike_price_gte=720&strike_price_lte=730&limit=20` | `200` | `20/20` contracts had `dailyBar`, `greeks` (`delta, gamma, rho, theta, vega`), `impliedVolatility` (**camelCase**), `latestQuote` (`ap, as, ax, bp, bs, bx, c, t`), `latestTrade` (`c, p, s, t, x`), `minuteBar`, `prevDailyBar`. **Zero** had `latestQuote.feed`, `indicative`, or `open_interest`. |
| `/v1beta1/options/snapshots/SPY` | Pagination (`feed=indicative&limit=100`, page 1 → page 2) | `200` | Page 1: `100` contracts (`SPY261222C00550000`..), `next_page_token` len `24`. Page 2: `100` contracts (`SPY261222C00738000`..), `pagination_overlap_count: 0`, `next_page_token` len `24`. |
| `/v1beta1/options/snapshots` | `symbols=SPY261228C00730000&feed=indicative` | `200` | Same schema; `delta=0.4011, theta=-0.4796, impliedVolatility=0.1358, bp=3.25 (bs=1, bx=D), ap=3.3 (as=215, ax=E), latestQuote.t=2026-12-22T21:14:59.979936561Z`. |
| `/v1beta1/options/quotes/latest` | `symbols=SPY261228C00730000&feed=opra` | `403` | Error: `{"message": "OPRA agreement is not signed"}`. |
| `/v1beta1/options/quotes/latest` | `symbols=SPY261228C00730000&feed=indicative` | `200` | `{"quotes": {"SPY261228C00730000": {"ap": 3.3, "as": 215, "ax": "E", "bp": 3.25, "bs": 1, "bx": "D", "c": "A", "t": "2026-12-22T21:14:59.979936561Z"}}}`. |
| `/v1beta1/options/quotes/latest` | `symbols=SPY261228C00730000` *(feed omitted)* | `200` | Identical to `feed=indicative`; no `feed` or `indicative` field in JSON. |
| `/v1beta1/options/trades/latest` | `symbols=SPY261228C00730000&feed=indicative` | `200` | `{"trades": {"SPY261228C00730000": {"c": "I", "p": 3.25, "s": 1, "t": "2026-12-22T21:14:57.335424604Z", "x": "E"}}}`. |
| `/v1beta1/options/meta/exchanges` | *(none)* | `200` | `19` exchange codes (`A`..`Z`). |
| `/v1beta1/options/meta/conditions/trade` | *(none)* | `200` | `33` trade condition codes. |
| `/v1beta1/options/meta/conditions/quote` | *(none)* | `200` | `11` quote condition codes (including `"I": "Indicative Value"`). |

> [!WARNING]
> **Silent indicative ambiguity:** Neither `/v1beta1/options/snapshots/{symbol}` nor `/v1beta1/options/quotes/latest` includes a `feed` or `indicative` boolean field in the response body when returning indicative data. In addition, the `latestQuote.c` condition code on `SPY261228C00730000` was `"A"` (`Eligible for Automatic Execution`), not `"I"`. Callers must track the requested `feed` parameter explicitly rather than relying on payload keys.
>
> Note also that `SPY261222C00550000` (same-day expired `2026-12-22`) omitted `greeks` and `impliedVolatility` even though it appeared in the snapshot chain post-close, whereas all `20/20` future-dated `2026-12-28`..`2027-01-27` contracts included both `greeks` and `impliedVolatility`.

---

### 4.3 Historical Option Bid/Ask Quotes (and Bars/Trades Comparison)

**Status: Not available** for bid/ask quotes. Historical **bars** and **trades** exist (delayed), without bid/ask data.

| Endpoint | Query Parameters | HTTP | Key Observation / Evidence |
|---|---|---|---|
| `/v1beta1/options/quotes` | `symbols=SPY261228C00730000&start=2026-12-16&end=2026-12-23T06:46:40Z&limit=5&feed=opra` | `404` | Error: `{"message": "Not Found"}`. |
| `/v1beta1/options/quotes` | Same with `feed=indicative` | `404` | Error: `{"message": "Not Found"}`. |
| `/v1beta1/options/quotes` | Same with omitted `feed` | `404` | Error: `{"message": "Not Found"}`. |
| `/v1beta1/options/bars` | `symbols=SPY261228C00730000&timeframe=1Day&start=2026-12-09&end=2026-12-23T06:46:40Z&limit=10` *(end=now)* | `403` | Error: `{"message": "OPRA agreement is not signed"}`. |
| `/v1beta1/options/bars` | Same with `end=2026-12-23T06:21:40Z` *(now − 25m)* | `200` | `7` daily bars (`2026-12-14`..`2026-12-22`). Keys: `c,h,l,n,o,t,v,vw` — **no bid/ask**. |
| `/v1beta1/options/bars` | Same with `feed=opra` or `feed=indicative` | `400` | Error: `{"message": "unexpected query parameter(s): feed"}`. |
| `/v1beta1/options/bars` | `symbols=SPY261228C00730000&timeframe=1Min&start=2026-12-22T14:30:00Z&end=2026-12-22T21:00:00Z&limit=10` | `200` | `10` bars (`14:30Z`..`14:39Z`), `next_page_token` present. |
| `/v1beta1/options/bars` | Pagination (`start=2026-11-23&end=2026-12-23T06:21:40Z&limit=2`) | `200` | Page 1: `2026-12-14`, `2026-12-15` (`npt=Y`). Page 2: `2026-12-16`, `2026-12-17` (`npt=Y`). |
| `/v1beta1/options/trades` | `symbols=SPY261228C00730000&start=2026-12-16&end=2026-12-23T06:46:40Z&limit=5` *(end=now)* | `403` | Error: `{"message": "OPRA agreement is not signed"}`. |
| `/v1beta1/options/trades` | Same with `end=2026-12-23T06:21:40Z` *(now − 25m)* | `200` | `5` trades (`14:30:01Z`..`14:49:52Z`), `npt=Y`. Keys: `c,p,s,t,x` — **no bid/ask**. |
| `/v1beta1/options/trades` | Same with `feed=opra` or `feed=indicative` | `400` | Error: `{"message": "unexpected query parameter(s): feed"}`. |
| `/v1beta1/options/trades` | Pagination page 2 (`limit=5&page_token=...`) | `200` | `5` trades (`14:55:13Z`..`16:02:16Z`), `npt=Y`. Non-overlapping progression confirmed. |

**Exact delay boundary note:** For `/v1beta1/options/bars` and `/v1beta1/options/trades`, `end=now` was rejected with `403 OPRA agreement is not signed` while `end=now-25m` succeeded with `200`. The exact minute threshold on options bars/trades was not bisected further (unlike stock SIP bars where `now-14m` = `403` and `now-16m` = `200`).

---

### 4.4 Historical Expired Option Contracts

**Status: Partial** (bars & trades available from Jan 2024 onward for known OCC symbols; NO expired bid/ask quotes, NO expired snapshots, NO expired contract listing on data host).

| Expiration | Constructed OCC Symbol(s) | `1Day` Bars | `1Min` Bars | Trades | `/options/quotes` | `/quotes/latest` | `/snapshots` & `/snapshots/SPY?expiration_date=...` |
|---|---|---|---|---|---|---|---|
| `2026-11-20` (1m ago) | `SPY261120C00690000`, `SPY261120C00695000` | `200` (`10` / `8` bars) | `200` (`10` bars, `npt=Y`) | `200` (`5` trades, `npt=Y`) | *(see 2m/6m)* | *(not probed)* | *(not probed)* |
| `2026-10-16` (2m ago) | `SPY261016C00765000`, `SPY261016C00770000` | `200` (`11` / `9` bars, `npt=Y`) | `200` (`10` bars, `npt=Y`) | `200` (`5` trades, `npt=Y`) | `404 Not Found` | `200 {}` (empty) | `200` (`0` snapshots) |
| `2026-06-18` (6m ago, Juneteenth-adj) | `SPY260618C00745000`, `SPY260618C00750000` | `200` (`11` / `9` bars, `npt=Y`) | *(not probed)* | `200` (`5` trades, `npt=Y`) | `404 Not Found` | `200 {}` (empty) | `200` (`0` snapshots) |
| `2025-08-15` (16m ago) | `SPY250815C00645000`, `SPY250815C00650000` | `200` (`11` / `9` bars, `npt=Y`) | *(not probed)* | `200` (`5` trades, `npt=Y`) | *(not probed)* | `200 {}` (empty) | `200` (`0` snapshots) |
| `2024-06-21` (30m ago) | `SPY240621C00545000`, `SPY240621C00550000` | `200` (`10` / `10` bars) | *(not probed)* | `200` (`5` trades, `npt=Y`) | *(not probed)* | *(not probed)* | *(not probed)* |
| `2024-02-16` (depth check) | `SPY240216C00500000` | `200` (`10` bars: `2024-02-05`..`02-16`) | *(not probed)* | *(not probed)* | *(not probed)* | *(not probed)* | *(not probed)* |
| `2024-01-19` (depth check) | `SPY240119C00480000` | `200` (`2` bars: `2024-01-18`..`01-19`) | *(not probed)* | *(not probed)* | *(not probed)* | *(not probed)* | *(not probed)* |
| `2023-12-15` (depth check) | `SPY231215C00470000` | `200` (`0` bars) | *(not probed)* | *(not probed)* | *(not probed)* | *(not probed)* | *(not probed)* |

**Historical depth takeaway:** On `data.alpaca.markets`, expired `SPY` option `1Day` bars begin around **mid-January 2024** (`2024-01-18` returned for `SPY240119C00480000`; zero bars returned for `2023-12-15` — exact first day across all symbols not exhaustively scanned). Note that in an earlier probe pass, `2026-06-19` (Juneteenth holiday) returned `0` bars for `SPY260619C00745000`, confirming the holiday-shifted expiration `2026-06-18` is the real listed contract.

---

### 4.5 Contract Metadata and Deliverables

**Status: Available on read-only Trading API GET** (`paper-api.alpaca.markets`); not on `data.alpaca.markets`.

Verified read-only follow-up probes (all `GET`, no orders/account endpoints):

| Endpoint (`paper-api.alpaca.markets`) | Query Parameters | HTTP | Key Observation / Evidence |
|---|---|---|---|
| `/v2/options/contracts` | `underlying_symbols=PFE&status=active&limit=1` | `200` | `PFE261224C00015000`: `id`, `status: active`, `tradable: true`, `style: american`, `strike_price: 15`, `multiplier: 100`, `size: 100`, `open_interest: 10`, `open_interest_date: 2026-12-21`, `ppind: true`, `next_page_token: "MQ=="`. |
| `/v2/options/contracts` | `underlying_symbols=PFE&status=inactive&limit=2` | `200` | Expired contracts returned oldest-first (`PFE240105C00016000`, `2024-01-05`) with `status: inactive`, `tradable: false`, `multiplier: 0`, `size: 100`, `open_interest: 0`; `next_page_token` works. |
| `/v2/options/contracts/PFE260717P00025000` | *(path lookup)* | `200` | `status: inactive`, `multiplier: 100`, `size: 100`, `expiration_date: 2026-07-17`, `strike_price: 25`, `style: american`, `open_interest: 22460`, `open_interest_date: 2026-07-16`, `close_price: 0.01`, `close_price_date: 2026-07-17`, and `deliverables: [{type: equity, symbol: PFE, amount: 100, allocation_percentage: 100, settlement_type: T+1, settlement_method: CCC, delayed_settlement: false}]`. |
| `/v2/options/contracts/PFE261218P00025000` | *(path lookup)* | `200` | Same deliverables shape; `open_interest: 35125` (`2026-12-17`); `status: inactive`, `tradable: false`. |
| `/v2/options/contracts` | `underlying_symbols=PFE&status=expired&limit=1` | `200` | Empty list (`[]`); `status=expired` does not enumerate. |
| `/v2/options/contracts` | `underlying_symbols=PFE&expiration_date=2026-07-17&status=active&limit=1` | `200` | Empty list; active filter excludes expired. |
| `/v2/clock` | *(none)* | `200` | `{"is_open": false, "next_close": "2026-12-23T16:00:00-05:00", "next_open": "2026-12-23T09:30:00-05:00", "timestamp": "2026-12-23T01:50:24.820085675-05:00"}`. |

Data-host probes confirming the endpoint is absent there:

| Endpoint (`data.alpaca.markets`) | Query Parameters | HTTP | Key Observation / Evidence |
|---|---|---|---|
| `/v2/options/contracts` | `underlying_symbols=SPY&limit=5` | `404` | Error: `{"message": "endpoint not found."}`. |
| `/v1beta1/options/contracts` | `underlying_symbols=SPY&limit=5` | `404` | Error: `{"message": "Not Found"}`. |
| `/v1beta1/options/snapshots` | `symbols=SPY261228C00730000&feed=indicative` | `200` | Contains **none** of `size`, `multiplier`, `deliverables`, `root_symbol`, `tradable`, `style`, `adjusted`, `open_interest`, `open_interest_date`. |
| `/v1/corporate-actions` | `symbols=SPY,AAPL,PFE&start=2025-12-23&end=2026-12-23&limit=5` | `200` | Returns `cash_dividends` (5 rows, `next_page_token` len `68`). |
| `/v1/corporate-actions` | `symbols=AAPL&types=forward_split,reverse_split&start=2019-01-01&end=2026-12-23&limit=5` | `200` | Returns AAPL 4:1 split (`ex_date: 2020-08-31, new_rate: 4, old_rate: 1`). Valid CA types (from `types=earnings` error) include `contract_adjustment`, `forward_split`, `reverse_split`, `spin_off`, `cash_merger`, `stock_merger`, `stock_and_cash_merger`, `reorganization`. |

> [!NOTE]
> Alpaca's documented contract reference endpoint (`GET /v2/options/contracts`) is hosted on `paper-api.alpaca.markets`, **not** `data.alpaca.markets`. Read-only GET probes there succeeded with the configured credentials (evidence table above) and gave `size`, `multiplier`, `deliverables`, `tradable`, `style`, `open_interest`, `open_interest_date`, and expired contract lookup by symbol/`status=inactive`. No order placement or account endpoints were used.

---

### 4.6 Open Interest and Daily Volume

**Status: Available** via two hosts: daily volume from `data.alpaca.markets`; open interest from read-only Trading API `/v2/options/contracts`.

- **Daily volume — Available (with delay for historical bars):**
  - Live snapshot (`GET /v1beta1/options/snapshots/SPY?feed=indicative`): `dailyBar.v` (e.g., `SPY261228C00730000`: `dailyBar.v=6133`, `dailyBar.n=1503`, `dailyBar.t="2026-12-22T05:00:00Z"`), distinctly separate from `latestTrade.s=1`.
  - Historical daily bars (`GET /v1beta1/options/bars?timeframe=1Day`, with `end` delayed past cutoff): `v` matches snapshot `dailyBar.v` (`6133` on `2026-12-22`). When `end=now`, returns `403 OPRA agreement is not signed`.
  - Note: in `indicative` snapshots, volume/trades are delayed 15 minutes relative to live OPRA per Alpaca docs.
- **Open interest — Not on `data.alpaca.markets`, available via read-only Trading API GET:**
  - Across all `100+` sampled data-host option snapshots (`SPY`, `PFE`, near-ATM filtered, and single-symbol lookup), `with_open_interest_key: 0` (no `open_interest`, `oi`, or `open_interest_date` fields exist). `/v1beta1/options/bars`, `/trades`, `/quotes/latest` also contain no open interest field.
  - Verified on Trading API: `GET /v2/options/contracts?underlying_symbols=PFE&status=active&limit=1` returns `open_interest: "10"`, `open_interest_date: "2026-12-21"`; `GET /v2/options/contracts/PFE260717P00025000` returns `open_interest: "22460"`, `open_interest_date: "2026-07-16"`, `close_price: "0.01"`, `close_price_date: "2026-07-17"`. Alpaca thus retains a dated final OI for expired contracts per contract record; it is not a time-series endpoint (need one dated archive snapshot per session for historical OI history).

---

### 4.7 Historical and Upcoming Earnings

**Status: Not available** (only unstructured news exists).

| Endpoint (`data.alpaca.markets`) | Query Parameters | HTTP | Key Observation / Evidence |
|---|---|---|---|
| `/v1/corporate-actions` | `symbols=AAPL,PFE&types=earnings&limit=5` | `400` | Verbatim error: `"invalid ca type: earnings, valid types are forward_split, reverse_split, stock_dividend, spin_off, cash_merger, stock_merger, stock_and_cash_merger, unit_split, cash_dividend, redemption, name_change, worthless_removal, rights_distribution, contract_adjustment, partial_call, reorganization, capital_gains_distribution"`. |
| `/v1/corporate-actions` | `symbols=AAPL,PFE&start=2026-06-26&end=2026-12-23&limit=5` | `200` | Returns only `cash_dividends` (`4` rows); no earnings dates. |
| `/v1/earnings` | `symbols=AAPL` | `404` | Error: `{"message": "endpoint not found."}`. |
| `/v1beta1/earnings` | `symbols=AAPL` | `404` | Error: `{"message": "endpoint not found."}`. |
| `/v2/stocks/earnings` | `symbols=AAPL` | `404` | Error: `{"message": "Not Found"}`. |
| `/v1beta1/news` | `symbols=AAPL&limit=5` (page 1 → page 2) | `200` | `5` articles/page, `source: "fiscal.ai"`, keys: `author, content, created_at, headline, id, images, source, summary, symbols, updated_at, url`. `next_page_token` len `40` paginates backwards cleanly (`2026-12-22` → `2026-12-17`). |
| `/v1beta1/news` | `symbols=AAPL&start=2026-06-26&end=2026-07-26&limit=5` | `200` | Historical news available (`5` articles, `2026-07-23`..`2026-07-24`, `next_page_token` len `40`). |

---

## 5. Implications for Options-Scout Replay & Forecast Validation

### 5.1 Direct Impact on `internal/autodata/alpaca.go`

1. **Default `OPTIONS_FEED=opra` fails with current credentials:** Because `.env` omits `OPTIONS_FEED`, `NewAlpacaProvider` defaults to `opra`, which returns `403 OPRA agreement is not signed` on every chain snapshot call. Switching to `indicative` works for development/smoke checks, **but** indicative quotes cannot pass live-trading/execution-grade validation.
2. **Code-schema mismatch on `impliedVolatility` (verified finding):** In [internal/autodata/alpaca.go](file:///data/data/com.termux/files/home/Github/options-scout/internal/autodata/alpaca.go#L592-L593), `optionSnapshot` defines JSON tags `implied_volatility` and `iv`, whereas the live Alpaca API response uses **camelCase `impliedVolatility`**. As a result, `IV` is silently parsed as `0` on live snapshots. *(No Go code was modified in Phase 2; flagged for parent review.)*
3. **Missing Greeks on `optionSnapshot`:** Live responses return `delta`, `gamma`, `rho`, `theta`, `vega`; `alpaca.go` currently decodes only `delta` and `theta`.
4. **Silent indicative feed gap:** When `OPTIONS_FEED` is not explicitly checked against the response (and Alpaca omits `latestQuote.feed` and `indicative`), `alpaca.go` falls back to setting `feed = p.optionsFeed` — accurate only if `p.optionsFeed` matches what was requested.
5. **Dependence on Trading API for metadata & OI:** `alpaca.go` calls `p.tradingBaseURL` (`https://paper-api.alpaca.markets`) for `/v2/options/contracts` (deliverable `size`, `open_interest`, `open_interest_date`) and `/v2/clock`. Those endpoints cannot be served from `data.alpaca.markets`; a follow-up read-only GET pass (§4.5) verified the configured credentials return `200` for both. Note the active list endpoint omits `deliverables`; per-symbol GET `/v2/options/contracts/{symbol}` returns the full deliverable array. Expired contracts are found via `status=inactive` or direct symbol GET (`status=expired` returns empty).
6. **Recent `sip` stock quotes/bars fail:** With default `ALPACA_FEED=iex`, live stock snapshots/bars work (`200`) but carry single-exchange IEX volume and wide post-close quotes (`SPY bp=707.01 / ap=750.78`). Switching `ALPACA_FEED=sip` without a paid SIP plan will fail with `403` on `/v2/stocks/{symbol}/snapshot` and recent `/v2/stocks/bars`.

### 5.2 Direct Impact on `internal/replay/` & `options-scout collect`

- **Retrospective replay archives CANNOT be backfilled from Alpaca alone.** Because `GET /v1beta1/options/quotes` returns `404` and expired snapshots return `{}`, it is **impossible** to reconstruct historical entry or exit bid/ask quotes (`long ask - short bid` and `long bid - short ask`) from `data.alpaca.markets` for past dates.
- **Forward read-only snapshot capture (`options-scout collect`) IS viable**, but with the current unsigned OPRA agreement it would only capture **indicative** (delayed/modified) quotes — unsuitable for validating live fill/slippage assumptions. Signing OPRA (and paying for SIP/OPRA if real-time is needed) is required for execution-grade forward archives.

### 5.3 Direct Impact on `internal/research/walkforward.go` (`eval-forecast`)

- `eval-forecast` requires **≥ 30 real (non-synthetic) historical observations across ≥ 15 unique trade dates**, plus an untouched chronological holdout, with **paired actual exit bid/ask quotes** at the fixed exit rule (`1_session_before_expiry_1530_ET`).
- Using Alpaca trade/bar closes instead of bid/ask quotes is **disallowed** because it hides bid-ask spread friction (often `$0.02–$0.10`/leg on small-account spreads — huge relative to a `$15` max-risk cap).
- Therefore, with current credentials alone, `eval-forecast` **must remain `WAIT`** with all unverified metrics `null`.

### 5.4 Direct Impact on `configs/profiles/small_account_50.yaml`

| Profile Gate | Impact with Current `data.alpaca.markets` Access |
|---|---|
| `reject_unmodeled_earnings: true` | **Blocks all live candidates** (`WAIT`) — no structured earnings calendar endpoint exists. |
| `require_standard_deliverable: true` | **Supported** via read-only Trading API GET `/v2/options/contracts/{symbol}` (verified `deliverables`, `size`, `multiplier`, `style`, `ppind`); data host alone has no deliverable metadata. |
| `min_open_interest: 100` | **Supported** via read-only Trading API GET `/v2/options/contracts` (`open_interest`, `open_interest_date` verified, e.g. `PFE260717P00025000` OI `22460`); data host alone has no OI field. Note OI is latest/current record, not a history series. |
| `min_volume: 10` | Supported via `dailyBar.v` (delayed/indicative), though OPRA-grade volume requires signing OPRA. |
| `indicative` rejection gate | **Rejects all current live option quotes** because `feed=opra` returns `403`. |
| `require_quote_sizes: true` | `bs`/`as` are present on indicative snapshots (e.g. `bs=1, as=215`), but indicative quotes are not executable NBBO sizes. |
| `max_option_quote_age_sec: 300`, `max_leg_quote_skew_sec: 60` | Cannot be meaningfully satisfied during live market hours with delayed indicative quotes. |

---

## 6. Concrete Gaps & Data Acquisition Needs

Priority order to unblock Options-Scout replay and forecast validation:

1. **Historical & Exit Option Bid/Ask Quotes (P0 — Hard Blocker for `eval-forecast`):**
   - *Gap:* No historical option bid/ask quotes endpoint exists on `data.alpaca.markets` (`404`).
   - *Options:*
     - Acquire historical OPRA NBBO quote archives from a dedicated options data vendor (e.g., Databento OPRA, Polygon/Massive Options, ThetaData, OptionMetrics, or CBOE DataShop) covering ≥ 2–6+ months for target underlyings and fixed-timestamp `15:30 ET` exit quotes; **and/or**
     - Sign the Alpaca OPRA agreement (and confirm real-time plan) and run `options-scout collect` forward on a schedule to record real OPRA entry + fixed-exit-rule quotes over ≥ 15+ unique trade dates (noting that forward collection takes weeks to accumulate statistically meaningful sample size).
2. **OPRA & SIP Subscriptions (P0 — Live Scanning Blocker):**
   - *Gap:* `feed=opra` returns `403 OPRA agreement is not signed`; real-time `feed=sip` returns `403 subscription does not permit querying recent SIP data`.
   - *Action:* Sign the OPRA agreement in the Alpaca dashboard if OPRA snapshots are needed; evaluate whether delayed/paid SIP is needed to avoid IEX single-venue quote noise (`bp=707.01 / ap=750.78` post-close).
3. **Structured Historical & Upcoming Earnings Calendar (P1 — Hard Blocker for `reject_unmodeled_earnings`):**
   - *Gap:* No earnings endpoint on `data.alpaca.markets` (`404` / invalid CA type).
   - *Action:* Wire a dedicated point-in-time earnings calendar provider (e.g., Nasdaq/Earnings calendar API, Finnhub, Polygon/Benzinga Earnings, or SEC 8-K/curated point-in-time JSON fixture) that preserves **as-of announcement timestamps** to prevent lookahead bias during replay.
4. **DONE — Read-Only Verification of Trading API Metadata Endpoints:**
   - *Result:* Read-only `GET` probes against `paper-api.alpaca.markets/v2/options/contracts`, `/v2/options/contracts/{symbol}`, and `/v2/clock` succeeded with the configured credentials (see §4.5/§4.6). Contract `deliverables`, `size`, `multiplier`, `style`, `tradable`, `status`, `open_interest`, `open_interest_date`, and the market clock are available. No order or account endpoints were used.
5. **Corporate Action Adjustment Check & `impliedVolatility` Parsing Fix (P2):**
   - *Action:* Fix `impliedVolatility` camelCase tag in `internal/autodata/alpaca.go` (and optionally decode `gamma`, `vega`, `rho`), and consider querying `/v1/corporate-actions` (`types=contract_adjustment,forward_split,reverse_split,spin_off,...`) as a secondary safety cross-check.
6. **Note on Expired Contract Discovery:**
   - Even for bars/trades back to Jan 2024, Alpaca's data host requires the caller to already know exact OCC contract symbols (including holiday-shifted dates like Juneteenth `2026-06-18`). Any retrospective loader must use an exchange holiday calendar and/or vendor contract master. Read-only Trading API `GET /v2/options/contracts?underlying_symbols=PFE&status=inactive` does enumerate expired contracts with pagination (oldest-first in the sample), so it can serve as a contract-master discovery source; `status=expired` is not a valid filter (`[]`).

---

## 7. Reproducibility

To re-run this read-only audit safely without exposing credentials:

```bash
python3 scripts/audit_data_capabilities.py --out /tmp/options_scout_data_audit.json
```

The script:
- Loads credentials from `.env` (handling CRLF line endings and optional quotes) or environment variables.
- Hard-enforces `GET https://data.alpaca.markets/...` only (raises immediately on any other host, scheme, or HTTP method).
- Redacts all occurrences of loaded credential strings and `APCA-*` / `Authorization` header values from its JSON output.
