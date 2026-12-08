"""自测：装完之后，这台到底通不通（端口 → 握手 → 出口/落地）。"""
import ipaddress, json, os, random, re, socket, subprocess, tempfile, time, urllib.request

CTL_KEY, KNOWN_HOSTS, BIN = "/root/.ssh/node_ctl", "/opt/sing-box/known_hosts", "/opt/sing-box/sing-box"
PROBE_URLS, _CC_RE = ("https://api.ipify.org", "https://ipv4.icanhazip.com"), re.compile(r"[A-Z]{2}")


def ssh_cmd(user, host, timeout=10, port=22):
    cmd = ["ssh"] + (["-p", str(int(port))] if int(port or 22) != 22 else [])
    return cmd + ["-i", CTL_KEY, "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=accept-new", "-o", "UserKnownHostsFile=" + KNOWN_HOSTS, "-o", f"ConnectTimeout={int(timeout)}", f"{user or 'root'}@{host}"]


def tcp_ok(host, port, timeout=6, retries=4, retry_interval=0.25):
    try: p = int(port)
    except Exception: return False
    if not host or not (1 <= p <= 65535): return False
    t0, n = time.time(), max(1, retries)
    for i in range(n):
        try:
            with socket.create_connection((str(host), p), timeout=min(max(0.5, timeout - (time.time() - t0)), 2.0)): return True
        except Exception:
            if i < n - 1: time.sleep(retry_interval)
    return False


def tls_ok(host, port, sni, timeout=8):
    try:
        p = int(port)
        if not host or not (1 <= p <= 65535): return False
        h = str(host).strip()
        target = f"[{h}]:{p}" if (":" in h and not h.startswith("[")) else f"{h}:{p}"
        out = subprocess.run(["openssl", "s_client", "-connect", target, "-servername", sni or h], input="", capture_output=True, text=True, timeout=timeout + 4).stdout or ""
        return ("Cipher is" in out) and ("Cipher is (NONE)" not in out)
    except Exception: return False


def is_ip(s):
    try: ipaddress.ip_address(s); return True
    except Exception: return False


def remote_exit_ip(host, user="root", timeout=10, port=22):
    cmd = ssh_cmd(user, host, timeout=timeout, port=port) + ["curl -s --max-time 8 https://api.ipify.org || curl -s --max-time 8 https://ifconfig.me/ip"]
    try:
        out = (subprocess.run(cmd, capture_output=True, text=True, timeout=timeout + 8).stdout or "").strip().splitlines()
        return out[-1].strip() if out and is_ip(out[-1].strip()) else ""
    except Exception: return ""


def country_of(ip):
    if not is_ip(ip): return ""
    hdrs = {"User-Agent": "curl/8.0"}
    for url, is_json in ((f"https://ipwho.is/{ip}", True), (f"https://ipinfo.io/{ip}/country", False)):
        try:
            with urllib.request.urlopen(urllib.request.Request(url, headers=hdrs), timeout=6) as r: raw = r.read().decode("utf-8", errors="replace")
            if is_json:
                d = json.loads(raw)
                cc = str(d.get("country_code") or "").strip().upper()
                if d.get("success") is not False and _CC_RE.fullmatch(cc): return cc
            elif _CC_RE.fullmatch(cc := raw.strip().upper()): return cc
        except Exception: pass
    return ""


def _client_cfg(node, socks_port):
    if node.get("type") == "hysteria2":
        ob = {"type": "hysteria2", "tag": "out", "server": node["host"], "server_port": int(node.get("port") or 443), "password": node["password"], "tls": {"enabled": True, "server_name": node.get("sni") or node["host"], "alpn": ["h3"], "insecure": True}}
        if node.get("obfs_password"): ob["obfs"] = {"type": "salamander", "password": node["obfs_password"]}
    else:
        ob = {"type": "vless", "tag": "out", "server": node["host"], "server_port": int(node["port"]), "uuid": node["uuid"], "flow": node.get("flow") or "xtls-rprx-vision", "tls": {"enabled": True, "server_name": node.get("sni") or node["host"], "utls": {"enabled": True, "fingerprint": "chrome"}, "reality": {"enabled": True, "public_key": node["pbk"], "short_id": node["sid"]}}}
    return {"log": {"level": "error"}, "inbounds": [{"type": "socks", "tag": "in", "listen": "127.0.0.1", "listen_port": socks_port}], "outbounds": [ob]}


