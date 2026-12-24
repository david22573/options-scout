"""Offline planning arithmetic only. No credentials, API calls or market data."""

import json


def estimate(sessions, label):
    definitions = 10_000 * 520 * sessions
    minute = 2 * 80 * sessions
    updates = 2 * 5 * 20 * 80 * sessions
    rows = {}
    for schema, quotes in (("cbbo-1m", minute), ("cmbp-1", updates)):
        total = definitions + quotes
        rows[schema] = {
            "quote_bytes": quotes,
            "uncompressed_bytes": total,
            "local_bytes_estimate": (total + 3) // 4 + sessions * 8192,
            "cost_usd_scenario": round((10 * definitions + quotes) / 1e9, 10),
            "cost_usd_definition_100_scenario": round((100 * definitions + quotes) / 1e9, 10),
        }
    return {
        "window": label,
        "sessions": sessions,
        "definition_bytes": definitions,
        "calls_per_alternative": {
            "databento_metadata": 3 + 4 * sessions,
            "databento_downloads_if_authorized": 2 * sessions,
            "databento_total_if_authorized": 3 + 6 * sessions,
            "sip_entry_and_maturity_before_dedup_or_pagination": 2 * sessions,
        },
        "alternatives": rows,
    }


plan = {
    "as_of": "2026-12-23",
    "status": "ESTIMATE_UNVERIFIED",
    "verified_cost_usd": None,
    "authenticated_calls": 0,
    "downloads": 0,
    "decision": "WAIT",
    "dataset": "OPRA.PILLAR",
    "scope": {
        "definition": "SPY.OPT parent, one UTC day per session, filter strictly before T",
        "quote_symbols": "Two as-of raw OSI symbols, same strike, call and put",
        "T": "15:45 America/New_York, full sessions",
        "calendar_dte": [12, 13, 14, 15, 16],
        "cbbo-1m": "One interval ending T, schema pilot only",
        "cmbp-1": "[T-5s,T), conditional on provable quote update timestamps",
        "excluded_costs": ["SIP", "calendar", "actions and deliverables", "licenses", "taxes"],
    },
    "published_start_dates": {
        "2013-04-01": ["definition", "cbbo-1m", "trades", "ohlcv", "statistics (early OI only)"],
        "2023-03-28": ["cmbp-1", "cbbo-1s", "tcbbo"],
    },
    "assumptions": {
        "sessions_per_year": 252,
        "definition_rows_per_session": 10000,
        "bytes_per_definition": 520,
        "bytes_per_quote": 80,
        "cmbp_rows_per_second_per_leg": 20,
        "compressed_fraction": 0.25,
        "extra_local_bytes_per_session": 8192,
        "bytes_per_gb": 1000000000,
        "illustrative_usd_per_gb_only": {"definition": 10, "cbbo-1m": 1, "cmbp-1": 1},
        "definition_sensitivity_usd_per_gb": 100,
        "authenticated_unit_prices": None,
    },
    "requirements": {
        "account": "Authorized Databento account, API key, billing and applicable entitlements",
        "research": "Conditional on internal non-display and publisher rights",
        "retention": "Unverified. No perpetual use assumed",
        "redistribution": "No permission assumed",
    },
    "sources": [
        "https://databento.com/datasets/OPRA.PILLAR",
        "https://databento.com/docs/datasets/opra-pillar",
        "https://databento.com/blog/opra-improvements-coming-soon",
        "https://databento.com/docs/schemas/bbo",
        "https://databento.com/docs/schemas/instrument-definitions",
        "https://databento.com/docs/api-historical/metadata",
        "https://databento.com/options",
        "https://databento.com/docs/faqs/usage-pricing-and-data-credits",
        "https://databento.com/legal/user-agreement",
    ],
    "estimates": [
        estimate(n, label)
        for n, label in [(1, "pilot"), (20, "20 sessions"), (60, "60 sessions"),
                         (252, "252 sessions"), (756, "3 years"), (1260, "5 years")]
    ],
}

if __name__ == "__main__":
    print(json.dumps(plan, indent=2))
