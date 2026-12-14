"""Independent verification gates for zero-PII UX episodes, blind-trace attribution, and canary redaction."""
import http.client
import json
import os
from pathlib import Path
import re
import sys
import tempfile
import threading
import unittest
from unittest.mock import MagicMock

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "server"))

import admin  # noqa: E402
from server.nodekit import ai_feedback, local_diag  # noqa: E402
from tests.contract.harness import LocalSetupProcess  # noqa: E402


class BlindTraceAttributionTests(unittest.TestCase):
    def test_blind_jsonl_trace_reconstructs_exact_rates_deconfounds_infra_and_emits_prescriptions(self):
        raw_lines = [
            # macOS scheme_clash: 1 direct hit, 2 unhandled fallbacks -> 66.7% fallback -> DEFAULT_SCHEME_MISMATCH
            {"episode": "connect_device", "surface": "dashboard", "platform": "macos", "default_attempt": "scheme_clash", "triggers": [], "frictions": [], "infra_code": "none", "redline": "none", "outcome": "direct_hit", "ui_ms": 210, "net_ms": 0},
            {"episode": "connect_device", "surface": "dashboard", "platform": "macos", "default_attempt": "scheme_clash", "triggers": ["scheme_timeout_hub", "alt_client_selected"], "frictions": [], "infra_code": "scheme_unhandled", "redline": "none", "outcome": "fallback_used", "ui_ms": 2400, "net_ms": 0},
            {"episode": "connect_device", "surface": "dashboard", "platform": "macos", "default_attempt": "scheme_clash", "triggers": ["scheme_timeout_hub"], "frictions": [], "infra_code": "scheme_unhandled", "redline": "none", "outcome": "abandoned", "ui_ms": 1800, "net_ms": 0},
            # missing_host_guide: 1 recovered via AI prompt, 2 pure-UI abandoned (infra_code == none) -> GUIDE_UI_ABANDON
            {"episode": "setup_server", "surface": "local_setup", "platform": "macos", "default_attempt": "ssh_direct", "triggers": ["missing_host_guide", "ai_prompt_copied"], "frictions": [], "infra_code": "none", "redline": "none", "outcome": "recovered", "ui_ms": 8400, "net_ms": 320},
            {"episode": "setup_server", "surface": "local_setup", "platform": "macos", "default_attempt": "ssh_direct", "triggers": ["missing_host_guide"], "frictions": [], "infra_code": "none", "redline": "none", "outcome": "abandoned", "ui_ms": 3100, "net_ms": 0},
            {"episode": "setup_server", "surface": "local_setup", "platform": "macos", "default_attempt": "ssh_direct", "triggers": ["missing_host_guide"], "frictions": [], "infra_code": "none", "redline": "none", "outcome": "abandoned", "ui_ms": 2900, "net_ms": 0},
            # firewall_guide: 2 abandoned due to ssh_timeout (+ rage_click during 5000ms net wait) -> INFRA_CONFOUNDER_ISOLATED (NOT UI!)
            {"episode": "setup_server", "surface": "local_setup", "platform": "windows", "default_attempt": "ssh_direct", "triggers": ["firewall_guide"], "frictions": ["rage_click"], "infra_code": "ssh_timeout", "redline": "none", "outcome": "abandoned", "ui_ms": 1400, "net_ms": 5200},
            {"episode": "setup_server", "surface": "local_setup", "platform": "windows", "default_attempt": "ssh_direct", "triggers": ["firewall_guide"], "frictions": [], "infra_code": "ssh_timeout", "redline": "none", "outcome": "abandoned", "ui_ms": 1900, "net_ms": 4800},
            # Dashboard fast pierce + peek_and_bail + mode_thrash + pure UI rage_click -> Rule 0 & UI feedback prescriptions
            {"episode": "ops_workspace", "surface": "dashboard", "platform": "macos", "default_attempt": "none", "triggers": [], "frictions": ["fast_pierce_ops", "peek_and_bail"], "infra_code": "none", "redline": "none", "outcome": "completed", "ui_ms": 950, "net_ms": 0},
            {"episode": "ops_workspace", "surface": "dashboard", "platform": "macos", "default_attempt": "none", "triggers": [], "frictions": ["fast_pierce_ops", "rage_click"], "infra_code": "none", "redline": "none", "outcome": "completed", "ui_ms": 1100, "net_ms": 0},
            {"episode": "setup_server", "surface": "dashboard", "platform": "macos", "default_attempt": "ssh_direct", "triggers": [], "frictions": ["mode_thrash"], "infra_code": "none", "redline": "none", "outcome": "cancelled", "ui_ms": 4200, "net_ms": 0},
            # Redline high cancel: ssh_fingerprint cancelled twice -> REDLINE_HIGH_CANCEL
            {"episode": "redline_confirm", "surface": "local_setup", "platform": "macos", "default_attempt": "none", "triggers": [], "frictions": [], "infra_code": "host_key_untrusted", "redline": "ssh_fingerprint", "outcome": "cancelled", "ui_ms": 4100, "net_ms": 0},
            {"episode": "redline_confirm", "surface": "local_setup", "platform": "macos", "default_attempt": "none", "triggers": [], "frictions": [], "infra_code": "host_key_untrusted", "redline": "ssh_fingerprint", "outcome": "cancelled", "ui_ms": 5900, "net_ms": 0},
        ]

        with tempfile.TemporaryDirectory() as tmp:
            ep_path = Path(tmp) / "blind_trace.jsonl"
            for row in raw_lines:
                local_diag.append_bounded_jsonl(ep_path, row)
            loaded = local_diag.read_bounded_jsonl(ep_path, limit=200)
            report = ai_feedback.analyze_ux_episodes(loaded)

        self.assertTrue(report["ok"])
        self.assertEqual(report["episode_count"], 13)

        clash_row = next(r for r in report["default_decisions"] if r["default_attempt"] == "scheme_clash")
        self.assertEqual(clash_row["attempts"], 3)
        self.assertEqual(clash_row["direct_hits"], 1)
        self.assertEqual(clash_row["fallbacks"], 2)
        self.assertAlmostEqual(clash_row["fallback_rate"], 0.667, places=3)

        host_funnel = next(f for f in report["trigger_funnels"] if f["trigger"] == "missing_host_guide")
        self.assertEqual(host_funnel["triggered"], 3)
        self.assertEqual(host_funnel["ai_assisted"], 1)
        self.assertEqual(host_funnel["recovered"], 1)
        self.assertEqual(host_funnel["ui_abandoned"], 2)
        self.assertEqual(host_funnel["infra_abandoned"], 0)

        fw_funnel = next(f for f in report["trigger_funnels"] if f["trigger"] == "firewall_guide")
        self.assertEqual(fw_funnel["ui_abandoned"], 0)
        self.assertEqual(fw_funnel["infra_abandoned"], 2)

        # De-confounded rage_click: 1 UI rage click (net_ms=0) vs 1 infra rage click (ssh_timeout, net_ms=5200)
        self.assertEqual(report["friction_signals"]["rage_click_ui"], 1)
        self.assertEqual(report["friction_signals"]["rage_click_infra"], 1)
        self.assertEqual(report["ai_collaboration"]["copied"], 1)
        self.assertEqual(report["ai_collaboration"]["recovered"], 1)
        self.assertEqual(report["ai_collaboration"]["recovery_rate"], 1.0)

        rules = {p["rule"] for p in report["prescriptions"]}
        self.assertEqual(
            rules,
            {
                "DEFAULT_SCHEME_MISMATCH",
                "GUIDE_UI_ABANDON",
                "INFRA_CONFOUNDER_ISOLATED",
                "RULE0_FAST_PIERCE",
                "RULE0_SEMANTIC_AMBIGUITY",
                "UI_RAGE_CLICK",
                "REDLINE_HIGH_CANCEL",
            },
        )

    def test_ineffective_ai_brief_emits_ai_handoff_prescription(self):
        episodes = [
            {
                "episode": "setup_server",
                "surface": "local_setup",
                "platform": "macos",
                "default_attempt": "ssh_direct",
                "triggers": ["missing_host_guide", "ai_prompt_copied"],
                "frictions": [],
                "infra_code": "none",
                "redline": "none",
                "outcome": "abandoned",
                "ui_ms": 5000,
                "net_ms": 0,
            },
            {
                "episode": "setup_server",
                "surface": "dashboard",
                "platform": "windows",
                "default_attempt": "tencent_api",
                "triggers": ["tc_subaccount_guide", "ai_prompt_copied"],
                "frictions": [],
                "infra_code": "none",
                "redline": "none",
                "outcome": "abandoned",
                "ui_ms": 6200,
                "net_ms": 0,
            },
        ]
        report = ai_feedback.analyze_ux_episodes(episodes)
        self.assertEqual(report["ai_collaboration"]["copied"], 2)
        self.assertEqual(report["ai_collaboration"]["ui_abandoned"], 2)
        self.assertEqual(report["ai_collaboration"]["recovery_rate"], 0.0)
        rules = {p["rule"] for p in report["prescriptions"]}
        self.assertIn("AI_BRIEF_INEFFECTIVE", rules)


