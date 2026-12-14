"""Offline contract checks for pure-Go host installer delivery & conflict verification."""
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
INSTALLER_GO = (ROOT / "go/internal/installer/installer.go").read_text(encoding="utf-8")
INSTALL_SH = (ROOT / "deploy/install.sh").read_text(encoding="utf-8")


class DeliveryCheckTests(unittest.TestCase):
    def test_go_delivery_probe_enforces_no_proxy_and_strict_tls(self):
        self.assertIn("func CheckDeliveryHTTPStatus(", INSTALLER_GO)
        self.assertIn("Proxy:                 nil,", INSTALLER_GO)
        self.assertNotIn("InsecureSkipVerify", INSTALLER_GO)

    def test_go_delivery_dns_and_conflict_checks_present(self):
        self.assertIn("func CheckDeliveryDNSMatches(", INSTALLER_GO)
        self.assertIn("func CheckInstallationConflict(", INSTALLER_GO)
        self.assertIn("nm.NodesPath()", INSTALLER_GO)
        self.assertIn("ss.SettingsPath()", INSTALLER_GO)

    def test_shell_launcher_is_thin_pure_go_trampoline(self):
        self.assertIn('exec "$OWNLINED_BIN" install --repo "$REPO" "$@"', INSTALL_SH)
        self.assertNotIn("python3", INSTALL_SH)
        self.assertLess(len(INSTALL_SH.splitlines()), 60)


if __name__ == "__main__":
    unittest.main()
