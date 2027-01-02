"""Tests enforcing mechanically checkable agent rules and repository invariants."""

import contextlib
import io
import json
import shutil
import tempfile
import unittest
from pathlib import Path

from scripts import lint_repo_invariants as lri

ROOT = Path(__file__).resolve().parents[1]


class AgentRulesEnforcedTests(unittest.TestCase):
    def test_live_repo_passes_all_invariants_and_cli_json(self):
        res = lri.run_lint(ROOT)
        self.assertEqual(res["exit_code"], 0, res["errors"])
        self.assertTrue(res["passed"], res["errors"])
        self.assertEqual(res["checks_run"], 13)

        buf = io.StringIO()
        with contextlib.redirect_stdout(buf):
            rc = lri.main(["--root", str(ROOT), "--json"])
        self.assertEqual(rc, 0)
        payload = json.loads(buf.getvalue())
        self.assertTrue(payload["passed"])
        self.assertEqual(payload["error_count"], 0)

    def test_zero_emojis_rejects_emoji_in_code_and_agent_docs(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "web" / "src" / "js").mkdir(parents=True)
            (tmp / "scripts").mkdir(parents=True)
            (tmp / "AGENTS.md").write_text("# Rules\nNo emoji \U0001f680\n", encoding="utf-8")
            (tmp / "web" / "src" / "js" / "app.js").write_text("const x = '\U0001f525';\n", encoding="utf-8")
            (tmp / "scripts" / "mod.py").write_text("MSG = 'ok \u2705'\n", encoding="utf-8")
            errs = lri.check_zero_emojis(tmp)
            paths = {e["path"] for e in errs}
            self.assertEqual(paths, {"AGENTS.md", "web/src/js/app.js", "scripts/mod.py"})

    def test_single_docs_root_rejects_stray_markdown(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "AGENTS.md").write_text("# Rules\n", encoding="utf-8")
            (tmp / "docs").mkdir()
            (tmp / "docs" / "adr.md").write_text("# ADR\n", encoding="utf-8")
            (tmp / "deploy").mkdir()
            (tmp / "deploy" / "notes.md").write_text("# Stray\n", encoding="utf-8")
            (tmp / ".gitignore").write_text(".ops-private/\n.backups-private/\n", encoding="utf-8")
            errs = lri.check_single_docs_root(tmp)
            self.assertEqual(len(errs), 1)
            self.assertEqual(errs[0]["path"], "deploy/notes.md")

    def test_dual_http_prefix_parity_catches_unhandled_api_call(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "go" / "internal" / "httpapi").mkdir(parents=True)
            (tmp / "go" / "internal" / "localsetup").mkdir(parents=True)
            (tmp / "web" / "src" / "js").mkdir(parents=True)
            shutil.copy2(ROOT / "go" / "internal" / "httpapi" / "server.go", tmp / "go" / "internal" / "httpapi" / "server.go")
            shutil.copy2(ROOT / "go" / "internal" / "localsetup" / "server.go", tmp / "go" / "internal" / "localsetup" / "server.go")
            (tmp / "web" / "src" / "js" / "99-rogue.js").write_text(
                "fetch('/api/nonexistent_endpoint');\n", encoding="utf-8"
            )
            errs = lri.check_dual_http_prefix_parity(tmp)
            self.assertTrue(any("/api/nonexistent_endpoint" in e["message"] for e in errs), errs)

    def test_control_plane_single_writer_catches_direct_go_write(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "go" / "internal" / "httpapi").mkdir(parents=True)
            (tmp / "go" / "internal" / "httpapi" / "rogue.go").write_text(
                'package httpapi\nimport "os"\nfunc bad() { _ = os.WriteFile("/opt/web-data/nodes.json", nil, 0o600) }\n',
                encoding="utf-8",
            )
            errs = lri.check_control_plane_single_writer(tmp)
            self.assertEqual(len(errs), 1)
            self.assertEqual(errs[0]["path"], "go/internal/httpapi/rogue.go")

    def test_provenance_guard_catches_unverified_restart(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "go" / "internal" / "ops").mkdir(parents=True)
            (tmp / "go" / "internal" / "ops" / "rogue.go").write_text(
                'package ops\nimport "os/exec"\nfunc kick() { _ = exec.Command("systemctl", "restart", "sing-box").Run() }\n',
                encoding="utf-8",
            )
            errs = lri.check_provenance_guard(tmp)
            self.assertEqual(len(errs), 1)
            self.assertEqual(errs[0]["path"], "go/internal/ops/rogue.go")

    def test_credentials_and_crypto_catches_weak_rsa_and_storage_leak(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "web" / "src" / "js").mkdir(parents=True)
            (tmp / "deploy").mkdir(parents=True)
            (tmp / "web" / "src" / "js" / "bad.js").write_text(
                "localStorage.setItem('ssh_password', '1234');\n", encoding="utf-8"
            )
            (tmp / "deploy" / "weak.sh").write_text(
                "openssl req -newkey rsa:1024\n", encoding="utf-8"
            )
            errs = lri.check_credentials_and_crypto(tmp)
            msgs = "\n".join(e["message"] for e in errs)
            self.assertIn("localStorage/sessionStorage", msgs)
            self.assertIn("rsa:1024", msgs)

    def test_host_shell_systemd_invariants_rejects_port_80_and_missing_condition(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "deploy" / "systemd").mkdir(parents=True)
            (tmp / "deploy" / "Caddyfile.example").write_text(":80 {\n}\n", encoding="utf-8")
            (tmp / "deploy" / "systemd" / "sing-box.service").write_text("[Unit]\n[Service]\n", encoding="utf-8")
            errs = lri.check_host_shell_systemd_invariants(tmp)
            msgs = "\n".join(e["message"] for e in errs)
            self.assertIn(":80", msgs)
            self.assertIn("ConditionPathExists=!/var/lib/ownline/quota-paused", msgs)

    def test_ethical_redlines_rejects_timezone_and_locale_spoofing(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "go" / "internal" / "ops").mkdir(parents=True)
            (tmp / "web" / "src" / "js").mkdir(parents=True)
            (tmp / "go" / "internal" / "ops" / "tz.go").write_text('package ops\nconst cmd = "timedatectl set-timezone UTC"\n', encoding="utf-8")
            (tmp / "web" / "src" / "js" / "spoof.js").write_text(
                "Object.defineProperty(navigator, 'language', { value: 'en-US' });\n", encoding="utf-8"
            )
            errs = lri.check_ethical_redlines(tmp)
            paths = {e["path"] for e in errs}
            self.assertEqual(paths, {"go/internal/ops/tz.go", "web/src/js/spoof.js"})

    def test_function_size_guard_rejects_new_oversized_function(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "scripts").mkdir(parents=True)
            body = "\n".join("    x += 1" for _ in range(125))
            (tmp / "scripts" / "bloat.py").write_text(
                f"def huge_fn():\n    x = 0\n{body}\n    return x\n",
                encoding="utf-8",
            )
            errs = lri.check_function_size_guard(tmp)
            self.assertEqual(len(errs), 1)
            self.assertIn("huge_fn", errs[0]["message"])

    def test_i18n_key_parity_catches_missing_translation_and_orphan_html_key(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "web" / "src" / "js").mkdir(parents=True)
            (tmp / "web" / "src" / "html").mkdir(parents=True)
            (tmp / "web" / "src" / "js" / "01-i18n.js").write_text(
                '  var I18N = {\n'
                '    en: {\n'
                '      hello: "Hello",\n'
                '      only_en: "Only EN"\n'
                '    },\n'
                '    zh: {\n'
                '      hello: "你好"\n'
                '    }\n'
                '  };\n',
                encoding="utf-8",
            )
            (tmp / "web" / "src" / "html" / "01-test.html").write_text(
                '<span data-i18n="missing_key">x</span>\n',
                encoding="utf-8",
            )
            errs = lri.check_i18n_key_parity(tmp)
            msgs = "\n".join(e["message"] for e in errs)
            self.assertIn("only_en", msgs)
            self.assertIn("missing_key", msgs)

    def test_relay_logic_ssot_forbids_ad_hoc_landing_policy_duplication(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "go" / "internal" / "ops").mkdir(parents=True)
            (tmp / "go" / "internal" / "ops" / "helper.go").write_text(
                'package ops\nconst k = "landing_policy"\n',
                encoding="utf-8",
            )
            errs = lri.check_relay_logic_ssot(tmp)
            paths = {e["path"] for e in errs}
            self.assertEqual(paths, {"go/internal/ops/helper.go"})

    def test_go_import_scanner_handles_adversarial_syntax(self):
        from scripts import lint_go_invariants as lgi

        target = lgi.HTTPAPI_IMPORT_PATH
        cases = [
            ("same_line", f'package p; import "{target}"\n', [target]),
            ("block_comment_sep", f'package/*c*/p;import/*c*/"{target}"\n', [target]),
            ("escaped_path", 'package p\nimport "\\x67ithub.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"\n', [target]),
            ("utf8_bom", f'\ufeffpackage p\nimport "{target}"\n', [target]),
            ("raw_multiline_after_decl", f'package p\nvar s = `\nimport "{target}"\n`\n', []),
        ]
        for name, src, expected in cases:
            with self.subTest(name=name):
                self.assertEqual(lgi._extract_go_imports(src), expected)

    def test_ux_schema_rejects_bool_float_version_and_duplicate_keys(self):
        from scripts import sync_contracts as sc

        base = {
            "episodes": ["setup_server"],
            "outcomes": ["direct_hit"],
            "triggers": ["missing_host_guide"],
            "surfaces": ["dashboard"],
            "platforms": ["macos"],
            "friction_keys": ["retry"],
        }
        for bad_ver in (True, 1.0, "1", 2):
            with self.subTest(schema_version=bad_ver):
                data = dict(base, schema_version=bad_ver)
                self.assertTrue(sc._validate_ux_schema(data))
                with tempfile.TemporaryDirectory() as td:
                    tmp = Path(td)
                    (tmp / "contracts").mkdir()
                    (tmp / "contracts" / "ux-schema.json").write_text(json.dumps(data), encoding="utf-8")
                    errs = lri.check_event_registry_schema(tmp)
                    self.assertTrue(any("schema_version" in e["message"] for e in errs), errs)

        dup_json = '{"schema_version": 1, "schema_version": 1}'
        with self.assertRaises(ValueError):
            sc.load_json_strict(dup_json)
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "contracts").mkdir()
            (tmp / "contracts" / "ux-schema.json").write_text(dup_json, encoding="utf-8")
            errs = lri.check_event_registry_schema(tmp)
            self.assertTrue(any("duplicate JSON key" in e["message"] for e in errs), errs)

        bad_updated_at = dict(base, schema_version=1, updated_at=True)
        self.assertTrue(sc._validate_ux_schema(bad_updated_at))
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "contracts").mkdir()
            (tmp / "contracts" / "ux-schema.json").write_text(json.dumps(bad_updated_at), encoding="utf-8")
            errs = lri.check_event_registry_schema(tmp)
            self.assertTrue(any("updated_at" in e["message"] for e in errs), errs)

        missing_updated_at = dict(base, schema_version=1)
        self.assertTrue(sc._validate_ux_schema(missing_updated_at))
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "contracts").mkdir()
            (tmp / "contracts" / "ux-schema.json").write_text(json.dumps(missing_updated_at), encoding="utf-8")
            errs = lri.check_event_registry_schema(tmp)
            self.assertTrue(any("updated_at" in e["message"] for e in errs), errs)


if __name__ == "__main__":
    unittest.main()
