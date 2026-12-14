import contextlib
import io
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile
import unittest
import urllib.parse
from types import SimpleNamespace
from unittest.mock import patch

import ownline

ROOT = Path(__file__).resolve().parents[1]
EMOJI_RE = re.compile(r"[\U0001F300-\U0001FAFF\u2600-\u27BF]")


class OnboardingSsotAndBackwardCompatTests(unittest.TestCase):
    def test_onboarding_json_ssot_valid_urls_dates_and_injected_fragments(self):
        data = json.loads((ROOT / "web/src/data/onboarding.json").read_text(encoding="utf-8"))
        self.assertRegex(data["checked_at"], r"^\d{4}-\d{2}-\d{2}$")

        urls = [item["url"] for item in data["vps_options"]]
        urls += [item["url"] for item in data["clients"]]
        urls.append(data["webshare_isp"]["url"])
        urls.append(data["ios_apple_id"]["shared_url"])
        urls.append(data["custom_domain"]["url"])
        bad_query_keys = {"ref", "aff", "affiliate", "invite", "code", "via", "r"}
        for url in urls:
            parsed = urllib.parse.urlsplit(url)
            self.assertEqual(parsed.scheme, "https", url)
            self.assertTrue(parsed.netloc, url)
            qs = urllib.parse.parse_qs(parsed.query)
            self.assertFalse(bad_query_keys & {k.lower() for k in qs}, f"referral param in {url}")

        for item in data["vps_options"]:
            self.assertRegex(item["checked_at"], r"^\d{4}-\d{2}-\d{2}$")

        setup_html = (ROOT / "web/local-setup.html").read_text(encoding="utf-8")
        vault_html = (ROOT / "web/local-vault.html").read_text(encoding="utf-8")
        panel_html = (ROOT / "web/index.html").read_text(encoding="utf-8")

        self.assertIn('id="no-server-guide"', setup_html)
        self.assertIn("Oracle Cloud Always Free", setup_html)
        self.assertIn("腾讯云", setup_html)
        self.assertNotIn("server-buying-guide.md", setup_html)

        self.assertIn('id="vault-webshare-guide"', vault_html)
        self.assertIn("Static Residential", vault_html)
        self.assertIn("ip:port:user:pass", vault_html)

        self.assertIn('id="panel-onboarding-guide"', panel_html)
        self.assertIn("Spaceship", panel_html)
        self.assertNotIn("server-buying-guide.md", panel_html)
        self.assertIn("只在 App Store 里登录，千万不要在手机「设置」最上方登录", panel_html)
        self.assertIn("下载完成后立即退出该账号", panel_html)

        setup_js = (ROOT / "web/src/js/local-setup.js").read_text(encoding="utf-8")
        self.assertIsNone(re.search(r"product\s*=\s*['\"]cvm['\"]", setup_js))

    def test_backward_compat_links_archived_legacy_and_zero_plaintext_prompts(self):
        readme = (ROOT / "README.md").read_text(encoding="utf-8")
        self.assertIn('id="ai-assisted-setup"', readme)

        self.assertFalse((ROOT / "docs/小白10分钟自建专属节点指南.md").exists())
        self.assertFalse((ROOT / "deploy/restore_master.sh").exists())
        self.assertFalse((ROOT / "archive").exists())

        for rel in (
            "README.md",
            "web/src/data/onboarding.json",
            "skills/ownline-local/SKILL.md",
            "web/local-setup.html",
            "web/index.html",
        ):
            p = ROOT / rel
            if not p.is_file():
                continue
            content = p.read_text(encoding="utf-8")
            self.assertNotIn("[IP:端口:密码]", content, rel)
            self.assertNotIn("填入新服务器 IP、密码、密钥", content, rel)

        for rel in (
            "web/src/data/onboarding.json",
            "ownline.py",
            "server/change_domain.sh",
            "web/local-setup.html",
            "web/local-vault.html",
        ):
            content = (ROOT / rel).read_text(encoding="utf-8")
            self.assertIsNone(EMOJI_RE.search(content), f"unexpected emoji in {rel}")


