#!/usr/bin/env python3
"""Read-only Alpaca historical SIP daily bar + corporate-action fetcher for directional research.

Loads ALPACA_API_KEY_ID / ALPACA_API_SECRET_KEY from the repo .env without printing them.
Writes data/research/daily_bars.json and data/research/corporate_actions.json plus a manifest.
No trading endpoints are called.
"""
import datetime as dt
import json
import os
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
ENV = ROOT / ".env"
OUT = ROOT / "data" / "research"
TARGETS = ["SPY", "QQQ", "IWM", "F", "PFE", "SOFI", "NU", "T", "BAC", "INTC"]
SECTOR_ETFS = ["XLY", "XLV", "XLF", "XLC", "XLK"]
ALL_SYMBOLS = TARGETS + SECTOR_ETFS
BASE = "https://data.alpaca.markets"
START = "2016-01-01"


def load_env(path):
    env = {}
    for line in path.read_text().splitlines():
        line = line.strip()
        if line.startswith("export "):
            line = line[7:]
        if "=" in line and not line.startswith("#"):
            k, v = line.split("=", 1)
            env[k.strip()] = v.strip().strip('"').strip("'")
    return env


def get_json(url, key, secret, attempts=5):
    for attempt in range(attempts):
        req = urllib.request.Request(url, headers={
            "APCA-API-KEY-ID": key,
            "APCA-API-SECRET-KEY": secret,
            "accept": "application/json",
        })
        try:
            with urllib.request.urlopen(req, timeout=60) as resp:
                return json.loads(resp.read().decode("utf-8"))
        except urllib.error.HTTPError as e:
            body = e.read().decode("utf-8", "replace")[:400]
            if e.code in (429, 500, 502, 503, 504) and attempt + 1 < attempts:
                time.sleep(2 ** attempt)
                continue
            raise RuntimeError(f"GET {url.split('?')[0]} -> HTTP {e.code}: {body}") from e
    raise RuntimeError("unreachable")


def fetch_bars(symbol, key, secret, end_iso):
    out = []
    token = None
    pages = 0
    while True:
        q = {
            "symbols": symbol,
            "timeframe": "1Day",
            "start": START,
            "end": end_iso,
            "adjustment": "all",
            "feed": "sip",
            "sort": "asc",
            "limit": "10000",
        }
        if token:
            q["page_token"] = token
        url = BASE + "/v2/stocks/bars?" + urllib.parse.urlencode(q)
        payload = get_json(url, key, secret)
        rows = payload.get("bars", {}).get(symbol, [])
        out.extend(rows)
        pages += 1
        token = payload.get("next_page_token")
        if not token:
            break
        if pages > 50:
            raise RuntimeError(f"too many pages for {symbol}")
        time.sleep(0.12)
    # Deduplicate by timestamp and sort ascending.
    by_t = {r["t"]: r for r in out}
    return [by_t[t] for t in sorted(by_t)], pages


def fetch_corporate_actions(key, secret, end_iso):
    out = []
    token = None
    pages = 0
    while True:
        q = {
            "symbols": ",".join(ALL_SYMBOLS),
            "start": START,
            "end": end_iso[:10],
            "limit": "1000",
        }
        if token:
            q["page_token"] = token
        url = BASE + "/v1/corporate-actions?" + urllib.parse.urlencode(q)
        payload = get_json(url, key, secret)
        # Response keys vary (cash_dividends, forward_splits, reverse_splits, ...).
        out.append(payload)
        pages += 1
        token = payload.get("next_page_token")
        if not token:
            break
        if pages > 50:
            break
        time.sleep(0.12)
    return out, pages


def main():
    env = load_env(ENV)
    key = env.get("ALPACA_API_KEY_ID", "")
    secret = env.get("ALPACA_API_SECRET_KEY", "")
    if not key or not secret:
        print("ERROR: missing ALPACA_API_KEY_ID/ALPACA_API_SECRET_KEY", file=sys.stderr)
        return 2
    now = dt.datetime.now(dt.timezone.utc)
    end = now - dt.timedelta(minutes=20)
    end_iso = end.strftime("%Y-%m-%dT%H:%M:%SZ")
    OUT.mkdir(parents=True, exist_ok=True)
    bars = {}
    manifest = {
        "source": "alpaca:/v2/stocks/bars",
        "feed": "sip",
        "adjustment": "all",
        "timeframe": "1Day",
        "requested_start": START,
        "requested_end": end_iso,
        "fetched_at_utc": now.strftime("%Y-%m-%dT%H:%M:%SZ"),
        "target_symbols": TARGETS,
        "auxiliary_sector_etfs": SECTOR_ETFS,
        "symbols": {},
    }
    for sym in ALL_SYMBOLS:
        rows, pages = fetch_bars(sym, key, secret, end_iso)
        bars[sym] = rows
        manifest["symbols"][sym] = {
            "rows": len(rows),
            "pages": pages,
            "first": rows[0]["t"] if rows else None,
            "last": rows[-1]["t"] if rows else None,
        }
        print(f"{sym}: {len(rows)} daily bars ({manifest['symbols'][sym]['first']} .. {manifest['symbols'][sym]['last']})")
        time.sleep(0.15)
    try:
        ca_pages, ca_page_count = fetch_corporate_actions(key, secret, end_iso)
        ca_counts = {}
        for page in ca_pages:
            ca = page.get("corporate_actions", {})
            if isinstance(ca, dict):
                for k, v in ca.items():
                    if isinstance(v, list):
                        ca_counts[k] = ca_counts.get(k, 0) + len(v)
        manifest["corporate_actions"] = {"pages": ca_page_count, "counts": ca_counts}
        (OUT / "corporate_actions.json").write_text(json.dumps(ca_pages, indent=2))
        print("corporate actions:", ca_counts)
    except Exception as exc:
        manifest["corporate_actions"] = {"error": str(exc)}
        print("corporate actions fetch failed:", exc)
    (OUT / "daily_bars.json").write_text(json.dumps(bars, separators=(",", ":")))
    (OUT / "manifest.json").write_text(json.dumps(manifest, indent=2))
    print("wrote", OUT / "daily_bars.json", "bytes", (OUT / "daily_bars.json").stat().st_size)
    print("wrote", OUT / "manifest.json")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