class AdversarialCanaryPrivacyTests(unittest.TestCase):
    def setUp(self):
        self.temp_dir = tempfile.TemporaryDirectory()
        self.orig_data = admin.DATA
        self.orig_log_data = admin.logger.DATA
        self.orig_log_file = admin.logger.LOG_FILE
        admin.DATA = self.temp_dir.name
        admin.logger.DATA = self.temp_dir.name
        admin.logger.LOG_FILE = os.path.join(self.temp_dir.name, "events.log")

    def tearDown(self):
        admin.DATA = self.orig_data
        admin.logger.DATA = self.orig_log_data
        admin.logger.LOG_FILE = self.orig_log_file
        self.temp_dir.cleanup()

    def _post_admin(self, path, payload, forwarded_ip="198.51.100.77"):
        handler = MagicMock()
        captured = {}
        handler._json = lambda status, data: captured.update(status=status, data=data)
        handler.path = path
        raw = json.dumps(payload).encode("utf-8")
        handler.headers = {
            "Content-Length": str(len(raw)),
            "Content-Type": "application/json",
            "Host": "127.0.0.1:8088",
            "Origin": "http://127.0.0.1:8088",
            "X-Forwarded-For": forwarded_ip,
        }
        handler.client_address = ("127.0.0.1", 54321)
        handler.rfile = MagicMock()
        handler.rfile.read = lambda n: raw
        admin.H.do_POST(handler)
        return captured

    def test_canary_secrets_and_client_ips_never_touch_disk_and_storage_stays_0600_bounded(self):
        canaries = [
            "CANARY_SSH_PASS_998877",
            "AKIDCANARYSECRETKEY999999",
            "CANARY_PEM_BODY_XYZ987",
            "CANARY_SUB_TOKEN_ABCDEF123456",
            "198.51.100.77",
            "203.0.113.250",
        ]
        pem = "-----BEGIN OPENSSH PRIVATE KEY-----\nCANARY_PEM_BODY_XYZ987\n-----END OPENSSH PRIVATE KEY-----"

        # 1. Inject canaries into /api/feedback
        res_fb = self._post_admin(
            "/api/feedback",
            {
                "type": "bug",
                "message": f"Connect failed password=CANARY_SSH_PASS_998877 key AKIDCANARYSECRETKEY999999 {pem} https://example.com/s/CANARY_SUB_TOKEN_ABCDEF123456 vless://uuid@203.0.113.250:443",
                "contact": "token=CANARY_SSH_PASS_998877",
                "diagnostics": {
                    "version": "v0.9.3",
                    "ip": "198.51.100.77",
                    "host": "203.0.113.250",
                    "secret_key": "AKIDCANARYSECRETKEY999999",
                    "nodes": [{"name": "US01", "host": "203.0.113.250", "exit_ip": "203.0.113.250", "health": "ok"}],
                    "ux_episodes": [
                        {
                            "episode": "connect_device",
                            "outcome": "direct_hit",
                            "default_attempt": "scheme_clash",
                            "password": "CANARY_SSH_PASS_998877",
                            "ip": "198.51.100.77",
                        },
                        {"episode": "INJECTED_FREE_TEXT_CANARY", "outcome": "direct_hit"},
                    ],
                },
            },
            forwarded_ip="198.51.100.77",
        )
        self.assertEqual(res_fb["status"], 200)

        # 2. Reject invalid enum injection on /api/ux/episode
        bad_ep = self._post_admin("/api/ux/episode", {"episode": "CANARY_SSH_PASS_998877", "outcome": "direct_hit"})
        self.assertEqual(bad_ep["status"], 400)

        # 3. Flood 520 valid episodes with rogue extra secret fields -> extra fields dropped, file capped <= 500 lines & 0600
        for i in range(520):
            ok_ep = self._post_admin(
                "/ux/episode",
                {
                    "episode": "connect_device",
                    "surface": "dashboard",
                    "platform": "macos",
                    "default_attempt": "clipboard_copy",
                    "outcome": "direct_hit",
                    "ui_ms": 120 + (i % 50),
                    "password": "CANARY_SSH_PASS_998877",
                    "ip": "198.51.100.77",
                },
            )
            self.assertEqual(ok_ep["status"], 200)

        fb_path = Path(self.temp_dir.name) / "feedback.jsonl"
        ep_path = Path(self.temp_dir.name) / "ux_episodes.jsonl"
        ev_path = Path(self.temp_dir.name) / "events.log"

        for p in (fb_path, ep_path):
            self.assertTrue(p.is_file(), f"missing {p}")
            if os.name == "posix":
                self.assertEqual(p.stat().st_mode & 0o777, 0o600, f"{p} must be 0600")

        ep_lines = ep_path.read_text(encoding="utf-8").splitlines()
        self.assertLessEqual(len(ep_lines), 500, "ux_episodes.jsonl must rotate at 500 lines")

        combined_disk = "\n".join(
            p.read_text(encoding="utf-8") for p in (fb_path, ep_path, ev_path) if p.is_file()
        )
        for canary in canaries:
            self.assertNotIn(canary, combined_disk, f"canary leaked to disk: {canary}")

    def test_local_setup_ux_episode_and_summary_round_trip_with_strict_guard(self):
        import urllib.parse
        with tempfile.TemporaryDirectory() as tmp:
            state_file = Path(tmp) / "local_agent.json"
            diag_file = Path(tmp) / "local_diag.jsonl"
            with LocalSetupProcess("go", state_file, diag_file) as info:
                origin = info["origin"]
                u = urllib.parse.urlsplit(origin)
                conn = http.client.HTTPConnection(u.hostname, u.port, timeout=5)
                try:
                    conn.request("GET", "/", headers={"Host": u.netloc})
                    r0 = conn.getresponse()
                    r0.read()
                    cookie = r0.getheader("Set-Cookie", "").split(";")[0]

                    headers = {
                        "Host": u.netloc,
                        "Origin": origin,
                        "Cookie": cookie,
                        "Content-Type": "text/plain;charset=UTF-8",  # sendBeacon text/plain compatibility
                    }
                    payload = json.dumps({
                        "episode": "setup_server",
                        "surface": "local_setup",
                        "platform": "macos",
                        "default_attempt": "ssh_direct",
                        "triggers": ["missing_host_guide", "ai_prompt_copied"],
                        "frictions": [],
                        "infra_code": "none",
                        "outcome": "recovered",
                        "ui_ms": 4300,
                        "net_ms": 240,
                        "secret_key": "CANARY_NEVER_SAVED",
                    })
                    conn.request("POST", "/api/ux/episode", body=payload, headers=headers)
                    r1 = conn.getresponse()
                    self.assertEqual(r1.status, 200)
                    r1.read()

                    conn.request("GET", "/api/ux/summary", headers={"Host": u.netloc, "Cookie": cookie})
                    r2 = conn.getresponse()
                    self.assertEqual(r2.status, 200)
                    summary = json.loads(r2.read().decode("utf-8"))
                    self.assertEqual(summary["episode_count"], 1)
                    self.assertEqual(summary["trigger_funnels"][0]["recovered"], 1)
                    self.assertNotIn("CANARY_NEVER_SAVED", diag_file.read_text(encoding="utf-8"))
                finally:
                    conn.close()


