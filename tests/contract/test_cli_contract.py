"""Black-box CLI contract tests (zero imports of server/nodekit)."""
from __future__ import annotations

import json
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from harness import local_targets, run_cli  # noqa: E402


class BlackBoxCLIContractTests(unittest.TestCase):
    def test_doctor_json_contract(self):
        for target in local_targets():
            with self.subTest(target=target), tempfile.TemporaryDirectory() as td:
                env = {
                    "OWNLINE_DIAG_LOG": str(Path(td) / "diag.jsonl"),
                    "OWNLINE_LOCAL_STATE": str(Path(td) / "state.json"),
                }
                rc, out, err = run_cli(["doctor", "--json"], target=target, env_extra=env)
                self.assertEqual(rc, 0, f"{target} doctor failed: {err or out}")
                payload = json.loads(out)
                self.assertIsInstance(payload, dict)
                for key in ("ok", "platform", "version"):
                    self.assertIn(key, payload, f"{target} missing {key}")
                self.assertTrue(payload["ok"], payload)

    def test_plan_list_json_contract(self):
        for target in local_targets():
            with self.subTest(target=target):
                rc, out, err = run_cli(["plan", "--list", "--json"], target=target)
                self.assertEqual(rc, 0, f"{target} plan --list failed: {err or out}")
                payload = json.loads(out)
                self.assertTrue(payload.get("ok"), payload)
                presets = payload.get("presets", {})
                for name in ("budget_basic", "ai_clean_ip", "peak_stable", "full_stack"):
                    self.assertIn(name, presets, f"{target} missing preset {name}")
                    self.assertIn("title", presets[name])
                    self.assertIn("required_vault_slots", presets[name])

    def test_plan_intent_json_contract(self):
        cases = (
            ("ChatGPT 晚高峰稳定", "full_stack"),
            ("ChatGPT 住宅防封", "ai_clean_ip"),
            ("晚高峰中转专线", "peak_stable"),
            ("便宜入门", "budget_basic"),
        )
        for target in local_targets():
            for intent_text, expected_preset in cases:
                with self.subTest(target=target, intent=intent_text):
                    rc, out, err = run_cli(["plan", "--intent", intent_text, "--json"], target=target)
                    self.assertEqual(rc, 0, f"{target} plan --intent failed: {err or out}")
                    payload = json.loads(out)
                    self.assertTrue(payload.get("ok"), payload)
                    self.assertEqual(payload.get("preset"), expected_preset, payload)
                    self.assertIn("title", payload)
                    self.assertIn("required_vault_slots", payload)
                    self.assertIn("apply_plan_template", payload)

    def test_events_json_contract(self):
        for target in local_targets():
            with self.subTest(target=target):
                rc, out, err = run_cli(["events", "--json"], target=target)
                self.assertEqual(rc, 0, f"{target} events failed: {err or out}")
                payload = json.loads(out)
                self.assertTrue(payload.get("ok"), payload)
                events = payload.get("events")
                self.assertIsInstance(events, dict)
                for code in ("local_cli_doctor", "vault_request_created", "ssh_check_started", "install_done"):
                    self.assertIn(code, events, f"{target} missing event {code}")
                    self.assertIn("stage", events[code])
                    self.assertIn("severity", events[code])
                    self.assertIn("summary", events[code])

    def test_cap_list_json_contract(self):
        expected_caps = {"panel-password", "relay-expand", "residential-isp", "topology-verify"}
        for target in local_targets():
            with self.subTest(target=target):
                rc, out, err = run_cli(["cap", "list", "--json"], target=target)
                self.assertEqual(rc, 0, f"{target} cap list failed: {err or out}")
                payload = json.loads(out)
                self.assertTrue(payload.get("ok"), payload)
                caps = payload.get("capabilities")
                self.assertIsInstance(caps, list)
                names = {c.get("name") for c in caps if isinstance(c, dict)}
                self.assertTrue(expected_caps.issubset(names), f"{target} missing capabilities: {expected_caps - names}")
                for cap in caps:
                    self.assertIn("title", cap)
                    self.assertIn("required_slots", cap)
                    self.assertIn("params_schema", cap)

    def test_logs_limit_json_contract(self):
        for target in local_targets():
            with self.subTest(target=target), tempfile.TemporaryDirectory() as td:
                diag_log = Path(td) / "diag.jsonl"
                env = {
                    "OWNLINE_DIAG_LOG": str(diag_log),
                    "OWNLINE_LOCAL_STATE": str(Path(td) / "state.json"),
                }
                # Run doctor first so diag_log has at least one redacted event.
                drc, dout, derr = run_cli(["doctor", "--json"], target=target, env_extra=env)
                self.assertEqual(drc, 0, f"{target} doctor pre-step failed: {derr or dout}")

                rc, out, err = run_cli(["logs", "--limit", "5", "--json"], target=target, env_extra=env)
                self.assertEqual(rc, 0, f"{target} logs failed: {err or out}")
                payload = json.loads(out)
                self.assertTrue(payload.get("ok"), payload)
                events = payload.get("events")
                self.assertIsInstance(events, list)
                self.assertLessEqual(len(events), 5)
                self.assertGreaterEqual(len(events), 1, f"{target} expected >=1 event in diag log")
                self.assertEqual(events[-1].get("event"), "local_cli_doctor")

    def test_unknown_command_fails_nonzero(self):
        for target in local_targets():
            with self.subTest(target=target):
                rc, _out, _err = run_cli(["nonexistent-subcommand-xyz"], target=target)
                self.assertNotEqual(rc, 0, f"{target} should reject unknown subcommand")

    def test_removed_mcp_commands_fail_with_unknown_command(self):
        for target in local_targets():
            for args in (["mcp"], ["mcp", "--mock"], ["mcp", "--read-only"]):
                with self.subTest(target=target, args=args):
                    rc, out, err = run_cli(args, target=target)
                    self.assertNotEqual(rc, 0, f"{target} {args} should exit non-zero")
                    self.assertIn("CLI_UNKNOWN_COMMAND", out + err, f"{target} {args} missing CLI_UNKNOWN_COMMAND")

    def test_node_help_contract(self):
        for target in local_targets():
            with self.subTest(target=target):
                rc, out, err = run_cli(["node", "--help"], target=target)
                self.assertEqual(rc, 0, f"{target} node --help failed: {err or out}")
                combined = (out + err).lower()
                self.assertIn("add", combined)
                self.assertIn("status", combined)
                self.assertNotIn("mcp", combined)

    def test_status_vault_and_apply_dry_run_parity(self):
        plan_json = json.dumps({"rotate_initial_password": {"new_panel_handle": "vh_demo"}, "verify": {"quick": True}})
        for target in local_targets():
            with self.subTest(target=target), tempfile.TemporaryDirectory() as td:
                env = {
                    "OWNLINE_DIAG_LOG": str(Path(td) / "diag.jsonl"),
                    "OWNLINE_LOCAL_STATE": str(Path(td) / "state.json"),
                }
                rc, out, err = run_cli(["status", "--json"], target=target, env_extra=env)
                self.assertEqual(rc, 0, f"{target} status failed: {err or out}")
                self.assertEqual(json.loads(out).get("state"), "idle")

                rc, out, err = run_cli(["vault", "list", "--json"], target=target, env_extra=env)
                self.assertEqual(rc, 0, f"{target} vault list failed: {err or out}")
                self.assertEqual(json.loads(out).get("handles"), [])

                rc, out, err = run_cli(["vault", "clear", "--json"], target=target, env_extra=env)
                self.assertEqual(rc, 0, f"{target} vault clear failed: {err or out}")
                self.assertEqual(json.loads(out).get("cleared"), 0)

                rc, out, err = run_cli(["apply", "--plan-json", plan_json, "--dry-run", "--json"], target=target, env_extra=env)
                self.assertEqual(rc, 0, f"{target} apply --dry-run failed: {err or out}")
                payload = json.loads(out)
                self.assertTrue(payload.get("ok"), payload)
                self.assertTrue(payload.get("dry_run"), payload)
                self.assertGreaterEqual(len(payload.get("steps", [])), 2)

                raw_secret_plan = json.dumps({"password": "CANARY_RAW_SECRET_FORBIDDEN", "confirm": True})
                rc, out, err = run_cli(["apply", "--plan-json", raw_secret_plan, "--dry-run", "--json"], target=target, env_extra=env)
                self.assertNotEqual(rc, 0, f"{target} must reject raw secret in apply plan")
                self.assertIn("RAW_SECRET_FORBIDDEN", out + err)


if __name__ == "__main__":
    unittest.main()
