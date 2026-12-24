import datetime as dt
import unittest
from unittest.mock import patch
import phase4_pilot as p


def complete_pairs():
    pairs = {}
    for day in p.DAYS:
        expiry = day + dt.timedelta(days=14)
        stem = "SPY   " + expiry.strftime("%y%m%d")
        pairs[str(day)] = [stem + "C00100000", stem + "P00100000"]
    return pairs


def fake_request(schemas=("definition", "status", "cmbp-1"), warning=False):
    calls = []

    def fake(method, q, key):
        calls.append((method, q))
        if method == "get_dataset_range":
            return {"start": "2026-01-01", "end": "2027-01-01"}, warning
        if method == "list_schemas":
            return list(schemas), False
        return (0 if method in p.ESTIMATE else {}), False

    return fake, calls


class Pilot(unittest.TestCase):
    def test_dry(self):
        r = p.plan({})
        self.assertEqual((r["sessions"], len(r["slices"])), (20, 100))
        self.assertFalse(r["acquisition_enabled"])
        c = r["completeness"]
        self.assertEqual((c["inventory"]["sessions"], c["inventory"]["slices"]), (20, 40))
        self.assertEqual((c["stock"]["sessions"], c["stock"]["slices"]), (20, 60))
        self.assertEqual(c["option_pairs"]["sessions_provided"], 0)
        self.assertEqual(len(c["option_pairs"]["sessions_missing"]), 20)
        self.assertFalse(c["option_pairs"]["complete"])
        self.assertFalse(c["maturity"]["complete"])
        self.assertFalse(c["slice_estimate_complete"])
        self.assertFalse(c["study_estimate_complete"])
        self.assertTrue(c["unpriced_dependencies"])
        with patch("http.client.HTTPSConnection", side_effect=AssertionError):
            p.estimate(r, "")
            self.assertIsNone(r["total_usd"])
            with self.assertRaises(ValueError):
                p.metadata("timeseries.get_range", {}, "dummy")

    def test_requests(self):
        fake, calls = fake_request()
        symbols = ["SPY   261111C00100000", "SPY   261111P00100000"]
        r = p.plan({"2026-10-28": symbols})
        p.estimate(r, "dummy", fake)
        self.assertEqual(len(calls), 6 + 2 * 104)
        for i in range(6, len(calls), 2):
            self.assertEqual(calls[i][1], calls[i + 1][1])
        quotes = [row["query"] for row in r["slices"] if row["query"]["schema"] == "cmbp-1"]
        self.assertEqual(quotes[0]["symbols"], ",".join(symbols))
        self.assertEqual(quotes[0]["start"], "2026-10-28T19:44:55Z")
        self.assertEqual(quotes[-1]["end"], "2026-11-11T20:45:00Z")
        self.assertIsNone(r["total_usd"])
        c = r["completeness"]
        self.assertEqual(c["option_pairs"]["sessions_provided"], 1)
        self.assertEqual(c["maturity"]["distinct_expiries"], ["2026-11-11"])
        self.assertEqual(c["priced_slices"], len(r["slices"]))
        self.assertFalse(c["slice_estimate_complete"])
        self.assertIsNotNone(r["priced_slices_usd"])
        with self.assertRaises(ValueError):
            p.plan({"2026-10-28": symbols[::-1]})
        with self.assertRaises(ValueError):
            p.plan({"2026-10-29": symbols})

    def test_completeness_complete_partial_empty(self):
        fake, _ = fake_request()
        complete = p.plan(complete_pairs())
        p.estimate(complete, "dummy", fake)
        c = complete["completeness"]
        self.assertTrue(c["option_pairs"]["complete"])
        self.assertTrue(c["maturity"]["complete"])
        self.assertEqual(c["maturity"]["sessions_with_expiry"], 20)
        self.assertEqual(c["priced_slices"], c["estimated_slices"])
        self.assertTrue(c["slice_estimate_complete"])
        self.assertFalse(c["study_estimate_complete"])
        self.assertEqual(complete["total_usd"], complete["priced_slices_usd"])
        partial = p.plan({"2026-10-28": complete_pairs()["2026-10-28"]})
        p.estimate(partial, "dummy", fake)
        self.assertFalse(partial["completeness"]["slice_estimate_complete"])
        self.assertEqual(partial["completeness"]["priced_slices"], len(partial["slices"]))
        self.assertIsNone(partial["total_usd"])
        empty = p.plan({})
        p.estimate(empty, "dummy", fake)
        self.assertFalse(empty["completeness"]["option_pairs"]["complete"])
        self.assertIsNone(empty["total_usd"])

    def test_missing_schema_and_warnings(self):
        fake, _ = fake_request(schemas=("definition", "status"))
        r = p.plan(complete_pairs())
        p.estimate(r, "dummy", fake)
        c = r["completeness"]
        self.assertEqual(c["priced_slices"], c["estimated_slices"] - 20 - 30)
        self.assertTrue(any(row.get("error") == "schema unavailable"
                            for row in r["slices"]))
        self.assertFalse(c["slice_estimate_complete"])
        self.assertIsNone(r["total_usd"])
        warn, _ = fake_request(warning=True)
        w = p.plan(complete_pairs())
        p.estimate(w, "dummy", warn)
        self.assertTrue(w["completeness"]["warnings"])
        self.assertFalse(w["completeness"]["slice_estimate_complete"])
        self.assertIsNone(w["total_usd"])

    def test_range(self):
        q = p.plan({})["slices"][0]["query"]
        self.assertFalse(p.in_range({"get_dataset_range": {}}, q))
        self.assertFalse(p.in_range({"get_dataset_range": {
            "start": "2026-01-01", "end": "2026-09-01"}}, q))


if __name__ == "__main__":
    unittest.main()