class FrontendBackendEnumLockstepTests(unittest.TestCase):
    def test_all_frontend_ux_tracker_enums_are_registered_in_backend_allowlists(self):
        js_dir = ROOT / "web" / "src" / "js"
        src = "\n".join(p.read_text(encoding="utf-8") for p in sorted(js_dir.glob("*.js")))

        for m in re.finditer(r'startEpisode\(\s*["\']([^"\']+)["\']', src):
            self.assertIn(m.group(1), local_diag.UX_EPISODE_TYPES)
        for m in re.finditer(r'recordTrigger\(\s*["\']([^"\']+)["\']', src):
            self.assertIn(m.group(1), local_diag.UX_TRIGGERS)
        for m in re.finditer(r'recordFriction\(\s*["\']([^"\']+)["\']', src):
            self.assertIn(m.group(1), local_diag.UX_FRICTIONS)
        for m in re.finditer(r'setInfra\(\s*["\']([^"\']+)["\']', src):
            self.assertIn(m.group(1), local_diag.UX_INFRA_CODES)
        for m in re.finditer(r'setRedline\(\s*["\']([^"\']+)["\']', src):
            self.assertIn(m.group(1), local_diag.UX_REDLINES)
        for m in re.finditer(r'finishEpisode\(\s*["\']([^"\']+)["\']', src):
            self.assertIn(m.group(1), local_diag.UX_OUTCOMES)
        for m in re.finditer(r'default_attempt:\s*["\']([^"\']+)["\']', src):
            self.assertIn(m.group(1), local_diag.UX_DEFAULTS)


