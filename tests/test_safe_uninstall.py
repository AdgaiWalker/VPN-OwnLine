"""Offline uninstallation contract checks for deploy/install.sh -> ownlined install --uninstall."""
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]


class SafeUninstallShellContractTests(unittest.TestCase):
    def test_install_sh_delegates_uninstall_exclusively_to_go_ownlined(self):
        script = (ROOT / "deploy/install.sh").read_text(encoding="utf-8")
        self.assertIn('IS_UNINSTALL=1', script)
        self.assertIn("/opt/web/ownlined", script)
        self.assertIn('exec "$OWNLINED_BIN" install --repo "$REPO" "$@"', script)
        self.assertNotIn("python3", script)
        self.assertNotIn("maintenance.py", script)

        installer_go = (ROOT / "go/internal/installer/installer.go").read_text(encoding="utf-8")
        self.assertIn("upgrader.Uninstall(", installer_go)


if __name__ == "__main__":
    unittest.main()