class ColdStartAndCliDefaultsTests(unittest.TestCase):
    def test_ownline_shim_prefers_prebuilt_go_binary_then_go_run_vendor(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            bin_name = "ownline.exe" if os.name == "nt" else "ownline"
            prebuilt = tmp_path / "go" / "bin" / bin_name
            prebuilt.parent.mkdir(parents=True, exist_ok=True)
            prebuilt.write_text("", encoding="utf-8")

            cmd, cwd = ownline.resolve_go_command(["doctor", "--json"], root=tmp_path, which_fn=lambda _: None)
            self.assertEqual(cmd, [str(prebuilt), "doctor", "--json"])
            self.assertEqual(cwd, tmp_path)

            prebuilt.unlink()
            (tmp_path / "go" / "vendor").mkdir(parents=True, exist_ok=True)
            cmd2, cwd2 = ownline.resolve_go_command(["doctor", "--json"], root=tmp_path, which_fn=lambda name: "/usr/local/bin/go" if name == "go" else None)
            self.assertEqual(cmd2, ["/usr/local/bin/go", "run", "-mod=vendor", "./cmd/ownline", "doctor", "--json"])
            self.assertEqual(cwd2, tmp_path / "go")

            cmd3, _ = ownline.resolve_go_command(["doctor", "--json"], root=tmp_path, which_fn=lambda _: None)
            self.assertIsNone(cmd3)

    def test_go_cli_tencent_instances_defaults_to_all_products(self):
        src = (ROOT / "go" / "cmd" / "ownline" / "main.go").read_text(encoding="utf-8")
        self.assertIn("tencent-instances", src)
        self.assertIn("/api/tencent/instances", src)


class BypassScriptsHardeningTests(unittest.TestCase):
    def test_change_domain_and_rotate_static_contracts(self):
        cd_text = (ROOT / "server/change_domain.sh").read_text(encoding="utf-8")
        rot_text = (ROOT / "server/rotate.sh").read_text(encoding="utf-8")
        self.assertIn("chmod 640", cd_text)
        self.assertNotIn("chmod 644", cd_text)
        self.assertNotIn("redir https://", cd_text)
        self.assertIn("AtomicJsonStore.update", cd_text)
        self.assertIn("AtomicJsonStore.update", rot_text)

    @unittest.skipIf(os.name == "nt", "POSIX shell scripts run on Linux target servers")
    def test_change_domain_and_rotate_offline_preserve_permissions_and_lock(self):
        with tempfile.TemporaryDirectory() as tmp:
            tmp_path = Path(tmp)
            mock_bin = tmp_path / "bin"
            mock_bin.mkdir()
            for name, script in (
                ("id", "#!/bin/sh\necho 0\n"),
                ("getent", "#!/bin/sh\nexit 1\n"),
                ("caddy", "#!/bin/sh\nexit 0\n"),
                ("systemctl", "#!/bin/sh\nexit 0\n"),
                ("qrencode", "#!/bin/sh\ntouch \"$2\" 2>/dev/null || true\n"),
                ("openssl", "#!/bin/sh\nprintf '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\\n'\n"),
            ):
                p = mock_bin / name
                p.write_text(script, encoding="utf-8")
                p.chmod(0o755)

            settings = tmp_path / "settings.json"
            settings.write_text(json.dumps({"domain": "old.example.com", "sub_token": "a" * 64, "sub_port": 8443}), encoding="utf-8")
            settings.chmod(0o600)

            caddyfile = tmp_path / "Caddyfile"
            caddyfile.write_text("https://old.example.com:8443 {\n  import app\n}\n", encoding="utf-8")
            caddyfile.chmod(0o640)

            env = dict(
                os.environ,
                PATH=f"{mock_bin}:{os.environ.get('PATH', '')}",
                LADDER_SETTINGS=str(settings),
                LADDER_CADDYFILE=str(caddyfile),
                LADDER_QR_OUT=str(tmp_path / "qr.png"),
            )

            res_cd = subprocess.run(
                ["bash", str(ROOT / "server/change_domain.sh"), "new.example.com", "--skip-dns-check"],
                env=env,
                capture_output=True,
                text=True,
                check=True,
            )
            self.assertIn("new.example.com", res_cd.stdout)
            self.assertIn("https://new.example.com:8443 {", caddyfile.read_text(encoding="utf-8"))
            self.assertEqual(stat.S_IMODE(caddyfile.stat().st_mode), 0o640)
            self.assertEqual(stat.S_IMODE(settings.stat().st_mode), 0o600)
            self.assertEqual(json.loads(settings.read_text(encoding="utf-8"))["domain"], "new.example.com")
            self.assertTrue((tmp_path / "settings.json.lock").exists())
            self.assertTrue(any(p.name.startswith("Caddyfile.bak-") for p in tmp_path.iterdir()))

            subprocess.run(
                ["bash", str(ROOT / "server/rotate.sh")],
                env=env,
                capture_output=True,
                text=True,
                check=True,
            )
            rotated = json.loads(settings.read_text(encoding="utf-8"))
            self.assertEqual(rotated["sub_token"], "0123456789abcdef" * 4)
            self.assertEqual(stat.S_IMODE(settings.stat().st_mode), 0o600)

    def test_release_bundle_and_ci_hygiene_contracts(self):
        ci_text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        rel_text = (ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")

        self.assertIn("macos-latest", ci_text)
        self.assertIn("macos-15-intel", ci_text)
        self.assertIn("windows-latest", ci_text)
        self.assertIn("macos-15-intel", rel_text)
        self.assertNotIn("macos-13", ci_text)
        self.assertNotIn("macos-13", rel_text)
        self.assertIn("hypothesis==", ci_text)
        self.assertNotIn("@v4", ci_text)
        self.assertNotIn("@v5", ci_text)
        self.assertNotIn("node-version: \"20\"", ci_text)

        self.assertNotIn("\n              scripts ", rel_text)
        self.assertNotIn("scripts/ops/同步源代码.sh", rel_text)
        self.assertNotIn("scripts/verify_real_binaries.py", rel_text)
        self.assertIn("scripts/drift.py", rel_text)
        self.assertIn("scripts/ops/cf_origin_lock.sh", rel_text)

        for dead_rel in (
            "scripts/decide_next_step.py",
            "scripts/evaluate_user_segmentation.py",
            "scripts/predict_journey.py",
            "scripts/predict_risks.py",
            "server/nodekit/jev.py",
            "server/nodekit/jev_tests.py",
            "docs/plans/2026-11-23-onboarding-resource-integration.md",
        ):
            self.assertFalse((ROOT / dead_rel).exists(), f"dead file still exists: {dead_rel}")

    def test_installer_arch_normalization_covers_arm64_and_intel_x64(self):
        from scripts import build_go_installer

        self.assertEqual(build_go_installer._normalize_installer_arch("arm64"), "arm64")
        self.assertEqual(build_go_installer._normalize_installer_arch("aarch64"), "arm64")
        self.assertEqual(build_go_installer._normalize_installer_arch("x86_64"), "x64")
        self.assertEqual(build_go_installer._normalize_installer_arch("AMD64"), "x64")


if __name__ == "__main__":
    unittest.main()
