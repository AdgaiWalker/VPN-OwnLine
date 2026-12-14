#!/usr/bin/env python3
"""Verify candidate sing-box and Caddy binaries against all Go ownlined config shapes and live fail-closed leak test."""
from __future__ import annotations

import argparse
import http.server
import json
import os
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def _free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def _run_live_fail_closed_cfg(singbox_bin: str, tmp_dir: Path, cfg: dict, label: str) -> dict:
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

    live_cfg = json.loads(json.dumps(cfg))
    live_cfg["inbounds"] = [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": mixed_port}]
    if isinstance(live_cfg.get("log"), dict):
        live_cfg["log"].pop("output", None)
    for ob in live_cfg.get("outbounds") or []:
        if isinstance(ob, dict) and ob.get("type") in ("socks", "http"):
            ob["server"] = "127.0.0.1"
            ob["server_port"] = dead_upstream_port

    cfg_path = tmp_dir / f"live-fail-closed-{label}.json"
    cfg_path.write_text(json.dumps(live_cfg), encoding="utf-8")
    proc = subprocess.Popen([singbox_bin, "run", "-c", str(cfg_path)], stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    try:
        deadline = time.time() + 8.0
        ready = False
        while time.time() < deadline:
            if proc.poll() is not None:
                stderr = (proc.stderr.read() if proc.stderr else b"").decode("utf-8", "replace")
                raise RuntimeError(f"sing-box exited early during live fail-closed check ({label}): {stderr[:300]}")
            try:
                with socket.create_connection(("127.0.0.1", mixed_port), timeout=0.3):
                    ready = True
                    break
            except OSError:
                time.sleep(0.1)
        if not ready:
            raise RuntimeError(f"sing-box mixed inbound did not open in time ({label})")
        with socket.create_connection(("127.0.0.1", mixed_port), timeout=2.0) as conn:
            conn.settimeout(2.0)
            conn.sendall(f"GET http://127.0.0.1:{echo_port}/ip HTTP/1.1\r\nHost: 127.0.0.1:{echo_port}\r\nConnection: close\r\n\r\n".encode())
            try:
                _ = conn.recv(4096)
            except OSError:
                pass
        time.sleep(0.2)
        if echo_hits["count"] != 0:
            raise RuntimeError(f"fail-closed violated ({label}): echo server received {echo_hits['count']} direct hit(s)")
        return {"ok": True, "label": label, "direct_leak_hits": 0}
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


def _build_temp_ownlined(tmp_dir: Path, run) -> str:
    suffix = ".exe" if os.name == "nt" else ""
    out = tmp_dir / f"ownlined{suffix}"
    env = dict(os.environ, CGO_ENABLED="0", GOPROXY="off")
    cmd = ["go", "build"]
    if (ROOT / "go" / "vendor").is_dir():
        cmd.append("-mod=vendor")
    cmd.extend(["-o", str(out), "./cmd/ownlined"])
    proc = run(cmd, cwd=str(ROOT / "go"), env=env, check=False, capture_output=True, text=True, timeout=60)
    if proc.returncode != 0:
        raise RuntimeError(f"failed to build Go ownlined: {(proc.stderr or proc.stdout or '').strip()[:300]}")
    return str(out)


def _verify_go_ownlined_artifacts(ownlined_bin: str, singbox_bin: str, caddy_bin: str, tmp_dir: Path, *, live_leak: bool, run) -> dict:
    go_dir = tmp_dir / "go-compat"
    proc = run([ownlined_bin, "--render-compat-dir", str(go_dir)], check=False, capture_output=True, text=True, timeout=30)
    if proc.returncode != 0:
        raise RuntimeError(f"ownlined --render-compat-dir failed: {(proc.stderr or proc.stdout or '').strip()[:300]}")

    go_sb_files = sorted(go_dir.glob("go-*.json"))
    if len(go_sb_files) < 6:
        raise RuntimeError(f"expected >= 6 Go sing-box configs, found {len(go_sb_files)}")
    checked_sb = []
    for cfg_path in go_sb_files:
        chk = run([singbox_bin, "check", "-c", str(cfg_path)], check=False, capture_output=True, text=True, timeout=30)
        if chk.returncode != 0:
            raise RuntimeError(f"Go sing-box check failed for {cfg_path.name}: {(chk.stderr or chk.stdout or '').strip()[:300]}")
        checked_sb.append(cfg_path.name)

    go_cd_files = sorted(go_dir.glob("Caddyfile.*"))
    if len(go_cd_files) < 2:
        raise RuntimeError(f"expected >= 2 Go Caddyfiles, found {len(go_cd_files)}")
    checked_cd = []
    for cf_path in go_cd_files:
        val = run([caddy_bin, "validate", "--config", str(cf_path), "--adapter", "caddyfile"], check=False, capture_output=True, text=True, timeout=30)
        if val.returncode != 0:
            raise RuntimeError(f"Go caddy validate failed for {cf_path.name}: {(val.stderr or val.stdout or '').strip()[:300]}")
        checked_cd.append(cf_path.name)

    clash_text = (go_dir / "go-clash.yaml").read_text(encoding="utf-8")
    for token in ("proxies:", "proxy-groups:", "rules:"):
        if token not in clash_text:
            raise RuntimeError(f"Go Clash YAML missing required section: {token}")
    sr_text = (go_dir / "go-shadowrocket.conf").read_text(encoding="utf-8")
    for token in ("[General]", "udp-policy-not-supported-behaviour = REJECT", "FINAL,PROXY,dns-failed"):
        if token not in sr_text:
            raise RuntimeError(f"Go Shadowrocket conf missing required directive: {token}")

    live_checks = []
    if live_leak:
        for fname in ("go-isp-socks-fail-closed.json", "go-isp-http-fail-closed.json"):
            cfg = json.loads((go_dir / fname).read_text(encoding="utf-8"))
            live_checks.append(_run_live_fail_closed_cfg(singbox_bin, tmp_dir, cfg, fname.removesuffix(".json")))

    return {
        "ok": True,
        "singbox_checked": checked_sb,
        "caddy_checked": checked_cd,
        "subscriptions_checked": ["go-clash.yaml", "go-shadowrocket.conf"],
        "live_fail_closed_go": live_checks,
    }


def verify_binaries(singbox_bin: str, caddy_bin: str, *, live_leak: bool = True, ownlined_bin: str | None = None, runner=None) -> dict:
    run = runner or subprocess.run
    with tempfile.TemporaryDirectory(prefix="ownline-upstream-compat-") as td:
        tmp_dir = Path(td)
        resolved_bin = ownlined_bin or _build_temp_ownlined(tmp_dir, run)
        go_res = _verify_go_ownlined_artifacts(resolved_bin, singbox_bin, caddy_bin, tmp_dir, live_leak=live_leak, run=run)
        return {
            "ok": True,
            "engine": "go",
            "singbox_checked": go_res["singbox_checked"],
            "caddy_checked": go_res["caddy_checked"],
            "subscriptions_checked": go_res["subscriptions_checked"],
            "live_fail_closed": go_res["live_fail_closed_go"],
        }


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Verify candidate sing-box and Caddy binaries against all Go ownlined configs.")
    parser.add_argument("--singbox", required=True)
    parser.add_argument("--caddy", required=True)
    parser.add_argument("--ownlined", default=None, help="Path to compiled Go ownlined binary (auto-builds if omitted)")
    parser.add_argument("--skip-live-leak", action="store_true")
    parser.add_argument("--json", action="store_true")
    args = parser.parse_args(argv)
    try:
        res = verify_binaries(args.singbox, args.caddy, live_leak=not args.skip_live_leak, ownlined_bin=args.ownlined)
        if args.json:
            print(json.dumps(res, indent=2, ensure_ascii=False))
        else:
            print(f"OK: sing-box ({len(res['singbox_checked'])} shapes) and caddy ({len(res['caddy_checked'])} shapes) verified ({res['engine']}).")
        return 0
    except Exception as exc:
        print(f"FAIL: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
