# Phase 5B · Robinhood Trading MCP read-only market-data audit

**Date:** 2026-12-23 Pacific (2026-12-24 04:15–04:35 UTC) · **Mode:** strict read-only · **Decision:** **BLOCKED for verified OPRA/SIP collection; exploratory indicative use only if written Robinhood permission is obtained. No market-data archiving from the MCP under current terms.**

## Scope and method

Authenticated Robinhood Trading MCP (`https://agent.robinhood.com/mcp/trading`, OAuth already completed). The server advertises **88 tools**. Calls were made over the MCP Streamable HTTP endpoint using the existing OAuth session; no password, token, account number or credential value is reproduced here.

Read-only tools actually invoked: `get_equity_quotes`, `get_option_chains`, `get_option_instruments`, `get_option_quotes`, `get_equity_historicals`, `get_equity_technical_indicators`, `get_option_historicals`, `get_equity_price_book`. No order, review/preview, cancel, exercise, transfer, watchlist, alert, scan, trade-approval or account-setting tool was called. Test symbols: SPY, PFE, F, SOFI.

## 1. Read-only market-data tool inventory

Inputs/outputs were read from live `tools/list` schemas. Mutating tools on the same server (not called) include `place_*_order`, `review_*_order`, `cancel_*_order`, `exercise_option`, `cancel_option_exercise`, watchlist/alert/scan create-update-delete, `decline_trade_approval`, `run_scan`, `preview_scan`, `preview_crypto_order`.

| Tool | Inputs (required marked) | Output shape |
|---|---|---|
| `get_equity_quotes` | `symbols[]` **required** (above 20, closes omitted with `closes_error`) | `results[]`: `symbol`, `quote` (last trade, `venue_last_trade_time`, non-reg trade/time, adjusted/raw previous close, bid/ask price, `venue_bid_time`, `venue_ask_time`, state); `close` (official settled close, date, price, interpolated, source); `not_found[]`, `closes_error` |
| `get_equity_price_book` | `symbols[]` **required** (max 4) | `books[]`: `symbol`, `updated_at`, `asks[{price,quantity}]`, `bids[{price,quantity}]`; `errors[]` |
| `get_equity_historicals` | `symbols[]`, `start_time` **required**; `end_time`, `interval`, `bounds`, `adjustment_type` | `results[]`: `symbol`, `interval`, `bounds`, `bars[{begins_at,open,high,low,close,volume,session,interpolated}]`; `not_found[]`, `notice`, `next_end_time` |
| `get_equity_technical_indicators` | `type`, `interval`, `start_time` **required**; `symbols[]`/`symbol`, `end_time`, `bounds`, `adjustment_type`, `output` (`series`/`latest`/`last:N`), `period`, MACD/Bollinger/etc params | `results[]`: `symbol`, `interval`, `bounds`, `indicators[{type,params,method,series[{begins_at,...value fields}]}]`; `not_found[]` |
| `get_option_chains` | one of `underlying_symbol` or `ids` | `chains[]`: `id`, `symbol`, `can_open_position`, `cash_component`, `expiration_dates[]`, `trade_value_multiplier`, `underlying_instruments[]`, `min_ticks`, `late_close_state`, `extended_hours_state`, `settle_on_open`, `sellout_time_to_expiration` |
| `get_option_instruments` | one of `chain_symbol`, `chain_id`, `ids`; optional `expiration_dates`, `strike_price`, `type`, `state`, `tradability`, `cursor` | `instruments[]`: `id`, `chain_id`, `chain_symbol`, `underlying_type`, `expiration_date`, `sellout_datetime`, `strike_price`, `type`, `state`, `tradability`, `trade_value_multiplier`, `min_ticks`, embedded `quote{mark_price,adjusted_mark_price,bid_price,ask_price,updated_at}`; `quotes_error`, `next` cursor |
| `get_option_quotes` | `instrument_ids[]` **required** (above 20, closes omitted) | `results[]`: `quote{instrument_id,bid_price,bid_size,ask_price,ask_size,mark_price,adjusted_mark_price,break_even_price,high/low_fill_rate_buy/sell_price,previous_close_price/date,implied_volatility,delta,gamma,theta,vega,rho,open_interest,volume,chance_of_profit_long/short,updated_at}`; `close{instrument_id,symbol,date,price,interpolated,source}`; `closes_error` |
| `get_option_historicals` | `instrument_ids[]` (max 10), `start_time` **required**; `end_time`, `interval`, `bounds` | `results[]`: `instrument_id`, **`occ_symbol`**, `symbol`, `interval`, `bounds`, `bars[{begins_at,OHLC,session,interpolated}]`; `not_found[]` |
| Other read-only market/context tools | — | `get_equity_fundamentals`, `get_financials`, `get_earnings_calendar`, `get_earnings_results`, `get_equity_analyst_ratings`, `get_equity_tradability`, `get_indexes`, `get_index_quotes`, `get_index_historicals`, `get_politician_trades`, `get_sec_filing_index`, `get_sec_filing`, `get_sec_filing_facts`, `get_sec_filing_facts_catalog`, `get_crypto_quotes`, `get_currency_pairs`, `get_scanner_datapoints`, `get_scanner_filter_specs`, `get_scans` |

