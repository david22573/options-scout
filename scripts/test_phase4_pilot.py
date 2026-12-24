import unittest
from unittest.mock import patch
import phase4_pilot as p


class Pilot(unittest.TestCase):
    def test_dry(self):
        r = p.plan({})
        self.assertEqual((r["sessions"], len(r["slices"])), (20, 100))
        self.assertFalse(r["acquisition_enabled"])
        with patch("http.client.HTTPSConnection", side_effect=AssertionError):
            p.estimate(r, "")
            self.assertIsNone(r["total_usd"])
            with self.assertRaises(ValueError):
                p.metadata("timeseries.get_range", {}, "dummy")

    def test_requests(self):
        calls = []

        def fake(method, q, key):
            calls.append((method, q))
            if method == "get_dataset_range":
                return {"start": "2026-01-01", "end": "2027-01-01"}, False
            if method == "list_schemas":
                return ["definition", "status", "cmbp-1"], False
            return (0 if method in p.ESTIMATE else {}), False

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
        with self.assertRaises(ValueError):
            p.plan({"2026-10-28": symbols[::-1]})
        with self.assertRaises(ValueError):
            p.plan({"2026-10-29": symbols})

    def test_range(self):
        q = p.plan({})["slices"][0]["query"]
        self.assertFalse(p.in_range({"get_dataset_range": {}}, q))
        self.assertFalse(p.in_range({"get_dataset_range": {
            "start": "2026-01-01", "end": "2026-09-01"}}, q))
