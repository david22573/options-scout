#!/usr/bin/env python3
"""Read-only Alpaca Market Data capability audit script.

Strictly enforces:
  - HTTP GET only
  - HTTPS scheme only
  - Host == data.alpaca.markets only (never calls trading endpoints)
  - Zero secret printing/logging (redacts exact credential values and auth headers)

Usage:
  python3 scripts/audit_data_capabilities.py [--out PATH]
"""

from __future__ import annotations

import argparse
import datetime as dt
import email.utils
import json
import os
import pathlib
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from typing import Any

ALLOWED_HOST = "data.alpaca.markets"
BASE_URL = f"https://{ALLOWED_HOST}"
DEFAULT_STOCK_FEED = "iex"
DEFAULT_OPTIONS_FEED = "indicative"
DEFAULT_SIP_DELAY_MINUTES = 16
SKIP_BASIC_TIER = "SKIP (Basic tier)"
REQUEST_DELAY_SEC = 0.20
REQUEST_TIMEOUT_SEC = 20
INTERESTING_HEADERS = (
    "Date",
    "Content-Type",
    "X-RateLimit-Limit",
    "X-RateLimit-Remaining",
    "X-RateLimit-Reset",
)


def _lookup_env(name: str, dotenv_map: dict[str, str], environ: dict[str, str]) -> str:
    val = environ.get(name)
    if val is not None and str(val).strip() != "":
        return str(val).strip()
    val = dotenv_map.get(name)
    if val is not None and str(val).strip() != "":
        return str(val).strip()
    return ""


def resolve_feed_config(
    dotenv_map: dict[str, str],
    environ: dict[str, str] | None = None,
) -> tuple[str, str, int]:
    """Resolve (stock_feed, options_feed, sip_delay_minutes) with precedence:
    new env vars (ALPACA_STOCK_FEED / ALPACA_OPTIONS_FEED) > legacy env vars
    (ALPACA_FEED / OPTIONS_FEED) > Basic free-tier defaults.
    Within each variable name, process environ overrides dotenv_map.
    """
    env_src = environ if environ is not None else {}
    stock_feed = (
        _lookup_env("ALPACA_STOCK_FEED", dotenv_map, env_src)
        or _lookup_env("ALPACA_FEED", dotenv_map, env_src)
        or DEFAULT_STOCK_FEED
    )
    options_feed = (
        _lookup_env("ALPACA_OPTIONS_FEED", dotenv_map, env_src)
        or _lookup_env("OPTIONS_FEED", dotenv_map, env_src)
        or DEFAULT_OPTIONS_FEED
    )
    delay_raw = _lookup_env("ALPACA_SIP_DELAY_MINUTES", dotenv_map, env_src)
    if delay_raw == "":
        delay_minutes = DEFAULT_SIP_DELAY_MINUTES
    else:
        try:
            delay_minutes = int(delay_raw)
        except ValueError as exc:
            raise ValueError(f"invalid ALPACA_SIP_DELAY_MINUTES: {delay_raw!r}") from exc
        if delay_minutes < 0:
            raise ValueError(f"ALPACA_SIP_DELAY_MINUTES must be >= 0, got {delay_minutes}")
    return stock_feed, options_feed, delay_minutes


def clamp_end(
    requested_end: dt.datetime | None,
    now_utc: dt.datetime,
    delay_minutes: int,
) -> dt.datetime:
    """Clamp requested_end to min(requested_end, now_utc - delay_minutes)."""
    now = now_utc.astimezone(dt.timezone.utc) if now_utc.tzinfo else now_utc.replace(tzinfo=dt.timezone.utc)
    if delay_minutes <= 0:
        if requested_end is None:
            return now
        return requested_end.astimezone(dt.timezone.utc) if requested_end.tzinfo else requested_end.replace(tzinfo=dt.timezone.utc)
    cutoff = now - dt.timedelta(minutes=delay_minutes)
    if requested_end is None:
        return cutoff
    req = requested_end.astimezone(dt.timezone.utc) if requested_end.tzinfo else requested_end.replace(tzinfo=dt.timezone.utc)
    return cutoff if req > cutoff else req


