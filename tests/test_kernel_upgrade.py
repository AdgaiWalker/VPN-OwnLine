"""Offline tests for M1: dependency SSOT, real version detection, Hop-1 staging, and master kernel upgrade."""
import hashlib
import io
import json
import os
import stat
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock, patch

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "server"))
sys.path.insert(0, str(ROOT / "deploy"))
sys.path.insert(0, str(ROOT / "scripts"))

from nodekit import dependencies, system_updater
import kernel_upgrade
import lint_repo_invariants
import release as deployment_release
import runtime_manifest


def _make_tarball(member_name: str, payload: bytes) -> bytes:
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        info = tarfile.TarInfo(member_name)
        info.size = len(payload)
        info.mode = 0o755
        tf.addfile(info, io.BytesIO(payload))
    return buf.getvalue()


class _FakeHTTPResponse:
    def __init__(self, body: bytes, final_url: str):
        self._buf = io.BytesIO(body)
        self._final_url = final_url

    def __enter__(self):
        return self

    def __exit__(self, *args):
        return False

    def geturl(self):
        return self._final_url

    def read(self, n=-1):
        return self._buf.read(n)


class M1DependencyAndVersionTests(unittest.TestCase):
    def test_dependencies_contract_and_specs(self):
        deps = dependencies.load_dependencies()
        self.assertEqual(deps["schema_version"], 1)
        sb = dependencies.component_download_spec("sing-box", arch="x86_64")
        cd = dependencies.component_download_spec("caddy", arch="aarch64")
        self.assertEqual(sb["arch"], "amd64")
        self.assertEqual(sb["hash_algorithm"], "sha256")
        self.assertEqual(len(sb["expected_digest"]), 64)
        self.assertTrue(sb["url"].startswith("https://github.com/SagerNet/sing-box/releases/download/"))
        self.assertEqual(cd["arch"], "arm64")
        self.assertEqual(cd["hash_algorithm"], "sha512")
        self.assertEqual(len(cd["expected_digest"]), 128)

    def test_lint_catches_hardcoded_drift_in_scripts(self):
        with tempfile.TemporaryDirectory() as td:
            fake_root = Path(td)
            (fake_root / "contracts").mkdir()
            (fake_root / "deploy").mkdir()
            (fake_root / "server" / "nodekit").mkdir(parents=True)
            (fake_root / "contracts" / "dependencies.json").write_bytes((ROOT / "contracts" / "dependencies.json").read_bytes())
            (fake_root / "deploy" / "install.sh").write_text('SINGBOX_VERSION="9.9.9"\n', encoding="utf-8")
            (fake_root / "server" / "addnode.sh").write_text('VER="9.9.9"\n', encoding="utf-8")
            (fake_root / "server" / "nodekit" / "join_token.py").write_text('SINGBOX_VERSION="1.14.4"\n', encoding="utf-8")
            errs = lint_repo_invariants.check_host_shell_systemd_invariants(fake_root)
            paths = {e["path"] for e in errs}
            self.assertIn("deploy/install.sh", paths)
            self.assertIn("server/addnode.sh", paths)
            self.assertIn("server/nodekit/join_token.py", paths)

    def test_version_detection_prefers_opt_singbox_path(self):
        sb_ver = dependencies.get_component("sing-box")["version"]
        cd_ver = dependencies.get_component("caddy")["version"]
        with tempfile.TemporaryDirectory() as td:
            sb_bin = Path(td) / "sing-box"
            sb_bin.write_text(f"#!/bin/sh\necho 'sing-box version {sb_ver}'\n", encoding="utf-8")
            sb_bin.chmod(0o755)
            cd_bin = Path(td) / "caddy"
            cd_bin.write_text(f"#!/bin/sh\necho 'v{cd_ver} h1:test'\n", encoding="utf-8")
            cd_bin.chmod(0o755)
            info = system_updater.get_version_info(singbox_candidates=(str(sb_bin),), caddy_candidates=(str(cd_bin),))
            self.assertEqual(info["singbox"], sb_ver)
            self.assertEqual(info["caddy"], cd_ver)
            status = system_updater.get_dependencies_status(singbox_candidates=(str(sb_bin),), caddy_candidates=(str(cd_bin),))
            self.assertTrue(status["ok"])
            self.assertEqual(status["components"]["sing-box"]["installed"], sb_ver)
            self.assertFalse(status["components"]["sing-box"]["needs_update"])
            self.assertEqual(status["components"]["caddy"]["installed"], cd_ver)


