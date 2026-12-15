"""Offline version SSOT and pure-Go upgrade entrypoint regression tests."""
from __future__ import annotations

import json
import re
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class VersionSsotAndGoUpgradeTests(unittest.TestCase):
    def test_version_ssot_consistent_across_web_go_desktop_and_release(self):
        index_html = (ROOT / "web/index.html").read_text(encoding="utf-8")
        m_web = re.search(r'id="footer-version-tag"[^>]*>(v\d+\.\d+\.\d+)<', index_html)
        self.assertIsNotNone(m_web, "web/index.html missing footer-version-tag")
        ver = m_web.group(1)
        modals_ts = (ROOT / "ui/apps/web/src/dashboard/Modals.tsx").read_text(encoding="utf-8")
        self.assertIn(f'"{ver}"', modals_ts)

        expectations = (
            ("go/cmd/ownlined/main.go", f'const Version = "{ver}"'),
            ("go/cmd/ownline/main.go", f'const Version = "{ver}"'),
            ("go/cmd/ownline-setup/main.go", f'const Version = "{ver}"'),
            ("go/cmd/ownline-desktop/main.go", f'const Version = "{ver}"'),
            ("go/internal/httpapi/server.go", f'CurrentVersion = "{ver}"'),
            ("go/internal/localsetup/server.go", f'ver = "{ver}"'),
            ("go/internal/sshkit/installer.go", f'ver = "{ver}"'),
            ("go/pkg/desktopapp/app.go", f'const Version = "{ver}"'),
            ("deploy/install.sh", f'OWNLINE_RELEASE_VERSION:-{ver}'),
            ("scripts/build_go_installer.py", f'or "{ver}"'),
            (".github/workflows/release.yml", f'GITHUB_REF_NAME:-{ver}'),
        )
        for rel, needle in expectations:
            txt = (ROOT / rel).read_text(encoding="utf-8")
            self.assertIn(needle, txt, f"{rel} version out of sync with {ver}")

        wails_cfg = json.loads((ROOT / "desktop/wails.json").read_text(encoding="utf-8"))
        self.assertEqual(f"v{wails_cfg['info']['productVersion']}", ver)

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
