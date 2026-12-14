#!/usr/bin/env python3
"""Verify candidate sing-box and Caddy binaries against all OwnLine config shapes and live fail-closed leak test."""
from __future__ import annotations

import argparse
import http.server
import json
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "server"))
from nodekit import remote_config, templates
import reset_admin_password


def _free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def _render_all_singbox_configs(tmp_dir: Path) -> dict[str, dict]:
    cert_pem, key_pem = remote_config.generate_self_signed_cert_pem("www.apple.com")
    crt_path = tmp_dir / "hy2.crt"
    key_path = tmp_dir / "hy2.key"
    crt_path.write_text(cert_pem, encoding="utf-8")
    key_path.write_text(key_pem, encoding="utf-8")

    uid = "11111111-1111-4111-8111-111111111111"
    priv = "cGFzc3dvcmQtc2VjcmV0LWtleS0xMjM0NTY3ODkwMTI"
    pub = "cHVibGljLWtleS1mb3ItdGVzdC0xMjM0NTY3ODkwMTI"
    sid = "abcd1234"
    hy2_cfg = {
        "port": 18443,
        "password": "hy2-test-password",
        "obfs_password": "hy2-test-obfs",
        "sni": "www.apple.com",
        "cert_path": str(crt_path),
        "key_path": str(key_path),
    }
    isp_socks = {"type": "socks", "server": "127.0.0.1", "server_port": 11080, "username": "u", "password": "p"}
    isp_http = {"type": "http", "server": "127.0.0.1", "server_port": 13128, "username": "u", "password": "p"}
    warp_cfg = {"type": "socks", "server": "127.0.0.1", "server_port": 40000}
    landing = {"host": "198.51.100.10", "port": 443, "uuid": uid, "pbk": pub, "sid": sid, "sni": "www.apple.com"}

    configs = {
        "direct_vless": templates.exit_config(1443, uid, "www.apple.com", priv, sid),
        "direct_vless_hy2": templates.exit_config(1443, uid, "www.apple.com", priv, sid, hy2=hy2_cfg),
        "isp_socks_fail_closed": templates.exit_config(1443, uid, "www.apple.com", priv, sid, isp=isp_socks),
        "isp_http_fail_closed": templates.exit_config(1443, uid, "www.apple.com", priv, sid, isp=isp_http),
        "ai_split_warp": templates.exit_config(1443, uid, "www.apple.com", priv, sid, warp=warp_cfg),
        "relay_chain": templates.relay_config(18443, uid, "www.apple.com", priv, sid, landing),
    }
    for cfg in configs.values():
        if isinstance(cfg.get("log"), dict) and "output" in cfg["log"]:
            cfg["log"]["output"] = str(tmp_dir / "sing-box.log")
    return configs


def _render_all_caddyfiles() -> dict[str, str]:
    bcrypt_hash = "$2a$14$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"
    app_lines = [
        ln.replace("USER HASH", f"admin {bcrypt_hash}")
        for ln in reset_admin_password._build_app_block(
            True, include_headers=True, include_handle_errors=True, route_order="s_first"
        )
    ]
    prefix = "# ownline-setup-job:compattest\n# ownline-managed-password-v1\n" + "\n".join(reset_admin_password._GLOBAL_OPTS + app_lines) + "\n"
    raw_ip = prefix + "https://198.51.100.1:8443 {\n\ttls internal\n\timport app\n}\n"
    raw_domain = prefix + "https://panel.example.com:8443 {\n\timport app\n}\n"
    return {
        "ip_internal_tls": reset_admin_password.render_canonical_caddyfile(raw_ip),
        "custom_domain": reset_admin_password.render_canonical_caddyfile(raw_domain),
    }


