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

ROOT = Path(__file__).resolve().parents[1]
EMOJI_RE = re.compile(r"[\U0001F300-\U0001FAFF\u2600-\u27BF]")


class OnboardingSsotAndBackwardCompatTests(unittest.TestCase):
    def test_onboarding_json_ssot_valid_urls_dates_and_injected_fragments(self):
        data = json.loads((ROOT / "contracts/onboarding.json").read_text(encoding="utf-8"))
        self.assertRegex(data["checked_at"], r"^\d{4}-\d{2}-\d{2}$")

        urls = [item["url"] for item in data["vps_options"]]
        urls += [item["url"] for item in data["clients"]]
        urls.append(data["webshare_isp"]["url"])
        urls.append(data["webshare_isp"]["purity_check_url"])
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
        self.assertIn("$13", vault_html)
        self.assertIn("250 GB", vault_html)
        self.assertIn("AS20012", vault_html)
        self.assertIn("5%", vault_html)
        self.assertIn("https://ippure.com/", vault_html)
        self.assertIn("ip:port:user:pass", vault_html)

        self.assertIn('id="panel-onboarding-guide"', panel_html)
        self.assertIn("Spaceship", panel_html)
        self.assertNotIn("server-buying-guide.md", panel_html)
        self.assertIn("只在 App Store 里登录，千万不要在手机「设置」最上方登录", panel_html)
        self.assertIn("下载完成后立即退出该账号", panel_html)

        setup_js = (ROOT / "ui/apps/web/src/pages/LocalSetupApp.tsx").read_text(encoding="utf-8")
        self.assertIsNone(re.search(r"product\s*=\s*['\"]cvm['\"]", setup_js))

    def test_backward_compat_links_archived_legacy_and_zero_plaintext_prompts(self):
        readme = (ROOT / "README.md").read_text(encoding="utf-8")
        self.assertIn('id="ai-assisted-setup"', readme)

        self.assertFalse((ROOT / "docs/小白10分钟自建专属节点指南.md").exists())
        self.assertFalse((ROOT / "deploy/restore_master.sh").exists())
        self.assertFalse((ROOT / "archive").exists())

        for rel in (
            "README.md",
            "contracts/onboarding.json",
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
            "contracts/onboarding.json",
            "web/local-setup.html",
            "web/local-vault.html",
        ):
            content = (ROOT / rel).read_text(encoding="utf-8")
            self.assertIsNone(EMOJI_RE.search(content), f"unexpected emoji in {rel}")


class ColdStartAndCliDefaultsTests(unittest.TestCase):
    def test_go_cli_tencent_instances_defaults_to_all_products(self):
        src = (ROOT / "go" / "internal" / "ownlinecli" / "cli.go").read_text(encoding="utf-8")
        self.assertIn("tencent-instances", src)
        self.assertIn("/api/tencent/instances", src)


class ReleaseAndCiHygieneTests(unittest.TestCase):
    def test_release_bundle_and_ci_hygiene_contracts(self):
        ci_text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        rel_text = (ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")

        self.assertIn("macos-latest", ci_text)
        self.assertIn("macos-15-intel", ci_text)
        self.assertIn("windows-latest", ci_text)
        self.assertNotIn("macos-13", ci_text)
        self.assertNotIn("macos-13", rel_text)
        self.assertNotIn("requirements.lock", ci_text)
        self.assertNotIn("requirements.lock", rel_text)
        self.assertNotIn("actions/checkout@v4", ci_text)
        self.assertNotIn("actions/setup-python@v4", ci_text)
        self.assertNotIn("actions/setup-node@v4", ci_text)
        self.assertNotIn("actions/setup-go@v5", ci_text)
        self.assertNotIn("node-version: \"20\"", ci_text)

        # Minimal 6-asset product release contract (zero excess entities)
        for asset in (
            "OwnLine-Setup-macOS.zip",
            "OwnLine-Setup-Windows.exe",
            "OwnLine-Setup-Linux",
            "ownlined-linux-amd64",
            "ownlined-linux-arm64",
            "SHA256SUMS.txt",
        ):
            self.assertIn(asset, rel_text)
        self.assertNotIn("vpn-ownline-", rel_text)
        self.assertNotIn("scripts/ops/同步源代码.sh", rel_text)
        self.assertNotIn("scripts/verify_real_binaries.py", rel_text)

        for dead_rel in (
            "scripts/decide_next_step.py",
            "scripts/evaluate_user_segmentation.py",
            "scripts/predict_journey.py",
            "scripts/predict_risks.py",
            "server",
            "deploy/release.py",
            "requirements.lock",
            "requirements.in",
            "ownline.py",
            "启动安装.command",
            "启动安装.bat",
            "deploy/windows_sni.ps1",
            "web/assets/icons/preview.html",
            "docs/plans/2026-11-23-onboarding-resource-integration.md",
        ):
            self.assertFalse((ROOT / dead_rel).exists(), f"dead path still exists: {dead_rel}")

    def test_installer_arch_normalization_covers_arm64_and_intel_x64(self):
        from scripts import build_go_installer

        self.assertEqual(build_go_installer._normalize_installer_arch("arm64"), "arm64")
        self.assertEqual(build_go_installer._normalize_installer_arch("aarch64"), "arm64")
        self.assertEqual(build_go_installer._normalize_installer_arch("x86_64"), "x64")
        self.assertEqual(build_go_installer._normalize_installer_arch("AMD64"), "x64")

    def test_ci_flakiness_and_concurrency_guards(self):
        ci_text = (ROOT / ".github/workflows/ci.yml").read_text(encoding="utf-8")
        rel_text = (ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")
        vitest_cfg = (ROOT / "ui/vitest.config.ts").read_text(encoding="utf-8")
        vitest_setup = (ROOT / "ui/vitest.setup.ts").read_text(encoding="utf-8")
        test_sh = (ROOT / "scripts/test.sh").read_text(encoding="utf-8")

        self.assertIn("concurrency:", ci_text)
        self.assertIn("cancel-in-progress:", ci_text)
        self.assertIn("os: [macos-latest, windows-latest, ubuntu-24.04]", ci_text)
        self.assertIn("macos-15-intel", ci_text)
        self.assertIn("if: github.event_name != 'pull_request'", ci_text)

        self.assertGreater(ci_text.count("actions/setup-go@v6"), 0)
        self.assertEqual(ci_text.count("cache: false"), ci_text.count("actions/setup-go@v6"))
        self.assertGreater(rel_text.count("actions/setup-go@v6"), 0)
        self.assertEqual(rel_text.count("cache: false"), rel_text.count("actions/setup-go@v6"))

        self.assertIn("./vitest.setup.ts", vitest_cfg)
        self.assertIn("testTimeout: 15000", vitest_cfg)
        self.assertIn("configure({ asyncUtilTimeout: 5000 })", vitest_setup)

        self.assertIn("--maxWorkers=", test_sh)
        self.assertIn("-p=", test_sh)


if __name__ == "__main__":
    unittest.main()