## 2. Test-call results (SPY, PFE, F, SOFI)

### Equities

All four `get_equity_quotes` results succeeded. Each returned last trade price/time, bid and ask **prices** (not sizes), separate `venue_bid_time`/`venue_ask_time` timestamps, non-regular trade price/time, raw and adjusted previous close, prior-session close with `source="sip-list-exchange-close"`, state and `has_traded`.

Example field evidence: after the close the last-trade timestamp was the 16:00 ET closing print; bid/ask timestamps were the after-hours quote refresh (2026-12-24T04:2xZ); live quote has **no feed/source/delay field**. The `close.source` is informational only.

### Options and contract metadata

`get_option_chains` returned one active chain per symbol, multiplier `100.0000`, `cash_component=null` (no adjusted chain). Expirations in the 7–21 DTE window as of 2026-12-24:

* SPY: 2026-12-30, 2026-12-31, 2027-01-04, 01-05, 01-06, 01-07, 01-08 (Jan 15 is 22 DTE, outside 7–21).
* PFE, F, SOFI: 2026-12-31 (7 DTE) and 2027-01-08 (15 DTE); Jan 15 is 22 DTE.

`get_option_instruments` paginates at 100 rows (`next` cursor); exact `strike_price` filtering works. Selected near-ATM contracts: SPY 735, PFE 26.50, F 12.50, SOFI 13.50, each call/put at 2026-12-31 and 2027-01-08 (16 contracts). Instruments returned UUID `id`, `chain_id`, expiry, strike, type, `state=active`, `tradability=tradable`, multiplier, min ticks, `sellout_datetime`; **no OCC symbol field** (OCC symbol appears only in `get_option_historicals`). No explicit adjusted-contract boolean: only chain `cash_component`, instrument `trade_value_multiplier`, and quote `adjusted_mark_price` as indirect clues.

`get_option_quotes` returned all 16 requested contracts. All 16 had non-empty bid/ask prices and **sizes**, IV, all five greeks (`delta`, `gamma`, `theta`, `vega`, `rho`), open interest, daily volume, `updated_at`, mark/adjusted mark, break-even, fill-rate prices, chance-of-profit, previous close and a settled close with `source="ddb-market-snapshot"`. Outside market hours the quotes were frozen: non-SPY `updated_at` ≈ 20:59:59Z (15:59:59 ET) and SPY ≈ 21:14:59Z (16:14:59 ET); the request was at 04:2xZ next day.

### Historicals, indicators, order book

* `get_equity_historicals` returned 7 daily bars (2026-12-15..23) for all four symbols with OHLC/volume/session/interpolated. The newest bar (2026-12-23) was flagged `interpolated=true` with `volume=0`; per the tool guide these are gap-fill and must not be treated as new information. `adjustment_type=none` accepted.
* `get_option_historicals` returned daily OHLC bars and an `occ_symbol` (e.g. `SPY   261231C00735000`) for the selected SPY call.
* `get_equity_technical_indicators` computed RSI(14) `output=latest` for all four symbols (one value each at 2026-12-23T00:00Z).
* `get_equity_price_book` for SPY returned `books[0]` with empty `asks`/`bids` outside hours and no error; `updated_at` carried a `-05:00` offset. Empty depth outside hours must not be read as “no liquidity”.

## 3. Required-field availability matrix (7–21 DTE)