class HumanScorecardAndBundledSkillE2ETests(unittest.TestCase):
    def test_content_negotiation_serves_human_chinese_html_to_browsers_and_json_to_programmatic_callers(self):
        with tempfile.TemporaryDirectory() as tmp:
            orig_data = admin.DATA
            admin.DATA = tmp
            try:
                ep_file = Path(tmp) / "ux_episodes.jsonl"
                local_diag.append_bounded_jsonl(
                    ep_file,
                    {
                        "episode": "ops_workspace",
                        "surface": "dashboard",
                        "platform": "macos",
                        "default_attempt": "none",
                        "triggers": [],
                        "frictions": ["fast_pierce_ops", "repeat_manual_toggle"],
                        "infra_code": "none",
                        "redline": "none",
                        "outcome": "completed",
                        "ui_ms": 1100,
                        "net_ms": 0,
                        "hesitation_ms": 850,
                        "cls_milli": 0,
                    },
                )
                local_diag.append_bounded_jsonl(
                    ep_file,
                    {
                        "episode": "ops_workspace",
                        "surface": "dashboard",
                        "platform": "macos",
                        "default_attempt": "none",
                        "triggers": [],
                        "frictions": ["fast_pierce_ops", "repeat_manual_toggle"],
                        "infra_code": "none",
                        "redline": "none",
                        "outcome": "completed",
                        "ui_ms": 900,
                        "net_ms": 0,
                        "hesitation_ms": 700,
                        "cls_milli": 0,
                    },
                )

                # 1. Browser Accept: text/html -> receives plain-Chinese HTML scorecard
                html_out = {}
                h_html = MagicMock()
                h_html.path = "/api/ux/summary"
                h_html.headers = {"Accept": "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"}
                h_html.wfile = MagicMock()
                h_html.wfile.write = lambda b: html_out.setdefault("body", b.decode("utf-8"))
                admin.H.do_GET(h_html)
                self.assertIn("用户体验体检单", html_out["body"])
                self.assertIn("首屏直觉", html_out["body"])
                self.assertIn("一步直达", html_out["body"])
                self.assertIn("受阻自愈", html_out["body"])
                self.assertIn("免重复度", html_out["body"])
                self.assertIn("复制体验改造单发给我的 AI", html_out["body"])

                # 2. API caller Accept: application/json -> still receives structured JSON
                json_out = {}
                h_json = MagicMock()
                h_json.path = "/api/ux/summary"
                h_json.headers = {"Accept": "application/json"}
                h_json._json = lambda status, data: json_out.update(status=status, data=data)
                admin.H.do_GET(h_json)
                self.assertEqual(json_out["status"], 200)
                self.assertIn("experience_scorecard", json_out["data"])
                rules = {p["rule"] for p in json_out["data"]["prescriptions"]}
                self.assertIn("REPEAT_MANUAL_TAX", rules)
                self.assertIn("RULE0_FAST_PIERCE", rules)
            finally:
                admin.DATA = orig_data

    def test_ux_tombstones_tb01_through_tb06_enforced_directly_in_web_code(self):
        index_html = (ROOT / "web" / "index.html").read_text(encoding="utf-8")
        setup_html = (ROOT / "web" / "local-setup.html").read_text(encoding="utf-8")
        comp_css = (ROOT / "web" / "src" / "css" / "03-components.css").read_text(encoding="utf-8")
        setup_css = (ROOT / "web" / "src" / "css" / "local-setup.css").read_text(encoding="utf-8")
        setup_input_js = (ROOT / "web" / "src" / "js" / "00-setup-input.js").read_text(encoding="utf-8")
        state_sync_js = (ROOT / "web" / "src" / "js" / "05-state-sync.js").read_text(encoding="utf-8")
        local_setup_js = (ROOT / "web" / "src" / "js" / "local-setup.js").read_text(encoding="utf-8")

        # TB-01: borderless & shadowless outer stage shells
        self.assertRegex(comp_css, r"\.hero-stage-card\s*\{[^}]*border:\s*0;[^}]*box-shadow:\s*none;")
        self.assertRegex(comp_css, r"\.setup-stage-card\s*\{[^}]*border:\s*0;[^}]*box-shadow:\s*none;")
        self.assertRegex(setup_css, r"\.stage-card\s*\{[^}]*border:\s*0;[^}]*box-shadow:\s*none;")

        # TB-02: error guidance & static tutorial drawers stay hidden at rest (ready home flattens quota + nodes per user walkthrough)
        for hid in ("ai-delegate-strip", "setup-missing-guide", "tc-missing-guide", "setup-onboarding-drawer"):
            self.assertRegex(index_html, rf'<[^>]*id="{hid}"[^>]*\bhidden\b', f"index.html #{hid} must be hidden at rest")
        for hid in ("missing-guidance", "ssh-help", "user-ai-strip"):
            self.assertRegex(setup_html, rf'<[^>]*id="{hid}"[^>]*\bhidden\b', f"local-setup.html #{hid} must be hidden at rest")

        # TB-03: primary action buttons are never disabled-locked at rest
        for btn_id, doc_src in (("btn-hero-connect", index_html), ("btn-onboarding-setup", index_html), ("start-setup", setup_html)):
            m = re.search(rf'<button[^>]*id="{btn_id}"[^>]*>', doc_src)
            self.assertIsNotNone(m, f"missing primary button #{btn_id}")
            self.assertNotIn("disabled", m.group(0), f"#{btn_id} must not be disabled at rest")

        # TB-04: custom validation forms declare novalidate so native bubbles never hijack on-demand guidance
        for form_id in ("quota-form", "billing-reconcile-form", "custom-domain-form", "settings-cred-form", "backup-password-form"):
            self.assertRegex(index_html, rf'<form[^>]*id="{form_id}"[^>]*\bnovalidate\b', f"index.html #{form_id} missing novalidate")
        for form_id in ("connection", "tencent-credentials"):
            self.assertRegex(setup_html, rf'<form[^>]*id="{form_id}"[^>]*\bnovalidate\b', f"local-setup.html #{form_id} missing novalidate")

        # TB-05: AI prompts contain negative secret-guard and zero raw secrets
        neg_guard_re = re.compile(r"(?:请勿|严禁|切勿|禁止|不要|never|do not)[\s\S]{0,60}(?:密码|私钥|密钥|明文|凭据|secret|password|private key)", re.I)
        raw_secret_re = re.compile(r"-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----|\bAKID[A-Za-z0-9]{12,}\b")
        for pid, doc_src in (
            ("user-ai-prompt", setup_html),
            ("ssh-prompt", setup_html),
            ("ai-prompt-text", index_html),
            ("user-ai-cloud-prompt", index_html),
            ("ai-ssh-prompt-text", index_html),
        ):
            m = re.search(rf'<pre[^>]*id="{pid}"[^>]*>([\s\S]*?)</pre>', doc_src)
            self.assertIsNotNone(m, f"missing AI prompt <pre id='{pid}'>")
            prompt_txt = m.group(1)
            self.assertIsNone(raw_secret_re.search(prompt_txt), f"#{pid} leaked raw secret")
            if prompt_txt.strip():
                self.assertRegex(prompt_txt, neg_guard_re, f"#{pid} missing negative secret guard")
        self.assertIn("sanitizeAiPromptText", setup_input_js)
        self.assertIn("compileOwnlineAiBrief", setup_input_js)

        # TB-06: dirty input pinning protects user-edited fields from background polling clobber
        self.assertIn("OwnlineInputPin", setup_input_js)
        self.assertIn("data-user-dirty", setup_input_js)
        self.assertIn("OwnlineInputPin.canSystemWrite", state_sync_js)
        self.assertIn("OwnlineInputPin.init", local_setup_js)

    def test_ux_scorecard_and_prescriptions_hold_vs_trigger_thresholds(self):
        hold_rows = [
            {"episode": "ops_workspace", "surface": "dashboard", "platform": "macos", "default_attempt": "none", "triggers": [], "frictions": [], "infra_code": "none", "redline": "none", "outcome": "completed", "ui_ms": 900, "net_ms": 0},
            {"episode": "connect_device", "surface": "dashboard", "platform": "macos", "default_attempt": "scheme_clash", "triggers": [], "frictions": [], "infra_code": "none", "redline": "none", "outcome": "direct_hit", "ui_ms": 180, "net_ms": 0},
        ]
        hold_rep = ai_feedback.analyze_ux_episodes(hold_rows)
        self.assertTrue(hold_rep["ok"])
        self.assertEqual(hold_rep["prescriptions"], [])

        trig_rows = [
            {"episode": "ops_workspace", "surface": "dashboard", "platform": "macos", "default_attempt": "none", "triggers": [], "frictions": ["fast_pierce_ops", "repeat_manual_toggle"], "infra_code": "none", "redline": "none", "outcome": "completed", "ui_ms": 800, "net_ms": 0}
            for _ in range(4)
        ] + [
            {"episode": "connect_device", "surface": "dashboard", "platform": "macos", "default_attempt": "scheme_clash", "triggers": ["scheme_timeout_hub"], "frictions": [], "infra_code": "scheme_unhandled", "redline": "none", "outcome": "fallback_used", "ui_ms": 1500, "net_ms": 0}
            for _ in range(4)
        ] + [
            {"episode": "setup_server", "surface": "local_setup", "platform": "macos", "default_attempt": "ssh_direct", "triggers": ["missing_host_guide", "ai_prompt_copied"], "frictions": [], "infra_code": "none", "redline": "none", "outcome": "abandoned", "ui_ms": 4000, "net_ms": 0}
            for _ in range(4)
        ]
        trig_rep = ai_feedback.analyze_ux_episodes(trig_rows)
        rules = {p["rule"] for p in trig_rep["prescriptions"]}
        self.assertTrue({"RULE0_FAST_PIERCE", "DEFAULT_SCHEME_MISMATCH", "GUIDE_UI_ABANDON", "AI_BRIEF_INEFFECTIVE", "REPEAT_MANUAL_TAX"}.issubset(rules))


