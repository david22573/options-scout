#!/usr/bin/env python3
"""Read-only Trading API probe for contract metadata, deliverables, open interest, and clock.

Loads ALPACA_API_KEY_ID / ALPACA_API_SECRET_KEY from the repo .env (never prints them).
Only GET requests to paper-api.alpaca.markets (no orders/account endpoints).
Run: python3 scripts/probe_contracts_trading_readonly.py
"""
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
ENV = ROOT / ".env"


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


def get(url, key, secret):
    req = urllib.request.Request(
        url,
        headers={
            "APCA-API-KEY-ID": key,
            "APCA-API-SECRET-KEY": secret,
            "accept": "application/json",
        },
    )
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            return resp.status, resp.read(4000).decode("utf-8", "replace")
    except urllib.error.HTTPError as exc:
        return exc.code, exc.read(1000).decode("utf-8", "replace")
    except Exception as exc:  # network error
        return "ERR", str(exc)


def main():
    env = load_env(ENV)
    key = env.get("ALPACA_API_KEY_ID", "")
    secret = env.get("ALPACA_API_SECRET_KEY", "")
    if not key or not secret:
        raise SystemExit("Missing ALPACA_API_KEY_ID/ALPACA_API_SECRET_KEY in .env")
    paths = [
        "/v2/options/contracts?underlying_symbols=PFE&status=active&limit=1",
        "/v2/options/contracts?underlying_symbols=PFE&status=inactive&limit=2",
        "/v2/options/contracts/PFE260717P00025000",
        "/v2/options/contracts/PFE261218P00025000",
        "/v2/clock",
    ]
    for path in paths:
        status, body = get("https://paper-api.alpaca.markets" + path, key, secret)
        safe = body.replace(key, "<KEY>").replace(secret, "<SECRET>")
        print(f"GET {path} -> HTTP {status}")
        print(safe[:2000])
        print("---")


if __name__ == "__main__":
    main()
