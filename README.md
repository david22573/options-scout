# options-scout

> Read-only, defined-risk options spread scanner and research harness. No auto-trading. Default output: **WAIT**.

## What It Does

`options-scout` scans liquid defined-risk vertical debit spreads (with opt-in small-account simulation controls), supports deterministic offline replay, and defaults to **WAIT** unless hard data, risk, exposure, and out-of-sample forecast validation gates pass.

Every recommendation or scan candidate includes contract IDs, conservative entry/exit pricing, spread friction, fees, max risk, max profit, expiry breakeven, exit plan, and assignment risk disclosures. All execution is manual. See [SAFETY.md](SAFETY.md).

> **Safety & Assignment Disclosures:**
> - **Manual close before expiry:** Planned exit is **1 trading session prior to expiration at 15:30 ET** (or **12:30 ET** on early-close days). Do **NOT** hold the short leg into expiration.
> - **Early assignment risk:** Short options carry early assignment risk (especially deep ITM or ahead of ex-dividend dates) and pin risk near expiration.

## Quick Start

```bash
# Build from source (never rely on an archived binary)
GOWORK=off go build -buildvcs=false -o options-scout ./cmd/options-scout

# Offline read-only small-account scan (synthetic PFE replay fixture)
./options-scout scan \
  --watchlist configs/watchlists/pfe_fixture.yaml \
  --profile small-account \
  --as-of 2026-07-06T10:30:00-04:00 \
  --replay-dir examples/replay/pfe_small_account \
  --direction both \
  --top 5 \
  --json

# Purged walk-forward forecast research evaluation (reports data gaps / WAIT when exit quotes are missing)
./options-scout eval-forecast --archive-dir examples/replay/pfe_small_account --json

# Offline snapshot collector (also supports live read-only provider when configured)
./options-scout collect \
  --watchlist configs/watchlists/pfe_fixture.yaml \
  --replay-dir examples/replay/pfe_small_account \
  --as-of 2026-07-06T10:30:00-04:00 \
  --out-dir /tmp/pfe_capture

# Single-packet evaluation
./options-scout recommend-packet --packet examples/packets/qqq_good_call_packet.json --max-risk 50 --no-journal

# Redacted environment status
./options-scout env-check

# Journal review stats
./options-scout review
```

## Phase 3 Research & Data Utilities

```bash
# Read-only historical SIP daily bars + corporate actions for Phase C research (writes gitignored data/research/)
python3 scripts/fetch_directional_data.py

# Cache or replay official Alpaca trading calendar (/v2/calendar, includes early closes)
./options-scout calendar --refresh --start 2026-01-01 --end 2026-12-31 --cache data/calendar/alpaca_calendar.json
./options-scout calendar --json   # offline deterministic replay from cache

# Pre-registered underlying directional research (walk-forward, purged labels, untouched holdout)
./options-scout direction-research --archive-dir data/research \
  --protocol docs/DIRECTIONAL_RESEARCH_PROTOCOL.md \
  --out docs/directional_research_results.json

# Read-only data capability audit + contract metadata probes (sanitized, no secrets printed)
python3 scripts/audit_data_capabilities.py
python3 scripts/probe_contracts_trading_readonly.py
```

Earnings coverage: `FINNHUB_API_KEY` enables the official Finnhub earnings adapter (header-only `X-Finnhub-Token`) for live scans, backed by a disk TTL cache (`EARNINGS_CACHE_PATH`, default `data/earnings/finnhub_earnings_cache.json`, and `EARNINGS_CACHE_TTL_MINUTES`, default `720`). Use `./options-scout earnings --watchlist configs/watchlists/liquid_core.yaml --json` (or `--refresh`) to inspect or warm the cache. Without fresh coverage or a key, non-exempt symbols remain explicitly unavailable and `UNKNOWN_EARNINGS_COVERAGE` blocks qualified recommendations.

