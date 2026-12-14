"""Offline regression checks for deploy/install.sh initial password marker and Caddyfile template."""
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]


class ResetConfigTemplateTests(unittest.TestCase):
    def test_install_persists_marker_before_atomic_config_publish(self):
        script = (ROOT / "deploy/install.sh").read_text(encoding="utf-8")
        guard = script.index("if [ -f /etc/caddy/Caddyfile ] &&")
        marker = script.index("ownlined init --touch-initial-pw", guard)
        gate = script.index('cat > "$CADDY_STAGED" << CADDYEOF', marker)
        publish = script.index('mv -f "$CADDY_STAGED" /etc/caddy/Caddyfile', gate)
        self.assertLess(guard, marker)
        self.assertLess(marker, gate)
        self.assertLess(gate, publish)

    def test_install_caddyfile_template_enforces_stealth_and_dual_prefix(self):
        script = (ROOT / "deploy/install.sh").read_text(encoding="utf-8")
        body = script.split('cat > "$CADDY_STAGED" << CADDYEOF\n', 1)[1].split("\nCADDYEOF", 1)[0]
        self.assertIn("handle_errors {", body)
        self.assertIn("header -Server", body)
        self.assertIn("handle_path /api/*", body)
        self.assertNotIn(":80 {", body)


if __name__ == "__main__":
    unittest.main()