class M1Hop1ReleaseTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)

    def test_download_verified_asset_allows_github_release_redirects_and_checks_digest(self):
        payload = b"verified-release-binary"
        digest = hashlib.sha256(payload).hexdigest()
        for final_host in ("objects.githubusercontent.com", "release-assets.githubusercontent.com"):
            dest = self.root / f"asset-{final_host}.bin"
            opener = lambda req, timeout=180, h=final_host: _FakeHTTPResponse(payload, f"https://{h}/releases/123")
            got = deployment_release.download_verified_asset(
                "https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/v1.0.0/ownlined-linux-amd64",
                dest,
                expected_digest=digest,
                alg="sha256",
                opener=opener,
            )
            self.assertEqual(got, digest)
            self.assertEqual(dest.read_bytes(), payload)

        # Bad digest must fail and leave no destination file.
        bad_dest = self.root / "bad.bin"
        opener_bad = lambda req, timeout=180: _FakeHTTPResponse(b"tampered", "https://objects.githubusercontent.com/x")
        with self.assertRaisesRegex(ValueError, "sha256 mismatch"):
            deployment_release.download_verified_asset(
                "https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/v1.0.0/ownlined-linux-amd64",
                bad_dest,
                expected_digest=digest,
                alg="sha256",
                opener=opener_bad,
            )
        self.assertFalse(bad_dest.exists())

        # Untrusted redirect host must be rejected.
        evil_dest = self.root / "evil.bin"
        opener_evil = lambda req, timeout=180: _FakeHTTPResponse(payload, "https://evil.example.com/x")
        with self.assertRaisesRegex(ValueError, "official HTTPS"):
            deployment_release.download_verified_asset(
                "https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/v1.0.0/ownlined-linux-amd64",
                evil_dest,
                expected_digest=digest,
                alg="sha256",
                opener=opener_evil,
            )
        self.assertFalse(evil_dest.exists())

        # Missing digest must be rejected.
        with self.assertRaisesRegex(ValueError, "missing or invalid"):
            deployment_release.download_verified_asset(
                "https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/v1.0.0/ownlined-linux-amd64",
                self.root / "nodigest.bin",
                expected_digest="",
                alg="sha256",
                opener=opener_bad,
            )

    def _setup_upgrade_fixture(self, new_version="v1.0.0"):
        src = self.root / "src"
        web = self.root / "web"

        def _populate(ver, marker):
            files = {
                "server/admin.py": f"marker = {marker!r}\n",
                "server/addnode.sh": "#!/bin/bash\ntrue\n",
                "server/nodekit/__init__.py": "",
                "server/nodekit/system_updater.py": f"CURRENT_VERSION = {ver!r}\n",
                "web/index.html": marker,
                "web/change-password.html": "pw",
                "web/backup-crypto.js": "",
                "requirements.lock": "# offline\n",
            }
            for rel, content in files.items():
                p = src / rel
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_text(content, encoding="utf-8")
            for name in ("install.sh", "upgrade.sh", "runtime_manifest.py", "release.py"):
                p = src / "deploy" / name
                p.parent.mkdir(exist_ok=True)
                p.write_bytes((ROOT / "deploy" / name).read_bytes())

        _populate("v0.9.8", "old")
        runtime_manifest.install_runtime(src, web)
        _populate(new_version, "new")
        archive = self.root / "release.tar.gz"
        with tarfile.open(archive, "w:gz") as tf:
            tf.add(src, arcname="release")
        rid = hashlib.sha256(archive.read_bytes()).hexdigest()
        return web, archive, rid

    def test_hop1_stages_verified_ownlined_before_exchange_and_aborts_on_selfcheck_fail(self):
        web, archive, rid = self._setup_upgrade_fixture("v1.0.0")
        fake_bin = b"#!/bin/sh\necho '{\"ok\":true,\"version\":\"v1.0.0\",\"binary\":\"ownlined\",\"self_check\":\"ok\"}'\n"
        bin_sha = hashlib.sha256(fake_bin).hexdigest()
        sums_txt = f"{bin_sha}  ownlined-linux-amd64\n"

        def fetch(target, dest):
            Path(dest).write_bytes(archive.read_bytes())
            return rid

        def fetch_asset_ok(url, dest, expected_sha):
            self.assertEqual(expected_sha, bin_sha)
            Path(dest).write_bytes(fake_bin)

        # 1. Failing --self-check MUST abort BEFORE renameat2 exchange.
        exchange_spy = Mock(side_effect=deployment_release.atomic_exchange)
        bad_runner = Mock(return_value=subprocess.CompletedProcess(["ownlined", "--self-check"], 1, "", "corrupt"))
        with self.assertRaisesRegex(RuntimeError, "self-check failed"):
            deployment_release.upgrade_release(
                "v1.0.0",
                web,
                fetch=fetch,
                restart=Mock(),
                probe=Mock(return_value=True),
                exchange=exchange_spy,
                fetch_binary_sums=lambda _u: sums_txt,
                fetch_binary_asset=fetch_asset_ok,
                binary_runner=bad_runner,
                binary_arch="amd64",
            )
        exchange_spy.assert_not_called()
        self.assertIn("old", (web / "admin.py").read_text(encoding="utf-8"))
        self.assertFalse((web / "ownlined").exists())

        # 2. Passing --self-check stages candidate/ownlined (0755) and commits atomically.
        ok_runner = Mock(return_value=subprocess.CompletedProcess(["ownlined", "--self-check"], 0, '{"ok":true,"version":"v1.0.0"}\n', ""))
        res = deployment_release.upgrade_release(
            "v1.0.0",
            web,
            fetch=fetch,
            restart=Mock(),
            probe=Mock(return_value=True),
            fetch_binary_sums=lambda _u: sums_txt,
            fetch_binary_asset=fetch_asset_ok,
            binary_runner=ok_runner,
            binary_arch="amd64",
        )
        self.assertEqual(res["version"], "v1.0.0")
        self.assertTrue((web / "ownlined").is_file())
        self.assertEqual(stat.S_IMODE((web / "ownlined").stat().st_mode), 0o755)


