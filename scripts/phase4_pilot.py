"""Bounded SPY metadata preflight. No market data or purchase endpoint."""
import argparse
import base64
import datetime as dt
import http.client
import json
import math
import os
import re
import sys
import time
import urllib.parse
from zoneinfo import ZoneInfo

NY = ZoneInfo("America/New_York")
UTC = dt.timezone.utc
OPRA, SIP = "OPRA.PILLAR", "EQUS.SIP"
START = dt.date(2026, 10, 1)
DAYS = [START + dt.timedelta(i) for i in range(28)
        if (START + dt.timedelta(i)).weekday() < 5]
CATALOG = ("list_schemas", "get_dataset_range", "list_unit_prices")
ESTIMATE = ("get_billable_size", "get_cost")
CAP = 100_000_000
UNPRICED = ["calendar revisions and emergency closures",
            "OCC terms, corporate actions and declarations",
            "sequence, loss, conditions and clock audit",
            "entitlements, licensing, retention and taxes",
            "prospective 777-session history and later study grid"]


def utc(t):
    return t.astimezone(UTC).isoformat().replace("+00:00", "Z")


def pair(symbols, day):
    if not isinstance(symbols, list) or len(symbols) != 2:
        raise ValueError("expected call and put")
    call, put = symbols
    if (not re.fullmatch(r"SPY   [0-9]{6}C[0-9]{8}", call)
            or put != call[:12] + "P" + call[13:] or int(call[13:]) == 0):
        raise ValueError("inconsistent raw OSI pair")
    expiry = dt.datetime.strptime(call[6:12], "%y%m%d").date()
    if not 12 <= (expiry - day).days <= 16 or expiry.weekday() >= 5:
        raise ValueError("invalid maturity")
    return expiry


def plan(pairs):
    if not isinstance(pairs, dict) or set(pairs) - {str(d) for d in DAYS}:
        raise ValueError("outside pilot")
    stock = set(DAYS)
    rows, missing, expiries = [], [], []
    counts = {"inventory": 0, "stock": 0, "pairs": 0}

    def add(dataset, schema, symbols, day, role):
        start = dt.datetime.combine(day, dt.time(), UTC)
        end = start + dt.timedelta(days=1)
        if schema == "cmbp-1":
            end = dt.datetime.combine(day, dt.time(15, 45), NY)
            start = end - dt.timedelta(seconds=5)
        query = dict(dataset=dataset, schema=schema, symbols=symbols,
                     stype_in="parent" if symbols == "SPY.OPT" else "raw_symbol",
                     stype_out="instrument_id", start=utc(start), end=utc(end))
        rows.append(dict(query=query, role=role, usd=None, billable_bytes=None))

    for day in DAYS:
        for schema in ("definition", "status"):
            add(OPRA, schema, "SPY.OPT", day, "inventory_and_halts")
            counts["inventory"] += 1
        if str(day) not in pairs:
            missing.append(str(day))
            continue
        symbols = pairs[str(day)]
        expiry = pair(symbols, day)
        expiries.append(expiry.isoformat())
        stock.add(expiry)
        add(OPRA, "cmbp-1", ",".join(symbols), day, "atm_pair")
        counts["pairs"] += 1
    for day in sorted(stock):
        for schema in ("definition", "status", "cmbp-1"):
            add(SIP, schema, "SPY", day, "stock" if day in DAYS else "runoff_estimate_only")
            counts["stock"] += 1
    completeness = {
        "inventory": {"sessions": len(DAYS), "slices": counts["inventory"],
                      "complete_plan": True},
        "stock": {"sessions": len(DAYS),
                  "runoff_dates": sorted(d.isoformat() for d in stock - set(DAYS)),
                  "slices": counts["stock"], "complete_plan": True},
        "option_pairs": {"sessions_provided": len(pairs),
                         "sessions_missing": list(missing),
                         "complete": not missing},
        "maturity": {"sessions_with_expiry": len(expiries),
                     "distinct_expiries": sorted(set(expiries)),
                     "complete": not missing},
        "warnings": [],
        "unpriced_dependencies": list(UNPRICED),
        "estimated_slices": 0,
        "priced_slices": 0,
        "slice_estimate_complete": False,
        "study_estimate_complete": False,
    }
    return dict(status="DRY_RUN", decision="WAIT", sessions=len(DAYS),
                storage_cap_bytes=CAP, acquisition_enabled=False, total_usd=None,
                missing_atm_and_maturity=missing, completeness=completeness,
                catalog={}, slices=rows, unpriced=list(UNPRICED))


