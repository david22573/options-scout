import datetime as dt
import unittest

import audit_data_capabilities as audit


class TestAuditDataCapabilities(unittest.TestCase):
    def test_resolve_feed_config_precedence_and_defaults(self):
        self.assertEqual(
            audit.resolve_feed_config({}, {}),
            ("iex", "indicative", 16),
        )
        # Legacy vars apply when new vars are unset.
        self.assertEqual(
            audit.resolve_feed_config({"ALPACA_FEED": "sip", "OPTIONS_FEED": "opra"}, {}),
            ("sip", "opra", 16),
        )
        # New vars beat legacy vars; process environ beats dotenv.
        dotenv = {
            "ALPACA_FEED": "sip",
            "ALPACA_STOCK_FEED": "iex",
            "OPTIONS_FEED": "opra",
            "ALPACA_OPTIONS_FEED": "indicative",
            "ALPACA_SIP_DELAY_MINUTES": "20",
        }
        self.assertEqual(audit.resolve_feed_config(dotenv, {}), ("iex", "indicative", 20))
        self.assertEqual(
            audit.resolve_feed_config(dotenv, {"ALPACA_STOCK_FEED": "sip", "ALPACA_SIP_DELAY_MINUTES": "0"}),
            ("sip", "indicative", 0),
        )
        with self.assertRaises(ValueError):
            audit.resolve_feed_config({"ALPACA_SIP_DELAY_MINUTES": "-5"}, {})
        with self.assertRaises(ValueError):
            audit.resolve_feed_config({"ALPACA_SIP_DELAY_MINUTES": "nope"}, {})

    def test_clamp_end(self):
        now = dt.datetime(2026, 7, 6, 15, 0, 0, tzinfo=dt.timezone.utc)
        cutoff = now - dt.timedelta(minutes=16)
        older = now - dt.timedelta(hours=2)

        self.assertEqual(audit.clamp_end(None, now, 16), cutoff)
        self.assertEqual(audit.clamp_end(now + dt.timedelta(minutes=5), now, 16), cutoff)
        self.assertEqual(audit.clamp_end(now - dt.timedelta(minutes=5), now, 16), cutoff)
        self.assertEqual(audit.clamp_end(older, now, 16), older)
        # Explicit delay 0 disables clamping.
        self.assertEqual(audit.clamp_end(now - dt.timedelta(minutes=2), now, 0), now - dt.timedelta(minutes=2))
        self.assertEqual(audit.clamp_end(None, now, 0), now)

    def test_basic_tier_skip_vs_strict_tier_checks(self):
        free_ok = [
            {"name": "anchor_spy_1d_iex", "http_status": 200},
            {"name": "spy_1d_sip_delay_minus_16m", "http_status": 200},
            {"name": "spy_snapshot_iex", "http_status": 200},
            {"name": "spy_opt_snapshots_indicative", "http_status": 200},
        ]
        redactor = audit.make_redactor(["top-secret-key"])
        aud = audit.AlpacaDataAuditor("top-secret-key", "top-secret-val", redactor)
        skipped_names = [
            "spy_1d_recent_sip_now",
            "spy_1d_sip_delay_minus_14m",
            "spy_snapshot_sip",
            "pfe_snapshot_sip",
            "spy_opt_snapshots_opra",
            "pfe_opt_snapshots_opra",
            "active_occ_quotes_latest_opra",
            "active_occ_hist_bars_1d_end_now",
            "active_occ_hist_trades_end_now",
        ]
        for name in skipped_names:
            aud.skip(name, "cap", "/v2/test")
        for rec in aud.results:
            self.assertEqual(rec["status"], audit.SKIP_BASIC_TIER)
            self.assertTrue(rec["skipped"])
            self.assertIsNone(rec["http_status"])

        basic_probes = free_ok + aud.results
        basic_summary = audit.evaluate_tier_checks(basic_probes, "iex", "indicative")
        self.assertTrue(basic_summary["passed"])
        self.assertEqual(basic_summary["http_403_count"], 0)
        self.assertEqual(basic_summary["skipped_count"], len(skipped_names))

        # Any 403 fails even on Basic tier.
        bad_basic = basic_probes + [{"name": "unexpected", "http_status": 403}]
        self.assertFalse(audit.evaluate_tier_checks(bad_basic, "iex", "indicative")["passed"])

        # Strict mode (sip / opra): skipped probes fail.
        strict_fail = audit.evaluate_tier_checks(basic_probes, "sip", "opra")
        self.assertFalse(strict_fail["passed"])
        self.assertEqual(len(strict_fail["strict_failures"]), len(skipped_names))

        # Strict mode passes when all required probes return 200.
        strict_ok = free_ok + [{"name": n, "http_status": 200} for n in skipped_names]
        strict_pass = audit.evaluate_tier_checks(strict_ok, "sip", "opra")
        self.assertTrue(strict_pass["passed"])
        self.assertEqual(strict_pass["http_403_count"], 0)
        self.assertEqual(strict_pass["skipped_count"], 0)

    def test_redactor_strips_secrets(self):
        redact = audit.make_redactor(["AKIA_TEST_KEY", "SECRET_VAL_123"])
        payload = {
            "msg": "bad key AKIA_TEST_KEY and SECRET_VAL_123",
            "APCA-API-KEY-ID": "AKIA_TEST_KEY",
            "nested": [{"detail": "SECRET_VAL_123"}],
        }
        cleaned = redact(payload)
        self.assertNotIn("AKIA_TEST_KEY", str(cleaned))
        self.assertNotIn("SECRET_VAL_123", str(cleaned))
        self.assertEqual(cleaned["APCA-API-KEY-ID"], "<REDACTED>")


if __name__ == "__main__":
    unittest.main()