Watchlists & ETF exemption: Watchlist YAML files support both legacy plain ticker lists (`configs/watchlists/pfe_fixture.yaml`) and structured per-symbol mappings with `asset_class` and `earnings_exempt` (`configs/watchlists/liquid_core.yaml`). Symbols with `asset_class: etf` or `earnings_exempt: true` bypass Finnhub earnings lookups and disclose `earnings_exempt: true` in scan coverage. `--watchlist` is supported across `scan`, `collect`, `morning-ready`, `observe`, and `earnings` and is mutually exclusive with `--symbols`.

Stage 1 shortlist mode: `scan --shortlist` preserves all hard gates (`decision: WAIT`, `qualified: []`, indicative quotes remain `REJECTED`), while emitting a strictly non-executable Stage 1 shortlist (`stage: STAGE1_SHORTLIST`, `executable: false`, `live_ready: false`) for candidates whose only remaining blocking reason is `INDICATIVE_QUOTE` and that require Stage 2 live OPRA/exposure verification.

`scan --top N` limits each sorted list independently. JSON `counts` covers all evaluated candidates before truncation. If rows are omitted, `truncation.top` records the limit and `truncation.omitted` gives the number hidden from each affected list. Shortlist entries also count as rejected. Use `--top 0` for full lists.

For the $50 small-account profile, the $15 risk cap leaves $12.84 after $2.16 round-trip fees. At whole-cent prices for a 100-share spread, a $0.12 conservative debit costs $14.16 all-in. A $0.13 debit costs $15.16 and fails the cap. The same bound applies to all three allowed widths ($0.50, $1 and $2). Passing this arithmetic alone does not establish liquidity or eligibility.

Historical option bid/ask quotes are unavailable under the current credentials;
forecast evaluation remains `WAIT` with null unverified metrics.


# Phase D–G research artifacts and tools
./options-scout observe --dry-run --symbols PFE --replay-dir examples/replay/pfe_small_account
./options-scout observe --replay-dir examples/replay/pfe_small_account --symbols PFE \
  --out-dir data/observations --max-observations 1 --max-duration 30s --max-storage-bytes 100000000
./options-scout feasibility | python3 -m json.tool
python3 scripts/rejection_ledger.py | cmp - docs/research/rejection_ledger.json
# Reports: docs/research/{options_provider_comparison,forward_collection_readiness,small_account_feasibility,options_specific_research,phase3_verdict}.md
#          docs/research/rejection_ledger.json

## Commands

| Command | Purpose |
|---------|---------|
| `scan` | Read-only deterministic debit spread scanner with offline replay, profile caps, exposure ledger, coverage disclosure, and `--shortlist` (Stage 1 non-executable) |
| `collect` | Capture timestamped read-only chains, underlying bars, and clock into a replay archive |
| `earnings` | Inspect or refresh cached Finnhub earnings coverage for a `--watchlist` or `--symbols` list |
| `observe` | Bounded research observations from replay or Alpaca data host (supports `--watchlist` or `--symbols`) |
| `eval-forecast` | Purged walk-forward forecast research evaluation with untouched holdout, Brier score, calibration, stress sensitivity, and explicit data gaps |
| `auto-packet` | Build a validated packet from market data |
| `auto-plan` | Night-before planning only; never outputs a live entry |
| `auto-recommend` | Build packet, evaluate, apply session policy, and enforce `DailyLimitCheck` |
| `recommend-packet` | Evaluate a filled manual recommendation packet |
| `packet-template` | Generate a blank manual intake packet |
| `packet-validate` | Validate a filled manual intake packet |
| `market-clock` | Print market session and data freshness status |
| `morning-ready` | Print readiness diagnostics for live recommendations |
| `recommend` | **[LEGACY HEURISTIC]** Single-symbol V1 heuristic scoring — excluded from validated rankings |
| `morning` | **[LEGACY HEURISTIC]** Watchlist V1 heuristic scoring — excluded from validated rankings |
| `nightly` | Build conditional watchlist plans for tomorrow |
| `snapshot` | Save market snapshot JSON |
| `journal` | Append a decision record |
| `grade` | Update outcome on a journal entry |
| `review` | Print journal performance stats |

