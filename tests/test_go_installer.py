"""Offline verification tests for pure Go 6-arch installer builder and smoke checks."""
from __future__ import annotations

import json
import os
import shutil
import stat
import subprocess
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path

from scripts import build_go_installer

ROOT = Path(__file__).resolve().parents[1]


class GoInstallerZipPackagingTests(unittest.TestCase):
    def test_zip_add_file_sets_unix_create_system_and_s_ifreg_mode(self):
        with tempfile.TemporaryDirectory(prefix="ownline-zip-mode-test-") as td:
            tp = Path(td)
            exec_src = tp / "bin_exec"
            data_src = tp / "Info.plist"
            exec_src.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            data_src.write_text("<plist/>\n", encoding="utf-8")
            os.chmod(exec_src, 0o644)
            zip_path = tp / "sample.zip"
            with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
                build_go_installer._zip_add_file(zf, exec_src, "OwnLine-Setup.app/Contents/MacOS/OwnLine-Setup", executable=True)
                build_go_installer._zip_add_file(zf, data_src, "OwnLine-Setup.app/Contents/Info.plist", executable=False)

            with zipfile.ZipFile(zip_path, "r") as zf:
                exec_info = zf.getinfo("OwnLine-Setup.app/Contents/MacOS/OwnLine-Setup")
                data_info = zf.getinfo("OwnLine-Setup.app/Contents/Info.plist")
                self.assertEqual(exec_info.create_system, 3)
                self.assertEqual(exec_info.external_attr >> 16, stat.S_IFREG | 0o755)
                self.assertEqual(data_info.create_system, 3)
                self.assertEqual(data_info.external_attr >> 16, stat.S_IFREG | 0o644)

            if sys.platform == "darwin" and shutil.which("ditto"):
                extract_dir = tp / "extracted"
                subprocess.run(["ditto", "-x", "-k", str(zip_path), str(extract_dir)], check=True)
                extracted_exec = extract_dir / "OwnLine-Setup.app" / "Contents" / "MacOS" / "OwnLine-Setup"
                extracted_data = extract_dir / "OwnLine-Setup.app" / "Contents" / "Info.plist"
                self.assertEqual(stat.S_IMODE(extracted_exec.stat().st_mode), 0o755)
                self.assertTrue(os.access(extracted_exec, os.X_OK))
                self.assertEqual(stat.S_IMODE(extracted_data.stat().st_mode), 0o644)


