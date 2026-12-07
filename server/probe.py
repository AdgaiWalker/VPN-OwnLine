#!/usr/bin/env python3
"""每 60 秒探活一次，写 status.json（并发探活，无 shell 拼接）。"""
import base64
from concurrent.futures import ThreadPoolExecutor
import json
import os
import socket
import subprocess
import sys
import time

sys.path.insert(0, "/opt/web")
from nodekit import verify as verify_mod, logger  # noqa: E402

NODES = os.environ.get("LADDER_DATA", "/opt/web-data") + "/nodes.json"
OUT = os.environ.get("LADDER_DATA", "/opt/web-data") + "/status.json"

REMOTE_PROBE_PY = """
import base64, concurrent.futures, json, socket, subprocess, sys, time
targets = json.loads(base64.b64decode(sys.argv[2]).decode())
vantage_host = sys.argv[3] if len(sys.argv) > 3 else ""
vantage_name = base64.b64decode(sys.argv[4]).decode("utf-8", errors="replace") if len(sys.argv) > 4 else ""
def probe_one(t):
    host, port, sni = t["host"], int(t["port"]), t.get("sni") or t["host"]
    tcp_ms = None
    for _ in range(2):
        t0 = time.time()
        try:
            s = socket.create_connection((str(host), port), timeout=2.5)
            ms = max(1, int((time.time() - t0) * 1000))
            s.close()
            if tcp_ms is None or ms < tcp_ms: tcp_ms = ms
            if ms < 400: break
        except Exception: pass
    meta = {"self_probe": bool(host == vantage_host), "vantage": vantage_name}
    if tcp_ms is None: return t["name"], {"cn_ok": False, "cn_ms": 0, "cn_reason": "port", **meta}
    ok = False
    for attempt in range(2):
        try:
            so = subprocess.run(["openssl", "s_client", "-connect", "%s:%d" % (host, port), "-servername", sni], input="", capture_output=True, text=True, timeout=5).stdout or ""
            if ("Cipher is" in so) and ("Cipher is (NONE)" not in so): ok = True; break
        except Exception: pass
        if attempt == 0: time.sleep(0.2)
    return t["name"], ({"cn_ok": True, "cn_ms": tcp_ms, "cn_reason": "", **meta} if ok else {"cn_ok": False, "cn_ms": 0, "cn_reason": "tls", **meta})
with concurrent.futures.ThreadPoolExecutor(max_workers=max(1, len(targets))) as ex:
    print(json.dumps(dict(ex.map(probe_one, targets))))
"""


def cn_probe(nodes, preferred_vantage=None):
    all_dom = [n for n in nodes if isinstance(n, dict) and n.get("source") != "external" and n.get("enabled") is not False and not n.get("cleanup_pending") and n.get("host") and (n.get("role") in ("relay", "standalone") or n.get("region_type") == "cn" or (n.get("country") or "").upper() == "CN")]
    if not all_dom: return {}
    ordered, seen = [], set()
    def _push(c):
        if c and c.get("host") not in seen: seen.add(c.get("host")); ordered.append(c)
    if preferred_vantage:
        _push(next((n for n in all_dom if n.get("name") == preferred_vantage or n.get("host") == preferred_vantage), None))
    sp = os.environ.get("LADDER_DATA", "/opt/web-data") + "/settings.json"
    if os.path.exists(sp):
        try:
            pref = json.load(open(sp, "r", encoding="utf-8")).get("probe_vantage")
            if pref: _push(next((n for n in all_dom if n.get("name") == pref or n.get("host") == pref), None))
        except Exception: pass
    for n in sorted(all_dom, key=lambda x: 0 if x.get("health") == "ok" else 1): _push(n)
    targets = [{"name": n["name"], "host": n["host"], "port": int(n.get("port") or 443), "sni": n.get("sni") or ""} for n in nodes if n.get("type") != "hysteria2" and n.get("host")]
    if not targets: return {}
    script = base64.b64encode(REMOTE_PROBE_PY.encode("utf-8")).decode("ascii")
    payload = base64.b64encode(json.dumps(targets).encode("utf-8")).decode("ascii")
    for v in ordered:
        vb64 = base64.b64encode(str(v.get("name") or "").encode("utf-8")).decode("ascii")
        cmd = verify_mod.ssh_cmd(v.get("ssh_user") or "root", v["host"], timeout=6, port=v.get("ssh_port") or 22) + [f"python3 -c 'import base64,sys;exec(base64.b64decode(sys.argv[1]))' {script} {payload} {v['host']} {vb64}"]
        try:
            p = subprocess.run(cmd, capture_output=True, text=True, timeout=25)
            if p.returncode == 0:
                lines = (p.stdout or "").strip().splitlines()
                parsed = json.loads(lines[-1]) if lines else {}
                if parsed: return parsed
        except Exception: continue
    return {}