class HarnessBoundaryAuthorizationProofTests(unittest.TestCase):
    def test_100_percent_backend_post_routes_and_capabilities_are_classified_in_l0_l4_tiers(self):
        from server.nodekit.capabilities import CapabilityRegistry

        admin_tiers = {
            "/ux/episode": "L0", "/render": "L0", "/relay/auto-pair": "L0", "/api/relay/auto-pair": "L0",
            "/hy2/toggle": "L0", "/warp/toggle": "L0", "/node/warp/toggle": "L0",
            "/ping": "L1", "/probe/vantage": "L1", "/verify": "L1", "/repair": "L1",
            "/reconcile/apply": "L1", "/quota/reconcile": "L1", "/node/check": "L1", "/tencent/instances": "L1",
            "/addnode": "L2", "/password/change": "L2", "/credentials/change": "L2", "/node/join-token": "L2",
            "/node/join": "L2", "/join/register": "L2", "/quota/settings": "L2", "/editnode": "L2",
            "/relay/bind": "L2", "/relay/switch": "L2", "/relay/unbind": "L2", "/domain/change": "L2", "/feedback": "L2",
            "/removenode": "L3", "/delnode": "L3", "/rotate": "L3", "/restore": "L3", "/system/upgrade": "L3", "/system/upgrade-kernel": "L3", "/resetpw": "L3",
        }
        setup_tiers = {
            "/api/ux/episode": "L0", "/api/vault/request": "L0", "/api/vault/cancel": "L0",
            "/api/vault/clear": "L0", "/api/quit": "L0",
            "/api/check": "L1", "/api/probe-ports": "L1", "/api/tencent/instances": "L1",
            "/api/install": "L2", "/api/vault/submit": "L2", "/api/capabilities/run": "L2", "/api/topology/apply": "L2",
        }
        cap_tiers = {
            "topology-verify": "L1",
            "panel-password": "L2",
            "residential-isp": "L2",
            "relay-expand": "L2",
        }

        admin_post = (ROOT / "server" / "admin.py").read_text(encoding="utf-8").split("def do_POST(self):", 1)[1]
        admin_routes = set(re.findall(r'norm_path\s*==\s*"([^"]+)"', admin_post))
        for tuple_body in re.findall(r"norm_path\s+in\s*\(([^)]+)\)", admin_post):
            for lit in re.findall(r'[\'"]([^\'"]+)[\'"]', tuple_body):
                admin_routes.add(lit)
        self.assertGreaterEqual(len(admin_routes), 34)
        self.assertEqual(admin_routes, set(admin_tiers), "admin POST routes drifted from L0-L4 tier registry")

        setup_post = (ROOT / "go" / "internal" / "localsetup" / "server.go").read_text(encoding="utf-8").split("func (s *Server) handlePost(", 1)[1]
        setup_routes = set(re.findall(r'case\s+"(/api/[^"]+)"', setup_post))
        self.assertGreaterEqual(len(setup_routes), 11)
        self.assertEqual(setup_routes, set(setup_tiers), "localsetup POST routes drifted from L0-L4 tier registry")

        caps = {c["name"] for c in CapabilityRegistry.discover().list_specs()}
        self.assertGreaterEqual(len(caps), 4)
        self.assertEqual(caps, set(cap_tiers), "CapabilityRegistry drifted from L0-L4 tier registry")

        # When docs/03-交互账本.md is present, also verify Section 2 inventory parity
        ledger_path = ROOT / "docs" / "03-交互账本.md"
        if ledger_path.is_file():
            ledger_text = ledger_path.read_text(encoding="utf-8")
            inv_match = re.search(
                r"## 2\.\s*Harness 内外动作与 L0–L4 授权边界全量盘点([\s\S]*?)## 3\.",
                ledger_text,
            )
            self.assertIsNotNone(inv_match, "03-交互账本.md must contain Section 2 Harness-Boundary inventory")
            inv_section = inv_match.group(1)
            for item in sorted(admin_routes | setup_routes | caps):
                self.assertIn(item, inv_section, f"{item!r} missing from L0-L4 inventory")

    def test_l2_l3_gates_fail_closed_without_consent_pass_with_consent_and_l4_floor_never_yields(self):
        import types
        from server.nodekit.capabilities import CapabilityError
        from server.nodekit.topology_plan import assert_plan_has_no_raw_secrets

        def post_admin(path, payload):
            handler = MagicMock()
            captured = {}
            handler._json = lambda status, data: captured.update(status=status, data=data)
            handler.path = path
            raw = json.dumps(payload).encode("utf-8")
            handler.headers = {
                "Content-Length": str(len(raw)),
                "Content-Type": "application/json",
                "Host": "127.0.0.1:8088",
                "Origin": "http://127.0.0.1:8088",
            }
            handler.client_address = ("127.0.0.1", 54321)
            handler.rfile = MagicMock()
            handler.rfile.read = lambda n: raw
            admin.H.do_POST(handler)
            return captured

        calls = []
        fake_providers = types.ModuleType("providers")

        def fake_reset(ip, dry_run=False):
            calls.append((ip, dry_run))
            if dry_run:
                return ("dry", "would reset root password", {}, "tencent")
            return ("ok", "reset ok", {"password": "RESET_FIXTURE_99", "reboot": True}, "tencent")

        fake_providers.reset_password = fake_reset

        with tempfile.TemporaryDirectory() as tmp:
            orig_data = admin.DATA
            orig_providers = sys.modules.get("providers")
            admin.DATA = tmp
            sys.modules["providers"] = fake_providers
            try:
                # 1. Missing explicit confirm on L3 /api/resetpw MUST fail closed (409) without calling provider
                r_no = post_admin("/api/resetpw", {"ip": "203.0.113.10"})
                self.assertEqual(r_no["status"], 409)
                self.assertEqual(r_no["data"]["code"], "CONFIRMATION_REQUIRED")
                self.assertEqual(calls, [])

                # 2. dry_run preview succeeds safely without mutating
                r_dry = post_admin("/api/resetpw", {"ip": "203.0.113.10", "dry_run": True})
                self.assertEqual(r_dry["status"], 200)
                self.assertTrue(r_dry["data"]["dry_run"])

                # 3. With explicit confirm=True, L3 operation passes through as authorized
                r_yes = post_admin("/api/resetpw", {"ip": "203.0.113.10", "confirm": True})
                self.assertEqual(r_yes["status"], 200)
                self.assertEqual(r_yes["data"]["password"], "RESET_FIXTURE_99")
                self.assertEqual(calls[-1], ("203.0.113.10", False))
            finally:
                admin.DATA = orig_data
                if orig_providers is None:
                    sys.modules.pop("providers", None)
                else:
                    sys.modules["providers"] = orig_providers

        # 4. L2 /api/install without confirm=True MUST reject
        import urllib.parse
        with tempfile.TemporaryDirectory() as tmp:
            state_file = Path(tmp) / "local_agent.json"
            diag_file = Path(tmp) / "diag.jsonl"
            with LocalSetupProcess("go", state_file, diag_file) as info:
                origin = info["origin"]
                u = urllib.parse.urlsplit(origin)
                conn = http.client.HTTPConnection(u.hostname, u.port, timeout=5)
                try:
                    conn.request("GET", "/", headers={"Host": u.netloc})
                    r0 = conn.getresponse()
                    r0.read()
                    cookie = r0.getheader("Set-Cookie", "").split(";")[0]
                    body = json.dumps({"check_token": "missing", "confirm": False}).encode("utf-8")
                    conn.request(
                        "POST",
                        "/api/install",
                        body=body,
                        headers={
                            "Host": u.netloc,
                            "Origin": origin,
                            "Cookie": cookie,
                            "Content-Type": "application/json",
                        },
                    )
                    r_inst = conn.getresponse()
                    inst_payload = json.loads(r_inst.read().decode("utf-8"))
                    self.assertNotEqual(r_inst.status, 202)
                    self.assertIn("确认", inst_payload.get("message", ""))
                finally:
                    conn.close()

        # 5. L4 physical floor CANNOT be bypassed even with confirm=True
        with self.assertRaises(CapabilityError) as ctx_err:
            assert_plan_has_no_raw_secrets({"password": "CANARY_SECRET_PASSWORD", "confirm": True})
        self.assertEqual(ctx_err.exception.code, "RAW_SECRET_FORBIDDEN")

    def test_ledger_mermaid_flowchart_syntax_and_four_swimlanes(self):
        ledger_path = ROOT / "docs" / "03-交互账本.md"
        if not ledger_path.is_file():
            return
        ledger_text = ledger_path.read_text(encoding="utf-8")
        m = re.search(r"(?:~~~|```)mermaid\n([\s\S]*?)\n(?:~~~|```)", ledger_text)
        self.assertIsNotNone(m, "03-交互账本.md must contain a Mermaid flowchart block")
        mermaid = m.group(1)
        lines = [ln.strip() for ln in mermaid.splitlines() if ln.strip()]
        self.assertTrue(lines[0].startswith("flowchart TD") or lines[0].startswith("flowchart LR"))

        subgraphs = [ln for ln in lines if ln.startswith("subgraph ")]
        ends = [ln for ln in lines if ln == "end"]
        self.assertGreaterEqual(len(subgraphs), 4, "Mermaid flow must separate 4 swimlanes")
        self.assertEqual(len(subgraphs), len(ends), "Mermaid subgraph/end blocks must be balanced")
        self.assertNotRegex(mermaid, r"<br\s*/?>|<b>|<div>|</div>", "Mermaid labels must not use HTML tags")

        for ln in lines:
            for bracket_m in re.finditer(r'\[([^\]]+)\]', ln):
                inner = bracket_m.group(1)
                if "(" in inner or ")" in inner:
                    self.assertTrue(
                        inner.startswith('"') and inner.endswith('"'),
                        f"unquoted parentheses inside Mermaid label: {ln}",
                    )
        self.assertIn("EXEC_OK", mermaid)
        self.assertIn("FALLBACK", mermaid)


if __name__ == "__main__":
    unittest.main()