def format_utc(ts: dt.datetime) -> str:
    return ts.astimezone(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def should_run_realtime_sip(stock_feed: str) -> bool:
    return stock_feed.strip().lower() == "sip"


def should_run_realtime_opra(options_feed: str) -> bool:
    return options_feed.strip().lower() == "opra"


def evaluate_tier_checks(
    probes: list[dict[str, Any]],
    stock_feed: str,
    options_feed: str,
) -> dict[str, Any]:
    by_name = {p.get("name"): p for p in probes}
    http_403_count = sum(1 for p in probes if p.get("http_status") == 403)
    skipped_count = sum(1 for p in probes if p.get("status") == SKIP_BASIC_TIER)
    strict_failures: list[str] = []

    free_required = (
        "anchor_spy_1d_iex",
        "spy_1d_sip_delay_minus_16m",
        "spy_snapshot_iex",
        "spy_opt_snapshots_indicative",
    )
    for name in free_required:
        rec = by_name.get(name)
        if not rec or rec.get("skipped") or rec.get("http_status") != 200:
            strict_failures.append(f"{name}: expected 200, got {rec.get('http_status') if rec else 'missing'}")

    if should_run_realtime_sip(stock_feed):
        sip_required = (
            "spy_1d_recent_sip_now",
            "spy_1d_sip_delay_minus_14m",
            "spy_snapshot_sip",
            "pfe_snapshot_sip",
        )
        for name in sip_required:
            rec = by_name.get(name)
            if not rec or rec.get("skipped") or rec.get("http_status") != 200:
                status = rec.get("status") if (rec and rec.get("skipped")) else (rec.get("http_status") if rec else "missing")
                strict_failures.append(f"{name}: strict sip check failed ({status})")

    if should_run_realtime_opra(options_feed):
        opra_required = (
            "spy_opt_snapshots_opra",
            "pfe_opt_snapshots_opra",
            "active_occ_quotes_latest_opra",
            "active_occ_hist_bars_1d_end_now",
            "active_occ_hist_trades_end_now",
        )
        for name in opra_required:
            rec = by_name.get(name)
            if not rec or rec.get("skipped") or rec.get("http_status") != 200:
                status = rec.get("status") if (rec and rec.get("skipped")) else (rec.get("http_status") if rec else "missing")
                strict_failures.append(f"{name}: strict opra check failed ({status})")

    return {
        "passed": http_403_count == 0 and len(strict_failures) == 0,
        "http_403_count": http_403_count,
        "skipped_count": skipped_count,
        "strict_failures": strict_failures,
    }


def load_dotenv(path: pathlib.Path) -> dict[str, str]:
    env: dict[str, str] = {}
    if not path.exists():
        return env
    raw = path.read_text(encoding="utf-8", errors="replace")
    for line in raw.splitlines():
        s = line.strip()
        if not s or s.startswith("#"):
            continue
        if s.startswith("export "):
            s = s[len("export ") :].strip()
        if "=" not in s:
            continue
        key, val = s.split("=", 1)
        key = key.strip()
        val = val.strip()
        if len(val) >= 2 and val[0] == val[-1] and val[0] in ("'", '"'):
            val = val[1:-1]
        env[key] = val
    return env


def make_redactor(secrets: list[str]):
    non_empty = sorted({s for s in secrets if s}, key=len, reverse=True)

    def redact_str(text: str) -> str:
        out = text
        for sec in non_empty:
            if sec in out:
                out = out.replace(sec, "<REDACTED>")
        return out

    def redact(obj: Any) -> Any:
        if isinstance(obj, str):
            return redact_str(obj)
        if isinstance(obj, list):
            return [redact(x) for x in obj]
        if isinstance(obj, dict):
            cleaned = {}
            for k, v in obj.items():
                lk = str(k).lower()
                if lk.startswith("apca-") or lk in (
                    "authorization",
                    "api_key",
                    "api_secret",
                    "alpaca_api_key_id",
                    "alpaca_api_secret_key",
                ):
                    cleaned[k] = "<REDACTED>"
                else:
                    cleaned[k] = redact(v)
            return cleaned
        return obj

    return redact


def third_friday(year: int, month: int) -> dt.date:
    first = dt.date(year, month, 1)
    # weekday(): Mon=0 .. Fri=4
    offset = (4 - first.weekday()) % 7
    first_fri = first + dt.timedelta(days=offset)
    return first_fri + dt.timedelta(days=14)


def shift_months(d: dt.date, months_delta: int) -> tuple[int, int]:
    total = (d.year * 12 + (d.month - 1)) + months_delta
    return total // 12, (total % 12) + 1


def occ_symbol(root: str, exp: dt.date, cp: str, strike: float) -> str:
    return f"{root.upper()}{exp.strftime('%y%m%d')}{cp.upper()}{int(round(strike * 1000)):08d}"


def collect_keys(obj: Any) -> list[str]:
    if isinstance(obj, dict):
        return sorted(obj.keys())
    return []


class AlpacaDataAuditor:
    def __init__(self, api_key: str, api_secret: str, redact_fn):
        self.api_key = api_key
        self.api_secret = api_secret
        self.redact = redact_fn
        self._last_req = 0.0
        self.results: list[dict[str, Any]] = []

    def get(
        self,
        name: str,
        capability: str,
        path: str,
        params: dict[str, Any] | None = None,
        sample_transform=None,
    ) -> tuple[dict[str, Any], Any]:
        # Strict read-only data host guard.
        query = urllib.parse.urlencode(
            {k: v for k, v in (params or {}).items() if v is not None and v != ""}
        )
        url = f"{BASE_URL}{path}"
        if query:
            url = f"{url}?{query}"

        parsed = urllib.parse.urlparse(url)
        if parsed.scheme != "https" or parsed.netloc != ALLOWED_HOST:
            raise RuntimeError(f"Blocked disallowed URL target: {parsed.scheme}://{parsed.netloc}")

        elapsed = time.monotonic() - self._last_req
        if elapsed < REQUEST_DELAY_SEC:
            time.sleep(REQUEST_DELAY_SEC - elapsed)

        req = urllib.request.Request(
            url,
            method="GET",
            headers={
                "Accept": "application/json",
                "APCA-API-KEY-ID": self.api_key,
                "APCA-API-SECRET-KEY": self.api_secret,
            },
        )
        assert req.get_method() == "GET", "Only GET requests are allowed"

        status = 0
        resp_headers: dict[str, str] = {}
        raw_body = ""
        error_type = None
        try:
            with urllib.request.urlopen(req, timeout=REQUEST_TIMEOUT_SEC) as resp:
                status = resp.status
                for h in INTERESTING_HEADERS:
                    val = resp.headers.get(h)
                    if val is not None:
                        resp_headers[h] = val
                raw_body = resp.read().decode("utf-8", errors="replace")
        except urllib.error.HTTPError as e:
            status = e.code
            for h in INTERESTING_HEADERS:
                val = e.headers.get(h) if e.headers else None
                if val is not None:
                    resp_headers[h] = val
            raw_body = e.read().decode("utf-8", errors="replace") if e.fp else ""
        except Exception as e:
            error_type = type(e).__name__
            raw_body = str(e)
        finally:
            self._last_req = time.monotonic()

        parsed_json = None
        if raw_body:
            try:
                parsed_json = json.loads(raw_body)
            except Exception:
                parsed_json = None

        record: dict[str, Any] = {
            "name": name,
            "capability": capability,
            "method": "GET",
            "host": ALLOWED_HOST,
            "path": path,
            "params": {k: v for k, v in (params or {}).items() if v is not None and v != ""},
            "http_status": status,
            "headers": resp_headers,
            "body_bytes": len(raw_body.encode("utf-8")),
        }
        if error_type:
            record["error_type"] = error_type

        if status >= 400 or status == 0:
            record["error_body"] = (
                parsed_json if parsed_json is not None else raw_body[:600]
            )
        elif parsed_json is not None:
            record["top_level_keys"] = collect_keys(parsed_json)
            if isinstance(parsed_json, dict) and "next_page_token" in parsed_json:
                tok = parsed_json.get("next_page_token")
                record["next_page_token_present"] = bool(tok)
                if tok:
                    record["next_page_token_len"] = len(str(tok))
            if sample_transform is not None:
                record["summary"] = sample_transform(parsed_json)
            else:
                record["summary"] = default_summary(parsed_json)
        else:
            record["raw_preview"] = raw_body[:300]

        redacted = self.redact(record)
        self.results.append(redacted)
        return redacted, parsed_json

    def skip(
        self,
        name: str,
        capability: str,
        path: str,
        params: dict[str, Any] | None = None,
        reason: str = SKIP_BASIC_TIER,
    ) -> dict[str, Any]:
        record: dict[str, Any] = {
            "name": name,
            "capability": capability,
            "method": "GET",
            "host": ALLOWED_HOST,
            "path": path,
            "params": {k: v for k, v in (params or {}).items() if v is not None and v != ""},
            "http_status": None,
            "skipped": True,
            "status": reason,
        }
        redacted = self.redact(record)
        self.results.append(redacted)
        return redacted


def default_summary(payload: Any) -> Any:
    if isinstance(payload, dict):
        if len(payload) <= 15:
            return payload
        keys = sorted(payload.keys())
        return {
            "count": len(keys),
            "sample_keys": keys[:10],
            "sample_items": {k: payload[k] for k in keys[:3]},
        }
    return payload


def summarize_stock_bars(symbol: str):
    def _fn(payload: dict[str, Any]) -> dict[str, Any]:
        bars = (payload.get("bars") or {}).get(symbol) or []
        return {
            "bar_count": len(bars),
            "first_bar": bars[0] if bars else None,
            "last_bar": bars[-1] if bars else None,
            "bar_keys": collect_keys(bars[0]) if bars else [],
        }

    return _fn


def summarize_option_bars(symbol: str):
    def _fn(payload: dict[str, Any]) -> dict[str, Any]:
        bars = (payload.get("bars") or {}).get(symbol) or []
        return {
            "bar_count": len(bars),
            "first_bar": bars[0] if bars else None,
            "last_bar": bars[-1] if bars else None,
            "bar_keys": collect_keys(bars[0]) if bars else [],
        }

    return _fn


def summarize_option_trades(symbol: str):
    def _fn(payload: dict[str, Any]) -> dict[str, Any]:
        trades = (payload.get("trades") or {}).get(symbol) or []
        return {
            "trade_count": len(trades),
            "first_trade": trades[0] if trades else None,
            "last_trade": trades[-1] if trades else None,
            "trade_keys": collect_keys(trades[0]) if trades else [],
        }

    return _fn


def summarize_option_quotes(symbol: str):
    def _fn(payload: dict[str, Any]) -> dict[str, Any]:
        quotes = (payload.get("quotes") or {}).get(symbol) or []
        return {
            "quote_count": len(quotes),
            "first_quote": quotes[0] if quotes else None,
            "last_quote": quotes[-1] if quotes else None,
            "quote_keys": collect_keys(quotes[0]) if quotes else [],
        }

    return _fn


def summarize_option_snapshots(payload: dict[str, Any]) -> dict[str, Any]:
    snaps = payload.get("snapshots") if isinstance(payload.get("snapshots"), dict) else {}
    keys = sorted(snaps.keys())
    all_snap_keys: set[str] = set()
    all_quote_keys: set[str] = set()
    all_trade_keys: set[str] = set()
    all_daily_bar_keys: set[str] = set()
    all_greek_keys: set[str] = set()
    has_bid_ask = 0
    has_trade = 0
    has_daily_bar = 0
    has_oi = 0
    has_iv = 0
    has_greeks = 0
    has_feed_field = 0
    has_indicative_field = 0
    sample_key = None

    for k in keys:
        v = snaps[k]
        if not isinstance(v, dict):
            continue
        all_snap_keys.update(v.keys())
        if "open_interest" in v or "oi" in v or "open_interest_date" in v:
            has_oi += 1
        if "impliedVolatility" in v or "implied_volatility" in v or "iv" in v:
            has_iv += 1
        if "indicative" in v:
            has_indicative_field += 1
        lq = v.get("latestQuote")
        if isinstance(lq, dict):
            all_quote_keys.update(lq.keys())
            if "feed" in lq:
                has_feed_field += 1
            if (lq.get("bp") or 0) > 0 and (lq.get("ap") or 0) > 0:
                has_bid_ask += 1
        lt = v.get("latestTrade")
        if isinstance(lt, dict):
            all_trade_keys.update(lt.keys())
            has_trade += 1
        db = v.get("dailyBar")
        if isinstance(db, dict):
            all_daily_bar_keys.update(db.keys())
            has_daily_bar += 1
        gr = v.get("greeks")
        if isinstance(gr, dict):
            all_greek_keys.update(gr.keys())
            has_greeks += 1
        if sample_key is None and isinstance(lq, dict) and isinstance(lt, dict) and (lq.get("bp") or 0) > 0:
            sample_key = k

    if sample_key is None and keys:
        sample_key = keys[0]

    return {
        "snapshot_count": len(keys),
        "all_snapshot_keys": sorted(all_snap_keys),
        "all_latestQuote_keys": sorted(all_quote_keys),
        "all_latestTrade_keys": sorted(all_trade_keys),
        "all_dailyBar_keys": sorted(all_daily_bar_keys),
        "all_greeks_keys": sorted(all_greek_keys),
        "counts": {
            "with_positive_bid_ask": has_bid_ask,
            "with_latestTrade": has_trade,
            "with_dailyBar": has_daily_bar,
            "with_open_interest_key": has_oi,
            "with_iv_key": has_iv,
            "with_greeks_key": has_greeks,
            "with_latestQuote_feed_key": has_feed_field,
            "with_indicative_key": has_indicative_field,
        },
        "sample_contract_symbol": sample_key,
        "sample_snapshot": snaps.get(sample_key) if sample_key else None,
        "first_5_symbols": keys[:5],
    }


def summarize_news(payload: dict[str, Any]) -> dict[str, Any]:
    items = payload.get("news") or []
    sample = None
    if items:
        it = items[0]
        sample = {
            "keys": collect_keys(it),
            "id": it.get("id"),
            "created_at": it.get("created_at"),
            "updated_at": it.get("updated_at"),
            "source": it.get("source"),
            "symbols": it.get("symbols"),
            "headline": it.get("headline"),
        }
    return {
        "news_count": len(items),
        "first_item": sample,
        "last_created_at": items[-1].get("created_at") if items else None,
    }


def summarize_corp_actions(payload: dict[str, Any]) -> dict[str, Any]:
    ca = payload.get("corporate_actions")
    if isinstance(ca, dict):
        counts = {k: len(v) if isinstance(v, list) else v for k, v in ca.items()}
        samples = {
            k: v[0] if isinstance(v, list) and v else None for k, v in sorted(ca.items())
        }
        return {"corporate_action_keys": sorted(ca.keys()), "counts": counts, "samples": samples}
    return default_summary(payload)


def parse_server_date(headers: dict[str, str]) -> dt.datetime:
    d = headers.get("Date")
    if d:
        try:
            parsed = email.utils.parsedate_to_datetime(d)
            if parsed.tzinfo is None:
                parsed = parsed.replace(tzinfo=dt.timezone.utc)
            return parsed.astimezone(dt.timezone.utc)
        except Exception:
            pass
    return dt.datetime.now(dt.timezone.utc)


def main() -> int:
    parser = argparse.ArgumentParser(description="Read-only Alpaca Market Data capability audit")
    parser.add_argument("--out", default="", help="Optional path to write redacted JSON report")
    args = parser.parse_args()

    repo_root = pathlib.Path(__file__).resolve().parent.parent
    env = load_dotenv(repo_root / ".env")
    # Also allow explicit environment overrides if present
    api_key = os.environ.get("ALPACA_API_KEY_ID") or env.get("ALPACA_API_KEY_ID", "")
    api_secret = os.environ.get("ALPACA_API_SECRET_KEY") or env.get("ALPACA_API_SECRET_KEY", "")
    marketdata_provider = os.environ.get("MARKETDATA_PROVIDER") or env.get("MARKETDATA_PROVIDER", "")
    alpaca_feed = os.environ.get("ALPACA_FEED") or env.get("ALPACA_FEED", "")
    options_feed = os.environ.get("OPTIONS_FEED") or env.get("OPTIONS_FEED", "")
    stock_feed, resolved_options_feed, sip_delay_minutes = resolve_feed_config(env, dict(os.environ))
    run_sip_realtime = should_run_realtime_sip(stock_feed)
    run_opra_realtime = should_run_realtime_opra(resolved_options_feed)

    if not api_key or not api_secret:
        print("ERROR: Missing ALPACA_API_KEY_ID or ALPACA_API_SECRET_KEY in .env/env", file=sys.stderr)
        return 2

    redact = make_redactor([api_key, api_secret])
    auditor = AlpacaDataAuditor(api_key, api_secret, redact)

    sys_utc = dt.datetime.now(dt.timezone.utc)
    sys_local = dt.datetime.now().astimezone()

    # ------------------------------------------------------------------
    # 0. Anchor probe & server clock date
    # ------------------------------------------------------------------
    prelim_date = dt.datetime.now(dt.timezone.utc).date()
    anchor_rec, anchor_json = auditor.get(
        "anchor_spy_1d_iex",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {
            "symbols": "SPY",
            "timeframe": "1Day",
            "start": (prelim_date - dt.timedelta(days=14)).isoformat(),
            "limit": 5,
            "feed": "iex",
            "sort": "desc",
        },
        sample_transform=summarize_stock_bars("SPY"),
    )
    server_now = parse_server_date(anchor_rec.get("headers", {}))
    server_date = server_now.date()
    end_minus_25m = format_utc(clamp_end(server_now - dt.timedelta(minutes=25), server_now, sip_delay_minutes))
    delayed_sip_end = format_utc(clamp_end(server_now - dt.timedelta(minutes=16), server_now, sip_delay_minutes))
    end_minus_14m = format_utc(server_now - dt.timedelta(minutes=14))
    d_10d = (server_date - dt.timedelta(days=10)).isoformat()
    d_30d = (server_date - dt.timedelta(days=30)).isoformat()
    d_14d = (server_date - dt.timedelta(days=14)).isoformat()
    d_7d = (server_date - dt.timedelta(days=7)).isoformat()
    d_1y = (server_date - dt.timedelta(days=365)).isoformat()
    d_3y = (server_date - dt.timedelta(days=365 * 3)).isoformat()
    d_6m = (server_date - dt.timedelta(days=180)).isoformat()
    d_5m = (server_date - dt.timedelta(days=150)).isoformat()

    # Use most recent completed bar date if available for intraday session probe
    recent_bar_date = (server_date - dt.timedelta(days=1)).isoformat()
    prev_bar_date = None
    if isinstance(anchor_json, dict):
        spy_bars = (anchor_json.get("bars") or {}).get("SPY") or []
        if spy_bars:
            ts = str(spy_bars[0].get("t", ""))
            if len(ts) >= 10:
                recent_bar_date = ts[:10]
        if len(spy_bars) > 1:
            ts2 = str(spy_bars[1].get("t", ""))
            if len(ts2) >= 10:
                prev_bar_date = ts2[:10]
    intraday_date = recent_bar_date
    intraday_start_dt = dt.datetime.fromisoformat(f"{intraday_date}T14:30:00+00:00")
    intraday_end_dt = dt.datetime.fromisoformat(f"{intraday_date}T21:00:00+00:00")
    clamped_intraday_end_dt = clamp_end(intraday_end_dt, server_now, sip_delay_minutes)
    if clamped_intraday_end_dt <= intraday_start_dt:
        intraday_date = prev_bar_date or (dt.date.fromisoformat(recent_bar_date) - dt.timedelta(days=1)).isoformat()
        intraday_start_dt = dt.datetime.fromisoformat(f"{intraday_date}T14:30:00+00:00")
        intraday_end_dt = dt.datetime.fromisoformat(f"{intraday_date}T21:00:00+00:00")
        clamped_intraday_end_dt = clamp_end(intraday_end_dt, server_now, sip_delay_minutes)
    intraday_start = format_utc(intraday_start_dt)
    intraday_end_clamped = format_utc(clamped_intraday_end_dt)

    # ------------------------------------------------------------------
    # 1. Historical underlying OHLCV
    # ------------------------------------------------------------------
    auditor.get(
        "spy_1d_recent_iex",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {"symbols": "SPY", "timeframe": "1Day", "start": d_10d, "end": server_date.isoformat(), "feed": "iex", "limit": 10},
        sample_transform=summarize_stock_bars("SPY"),
    )
    if run_sip_realtime:
        auditor.get(
            "spy_1d_recent_sip_now",
            "underlying_ohlcv",
            "/v2/stocks/bars",
            {"symbols": "SPY", "timeframe": "1Day", "start": d_10d, "end": format_utc(server_now), "feed": "sip", "limit": 10},
            sample_transform=summarize_stock_bars("SPY"),
        )
    else:
        auditor.skip(
            "spy_1d_recent_sip_now",
            "underlying_ohlcv",
            "/v2/stocks/bars",
            {"symbols": "SPY", "timeframe": "1Day", "start": d_10d, "feed": "sip", "limit": 10},
        )
    auditor.get(
        "spy_1d_recent_sip_minus25m",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {"symbols": "SPY", "timeframe": "1Day", "start": d_10d, "end": end_minus_25m, "feed": "sip", "limit": 10},
        sample_transform=summarize_stock_bars("SPY"),
    )
    auditor.get(
        "spy_1d_recent_default_feed",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {"symbols": "SPY", "timeframe": "1Day", "start": d_10d, "end": end_minus_25m, "limit": 10},
        sample_transform=summarize_stock_bars("SPY"),
    )
    auditor.get(
        "spy_1m_iex_recent_session",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {
            "symbols": "SPY",
            "timeframe": "1Min",
            "start": f"{recent_bar_date}T14:30:00Z",
            "end": f"{recent_bar_date}T21:00:00Z",
            "feed": "iex",
            "limit": 1000,
        },
        sample_transform=summarize_stock_bars("SPY"),
    )
    auditor.get(
        "spy_1m_sip_recent_session",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {
            "symbols": "SPY",
            "timeframe": "1Min",
            "start": intraday_start,
            "end": intraday_end_clamped,
            "feed": "sip",
            "limit": 1000,
        },
        sample_transform=summarize_stock_bars("SPY"),
    )
    auditor.get(
        "spy_5m_iex_recent_session",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {
            "symbols": "SPY",
            "timeframe": "5Min",
            "start": f"{recent_bar_date}T14:30:00Z",
            "end": f"{recent_bar_date}T21:00:00Z",
            "feed": "iex",
            "limit": 500,
        },
        sample_transform=summarize_stock_bars("SPY"),
    )
    auditor.get(
        "spy_5m_sip_recent_session",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {
            "symbols": "SPY",
            "timeframe": "5Min",
            "start": intraday_start,
            "end": intraday_end_clamped,
            "feed": "sip",
            "limit": 500,
        },
        sample_transform=summarize_stock_bars("SPY"),
    )
    # Historical depth probes
    for label, s_date, e_date in (
        ("1y_ago", d_1y, (server_date - dt.timedelta(days=355)).isoformat()),
        ("3y_ago", d_3y, (server_date - dt.timedelta(days=365 * 3 - 10)).isoformat()),
        ("2020_01", "2020-01-02", "2020-01-10"),
        ("2016_01", "2016-01-04", "2016-01-15"),
    ):
        for feed in ("iex", "sip"):
            auditor.get(
                f"spy_1d_depth_{label}_{feed}",
                "underlying_ohlcv",
                "/v2/stocks/bars",
                {"symbols": "SPY", "timeframe": "1Day", "start": s_date, "end": e_date, "feed": feed, "limit": 10},
                sample_transform=summarize_stock_bars("SPY"),
            )
    # Check earliest SPY 1Day bar on sip vs iex + SIP delay boundary
    if run_sip_realtime:
        auditor.get(
            "spy_1d_sip_delay_minus_14m",
            "underlying_ohlcv",
            "/v2/stocks/bars",
            {"symbols": "SPY", "timeframe": "1Day", "start": d_10d, "end": end_minus_14m, "feed": "sip", "limit": 5},
            sample_transform=summarize_stock_bars("SPY"),
        )
    else:
        auditor.skip(
            "spy_1d_sip_delay_minus_14m",
            "underlying_ohlcv",
            "/v2/stocks/bars",
            {"symbols": "SPY", "timeframe": "1Day", "start": d_10d, "end": end_minus_14m, "feed": "sip", "limit": 5},
        )
    auditor.get(
        "spy_1d_sip_delay_minus_16m",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {"symbols": "SPY", "timeframe": "1Day", "start": d_10d, "end": delayed_sip_end, "feed": "sip", "limit": 5},
        sample_transform=summarize_stock_bars("SPY"),
    )
    for feed in ("iex", "sip"):
        auditor.get(
            f"spy_1d_earliest_{feed}",
            "underlying_ohlcv",
            "/v2/stocks/bars",
            {"symbols": "SPY", "timeframe": "1Day", "start": "2015-01-01", "end": "2022-01-01", "feed": feed, "limit": 3, "sort": "asc"},
            sample_transform=summarize_stock_bars("SPY"),
        )
    # Split adjustment check (AAPL 4:1 split on 2020-08-31)
    for adj in ("raw", "all"):
        auditor.get(
            f"aapl_split_2020_08_{adj}",
            "underlying_ohlcv",
            "/v2/stocks/bars",
            {"symbols": "AAPL", "timeframe": "1Day", "start": "2020-08-27", "end": "2020-09-02", "feed": "sip", "adjustment": adj, "limit": 10},
            sample_transform=summarize_stock_bars("AAPL"),
        )
    # Stock bars pagination test
    pg1_rec, pg1_json = auditor.get(
        "spy_1d_pagination_page1",
        "underlying_ohlcv",
        "/v2/stocks/bars",
        {"symbols": "SPY", "timeframe": "1Day", "start": d_30d, "end": server_date.isoformat(), "feed": "iex", "limit": 2},
        sample_transform=summarize_stock_bars("SPY"),
    )
    if isinstance(pg1_json, dict) and pg1_json.get("next_page_token"):
        auditor.get(
            "spy_1d_pagination_page2",
            "underlying_ohlcv",
            "/v2/stocks/bars",
            {
                "symbols": "SPY",
                "timeframe": "1Day",
                "start": d_30d,
                "end": server_date.isoformat(),
                "feed": "iex",
                "limit": 2,
                "page_token": pg1_json["next_page_token"],
            },
            sample_transform=summarize_stock_bars("SPY"),
        )
    # Stock snapshots
    for sym in ("SPY", "PFE"):
        for feed in ("iex", "sip"):
            if feed == "sip" and not run_sip_realtime:
                auditor.skip(
                    f"{sym.lower()}_snapshot_{feed}",
                    "underlying_ohlcv",
                    f"/v2/stocks/{sym}/snapshot",
                    {"feed": feed},
                )
                continue
            auditor.get(
                f"{sym.lower()}_snapshot_{feed}",
                "underlying_ohlcv",
                f"/v2/stocks/{sym}/snapshot",
                {"feed": feed},
            )

    # ------------------------------------------------------------------
    # 2. OPRA vs indicative options data & live chain snapshots
    # ------------------------------------------------------------------
    if run_opra_realtime:
        opt_snap_opra_rec, opt_snap_opra_json = auditor.get(
            "spy_opt_snapshots_opra",
            "opra_vs_indicative",
            "/v1beta1/options/snapshots/SPY",
            {"feed": "opra", "limit": 10},
            sample_transform=summarize_option_snapshots,
        )
    else:
        opt_snap_opra_rec = auditor.skip(
            "spy_opt_snapshots_opra",
            "opra_vs_indicative",
            "/v1beta1/options/snapshots/SPY",
            {"feed": "opra", "limit": 10},
        )
        opt_snap_opra_json = None
    opt_snap_ind_rec, opt_snap_ind_json = auditor.get(
        "spy_opt_snapshots_indicative",
        "opra_vs_indicative",
        "/v1beta1/options/snapshots/SPY",
        {"feed": "indicative", "limit": 10},
        sample_transform=summarize_option_snapshots,
    )
    opt_snap_def_rec, opt_snap_def_json = auditor.get(
        "spy_opt_snapshots_default_feed",
        "opra_vs_indicative",
        "/v1beta1/options/snapshots/SPY",
        {"limit": 10},
        sample_transform=summarize_option_snapshots,
    )
    if run_opra_realtime:
        auditor.get(
            "pfe_opt_snapshots_opra",
            "opra_vs_indicative",
            "/v1beta1/options/snapshots/PFE",
            {"feed": "opra", "limit": 10},
            sample_transform=summarize_option_snapshots,
        )
    else:
        auditor.skip(
            "pfe_opt_snapshots_opra",
            "opra_vs_indicative",
            "/v1beta1/options/snapshots/PFE",
            {"feed": "opra", "limit": 10},
        )
    auditor.get(
        "pfe_opt_snapshots_indicative",
        "opra_vs_indicative",
        "/v1beta1/options/snapshots/PFE",
        {"feed": "indicative", "limit": 10},
        sample_transform=summarize_option_snapshots,
    )

    working_opt_feed = "opra" if (run_opra_realtime and opt_snap_opra_rec.get("http_status") == 200) else resolved_options_feed
    # Pagination test on option chain snapshots (limit=100)
    opt_pg1_rec, opt_pg1_json = auditor.get(
        f"spy_opt_snapshots_pagination_page1_{working_opt_feed}",
        "opra_vs_indicative",
        "/v1beta1/options/snapshots/SPY",
        {"feed": working_opt_feed, "limit": 100},
        sample_transform=summarize_option_snapshots,
    )
    if isinstance(opt_pg1_json, dict) and opt_pg1_json.get("next_page_token"):
        opt_pg2_rec, opt_pg2_json = auditor.get(
            f"spy_opt_snapshots_pagination_page2_{working_opt_feed}",
            "opra_vs_indicative",
            "/v1beta1/options/snapshots/SPY",
            {"feed": working_opt_feed, "limit": 100, "page_token": opt_pg1_json["next_page_token"]},
            sample_transform=summarize_option_snapshots,
        )
        s1 = set((opt_pg1_json.get("snapshots") or {}).keys())
        s2 = set((opt_pg2_json.get("snapshots") or {}).keys()) if isinstance(opt_pg2_json, dict) else set()
        opt_pg2_rec["pagination_overlap_count"] = len(s1 & s2)

    # Pick a liquid active OCC contract near current SPY price (~7-30 DTE)
    active_occ = None
    ref_price = None
    if isinstance(anchor_json, dict):
        bars = (anchor_json.get("bars") or {}).get("SPY") or []
        if bars:
            ref_price = float(bars[0].get("c") or 0) or None
    if ref_price:
        near_exp_lo = (server_date + dt.timedelta(days=5)).isoformat()
        near_exp_hi = (server_date + dt.timedelta(days=35)).isoformat()
        strike_lo = int(ref_price // 5 * 5) - 5
        strike_hi = strike_lo + 10
        _, near_json = auditor.get(
            f"spy_opt_snapshots_near_atm_{working_opt_feed}",
            "opra_vs_indicative",
            "/v1beta1/options/snapshots/SPY",
            {
                "feed": working_opt_feed,
                "type": "call",
                "expiration_date_gte": near_exp_lo,
                "expiration_date_lte": near_exp_hi,
                "strike_price_gte": strike_lo,
                "strike_price_lte": strike_hi,
                "limit": 20,
            },
            sample_transform=summarize_option_snapshots,
        )
        if isinstance(near_json, dict):
            snaps = near_json.get("snapshots") or {}
            # Prefer contract with dailyBar + latestTrade + positive bid/ask
            ranked = []
            for sym, v in snaps.items():
                if not isinstance(v, dict):
                    continue
                lq = v.get("latestQuote") or {}
                lt = v.get("latestTrade") or {}
                db = v.get("dailyBar") or {}
                score = (
                    (100 if (db.get("v") or 0) > 0 else 0)
                    + (10 if (lq.get("bp") or 0) > 0 and (lq.get("ap") or 0) > 0 else 0)
                    + (1 if (lt.get("p") or 0) > 0 else 0)
                )
                ranked.append((score, db.get("v") or 0, sym))
            ranked.sort(reverse=True)
            if ranked:
                active_occ = ranked[0][2]

    if active_occ is None:
        for j in (opt_snap_opra_json, opt_snap_ind_json, opt_snap_def_json):
            if isinstance(j, dict) and isinstance(j.get("snapshots"), dict) and j["snapshots"]:
                active_occ = sorted(j["snapshots"].keys())[0]
                break

    if active_occ:
        for feed in ("opra", "indicative", None):
            params = {"symbols": active_occ}
            label = feed if feed else "default_feed"
            if feed:
                params["feed"] = feed
            if feed == "opra" and not run_opra_realtime:
                auditor.skip(
                    f"active_occ_quotes_latest_{label}",
                    "opra_vs_indicative",
                    "/v1beta1/options/quotes/latest",
                    params,
                )
                continue
            auditor.get(
                f"active_occ_quotes_latest_{label}",
                "opra_vs_indicative",
                "/v1beta1/options/quotes/latest",
                params,
            )

    # Options metadata reference endpoints
    auditor.get("options_meta_exchanges", "opra_vs_indicative", "/v1beta1/options/meta/exchanges")
    auditor.get("options_meta_conditions_trade", "opra_vs_indicative", "/v1beta1/options/meta/conditions/trade")
    auditor.get("options_meta_conditions_quote", "opra_vs_indicative", "/v1beta1/options/meta/conditions/quote")

    # ------------------------------------------------------------------
    # 3. Historical option bid/ask quotes (plus bars/trades comparison)
    # ------------------------------------------------------------------
    hist_opt_end = (
        format_utc(clamp_end(server_now, server_now, sip_delay_minutes))
        if not run_opra_realtime
        else end_minus_25m
    )
    if active_occ:
        for feed in ("opra", "indicative", None):
            params = {
                "symbols": active_occ,
                "start": d_7d,
                "end": hist_opt_end,
                "limit": 5,
            }
            label = feed if feed else "default_feed"
            if feed:
                params["feed"] = feed
            if feed == "opra" and not run_opra_realtime:
                auditor.skip(
                    f"active_occ_hist_quotes_{label}",
                    "historical_option_quotes",
                    "/v1beta1/options/quotes",
                    params,
                )
                continue
            auditor.get(
                f"active_occ_hist_quotes_{label}",
                "historical_option_quotes",
                "/v1beta1/options/quotes",
                params,
                sample_transform=summarize_option_quotes(active_occ),
            )
        # Historical option bars (1Day and 1Min): gate end=now behind OPRA entitlement
        if run_opra_realtime:
            auditor.get(
                "active_occ_hist_bars_1d_end_now",
                "historical_option_quotes",
                "/v1beta1/options/bars",
                {"symbols": active_occ, "timeframe": "1Day", "start": d_14d, "end": format_utc(server_now), "limit": 10},
                sample_transform=summarize_option_bars(active_occ),
            )
        else:
            auditor.skip(
                "active_occ_hist_bars_1d_end_now",
                "historical_option_quotes",
                "/v1beta1/options/bars",
                {"symbols": active_occ, "timeframe": "1Day", "start": d_14d, "limit": 10},
            )
        _, ob_json = auditor.get(
            "active_occ_hist_bars_1d_end_minus25m",
            "historical_option_quotes",
            "/v1beta1/options/bars",
            {"symbols": active_occ, "timeframe": "1Day", "start": d_14d, "end": hist_opt_end, "limit": 10},
            sample_transform=summarize_option_bars(active_occ),
        )
        if run_opra_realtime:
            auditor.get(
                "active_occ_hist_bars_1d_feed_opra",
                "historical_option_quotes",
                "/v1beta1/options/bars",
                {"symbols": active_occ, "timeframe": "1Day", "start": d_14d, "end": hist_opt_end, "feed": "opra", "limit": 10},
                sample_transform=summarize_option_bars(active_occ),
            )
        else:
            auditor.skip(
                "active_occ_hist_bars_1d_feed_opra",
                "historical_option_quotes",
                "/v1beta1/options/bars",
                {"symbols": active_occ, "timeframe": "1Day", "start": d_14d, "end": hist_opt_end, "feed": "opra", "limit": 10},
            )
        auditor.get(
            "active_occ_hist_bars_1d_feed_indicative",
            "historical_option_quotes",
            "/v1beta1/options/bars",
            {"symbols": active_occ, "timeframe": "1Day", "start": d_14d, "end": hist_opt_end, "feed": "indicative", "limit": 10},
            sample_transform=summarize_option_bars(active_occ),
        )
        auditor.get(
            "active_occ_hist_bars_1m",
            "historical_option_quotes",
            "/v1beta1/options/bars",
            {
                "symbols": active_occ,
                "timeframe": "1Min",
                "start": intraday_start,
                "end": intraday_end_clamped,
                "limit": 10,
            },
            sample_transform=summarize_option_bars(active_occ),
        )
        # Pagination check on option bars (using delayed end so request succeeds)
        ob_p1_rec, ob_p1_json = auditor.get(
            "active_occ_hist_bars_pagination_page1",
            "historical_option_quotes",
            "/v1beta1/options/bars",
            {"symbols": active_occ, "timeframe": "1Day", "start": d_30d, "end": hist_opt_end, "limit": 2},
            sample_transform=summarize_option_bars(active_occ),
        )
        if isinstance(ob_p1_json, dict) and ob_p1_json.get("next_page_token"):
            auditor.get(
                "active_occ_hist_bars_pagination_page2",
                "historical_option_quotes",
                "/v1beta1/options/bars",
                {
                    "symbols": active_occ,
                    "timeframe": "1Day",
                    "start": d_30d,
                    "end": hist_opt_end,
                    "limit": 2,
                    "page_token": ob_p1_json["next_page_token"],
                },
                sample_transform=summarize_option_bars(active_occ),
            )
        # Historical option trades: gate end=now behind OPRA entitlement
        if run_opra_realtime:
            auditor.get(
                "active_occ_hist_trades_end_now",
                "historical_option_quotes",
                "/v1beta1/options/trades",
                {"symbols": active_occ, "start": d_7d, "end": format_utc(server_now), "limit": 5},
                sample_transform=summarize_option_trades(active_occ),
            )
        else:
            auditor.skip(
                "active_occ_hist_trades_end_now",
                "historical_option_quotes",
                "/v1beta1/options/trades",
                {"symbols": active_occ, "start": d_7d, "limit": 5},
            )
        ot_p1_rec, ot_p1_json = auditor.get(
            "active_occ_hist_trades_end_minus25m",
            "historical_option_quotes",
            "/v1beta1/options/trades",
            {"symbols": active_occ, "start": d_7d, "end": hist_opt_end, "limit": 5},
            sample_transform=summarize_option_trades(active_occ),
        )
        if run_opra_realtime:
            auditor.get(
                "active_occ_hist_trades_opra",
                "historical_option_quotes",
                "/v1beta1/options/trades",
                {"symbols": active_occ, "start": d_7d, "end": hist_opt_end, "feed": "opra", "limit": 5},
                sample_transform=summarize_option_trades(active_occ),
            )
        else:
            auditor.skip(
                "active_occ_hist_trades_opra",
                "historical_option_quotes",
                "/v1beta1/options/trades",
                {"symbols": active_occ, "start": d_7d, "end": hist_opt_end, "feed": "opra", "limit": 5},
            )
        auditor.get(
            "active_occ_hist_trades_indicative",
            "historical_option_quotes",
            "/v1beta1/options/trades",
            {"symbols": active_occ, "start": d_7d, "end": hist_opt_end, "feed": "indicative", "limit": 5},
            sample_transform=summarize_option_trades(active_occ),
        )
        if isinstance(ot_p1_json, dict) and ot_p1_json.get("next_page_token"):
            auditor.get(
                "active_occ_hist_trades_pagination_page2",
                "historical_option_quotes",
                "/v1beta1/options/trades",
                {
                    "symbols": active_occ,
                    "start": d_7d,
                    "end": hist_opt_end,
                    "limit": 5,
                    "page_token": ot_p1_json["next_page_token"],
                },
                sample_transform=summarize_option_trades(active_occ),
            )
        # Also test multi-symbol snapshot endpoint
        auditor.get(
            "active_occ_snapshots_by_symbol",
            "contract_metadata",
            "/v1beta1/options/snapshots",
            {"symbols": active_occ, "feed": working_opt_feed},
            sample_transform=summarize_option_snapshots,
        )

    # ------------------------------------------------------------------
    # 4. Historical expired option contracts
    # ------------------------------------------------------------------
    expired_specs: list[dict[str, Any]] = []
    for label, months_back in (("1m_ago", -1), ("2m_ago", -2), ("6m_ago", -6), ("16m_ago", -16), ("30m_ago", -30)):
        y, m = shift_months(server_date, months_back)
        exp = third_friday(y, m)
        if exp >= server_date - dt.timedelta(days=5):
            continue
        # Shift back 1 day if 3rd Friday falls on a fixed market holiday (e.g. Juneteenth 2026-06-19)
        if (exp.month, exp.day) == (6, 19):
            exp = exp - dt.timedelta(days=1)
        # Fetch SPY close near expiration to choose an ATM $5 strike
        _, exp_spy_json = auditor.get(
            f"spy_ref_for_expired_{label}",
            "expired_contracts",
            "/v2/stocks/bars",
            {
                "symbols": "SPY",
                "timeframe": "1Day",
                "start": (exp - dt.timedelta(days=7)).isoformat(),
                "end": exp.isoformat(),
                "feed": "iex",
                "limit": 10,
            },
            sample_transform=summarize_stock_bars("SPY"),
        )
        close_px = None
        if isinstance(exp_spy_json, dict):
            eb = (exp_spy_json.get("bars") or {}).get("SPY") or []
            if eb:
                close_px = float(eb[-1].get("c") or 0) or None
        if close_px is None:
            continue
        atm_strike = round(close_px / 5.0) * 5.0
        sym_atm = occ_symbol("SPY", exp, "C", atm_strike)
        sym_adj = occ_symbol("SPY", exp, "C", atm_strike + 5.0)
        expired_specs.append({"label": label, "exp": exp, "close": close_px, "strike": atm_strike, "sym": sym_atm, "sym_adj": sym_adj})

        # Probe bars (1Day) for ATM (and adjacent strike if ATM empty)
        _, ex_b_json = auditor.get(
            f"expired_{label}_bars_1d",
            "expired_contracts",
            "/v1beta1/options/bars",
            {
                "symbols": f"{sym_atm},{sym_adj}",
                "timeframe": "1Day",
                "start": (exp - dt.timedelta(days=14)).isoformat(),
                "end": (exp + dt.timedelta(days=1)).isoformat(),
                "limit": 20,
            },
            sample_transform=lambda p, s1=sym_atm, s2=sym_adj: {
                s1: summarize_option_bars(s1)(p),
                s2: summarize_option_bars(s2)(p),
            },
        )
        # 1Min bars on 1m_ago / 2m_ago
        if label in ("1m_ago", "2m_ago"):
            auditor.get(
                f"expired_{label}_bars_1m",
                "expired_contracts",
                "/v1beta1/options/bars",
                {
                    "symbols": sym_atm,
                    "timeframe": "1Min",
                    "start": f"{(exp - dt.timedelta(days=1)).isoformat()}T14:30:00Z",
                    "end": f"{(exp - dt.timedelta(days=1)).isoformat()}T21:00:00Z",
                    "limit": 10,
                },
                sample_transform=summarize_option_bars(sym_atm),
            )
        # Trades
        auditor.get(
            f"expired_{label}_trades",
            "expired_contracts",
            "/v1beta1/options/trades",
            {
                "symbols": sym_atm,
                "start": (exp - dt.timedelta(days=7)).isoformat(),
                "end": (exp + dt.timedelta(days=1)).isoformat(),
                "limit": 5,
            },
            sample_transform=summarize_option_trades(sym_atm),
        )
        # Historical quotes probe on expired contract
        if label in ("2m_ago", "6m_ago"):
            auditor.get(
                f"expired_{label}_quotes_hist",
                "expired_contracts",
                "/v1beta1/options/quotes",
                {
                    "symbols": sym_atm,
                    "start": (exp - dt.timedelta(days=7)).isoformat(),
                    "end": (exp + dt.timedelta(days=1)).isoformat(),
                    "limit": 5,
                },
                sample_transform=summarize_option_quotes(sym_atm),
            )
        # Latest quotes & snapshots for expired contract
        if label in ("2m_ago", "6m_ago", "16m_ago"):
            auditor.get(
                f"expired_{label}_quotes_latest",
                "expired_contracts",
                "/v1beta1/options/quotes/latest",
                {"symbols": sym_atm, "feed": working_opt_feed},
            )
            auditor.get(
                f"expired_{label}_snapshot_by_sym",
                "expired_contracts",
                "/v1beta1/options/snapshots",
                {"symbols": sym_atm, "feed": working_opt_feed},
                sample_transform=summarize_option_snapshots,
            )
            auditor.get(
                f"expired_{label}_chain_by_exp_date",
                "expired_contracts",
                "/v1beta1/options/snapshots/SPY",
                {"expiration_date": exp.isoformat(), "feed": working_opt_feed, "limit": 5},
                sample_transform=summarize_option_snapshots,
            )

    # Historical expired options earliest-depth probes (Feb 2024 vs Jan 2024 vs Dec 2023)
    for exp_str, strike in (("2024-02-16", 500.0), ("2024-01-19", 480.0), ("2023-12-15", 470.0)):
        ed = dt.date.fromisoformat(exp_str)
        osym = occ_symbol("SPY", ed, "C", strike)
        auditor.get(
            f"expired_depth_{exp_str.replace('-', '_')}_bars_1d",
            "expired_contracts",
            "/v1beta1/options/bars",
            {
                "symbols": osym,
                "timeframe": "1Day",
                "start": (ed - dt.timedelta(days=14)).isoformat(),
                "end": (ed + dt.timedelta(days=1)).isoformat(),
                "limit": 15,
            },
            sample_transform=summarize_option_bars(osym),
        )

    # ------------------------------------------------------------------
    # 5. Contract metadata and deliverables (data.alpaca.markets only)
    # ------------------------------------------------------------------
    auditor.get(
        "data_host_v2_options_contracts",
        "contract_metadata",
        "/v2/options/contracts",
        {"underlying_symbols": "SPY", "limit": 5},
    )
    auditor.get(
        "data_host_v1beta1_options_contracts",
        "contract_metadata",
        "/v1beta1/options/contracts",
        {"underlying_symbols": "SPY", "limit": 5},
    )
    auditor.get(
        "corp_actions_spy_aapl_pfe_1y",
        "contract_metadata",
        "/v1/corporate-actions",
        {"symbols": "SPY,AAPL,PFE", "start": d_1y, "end": server_date.isoformat(), "limit": 5},
        sample_transform=summarize_corp_actions,
    )
    auditor.get(
        "corp_actions_aapl_split_history",
        "contract_metadata",
        "/v1/corporate-actions",
        {"symbols": "AAPL", "types": "forward_split,reverse_split", "start": "2019-01-01", "end": server_date.isoformat(), "limit": 5},
        sample_transform=summarize_corp_actions,
    )

    # ------------------------------------------------------------------
    # 6. Open interest and daily volume (cross-check snapshots vs bars)
    # ------------------------------------------------------------------
    # Already captured in summarize_option_snapshots and active_occ_hist_bars_1d_*.
    # Also check an explicit multi-day SPY option chain sample for dailyBar vs volume/oi keys.
    if active_occ:
        auditor.get(
            "active_occ_trades_latest",
            "open_interest_and_volume",
            "/v1beta1/options/trades/latest",
            {"symbols": active_occ, "feed": working_opt_feed},
        )
        auditor.get(
            "active_occ_oi_vol_bars_1d",
            "open_interest_and_volume",
            "/v1beta1/options/bars",
            {"symbols": active_occ, "timeframe": "1Day", "start": d_7d, "end": hist_opt_end, "limit": 5},
            sample_transform=summarize_option_bars(active_occ),
        )

    # ------------------------------------------------------------------
    # 7. Historical and upcoming earnings
    # ------------------------------------------------------------------
    auditor.get(
        "corp_actions_types_earnings",
        "earnings",
        "/v1/corporate-actions",
        {"symbols": "AAPL,PFE", "types": "earnings", "limit": 5},
    )
    auditor.get(
        "corp_actions_aapl_pfe_recent",
        "earnings",
        "/v1/corporate-actions",
        {"symbols": "AAPL,PFE", "start": d_6m, "end": server_date.isoformat(), "limit": 5},
        sample_transform=summarize_corp_actions,
    )
    auditor.get("earnings_v1_endpoint", "earnings", "/v1/earnings", {"symbols": "AAPL"})
    auditor.get("earnings_v1beta1_endpoint", "earnings", "/v1beta1/earnings", {"symbols": "AAPL"})
    auditor.get("earnings_v2_stocks_endpoint", "earnings", "/v2/stocks/earnings", {"symbols": "AAPL"})
    # News API check (current + historical + pagination)
    nw_rec, nw_json = auditor.get(
        "news_aapl_recent_limit5",
        "earnings",
        "/v1beta1/news",
        {"symbols": "AAPL", "limit": 5},
        sample_transform=summarize_news,
    )
    if isinstance(nw_json, dict) and nw_json.get("next_page_token"):
        auditor.get(
            "news_aapl_recent_page2",
            "earnings",
            "/v1beta1/news",
            {"symbols": "AAPL", "limit": 5, "page_token": nw_json["next_page_token"]},
            sample_transform=summarize_news,
        )
    auditor.get(
        "news_aapl_hist_6m_to_5m",
        "earnings",
        "/v1beta1/news",
        {"symbols": "AAPL", "start": d_6m, "end": d_5m, "limit": 5},
        sample_transform=summarize_news,
    )

    tier_summary = evaluate_tier_checks(auditor.results, stock_feed, resolved_options_feed)
    report = redact(
        {
            "audit_meta": {
                "system_utc": sys_utc.isoformat(),
                "system_local": sys_local.isoformat(),
                "alpaca_http_date": anchor_rec.get("headers", {}).get("Date"),
                "parsed_server_utc": server_now.isoformat(),
                "allowed_host": ALLOWED_HOST,
                "trading_endpoints_called": False,
                "env_config": {
                    "MARKETDATA_PROVIDER": marketdata_provider or "(unset)",
                    "ALPACA_API_KEY_ID": "set",
                    "ALPACA_API_SECRET_KEY": "set",
                    "ALPACA_STOCK_FEED": stock_feed,
                    "ALPACA_OPTIONS_FEED": resolved_options_feed,
                    "ALPACA_SIP_DELAY_MINUTES": sip_delay_minutes,
                    "ALPACA_FEED": alpaca_feed or "(unset)",
                    "OPTIONS_FEED": options_feed or "(unset)",
                },
                "tier_summary": tier_summary,
                "selected_active_occ": active_occ,
                "expired_specs_tested": [
                    {
                        "label": s["label"],
                        "expiration": s["exp"].isoformat(),
                        "spy_ref_close": s["close"],
                        "atm_strike": s["strike"],
                        "symbol_atm": s["sym"],
                        "symbol_adj": s["sym_adj"],
                    }
                    for s in expired_specs
                ],
                "total_requests": len(auditor.results),
            },
            "probes": auditor.results,
        }
    )

    rendered = json.dumps(report, indent=2)
    if args.out:
        out_path = pathlib.Path(args.out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(rendered + "\n", encoding="utf-8")
        print(f"Wrote {len(auditor.results)} redacted probe records to {out_path}")
    else:
        print(rendered)
    return 0 if tier_summary["passed"] else 1


if __name__ == "__main__":
    raise SystemExit(main())