| Property | Available? | Exact evidence / limitation |
|---|---|---|
| Bid and ask prices | **Yes** | Option `get_option_quotes`: `bid_price`, `ask_price`. Stock `get_equity_quotes`: `bid_price`, `ask_price`. |
| Bid and ask sizes | **Partial** | Option quotes: `bid_size`, `ask_size` (yes). Stock quotes: **no sizes**; `get_equity_price_book` gives aggregated Level-2 price/quantity but returned empty outside hours. |
| Quote timestamps | **Partial** | Option: only single `updated_at` (refresh time), no separate bid/ask timestamps. Stock: `venue_bid_time`, `venue_ask_time`, `venue_last_trade_time`. |
| Exchange timestamps | **Partial / unproven** | Stock has `venue_*` fields (exchange-venue labelled). Options have **no explicit exchange timestamp**; `updated_at` is a quote-refresh time, not documented as exchange time. |
| OPRA / NBBO provenance | **No** | No `opra`, `nbbo`, `feed`, entitlement or provenance field in any live quote schema. Only informational `close.source` (`sip-list-exchange-close` for stock close; `ddb-market-snapshot` for option close). Not acceptable as OPRA/SIP provenance proof. |
| Real-time vs delayed status | **Unproven** | Tool descriptions say “real-time”; responses contain no delay/feed/status field. Test was outside regular hours with frozen close timestamps; live-session freshness not tested. |
| Implied volatility | **Yes** | `implied_volatility` (nullable string), populated for all 16. |
| Delta, gamma, theta, vega, rho | **Yes** | All five fields present and populated; nullable strings. |
| Open interest | **Yes** | Integer `open_interest`, populated. |
| Daily volume | **Yes** | Integer `volume`, populated. |
| Contract identifiers | **Partial** | UUID `instrument_id`, `chain_id`, `chain_symbol`; **no OCC/OSI symbol on instruments/quotes**; `occ_symbol` only from `get_option_historicals`. |
| Strike and expiration | **Yes** | `strike_price` (string), `expiration_date` (YYYY-MM-DD). |
| Contract multiplier | **Yes** | `trade_value_multiplier` on chain and instrument (100.0000); quote adjusted mark available. |
| Adjusted contract status | **No explicit field** | No adjusted boolean/flag. Indirect only: chain `cash_component` (null here), instrument `trade_value_multiplier`, quote `adjusted_mark_price`. Cannot certify standard vs adjusted from instrument data alone. |

## 4. Official usage restrictions and implications

Official sources reviewed (accessed 2026-12-24 UTC):

* **Robinhood Financial LLC & Robinhood Securities, LLC Customer Agreement** (revised 2026-12-18), §3 Market Data and the incorporated **Market Data Addendum** §2: Market Data is provided on the basis that the user is a Non-professional and will use it **solely for personal non-business use**; the user must not use Market Data “for any purpose not directly related to the Platform or your Account,” and must not “provide, retransmit, redistribute or publish any Market Data to any other person or entity.” §4.11 No Business Use: platform only for personal, non-business, non-commercial use. No rights are granted except those expressly stated.
* **Robinhood Terms and Conditions**, Content: provided exclusively for personal and noncommercial access/use; no copying, reproduction, republishing, uploading, posting, public display, encoding, translation, transmission or distribution without prior written consent.
* **Robinhood Agentic Account Agreement** (2026-11-02), Part B (third-party AI agent via RH MCP): RH MCP is offered by Robinhood Labs; data shared with a third-party agent leaves Robinhood’s environment and is governed by the agent provider’s terms; the user is responsible for agent decisions/orders; §29.8 Use of AI Agents (sole responsibility for instructions/transactions). The separate **Robinhood Agents Agreement** §7 (built-in agents, Part C) additionally prohibits aggregating/compiling/systematically harvesting any data including market data into a database/dataset/corpus or using it to develop/benchmark an automated trading strategy; while that agreement governs built-in agents rather than external MCP, it shows the policy direction and makes written clarification prudent before any archive.
* **Trading with your agent** support article: trade approvals are off by default for MCP accounts (on by default for built-in agents); agent can place real trades in the Agentic/MCP account; certain trades may still require approval. Latest tool list and the market-data tool table are published there.

**Implication for Options-Scout:** the MCP is a personal brokerage/agent interface, not a licensed research-data feed. Archiving snapshots into `data/phase5a-observations`, redistributing quote values in reports, or using them in an automated strategy is not supported by current public terms. Written Robinhood permission (or a licensed data vendor) is required before any pilot archive. The audit itself used a small number of read-only GET/tool calls and retained only field/availability summaries, not raw market data.

## 5. Verdict for Phase 5A feasibility pilot

* **Strict verified-quote study (v1 / OPRA+SIP): BLOCKED.** No OPRA/NBBO provenance, no exchange timestamp on options, no delay/feed status, no explicit adjusted flag, no OCC symbol on instruments. Cannot satisfy timestamp/sequence/condition requirements.
* **Indicative exploratory use: only with written permission.** Fields are otherwise unusually complete (bid/ask sizes, all greeks, IV, OI, volume), but personal non-commercial/no-redistribution terms and “purpose not directly related to Account” restriction prevent archiving/publication without clearance.
* **No stop/order actions performed; no integration, gate or config change.**