def metadata(method, params, key):
    if method not in CATALOG + ESTIMATE:
        raise ValueError("metadata only")
    path = "/v0/metadata." + method
    body = urllib.parse.urlencode(params)
    headers = {"Authorization": "Basic " + base64.b64encode(
        (key + ":").encode()).decode()}
    if method in CATALOG:
        path += "?" + body
        body = None
    else:
        headers["Content-Type"] = "application/x-www-form-urlencoded"
    conn = http.client.HTTPSConnection("hist.databento.com", timeout=15)
    try:
        time.sleep(0.1)
        conn.request("POST" if body else "GET", path, body, headers)
        res = conn.getresponse()
        if res.status != 200:
            raise RuntimeError(f"metadata HTTP {res.status}")
        raw = res.read(256_001)
        if len(raw) > 256_000 or key.encode() in raw:
            raise RuntimeError("unsafe metadata response")
        return json.loads(raw), bool(res.getheader("X-Warning") or res.getheader("Warning"))
    finally:
        conn.close()


def in_range(catalog, query):
    bounds = catalog["get_dataset_range"]
    if not isinstance(bounds, dict):
        return False
    bounds = bounds.get("schema", {}).get(query["schema"], bounds)
    if not isinstance(bounds, dict) or not bounds.get("start") or not bounds.get("end"):
        return False

    def parse(t):
        stamp = dt.datetime.fromisoformat(t.replace("Z", "+00:00"))
        return stamp.replace(tzinfo=UTC) if stamp.tzinfo is None else stamp

    return (parse(bounds["start"]) <= parse(query["start"])
            and parse(query["end"]) <= parse(bounds["end"]))


def estimate(report, key, request=metadata):
    report["status"] = "DATA_ACCESS_BLOCKED"
    if not key:
        report["error"] = "DATABENTO_API_KEY unavailable"
        return
    report["as_of"] = utc(dt.datetime.now(UTC))
    for dataset in (SIP, OPRA):
        catalog = report["catalog"][dataset] = {}
        for method in CATALOG:
            value, warning = request(method, {"dataset": dataset}, key)
            catalog[method] = value
            if warning:
                report["completeness"]["warnings"].append(f"{dataset}:{method}")
    for row in report["slices"]:
        query = row["query"]
        catalog = report["catalog"][query["dataset"]]
        if query["schema"] not in catalog["list_schemas"]:
            row["error"] = "schema unavailable"
            continue
        if not in_range(catalog, query):
            row["error"] = "unverified range"
            continue
        for method, field in zip(ESTIMATE, ("billable_bytes", "usd")):
            value, warning = request(method, query, key)
            if (type(value) not in (float, int) or value < 0 or not math.isfinite(value)
                    or (field == "billable_bytes" and type(value) is not int)):
                raise RuntimeError("invalid estimate")
            row[field] = value
            if warning:
                row["warning"] = True
                report["completeness"]["warnings"].append(f"{query['schema']}:{method}")
    report["status"] = "METADATA_ONLY"
    rows = report["slices"]
    priced = [row for row in rows if row["usd"] is not None]
    completeness = report["completeness"]
    completeness["estimated_slices"] = len(rows)
    completeness["priced_slices"] = len(priced)
    completeness["slice_estimate_complete"] = (
        len(priced) == len(rows) and not completeness["warnings"]
        and not any("error" in row for row in rows)
        and completeness["option_pairs"]["complete"])
    if not priced:
        report["status"] = "DATA_ACCESS_BLOCKED"
        report["error"] = "no eligible metadata slices"
        return
    report["priced_slices_usd"] = math.fsum(row["usd"] for row in priced)
    report["priced_slices_bytes"] = sum(row["billable_bytes"] or 0 for row in rows)
    if completeness["slice_estimate_complete"]:
        report["total_usd"] = report["priced_slices_usd"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--pairs", help="audited local JSON mapping dates to padded OSI pairs")
    parser.add_argument("--estimate", action="store_true", help="metadata only, uses DATABENTO_API_KEY")
    args = parser.parse_args()
    pairs = {}
    if args.pairs:
        with open(args.pairs, encoding="utf8") as f:
            pairs = json.loads(f.read(8193))
    report = plan(pairs)
    if args.estimate:
        try:
            estimate(report, os.environ.get("DATABENTO_API_KEY"))
        except RuntimeError as err:
            report["error"] = str(err)
        except (OSError, http.client.HTTPException, ValueError, TypeError, OverflowError):
            report["error"] = "metadata transport or response failure"
    print(json.dumps(report, indent=2, allow_nan=False))
    return int("error" in report)


if __name__ == "__main__":
    sys.exit(main())
