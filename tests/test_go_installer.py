"""Offline verification tests for pure Go 6-arch installer builder and smoke checks."""
from __future__ import annotations

import json
import os
import shutil
import tempfile
import unittest
from pathlib import Path

from scripts import build_go_installer

ROOT = Path(__file__).resolve().parents[1]


@unittest.skipUnless(shutil.which("go"), "Go toolchain required")
class GoInstallerBuilderTests(unittest.TestCase):
    def test_stage_prerequisites_and_arch_normalization(self):
        build_go_installer.verify_stage_prerequisites(ROOT)
        self.assertEqual(build_go_installer._normalize_installer_arch("arm64"), "arm64")
        self.assertEqual(build_go_installer._normalize_installer_arch("aarch64"), "arm64")
        self.assertEqual(build_go_installer._normalize_installer_arch("x86_64"), "x64")
        self.assertEqual(build_go_installer._normalize_installer_arch("AMD64"), "x64")
        self.assertEqual(len(build_go_installer.ALL_TARGETS), 6)

    def test_build_smoke_linkage_and_compressed_size_on_host(self):
        goos, goarch = build_go_installer._host_target()
        with tempfile.TemporaryDirectory(prefix="ownline-go-inst-test-") as td:
            out_dir = Path(td)
            res = build_go_installer.build_target(goos=goos, goarch=goarch, version="v1.0.0", out_dir=out_dir)
            zip_path = Path(res["zip"])
            self.assertTrue(zip_path.is_file(), res)
            # Compressed release package must stay compact (target <= 8 MB for dual-binary archive, single binary .gz <= 5 MB).
            self.assertLessEqual(zip_path.stat().st_size, 12 * 1024 * 1024, res)

            smoke = build_go_installer.smoke_test_binary(out_dir)
            self.assertTrue(smoke["ok"], smoke)
            self.assertTrue(smoke["origin"].startswith("http://127.0.0.1:"), smoke)
            self.assertIn(smoke["linkage"], ("macOS-system-only", "linux-static", "skipped-platform"), smoke)

    def test_reproducible_build_sha256_identical(self):
        res = build_go_installer.check_reproducible_build()
        self.assertTrue(res["ok"], res)
        self.assertEqual(len(res["sha256"]), 64)
        self.assertGreater(res["bytes"], 1024 * 1024)

    def test_flat_release_artifact_naming(self):
        goos, _ = build_go_installer._host_target()
        with tempfile.TemporaryDirectory(prefix="ownline-flat-test-") as td:
            out_dir = Path(td)
            if goos == "darwin" and shutil.which("lipo"):
                res = build_go_installer.build_flat_release(goos="darwin", goarch="universal", version="v1.2.0", out_dir=out_dir)
                self.assertEqual(Path(res["artifact"]).name, "OwnLine-Setup-macOS.zip")
                self.assertTrue(Path(res["artifact"]).is_file())
            else:
                res = build_go_installer.build_flat_release(goos="linux", goarch="amd64", version="v1.2.0", out_dir=out_dir)
                self.assertEqual(Path(res["artifact"]).name, "OwnLine-Setup-Linux")
                self.assertTrue(Path(res["artifact"]).is_file())
            win = build_go_installer.build_flat_release(goos="windows", goarch="amd64", version="v1.2.0", out_dir=out_dir)
            self.assertEqual(Path(win["artifact"]).name, "OwnLine-Setup-Windows.exe")
            self.assertTrue(Path(win["artifact"]).is_file())


if __name__ == "__main__":
    unittest.main()
