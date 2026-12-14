"""Offline uninstallation contract checks for deploy/install.sh -> ownlined uninstall."""
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]


class SafeUninstallShellContractTests(unittest.TestCase):
    def test_install_sh_delegates_uninstall_exclusively_to_go_ownlined(self):
        script = (ROOT / "deploy/install.sh").read_text(encoding="utf-8")
        self.assertIn('"$UNINSTALL_BIN" uninstall', script)
        self.assertIn("/opt/web/ownlined", script)
        self.assertNotIn("python3", script)
        self.assertNotIn("maintenance.py", script)


if __name__ == "__main__":
    unittest.main()