def proxy_probe(node, timeout=8):
    port, (fd, path), p = random.randint(20000, 45000), tempfile.mkstemp(prefix="ownline-px-", suffix=".json"), None
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f: json.dump(_client_cfg(node, port), f)
        p = subprocess.Popen([BIN, "run", "-c", path], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        deadline, ready = time.time() + 6, False
        while time.time() < deadline:
            if tcp_ok("127.0.0.1", port, timeout=0.5, retries=1): ready = True; break
            time.sleep(0.05)
        if not ready: return {"ok": False, "exit_ip": "", "ms": 0}
        for url in PROBE_URLS:
            r = subprocess.run(["curl", "-s", "--max-time", str(timeout), "--socks5-hostname", f"127.0.0.1:{port}", "-w", "\n%{time_starttransfer}", url], capture_output=True, text=True)
            lines = [ln.strip() for ln in (r.stdout or "").splitlines() if ln.strip()]
            ip = lines[0] if lines else ""
            if is_ip(ip):
                try: ms = max(1, int(float(lines[-1]) * 1000)) if len(lines) >= 2 else 1
                except Exception: ms = 1
                return {"ok": True, "exit_ip": ip, "ms": ms}
        return {"ok": False, "exit_ip": "", "ms": 0}
    except Exception: return {"ok": False, "exit_ip": "", "ms": 0}
    finally:
        if p is not None:
            try: p.terminate(); p.wait(timeout=5)
            except Exception:
                try: p.kill()
                except Exception: pass
        try: os.remove(path)
        except Exception: pass


proxy_exit_ip = lambda node, timeout=8: proxy_probe(node, timeout=timeout)["exit_ip"]


def run(node):
    host, port, sni, is_hy2 = node.get("host"), int(node.get("port") or 443), node.get("sni") or "", node.get("type") == "hysteria2"
    if not is_hy2:
        if not tcp_ok(host, port): return {"health": "port", "detail": "端口连不上"}
        if not tls_ok(host, port, sni): return {"health": "tls", "detail": "端口通但握手失败"}
    ip = proxy_exit_ip(node)
    if (node.get("role") or "exit") == "relay":
        if ip:
            cc = country_of(ip)
            return {"health": "ok", "exit_ip": ip, "exit_country": cc, "detail": "中转：经落地出网，出口 %s (%s)" % (ip, cc or "?")}
        landing = node.get("landing") or {}
        if landing.get("host") and tcp_ok(landing["host"], landing.get("port") or 443): return {"health": "landing", "detail": "入口和落地都通，但代理连不出去"}
        return {"health": "proxy", "detail": "入口通，但代理连不通"}
    if ip:
        cc = country_of(ip)
        if cc == "CN": return {"health": "role_mismatch", "exit_ip": ip, "exit_country": cc, "detail": "出口还在国内，这条帮不上你"}
        if node.get("isp") and ip == str(host or "").strip(): return {"health": "isp_leak", "exit_ip": ip, "exit_country": cc, "detail": "已挂载住宅代理但出口仍为机房 IP %s，存在泄漏风险" % ip}
        return {"health": "ok", "exit_ip": ip, "exit_country": cc, "detail": "出口 %s (%s)" % (ip, cc or "?")}
    if is_hy2 and tcp_ok(host, port): return {"health": "proxy", "detail": "机器活着，但 Hysteria2 连不通（UDP 端口未放行或密码不对）"}
    if remote_exit_ip(host, node.get("ssh_user") or "root", port=node.get("ssh_port") or 22): return {"health": "proxy", "detail": "机器活着，但代理连不通（密钥或路由不对）"}
    return {"health": "blocked", "detail": "代理和 SSH 都不通，可能被墙"}