## Opt-In Small-Account Profile (`small-account`)

> **Disclaimer:** `configs/profiles/small_account_50.yaml` contains **proposed simulation settings — not proven trading rules**. Existing `configs/config.yaml` (`$150` per trade) remains untouched and compatible.

| Setting | Value |
|---------|-------|
| Capital | `$50.00` |
| Preferred risk | `$10.00` |
| Hard cap (per trade / day / open) | `$15.00` all-in |
| Max open positions / same direction | `1` / `1` |
| DTE window | `7–21` exchange-local calendar days |
| Strategies / directions | Standard 100-share `CALL_DEBIT_SPREAD`, `PUT_DEBIT_SPREAD` (`both` directions) |
| Widths | `$0.50`, `$1.00`, `$2.00` |
| Max bid-ask spread per leg | `10%` of midpoint |
| Liquidity minimums | OI `>= 100`, daily volume `>= 10` (never substitutes last trade size) |
| Entry / Exit pricing | Conservative `long ask - short bid` entry; `long bid - short ask` exit (no midpoint fills) |
| Fees (explicit) | `$0.50` commission + `$0.04` regulatory fee per leg (`$2.16` round-trip); unknown costs rejected |
| Event coverage | Rejects unmodeled/unknown earnings coverage |
| Exposure ledger | Requires dated account snapshot or explicit paper starting state; missing/stale = `WAIT` |

A CLI flag (`--max-risk`) can tighten a profile cap but can **never** silently raise it.

## Legacy Heuristic Scoring (Excluded from Validated Rankings)

The `recommend` and `morning` commands retain the original V1 100-point fixed-point heuristic (`setup`, `market context`, `option quality`, `risk/reward`). They are labeled `[LEGACY HEURISTIC]` in CLI help and Markdown output and are **excluded** from validated rankings and forecast qualification.

## V1 Workflow

V1 uses manually saved option chain JSON files (`examples/chain_SYMBOL.json`).

After the spread math and scoring engine are validated, live data providers (Polygon, Alpaca) can be plugged in via `configs/config.yaml`.

## Chain File Format

```json
{
  "symbol": "QQQ",
  "underlying_last": 484.50,
  "contracts": [
    {
      "expiration": "2026-07-02",
      "strike": 485.0,
      "option_type": "call",
      "bid": 3.90,
      "ask": 4.10,
      "volume": 528,
      "open_interest": 5100,
      "iv": 0.20,
      "delta": 0.42,
      "theta": -0.20
    }
  ]
}
```

## Project Structure

```text
options-scout/
  cmd/options-scout/main.go        — CLI entry point (cobra)
  internal/
    config/          — YAML config + watchlist loader
    marketdata/      — Provider interface + manual file loader
    optionsdata/     — Chain types + FileProvider + liquidity checks
    features/        — Trend, ATR, VWAP, relative strength, opening range
    scanner/         — Nightly + morning scan orchestrators
    strategies/      — Call/put debit + credit spread selectors
    scoring/         — 100-pt composite score
    risk/            — Spread math, position sizing, daily limits
    journal/         — JSONL append-only log + stats
    report/          — Markdown + JSON writers
  configs/
    config.yaml              — Risk limits, scoring thresholds
    watchlists/liquid_core.yaml
  examples/
    chain_QQQ.json           — Sample chain for testing
  runs/
    snapshots/
    reports/
    journal/
```

## Risk Rules (defaults)

```text
Max risk per trade:  $150
Max risk per day:    $300
Max open risk:       $500
Max same direction:  2 trades
```

Override in `configs/config.yaml` or via `--max-risk` flag.

## First Success Target

Generate 30 journaled recommendations. After 30:
- Calculate win rate, expectancy, avg R
- Measure WAIT accuracy (did WAIT avoid bad days?)
- Run `options-scout review` to see the full summary