class M1MasterKernelUpgradeTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        self.sb_dir = self.root / "sing-box"
        self.sb_dir.mkdir()
        self.sb_live = self.sb_dir / "sing-box"
        self.sb_live.write_text("#!/bin/sh\necho 'sing-box version 1.14.0'\n", encoding="utf-8")
        self.sb_live.chmod(0o755)
        (self.sb_dir / "config.json").write_text('{"log":{"level":"info"}}\n', encoding="utf-8")
        self.caddy_dir = self.root / "bin"
        self.caddy_dir.mkdir()
        self.caddy_live = self.caddy_dir / "caddy"
        self.caddy_live.write_text("#!/bin/sh\necho 'v2.9.0'\n", encoding="utf-8")
        self.caddy_live.chmod(0o755)
        self.caddyfile = self.root / "Caddyfile"
        self.caddyfile.write_text(":443 {\n}\n", encoding="utf-8")

        self.sb_new = b"#!/bin/sh\ncase \"$1\" in version) echo 'sing-box version 1.14.4';; check) exit 0;; esac\n"
        self.sb_tar = _make_tarball("sing-box-1.14.4-linux-amd64/sing-box", self.sb_new)
        self.cd_new = b"#!/bin/sh\ncase \"$1\" in version) echo 'v2.10.2';; validate) exit 0;; esac\n"
        self.cd_tar = _make_tarball("caddy", self.cd_new)
        self.deps_file = self.root / "dependencies.json"
        deps = json.loads((ROOT / "contracts" / "dependencies.json").read_text(encoding="utf-8"))
        deps["components"]["sing-box"]["version"] = "1.14.4"
        deps["components"]["caddy"]["version"] = "2.10.2"
        deps["components"]["sing-box"]["checksums"]["amd64"] = hashlib.sha256(self.sb_tar).hexdigest()
        deps["components"]["caddy"]["checksums"]["amd64"] = hashlib.sha512(self.cd_tar).hexdigest()
        self.deps_file.write_text(json.dumps(deps), encoding="utf-8")

    def _opener(self, payload):
        return lambda req, timeout=180: _FakeHTTPResponse(payload, "https://objects.githubusercontent.com/pkg.tar.gz")

    def test_singbox_and_caddy_happy_paths_and_permissions(self):
        events = []

        def fake_runner(cmd, **kwargs):
            events.append(cmd)
            if cmd[1] == "version":
                out = "sing-box version 1.14.4\n" if "sing-box" in cmd[0] else "v2.10.2\n"
                return subprocess.CompletedProcess(cmd, 0, out, "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        auth_called = []
        res_sb = kernel_upgrade.upgrade_component(
            "sing-box",
            dependencies_path=self.deps_file,
            arch="amd64",
            opener=self._opener(self.sb_tar),
            runner=fake_runner,
            authorize=lambda: auth_called.append("sb"),
            singbox_dir=self.sb_dir,
            quota_pause_flag=self.root / "no-pause",
        )
        self.assertTrue(res_sb["ok"])
        self.assertEqual(auth_called, ["sb"])
        self.assertEqual(self.sb_live.read_bytes(), self.sb_new)
        self.assertEqual(stat.S_IMODE(self.sb_live.stat().st_mode), 0o755)
        self.assertTrue((self.sb_dir / ".sing-box.prev").is_file())
        self.assertIn(["systemctl", "restart", "sing-box"], events)
        self.assertIn(["systemctl", "is-active", "--quiet", "sing-box"], events)

        res_cd = kernel_upgrade.upgrade_component(
            "caddy",
            dependencies_path=self.deps_file,
            arch="amd64",
            opener=self._opener(self.cd_tar),
            runner=fake_runner,
            authorize=lambda: auth_called.append("cd"),
            caddy_bin=self.caddy_live,
            caddyfile=self.caddyfile,
        )
        self.assertTrue(res_cd["ok"])
        self.assertEqual(self.caddy_live.read_bytes(), self.cd_new)
        self.assertEqual(stat.S_IMODE(self.caddy_live.stat().st_mode), 0o755)
        self.assertTrue((self.caddy_dir / ".caddy.prev").is_file())

    def test_aborts_before_replace_on_bad_config_or_provenance_and_rolls_back_on_restart_fail(self):
        orig = self.sb_live.read_bytes()

        # 1. Offline check -c failure must not touch live binary or call authorize.
        auth_mock = Mock()
        def fail_check(cmd, **kwargs):
            if cmd[1] == "version":
                return subprocess.CompletedProcess(cmd, 0, "sing-box version 1.14.4\n", "")
            if cmd[1] == "check":
                return subprocess.CompletedProcess(cmd, 1, "", "invalid config field")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        with self.assertRaisesRegex(RuntimeError, "config check failed"):
            kernel_upgrade.upgrade_component(
                "sing-box",
                dependencies_path=self.deps_file,
                arch="amd64",
                opener=self._opener(self.sb_tar),
                runner=fail_check,
                authorize=auth_mock,
                singbox_dir=self.sb_dir,
            )
        auth_mock.assert_not_called()
        self.assertEqual(self.sb_live.read_bytes(), orig)
        self.assertFalse((self.sb_dir / ".sing-box.next").exists())

        # 2. Provenance denial must not touch live binary.
        def pass_check(cmd, **kwargs):
            if cmd[1] == "version":
                return subprocess.CompletedProcess(cmd, 0, "sing-box version 1.14.4\n", "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        with self.assertRaises(PermissionError):
            kernel_upgrade.upgrade_component(
                "sing-box",
                dependencies_path=self.deps_file,
                arch="amd64",
                opener=self._opener(self.sb_tar),
                runner=pass_check,
                authorize=Mock(side_effect=PermissionError("hmac mismatch")),
                singbox_dir=self.sb_dir,
            )
        self.assertEqual(self.sb_live.read_bytes(), orig)

        # 3. Failed restart/is-active must restore .prev binary and restart.
        calls = []
        def fail_active(cmd, **kwargs):
            calls.append(cmd)
            if cmd[1] == "version":
                return subprocess.CompletedProcess(cmd, 0, "sing-box version 1.14.4\n", "")
            if cmd[:2] == ["systemctl", "is-active"]:
                raise subprocess.CalledProcessError(3, cmd)
            return subprocess.CompletedProcess(cmd, 0, "", "")

        with self.assertRaisesRegex(RuntimeError, "previous sing-box binary restored"):
            kernel_upgrade.upgrade_component(
                "sing-box",
                dependencies_path=self.deps_file,
                arch="amd64",
                opener=self._opener(self.sb_tar),
                runner=fail_active,
                authorize=lambda: None,
                singbox_dir=self.sb_dir,
                quota_pause_flag=self.root / "no-pause",
            )
        self.assertEqual(self.sb_live.read_bytes(), orig)
        self.assertEqual(calls.count(["systemctl", "restart", "sing-box"]), 2)

    def test_respects_quota_paused_flag_and_systemd_run_launch(self):
        pause_flag = self.root / "quota-paused"
        pause_flag.write_text("1", encoding="utf-8")
        cmds = []
        def ok_runner(cmd, **kwargs):
            cmds.append(cmd)
            if cmd[1] == "version":
                return subprocess.CompletedProcess(cmd, 0, "sing-box version 1.14.4\n", "")
            return subprocess.CompletedProcess(cmd, 0, "", "")

        res = kernel_upgrade.upgrade_component(
            "sing-box",
            dependencies_path=self.deps_file,
            arch="amd64",
            opener=self._opener(self.sb_tar),
            runner=ok_runner,
            authorize=lambda: None,
            singbox_dir=self.sb_dir,
            quota_pause_flag=pause_flag,
        )
        self.assertTrue(res["quota_paused"])
        self.assertNotIn(["systemctl", "restart", "sing-box"], cmds)

        # Verify trigger_kernel_upgrade builds systemd-run unit on Linux.
        system_updater.reset_upgrade_state_for_tests()
        launched = []

        class _FakeProc:
            def wait(self):
                return 0

        def fake_popen(cmd, **kwargs):
            launched.append(cmd)
            return _FakeProc()

        with patch.object(system_updater.sys, "platform", "linux"), \
             patch.object(system_updater.shutil, "which", return_value="/usr/bin/systemd-run"), \
             patch.object(system_updater.subprocess, "Popen", side_effect=fake_popen), \
             patch.dict(os.environ, {"LADDER_DATA": str(self.root)}):
            out = system_updater.trigger_kernel_upgrade("caddy")
        self.assertTrue(out["ok"])
        self.assertEqual(launched[0][0], "/usr/bin/systemd-run")
        self.assertTrue(launched[0][1].startswith("--unit=ownline-kernel-upgrade-"))
        self.assertIn("--component", launched[0])
        self.assertIn("caddy", launched[0])


if __name__ == "__main__":
    unittest.main()
