"""Offline unit tests for scripts/check_upstream_deps.py and scripts/verify_upstream_compat.py."""
import hashlib
import io
import json
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "scripts"))

import check_upstream_deps
import verify_upstream_compat


def _tar_bytes(member: str, body: bytes) -> bytes:
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        ti = tarfile.TarInfo(member)
        ti.size = len(body)
        tf.addfile(ti, io.BytesIO(body))
    return buf.getvalue()


class UpstreamDepsTests(unittest.TestCase):
    def test_check_latest_and_apply_roundtrip(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            deps_path = root / "dependencies.json"
            fixture = json.loads((ROOT / "contracts" / "dependencies.json").read_text(encoding="utf-8"))
            fixture["components"]["sing-box"]["version"] = "1.14.0"
            fixture["components"]["caddy"]["version"] = "2.10.0"
            deps_path.write_text(json.dumps(fixture), encoding="utf-8")

            sb_amd = _tar_bytes("sing-box-1.15.0-linux-amd64/sing-box", b"fake-sb-amd64")
            sb_arm = _tar_bytes("sing-box-1.15.0-linux-arm64/sing-box", b"fake-sb-arm64")
            cd_amd = _tar_bytes("caddy", b"fake-cd-amd64")
            cd_arm = _tar_bytes("caddy", b"fake-cd-arm64")
            cd_sums = (
                f"{hashlib.sha512(cd_amd).hexdigest()}  caddy_2.11.0_linux_amd64.tar.gz\n"
                f"{hashlib.sha512(cd_arm).hexdigest()}  caddy_2.11.0_linux_arm64.tar.gz\n"
            ).encode("utf-8")

            responses = {
                "https://api.github.com/repos/SagerNet/sing-box/releases/latest": json.dumps({"tag_name": "v1.15.0", "assets": []}).encode(),
                "https://api.github.com/repos/caddyserver/caddy/releases/latest": json.dumps({
                    "tag_name": "v2.11.0",
                    "assets": [{"name": "caddy_2.11.0_checksums.txt", "browser_download_url": "https://github.com/caddyserver/caddy/releases/download/v2.11.0/caddy_2.11.0_checksums.txt"}],
                }).encode(),
                "https://github.com/SagerNet/sing-box/releases/download/v1.15.0/sing-box-1.15.0-linux-amd64.tar.gz": sb_amd,
                "https://github.com/SagerNet/sing-box/releases/download/v1.15.0/sing-box-1.15.0-linux-arm64.tar.gz": sb_arm,
                "https://github.com/caddyserver/caddy/releases/download/v2.11.0/caddy_2.11.0_checksums.txt": cd_sums,
                "https://github.com/caddyserver/caddy/releases/download/v2.11.0/caddy_2.11.0_linux_amd64.tar.gz": cd_amd,
            }

            dl_dir = root / "bins"
            report = check_upstream_deps.check_latest_dependencies(
                deps_path=deps_path,
                fetcher=lambda url, **kw: responses[url],
                download_dir=dl_dir,
            )
            self.assertTrue(report["has_updates"])
            self.assertEqual(report["components"]["sing-box"]["latest_version"], "1.15.0")
            self.assertEqual(report["components"]["caddy"]["latest_version"], "2.11.0")
            self.assertEqual((dl_dir / "sing-box").read_bytes(), b"fake-sb-amd64")
            self.assertEqual((dl_dir / "caddy").read_bytes(), b"fake-cd-amd64")

            changed = check_upstream_deps.apply_report(report, deps_path=deps_path)
            self.assertTrue(changed)
            updated = json.loads(deps_path.read_text(encoding="utf-8"))
            self.assertEqual(updated["components"]["sing-box"]["version"], "1.15.0")
            self.assertEqual(updated["components"]["caddy"]["version"], "2.11.0")
            self.assertEqual(updated["components"]["sing-box"]["checksums"]["amd64"], hashlib.sha256(sb_amd).hexdigest())

    def test_verify_upstream_compat_checks_all_shapes_and_blocks_failures(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            sb = root / "sing-box"
            sb.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            sb.chmod(0o755)
            cd = root / "caddy"
            cd.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            cd.chmod(0o755)

            res = verify_upstream_compat.verify_binaries(str(sb), str(cd), live_leak=False)
            self.assertTrue(res["ok"])
            self.assertEqual(len(res["singbox_checked"]), 6)
            self.assertEqual(len(res["caddy_checked"]), 2)

            sb.write_text("#!/bin/sh\necho 'deprecated field' >&2\nexit 1\n", encoding="utf-8")
            with self.assertRaisesRegex(RuntimeError, "sing-box check failed"):
                verify_upstream_compat.verify_binaries(str(sb), str(cd), live_leak=False)

    def test_verify_upstream_compat_go_ownlined_mode(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            sb = root / "sing-box"
            sb.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            sb.chmod(0o755)
            cd = root / "caddy"
            cd.write_text("#!/bin/sh\nexit 0\n", encoding="utf-8")
            cd.chmod(0o755)
            ownlined = root / "ownlined"
            ownlined.write_text(
                "#!/bin/sh\n"
                "OUT=\"$2\"\n"
                "mkdir -p \"$OUT\"\n"
                "for f in go-direct-vless.json go-vless-hy2.json go-isp-socks-fail-closed.json go-isp-http-fail-closed.json go-isp-ai-only.json go-relay-chain.json; do echo '{}' > \"$OUT/$f\"; done\n"
                "echo ':8443 {}' > \"$OUT/Caddyfile.ip-internal-tls\"\n"
                "echo ':8443 {}' > \"$OUT/Caddyfile.custom-domain\"\n"
                "printf 'proxies:\\nproxy-groups:\\nrules:\\n' > \"$OUT/go-clash.yaml\"\n"
                "printf '[General]\\nudp-policy-not-supported-behaviour = REJECT\\nFINAL,PROXY,dns-failed\\n' > \"$OUT/go-shadowrocket.conf\"\n",
                encoding="utf-8",
            )
            ownlined.chmod(0o755)
            res = verify_upstream_compat.verify_binaries(str(sb), str(cd), live_leak=False, ownlined_bin=str(ownlined))
            self.assertTrue(res["ok"])
            self.assertEqual(res["engine"], "go")
            self.assertEqual(len(res["singbox_checked"]), 6)
            self.assertEqual(len(res["caddy_checked"]), 2)


if __name__ == "__main__":
    unittest.main()