def tcp_ping(host, port, timeout=4):
    best = None
    for _ in range(2):
        t0 = time.time()
        try:
            s = socket.create_connection((str(host), int(port)), timeout=timeout)
            ms = max(1, int((time.time() - t0) * 1000))
            s.close()
            if best is None or ms < best: best = ms
            if ms < 400: break
        except Exception: pass
    return (True, best) if best is not None else (False, 0)


def tcp_ok(host, port, timeout=4):
    return tcp_ping(host, port, timeout=timeout)[0]


def tls_ok(host, port, sni):
    try:
        out = subprocess.run(["openssl", "s_client", "-connect", "%s:%s" % (host, int(port)), "-servername", sni or host], input="", capture_output=True, text=True, timeout=12).stdout or ""
    except Exception: return False
    return ("Cipher is" in out) and ("Cipher is (NONE)" not in out)


def probe_node(n, proxy_probe_fn=None, tcp_ping_fn=None, tls_ok_fn=None):
    if not isinstance(n, dict) or n.get("enabled") is False: return None
    is_hy2, host, port = n.get("type") == "hysteria2", n.get("host"), n.get("port")
    if not host or not port: return None
    has_creds = n.get("source") != "external" and ((is_hy2 and bool(n.get("password"))) or (not is_hy2 and bool(n.get("uuid") and n.get("pbk") and n.get("sid"))))
    do_tcp, do_tls = tcp_ping_fn or tcp_ping, tls_ok_fn or tls_ok
    if has_creds and (proxy_probe_fn is not None or os.path.exists(verify_mod.BIN)):
        res = (proxy_probe_fn or verify_mod.proxy_probe)(n) or {}
        exit_ip = str(res.get("exit_ip") or "").strip()
        if res.get("ok") and exit_ip:
            if n.get("isp") and exit_ip == str(host).strip():
                return {"ok": False, "ms": 0, "reason": "isp_leak", "exit_ip": exit_ip, "verified_by": "proxy"}
            return {"ok": True, "ms": max(1, int(res.get("ms") or 1)), "reason": "", "exit_ip": exit_ip, "verified_by": "proxy"}
        return {"ok": False, "ms": 0, "reason": ("proxy" if do_tcp(host, port)[0] else "port") if not is_hy2 else "proxy", "verified_by": "proxy"}
    if is_hy2: return None
    ok_tcp, tcp_ms = do_tcp(host, port)
    if not ok_tcp: return {"ok": False, "ms": 0, "reason": "port"}
    return {"ok": True, "ms": tcp_ms, "reason": ""} if do_tls(host, port, n.get("sni")) else {"ok": False, "ms": 0, "reason": "tls"}


def run_probe_cycle(nodes_path=NODES, out_path=OUT, preferred_vantage=None, proxy_probe_fn=None, cn_probe_fn=None, notify=True):
    with open(nodes_path, encoding="utf-8") as f: nodes = json.load(f)
    old_status = {}
    if os.path.exists(out_path):
        try: old_status = json.load(open(out_path, encoding="utf-8"))
        except Exception: pass
    named = [n for n in nodes if isinstance(n, dict) and n.get("name")]
    if len(named) > 1:
        with ThreadPoolExecutor(max_workers=min(8, len(named))) as ex:
            probed = list(ex.map(lambda n: (n["name"], probe_node(n, proxy_probe_fn=proxy_probe_fn)), named))
    else:
        probed = [(n["name"], probe_node(n, proxy_probe_fn=proxy_probe_fn)) for n in named]
    out = {}
    for name, st in probed:
        if st is None: continue
        out[name] = st
        old_n = old_status.get(name) or {}
        if old_n.get("ok") is True and st["ok"] is False: logger.log("ERROR", "PROBE", f"节点 [{name}] 变为不通 (原因={st['reason']})")
        elif old_n.get("ok") is False and st["ok"] is True: logger.log("SUCCESS", "PROBE", f"节点 [{name}] 恢复通畅 (延迟={st['ms']}ms)")
    for name, ci in ((cn_probe_fn or cn_probe)(nodes, preferred_vantage=preferred_vantage) or {}).items():
        if name in out and isinstance(ci, dict):
            out[name].update(ci)
            old_n = old_status.get(name) or {}
            if old_n.get("cn_ok") is True and ci.get("cn_ok") is False: logger.log("WARN", "PROBE", f"节点 [{name}] 国内握手失败 · 疑似被墙")
            elif old_n.get("cn_ok") is False and ci.get("cn_ok") is True: logger.log("SUCCESS", "PROBE", f"节点 [{name}] 国内连接已恢复 ({ci.get('cn_ms', 0)}ms)")
    out["_ts"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    tmp = out_path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(out, f, ensure_ascii=False); f.flush(); os.fsync(f.fileno())
    os.replace(tmp, out_path)
    if notify:
        for fn in (lambda: __import__("alert").check_and_notify(out), logger.rotate_if_needed):
            try: fn()
            except Exception: pass
    return out


def main(): run_probe_cycle()
if __name__ == "__main__": main()
