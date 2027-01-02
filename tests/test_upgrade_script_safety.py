"""Offline version SSOT and pure-Go upgrade entrypoint regression tests."""
from __future__ import annotations

import json
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class VersionSsotAndGoUpgradeTests(unittest.TestCase):
    def test_version_ssot_consistent_across_web_go_and_release(self):
        ver = (ROOT / "VERSION").read_text(encoding="utf-8").strip()
        self.assertRegex(ver, r"^v\d+\.\d+\.\d+$", "root VERSION must match vX.Y.Z")

        for rel in (
            "go/internal/contracts/embedded/version.json",
            "ui/apps/web/src/sdk/generated/version.json",
        ):
            payload = json.loads((ROOT / rel).read_text(encoding="utf-8"))
            self.assertEqual(payload.get("version"), ver, f"{rel} out of sync with VERSION")

        install_sh = (ROOT / "deploy/install.sh").read_text(encoding="utf-8")
        self.assertIn("# BEGIN SYNCED VERSION", install_sh)
        self.assertIn("# END SYNCED VERSION", install_sh)
        self.assertIn(f"OWNLINE_RELEASE_VERSION:-{ver}", install_sh)

        index_html = (ROOT / "web/index.html").read_text(encoding="utf-8")
        m_web = re.search(r'id="footer-version-tag"[^>]*>(v\d+\.\d+\.\d+)<', index_html)
        self.assertIsNotNone(m_web, "web/index.html missing footer-version-tag")
        self.assertEqual(m_web.group(1), ver, "web/index.html version out of sync with VERSION")

        for rel in (
            "go/cmd/ownlined/main.go",
            "go/cmd/ownline/main.go",
            "go/cmd/ownline-setup/main.go",
            "go/internal/httpapi/server.go",
            "go/internal/localsetup/server.go",
            "go/internal/sshkit/installer.go",
            "go/internal/nodeagent/agent_test.go",
        ):
            txt = (ROOT / rel).read_text(encoding="utf-8")
            self.assertIn("contracts.Version", txt, f"{rel} must reference contracts.Version")
            self.assertIsNone(
                re.search(r'(?:Version|ver)\s*:?=\s*"v\d+\.\d+\.\d+"', txt),
                f"{rel} contains hardcoded Go version literal",
            )

        build_py = (ROOT / "scripts/build_go_installer.py").read_text(encoding="utf-8")
        self.assertIn('ROOT / "VERSION"', build_py)
        self.assertIsNone(re.search(r'or\s+"v\d+\.\d+\.\d+"', build_py))

        release_yml = (ROOT / ".github/workflows/release.yml").read_text(encoding="utf-8")
        self.assertIn('GITHUB_REF_NAME:-$(cat VERSION)', release_yml)
        self.assertIsNone(re.search(r'GITHUB_REF_NAME:-v\d+\.\d+\.\d+', release_yml))

    def test_upgrade_script_and_admin_service_are_pure_go(self):
        upgrade_sh = (ROOT / "deploy/upgrade.sh").read_text(encoding="utf-8")
        self.assertIn("/opt/web/ownlined upgrade --prepare", upgrade_sh)
        self.assertNotIn("python3", upgrade_sh)
        self.assertNotIn("release.py", upgrade_sh)

        admin_svc = (ROOT / "deploy/systemd/admin.service").read_text(encoding="utf-8")
        self.assertIn("ExecStart=/opt/web/ownlined --listen 127.0.0.1:8099 --data-dir /opt/web-data", admin_svc)
        self.assertNotIn("python3", admin_svc)
        self.assertNotIn("admin.py", admin_svc)


if __name__ == "__main__":
    unittest.main()
