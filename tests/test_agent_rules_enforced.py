"""Tests enforcing mechanically checkable agent rules and repository invariants."""

import contextlib
import io
import json
import os
import shutil
import stat
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import MagicMock, patch

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "server"))

import admin  # noqa: E402
from nodekit.store import AtomicJsonStore  # noqa: E402
from scripts import lint_repo_invariants as lri  # noqa: E402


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
            (tmp / "server").mkdir(parents=True)
            (tmp / "AGENTS.md").write_text("# Rules\nNo emoji \U0001f680\n", encoding="utf-8")
            (tmp / "web" / "src" / "js" / "app.js").write_text("const x = '\U0001f525';\n", encoding="utf-8")
            (tmp / "server" / "mod.py").write_text("MSG = 'ok \u2705'\n", encoding="utf-8")
            errs = lri.check_zero_emojis(tmp)
            paths = {e["path"] for e in errs}
            self.assertEqual(paths, {"AGENTS.md", "web/src/js/app.js", "server/mod.py"})

    def test_single_docs_root_rejects_stray_markdown(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "AGENTS.md").write_text("# Rules\n", encoding="utf-8")
            (tmp / "docs").mkdir()
            (tmp / "docs" / "adr.md").write_text("# ADR\n", encoding="utf-8")
            (tmp / "server").mkdir()
            (tmp / "server" / "notes.md").write_text("# Stray\n", encoding="utf-8")
            (tmp / ".gitignore").write_text(".ops-private/\n.backups-private/\n", encoding="utf-8")
            errs = lri.check_single_docs_root(tmp)
            self.assertEqual(len(errs), 1)
            self.assertEqual(errs[0]["path"], "server/notes.md")

    def test_dual_http_prefix_parity_catches_unhandled_api_call(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "server" / "nodekit").mkdir(parents=True)
            (tmp / "go" / "internal" / "localsetup").mkdir(parents=True)
            (tmp / "web" / "src" / "js").mkdir(parents=True)
            shutil.copy2(ROOT / "server" / "nodekit" / "http_utils.py", tmp / "server" / "nodekit" / "http_utils.py")
            shutil.copy2(ROOT / "server" / "admin.py", tmp / "server" / "admin.py")
            shutil.copy2(ROOT / "go" / "internal" / "localsetup" / "server.go", tmp / "go" / "internal" / "localsetup" / "server.go")
            (tmp / "web" / "src" / "js" / "99-rogue.js").write_text(
                "fetch('/api/nonexistent_endpoint');\n", encoding="utf-8"
            )
            errs = lri.check_dual_http_prefix_parity(tmp)
            self.assertTrue(any("/api/nonexistent_endpoint" in e["message"] for e in errs), errs)

    def test_control_plane_single_writer_and_atomic_store_0600(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "server" / "nodekit").mkdir(parents=True)
            (tmp / "server" / "rogue.py").write_text(
                "def bad_write():\n"
                "    p = '/opt/web-data/nodes.json'\n"
                "    with open(p, 'w') as f:\n"
                "        f.write('[]')\n"
                "def bad_settings():\n"
                "    with open('/opt/web-data/settings.json', 'w') as f:\n"
                "        f.write('{}')\n",
                encoding="utf-8",
            )
            errs = lri.check_control_plane_single_writer(tmp)
            msgs = "\n".join(e["message"] for e in errs)
            self.assertIn("nodes.json", msgs)
            self.assertIn("settings.json", msgs)

            if os.name == "posix":
                settings_p = tmp / "settings.json"
                AtomicJsonStore.dump(settings_p, {"sub_token": "abc"})
                self.assertEqual(stat.S_IMODE(settings_p.stat().st_mode), 0o600)
                AtomicJsonStore.update(settings_p, lambda d: {**d, "domain": "v.example.com"})
                self.assertEqual(stat.S_IMODE(settings_p.stat().st_mode), 0o600)

    def test_provenance_guard_catches_unverified_restart(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "server" / "nodekit").mkdir(parents=True)
            (tmp / "server" / "nodekit" / "rogue_ops.py").write_text(
                "import subprocess\n"
                "def kick():\n"
                "    subprocess.run(['systemctl', 'restart', 'sing-box'])\n",
                encoding="utf-8",
            )
            errs = lri.check_provenance_guard(tmp)
            self.assertEqual(len(errs), 1)
            self.assertEqual(errs[0]["path"], "server/nodekit/rogue_ops.py")

    def test_credentials_and_crypto_catches_weak_rsa_and_storage_leak(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "web" / "src" / "js").mkdir(parents=True)
            (tmp / "server").mkdir(parents=True)
            (tmp / "web" / "src" / "js" / "bad.js").write_text(
                "localStorage.setItem('ssh_password', '1234');\n", encoding="utf-8"
            )
            (tmp / "server" / "weak.py").write_text(
                "CMD = ['openssl', 'req', '-newkey', 'rsa:1024']\n", encoding="utf-8"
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
            (tmp / "server").mkdir(parents=True)
            (tmp / "web" / "src" / "js").mkdir(parents=True)
            (tmp / "server" / "tz.py").write_text("CMD = 'timedatectl set-timezone UTC'\n", encoding="utf-8")
            (tmp / "web" / "src" / "js" / "spoof.js").write_text(
                "Object.defineProperty(navigator, 'language', { value: 'en-US' });\n", encoding="utf-8"
            )
            errs = lri.check_ethical_redlines(tmp)
            paths = {e["path"] for e in errs}
            self.assertEqual(paths, {"server/tz.py", "web/src/js/spoof.js"})

    def test_delnode_requires_explicit_cleanup_confirmation(self):
        with tempfile.TemporaryDirectory() as td:
            nodes_path = Path(td) / "nodes.json"
            AtomicJsonStore.dump(nodes_path, [{"name": "JP01", "host": "198.51.100.1", "port": 443, "enabled": True}])

            from nodekit.node_manager import FileNodeStore, NodeManager

            mgr = NodeManager(store=FileNodeStore(nodes_path))
            captured = {}
            handler = MagicMock()
            handler._json = lambda status, data: captured.update(status=status, data=data)
            handler.path = "/api/delnode"
            raw = json.dumps({"name": "JP01"}).encode("utf-8")
            handler.headers = {
                "Content-Length": str(len(raw)),
                "Content-Type": "application/json",
                "Host": "127.0.0.1:8099",
                "Origin": "http://127.0.0.1:8099",
            }
            handler.client_address = ("127.0.0.1", 54321)
            handler.rfile = MagicMock()
            handler.rfile.read = lambda n: raw

            with patch.object(admin, "DATA", td), patch.object(admin, "NODES", str(nodes_path)), patch.object(
                admin, "node_manager", mgr
            ), patch.object(admin, "INITIAL_PASSWORD_MARKER", Path(td) / ".missing"):
                admin.H.do_POST(handler)

            self.assertEqual(captured["status"], 200)
            self.assertTrue(captured["data"]["cleanup_pending"])
            self.assertEqual(len(mgr.list_nodes()), 1)

    def test_function_size_guard_rejects_new_oversized_function(self):
        with tempfile.TemporaryDirectory() as td:
            tmp = Path(td)
            (tmp / "server" / "nodekit").mkdir(parents=True)
            body = "\n".join("    x += 1" for _ in range(125))
            (tmp / "server" / "nodekit" / "bloat.py").write_text(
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
            (tmp / "server" / "nodekit").mkdir(parents=True)
            (tmp / "server" / "admin.py").write_text(
                "a = n.get('landing_policy')\nb = n.get('landing_policy')\nc = n.get('landing_policy')\n",
                encoding="utf-8",
            )
            (tmp / "server" / "nodekit" / "helper.py").write_text(
                "x = node.get('landing_policy')\n",
                encoding="utf-8",
            )
            errs = lri.check_relay_logic_ssot(tmp)
            paths = {e["path"] for e in errs}
            self.assertEqual(paths, {"server/admin.py", "server/nodekit/helper.py"})


if __name__ == "__main__":
    unittest.main()
