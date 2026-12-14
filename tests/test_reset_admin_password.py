"""Offline regression checks for pure-Go installer initial password marker and Caddyfile template."""
from pathlib import Path
import unittest

ROOT = Path(__file__).resolve().parents[1]


class ResetConfigTemplateTests(unittest.TestCase):
    def test_install_persists_marker_before_atomic_config_publish(self):
        src = (ROOT / "go/internal/installer/installer.go").read_text(encoding="utf-8")
        marker = src.index('filepath.Join(dataDir, ".initial-password-required")')
        render = src.index("httpapi.RenderCanonicalCaddyfile(", marker)
        validate = src.index('"validate", "--config", tmpPath', render)
        publish = src.index("os.Rename(tmpPath, caddyPath)", validate)
        self.assertLess(marker, render)
        self.assertLess(render, validate)
        self.assertLess(validate, publish)

    def test_install_caddyfile_template_enforces_stealth_and_dual_prefix(self):
        caddy_go = (ROOT / "go/internal/httpapi/caddy.go").read_text(encoding="utf-8")
        body = caddy_go.split("func RenderCanonicalCaddyfile(", 1)[1]
        self.assertIn("handle_errors {", body)
        self.assertIn("header -Server", body)
        self.assertIn("handle_path /api/*", body)
        self.assertNotIn(":80 {", body)


if __name__ == "__main__":
    unittest.main()