@unittest.skipUnless(shutil.which("go"), "Go toolchain required")
class GoInstallerBuilderTests(unittest.TestCase):
    _host_tmp: tempfile.TemporaryDirectory[str] | None = None
    _host_build: dict[str, object] | None = None

    @classmethod
    def setUpClass(cls):
        cls._host_tmp = tempfile.TemporaryDirectory(prefix="ownline-go-inst-shared-")
        out_dir = Path(cls._host_tmp.name)
        goos, goarch = build_go_installer._host_target()
        cls._host_build = build_go_installer.build_target(goos=goos, goarch=goarch, version="v1.0.0", out_dir=out_dir)
        cls._host_build["out_dir"] = str(out_dir)

    @classmethod
    def tearDownClass(cls):
        if cls._host_tmp is not None:
            cls._host_tmp.cleanup()
            cls._host_tmp = None
        cls._host_build = None

    def test_stage_prerequisites_and_arch_normalization(self):
        build_go_installer.verify_stage_prerequisites(ROOT)
        self.assertEqual(build_go_installer._normalize_installer_arch("arm64"), "arm64")
        self.assertEqual(build_go_installer._normalize_installer_arch("aarch64"), "arm64")
        self.assertEqual(build_go_installer._normalize_installer_arch("x86_64"), "x64")
        self.assertEqual(build_go_installer._normalize_installer_arch("AMD64"), "x64")
        self.assertEqual(len(build_go_installer.ALL_TARGETS), 6)

    def test_build_smoke_linkage_and_compressed_size_on_host(self):
        goos, _ = build_go_installer._host_target()
        assert self._host_build is not None
        out_dir = Path(str(self._host_build["out_dir"]))
        res = self._host_build
        with tempfile.TemporaryDirectory(prefix="ownline-go-inst-extract-") as td:
            extract_root = Path(td)
            zip_path = Path(str(res["zip"]))
            self.assertTrue(zip_path.is_file(), res)
            # Compressed unified installer archive must stay compact (single binary zip <= 8 MB target, <= 12 MB ceiling).
            self.assertLessEqual(zip_path.stat().st_size, 12 * 1024 * 1024, res)
            with zipfile.ZipFile(zip_path, "r") as zf:
                names = set(zf.namelist())
                self.assertNotIn("ownline", names)
                self.assertNotIn("ownline.exe", names)
            if goos == "darwin" and shutil.which("ditto") and shutil.which("codesign"):
                with zipfile.ZipFile(zip_path, "r") as zf:
                    exec_info = zf.getinfo("OwnLine-Setup.app/Contents/MacOS/OwnLine-Setup")
                    self.assertEqual(exec_info.create_system, 3)
                    self.assertEqual(exec_info.external_attr >> 16, stat.S_IFREG | 0o755)
                    self.assertIn("OwnLine-Setup.app/Contents/_CodeSignature/CodeResources", zf.namelist())
                extract_dir = extract_root / "extracted_target"
                subprocess.run(["ditto", "-x", "-k", str(zip_path), str(extract_dir)], check=True)
                extracted_app = extract_dir / "OwnLine-Setup.app"
                extracted_bin = extracted_app / "Contents" / "MacOS" / "OwnLine-Setup"
                self.assertEqual(stat.S_IMODE(extracted_bin.stat().st_mode), 0o755)
                subprocess.run(["codesign", "--verify", "--deep", "--strict", str(extracted_app)], check=True)
                sig_info = subprocess.run(
                    ["codesign", "-dv", str(extracted_app)],
                    capture_output=True,
                    text=True,
                    check=True,
                )
                self.assertIn("Identifier=com.evergreen.ownline.setup", sig_info.stdout + sig_info.stderr)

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
                artifact = Path(res["artifact"])
                self.assertEqual(artifact.name, "OwnLine-Setup-macOS.zip")
                self.assertTrue(artifact.is_file())
                with zipfile.ZipFile(artifact, "r") as zf:
                    exec_info = zf.getinfo("OwnLine-Setup.app/Contents/MacOS/OwnLine-Setup")
                    plist_info = zf.getinfo("OwnLine-Setup.app/Contents/Info.plist")
                    code_res_info = zf.getinfo("OwnLine-Setup.app/Contents/_CodeSignature/CodeResources")
                    self.assertEqual(exec_info.create_system, 3)
                    self.assertEqual(exec_info.external_attr >> 16, stat.S_IFREG | 0o755)
                    self.assertEqual(plist_info.create_system, 3)
                    self.assertEqual(plist_info.external_attr >> 16, stat.S_IFREG | 0o644)
                    self.assertEqual(code_res_info.create_system, 3)
                    self.assertEqual(code_res_info.external_attr >> 16, stat.S_IFREG | 0o644)
                if shutil.which("ditto") and shutil.which("codesign"):
                    extract_dir = out_dir / "extracted"
                    subprocess.run(["ditto", "-x", "-k", str(artifact), str(extract_dir)], check=True)
                    extracted_app = extract_dir / "OwnLine-Setup.app"
                    extracted_bin = extracted_app / "Contents" / "MacOS" / "OwnLine-Setup"
                    self.assertEqual(stat.S_IMODE(extracted_bin.stat().st_mode), 0o755)
                    self.assertTrue(os.access(extracted_bin, os.X_OK))
                    subprocess.run(["codesign", "--verify", "--deep", "--strict", str(extracted_app)], check=True)
                    sig_info = subprocess.run(
                        ["codesign", "-dv", str(extracted_app)],
                        capture_output=True,
                        text=True,
                        check=True,
                    )
                    sig_text = sig_info.stdout + sig_info.stderr
                    self.assertIn("Identifier=com.evergreen.ownline.setup", sig_text)
                    self.assertIn("Signature=adhoc", sig_text)
            else:
                res = build_go_installer.build_flat_release(goos="linux", goarch="amd64", version="v1.2.0", out_dir=out_dir)
                self.assertEqual(Path(res["artifact"]).name, "OwnLine-Setup-Linux")
                self.assertTrue(Path(res["artifact"]).is_file())
            if goos == "windows":
                win = build_go_installer.build_flat_release(goos="windows", goarch="amd64", version="v1.2.0", out_dir=out_dir)
                self.assertEqual(Path(win["artifact"]).name, "OwnLine-Setup-Windows.exe")
                self.assertTrue(Path(win["artifact"]).is_file())


if __name__ == "__main__":
    unittest.main()