def _run_live_fail_closed_check(singbox_bin: str, tmp_dir: Path) -> dict:
    echo_hits = {"count": 0}

    class _EchoHandler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_GET(self):
            echo_hits["count"] += 1
            body = b"leaked"
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

    class _Srv(socketserver.ThreadingMixIn, http.server.HTTPServer):
        allow_reuse_address = True
        daemon_threads = True

    echo_port = _free_port()
    dead_upstream_port = _free_port()
    mixed_port = _free_port()
    srv = _Srv(("127.0.0.1", echo_port), _EchoHandler)
    th = threading.Thread(target=srv.serve_forever, daemon=True)
    th.start()

    cfg = {
        "log": {"level": "error"},
        "dns": {"servers": [{"tag": "bootstrap-dns", "type": "local"}]},
        "inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": mixed_port}],
        "outbounds": [{"type": "socks", "tag": "isp-proxy", "server": "127.0.0.1", "server_port": dead_upstream_port}],
        "route": {"default_domain_resolver": "bootstrap-dns", "final": "isp-proxy"},
    }
    cfg_path = tmp_dir / "live-fail-closed.json"
    cfg_path.write_text(json.dumps(cfg), encoding="utf-8")
    proc = subprocess.Popen([singbox_bin, "run", "-c", str(cfg_path)], stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    try:
        deadline = time.time() + 8.0
        ready = False
        while time.time() < deadline:
            if proc.poll() is not None:
                raise RuntimeError("sing-box exited early during live fail-closed check")
            try:
                with socket.create_connection(("127.0.0.1", mixed_port), timeout=0.3):
                    ready = True
                    break
            except OSError:
                time.sleep(0.1)
        if not ready:
            raise RuntimeError("sing-box mixed inbound did not open in time")
        # Attempt HTTP request through mixed proxy while upstream residential SOCKS5 is dead.
        with socket.create_connection(("127.0.0.1", mixed_port), timeout=2.0) as conn:
            conn.settimeout(2.0)
            conn.sendall(f"GET http://127.0.0.1:{echo_port}/ip HTTP/1.1\r\nHost: 127.0.0.1:{echo_port}\r\nConnection: close\r\n\r\n".encode())
            try:
                _ = conn.recv(4096)
            except OSError:
                pass
        time.sleep(0.2)
        if echo_hits["count"] != 0:
            raise RuntimeError(f"fail-closed violated: echo server received {echo_hits['count']} direct hit(s)")
        return {"ok": True, "direct_leak_hits": 0}
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=3)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=2)
        srv.shutdown()
        srv.server_close()


def verify_binaries(singbox_bin: str, caddy_bin: str, *, live_leak: bool = True, runner=None) -> dict:
    run = runner or subprocess.run
    with tempfile.TemporaryDirectory(prefix="ownline-upstream-compat-") as td:
        tmp_dir = Path(td)
        sb_configs = _render_all_singbox_configs(tmp_dir)
        checked_sb = []
        for name, cfg in sb_configs.items():
            cfg_path = tmp_dir / f"{name}.json"
            cfg_path.write_text(json.dumps(cfg, indent=2), encoding="utf-8")
            proc = run([singbox_bin, "check", "-c", str(cfg_path)], check=False, capture_output=True, text=True, timeout=30)
            if proc.returncode != 0:
                raise RuntimeError(f"sing-box check failed for {name}: {(proc.stderr or proc.stdout or '').strip()[:300]}")
            checked_sb.append(name)

        caddyfiles = _render_all_caddyfiles()
        checked_cd = []
        for name, content in caddyfiles.items():
            cf_path = tmp_dir / f"Caddyfile.{name}"
            cf_path.write_text(content, encoding="utf-8")
            proc = run([caddy_bin, "validate", "--config", str(cf_path), "--adapter", "caddyfile"], check=False, capture_output=True, text=True, timeout=30)
            if proc.returncode != 0:
                raise RuntimeError(f"caddy validate failed for {name}: {(proc.stderr or proc.stdout or '').strip()[:300]}")
            checked_cd.append(name)

        leak_res = _run_live_fail_closed_check(singbox_bin, tmp_dir) if live_leak else {"ok": True, "skipped": True}
        return {
            "ok": True,
            "singbox_checked": checked_sb,
            "caddy_checked": checked_cd,
            "live_fail_closed": leak_res,
        }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Verify candidate sing-box and Caddy binaries against all OwnLine configs.")
    parser.add_argument("--singbox", required=True)
    parser.add_argument("--caddy", required=True)
    parser.add_argument("--skip-live-leak", action="store_true")
    parser.add_argument("--json", action="store_true")
    args = parser.parse_args(argv)
    try:
        res = verify_binaries(args.singbox, args.caddy, live_leak=not args.skip_live_leak)
        if args.json:
            print(json.dumps(res, indent=2, ensure_ascii=False))
        else:
            print(f"OK: sing-box ({len(res['singbox_checked'])} shapes) and caddy ({len(res['caddy_checked'])} shapes) verified.")
        return 0
    except Exception as exc:
        print(f"FAIL: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
