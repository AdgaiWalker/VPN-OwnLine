#!/usr/bin/env python3
import base64, datetime, fcntl, hmac, ipaddress as _ip, json, math, os, re, secrets
import socket as _socket, subprocess, sys, threading, time, urllib.parse, uuid
from collections import deque
from contextlib import suppress
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

WEB, DATA, MAX_BODY, _MAX_JOBS = "/opt/web", os.environ.get("LADDER_DATA", "/opt/web-data"), 1_000_000, 128
from nodekit import (  # noqa: E402
    advise as advise_mod, ai_feedback as ai_feedback_mod, hints as hints_mod, http_utils,
    installations as install_mod, join_token as join_token_mod, lifecycle as lifecycle_mod,
    links as links_mod, local_diag as local_diag_mod, logger, node_check_bridge,
    quota_guard as quota_mod, reconcile as reconcile_mod, remote_config as remote_cfg_mod,
    repair as repair_mod, subscriptions as subs_mod, system_updater as updater_mod,
    templates as templates_mod, verify as verify_mod,
)
from nodekit.node_manager import FileNodeStore, NodeManager, NodeManagerError  # noqa: E402
from nodekit.store import AtomicJsonStore  # noqa: E402
import reset_admin_password as password_mod  # noqa: E402
import tencent_discovery as tencent_discovery_mod  # noqa: E402

sys.path.insert(0, WEB)
NODES, CADDY, JOBS = os.path.join(DATA, "nodes.json"), "/etc/caddy/Caddyfile", {}
CHECKED_TARGETS = install_mod.CheckedTargets()
_INSTALL_LOCK, _PASSWORD_LOCK = threading.Lock(), threading.Lock()
INITIAL_PASSWORD_MARKER = Path(DATA) / ".initial-password-required"
_PASSWORD_ATTEMPTS = deque()
_PUBLIC_RATE_LIMITER = http_utils.SlidingWindowRateLimiter(max_requests=60, window_seconds=60.0)
_CADDY_TOKEN_LOCK, _CADDY_TOKEN_CACHE = threading.Lock(), {"key": None, "token": ""}
_RAW_JSON_LOCK, _RAW_JSON_CACHE = threading.Lock(), {}
_JSON_CACHE_LOCK, _JSON_CACHE = _RAW_JSON_LOCK, _RAW_JSON_CACHE
_SUB_HOST_RE = re.compile(r"^(?:[A-Za-z0-9.-]+|\[[0-9a-fA-F:]+\])(?::([0-9]{1,5}))?$")
_SUB_CTRL = ("\r", "\n", "\u2028", "\u2029", "\x00", ",")
_SNAPSHOT_PATHS = frozenset({"/status.json", "/servers.json", "/usage.json", "/quota.json", "/traffic_stats.json"})


class HardenedThreadingHTTPServer(ThreadingHTTPServer):
    allow_reuse_address, daemon_threads, request_queue_size, max_concurrent_requests = True, True, 64, 32

    def __init__(self, server_address, RequestHandlerClass, bind_and_activate=True):
        self._concurrency_sem = threading.BoundedSemaphore(self.max_concurrent_requests)
        super().__init__(server_address, RequestHandlerClass, bind_and_activate=bind_and_activate)

    def process_request_thread(self, request, client_address):
        try: super().process_request_thread(request, client_address)
        finally: self._concurrency_sem.release()

    def process_request(self, request, client_address):
        if not self._concurrency_sem.acquire(blocking=False):
            with suppress(OSError): request.sendall(b"HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
            return self.shutdown_request(request)
        try: super().process_request(request, client_address)
        except BaseException: self._concurrency_sem.release(); raise


def join_base_url(host):
    h = (host or "").strip()
    return ("https://" + h) if re.fullmatch(r"(?:[A-Za-z0-9.-]+|\[[0-9a-fA-F:]+\])(?::[0-9]{1,5})?", h) else None


node_manager = NodeManager(
    store=FileNodeStore(lambda: NODES), remote_cfg_mod=remote_cfg_mod, links_mod=links_mod,
    logger=logger, open_firewall_fn=lambda ip, port, proto="TCP": open_firewall(ip, port, proto), on_change=lambda: render(),
)
load_nodes, save_nodes, update_nodes, render = node_manager.list_nodes, node_manager.save_nodes, node_manager.update_nodes, (lambda: None)
_err = lambda h, status, msg, **kw: h._json(status, {"ok": False, "error": msg, **kw})
_ok = lambda h, **kw: h._json(200, {"ok": True, **kw})
_q = lambda qs, key, default="": (urllib.parse.parse_qs(qs).get(key) or [default])[0]
_load_json = lambda name, default: AtomicJsonStore.load(os.path.join(DATA, name), default=default)


def _invalidate_raw_cache(path):
    with _RAW_JSON_LOCK: _RAW_JSON_CACHE.pop(os.path.abspath(str(path)), None)


def _save_json(path, data):
    AtomicJsonStore.dump(path, data, indent=2)
    _invalidate_raw_cache(path)


def _prune_jobs():
    if len(JOBS) <= _MAX_JOBS: return
    for jid in [k for k, v in list(JOBS.items()) if v.get("state") not in ("queued", "running")]:
        JOBS.pop(jid, None)
        if len(JOBS) <= _MAX_JOBS: break


def get_sub_token():
    s = _load_json("settings.json", {})
    if isinstance(s, dict) and s.get("sub_token"): return str(s["sub_token"])
    try:
        st = os.stat(CADDY); key = (CADDY, st.st_mtime_ns, st.st_size, st.st_ino)
        with _CADDY_TOKEN_LOCK:
            if _CADDY_TOKEN_CACHE["key"] == key: return _CADDY_TOKEN_CACHE["token"]
        m = re.search(r"/s/([0-9a-fA-F]{8,64})", Path(CADDY).read_text(encoding="utf-8"))
        tok = m.group(1) if m else ""
        with _CADDY_TOKEN_LOCK: _CADDY_TOKEN_CACHE.update(key=key, token=tok)
        return tok
    except Exception: return ""


def _gen_node():
    binp = "/opt/sing-box/sing-box"
    try:
        uid = subprocess.check_output([binp, "generate", "uuid"], text=True).strip()
        kp = subprocess.check_output([binp, "generate", "reality-keypair"], text=True)
        priv, pub = re.search(r"PrivateKey:\s*(\S+)", kp).group(1), re.search(r"PublicKey:\s*(\S+)", kp).group(1)
    except Exception: raise RuntimeError("sing-box 密钥生成失败，未启动安装") from None
    cert, cert_key = remote_cfg_mod.generate_self_signed_cert_pem("www.apple.com")
    return {"uuid": uid, "private_key": priv, "pbk": pub, "sid": os.urandom(4).hex(), "sni": "www.apple.com",
            "hy2_password": os.urandom(12).hex(), "obfs_password": os.urandom(8).hex(), "hy2_sni": "www.apple.com",
            "hy2_cert_b64": base64.b64encode(cert.encode()).decode(), "hy2_key_b64": base64.b64encode(cert_key.encode()).decode(),
            "initial_password": secrets.token_urlsafe(16)}


def _write_job(jid, data, secret):
    return {**data, ("private_key" if data.get("auth_type") == "key" else "password"): secret}


def _consume_install_output(proc, j, spec):
    records, candidate = [], None
    for raw in proc.stdout:
        line = raw.rstrip("\n")
        if not line: continue
        if line.startswith("STEP "):
            parts = line.split(" ", 2); j["step"], j["stepname"] = int(parts[1]), (parts[2] if len(parts) > 2 else "")
        elif line.startswith("{"):
            ev = json.loads(line)
            if "delivery" in ev: candidate = ev["delivery"]
            elif ev.get("name") and ev.get("host"): records.append(ev)
            continue
        for k in ("password", "private_key", "passphrase", "control_secret"):
            if spec.get(k): line = line.replace(spec[k], "[redacted]")
        j["log"] = (j["log"] + [line])[-60:]
    return records, candidate


def run_job(jid, spec):
    j, proc, checked = JOBS[jid], None, spec.pop("checked_target", None)
    j["state"] = "running"
    try:
        if not checked: raise install_mod.InstallError("缺少已验证的安装目标")
        install_mod.CheckedTargets.recheck(checked, node_check_bridge.check)
        if not spec.get("dry_run"): install_mod.pin_known_host(checked, verify_mod.KNOWN_HOSTS)
        login, ident = checked["login"], checked["identity"]
        spec.update(ip=ident[0], user=login["username"], ssh_port=login["ssh_port"], password=login.get("password", ""),
                    private_key=login.get("private_key", ""), auth_type="key" if login.get("private_key") else "password",
                    passphrase=login.get("passphrase", ""), machine_id=ident[2], host_key_type=ident[3], host_key=ident[4])
        ports = {(int(spec.get("port") or 443), p) for p in ("TCP", "UDP")} | ({(80, "TCP"), (8443, "TCP")} if spec.get("self_bootstrap") else set())
        for port, proto in ([] if spec.get("dry_run") else sorted(ports)):
            try:
                if open_firewall(ident[0], port, proto=proto)[0] not in ("opened", "already"):
                    j["log"].append("云防火墙未确认放行 %s/%s，请核对云安全组" % (port, proto))
            except Exception: j["log"].append("云防火墙未确认，请核对云安全组")
        proc = subprocess.Popen(["/opt/web/addnode.sh", "--stdin"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, bufsize=1)
        proc.stdin.write(json.dumps(spec, ensure_ascii=False)); proc.stdin.close()
        records, candidate = _consume_install_output(proc, j, spec)
        if proc.wait() != 0: raise install_mod.InstallError("目标安装未完成，请检查服务器状态后重新检测")
        if spec.get("dry_run"): return j.update(state="done", warn="dry_run")
        main = next((n for n in records if n.get("type") != "hysteria2"), None)
        if not records or main is None: raise install_mod.InstallError("安装没有返回主节点，未交付资产" if records else "安装没有返回节点记录，未交付资产")
        for rec in records:
            rec.update(control_secret=spec["control_secret"], provenance_id=ident[0])
            ver = verify_mod.run(rec)
            rec.update(health=ver.get("health", "unknown"), health_detail=ver.get("detail", ""), **{k: ver[k] for k in ("exit_ip", "exit_country") if ver.get(k)})
            node_manager.add_node(rec)
            if rec is main: j["node"], j["verify"] = rec, ver
        if any(r.get("health") != "ok" for r in records): raise install_mod.InstallError("节点已安装但真实代理验收未通过，未交付可用资产")
        if spec.get("self_bootstrap"):
            if not candidate: raise install_mod.InstallError("独立后台未完成部署，未交付管理地址")
            delivery = install_mod.verify_delivery(candidate, ident[0], spec["node"]["initial_password"])
            delivery["deep_links"] = links_mod.build_deep_links(delivery["direct_sub_url"], name=main["name"])
            j["delivery"] = delivery
        else: j["delivery"] = {"kind": "managed_node", "node_name": main["name"]}
        j["state"] = "done"
    except Exception as exc:
        j.update(state="error", error=str(exc) if isinstance(exc, install_mod.InstallError) else "安装或验收未完成，请重新检查服务器状态", error_code=type(exc).__name__)
        j.pop("delivery", None)
    finally:
        if proc is not None and proc.poll() is None:
            proc.terminate()
            try: proc.wait(timeout=5)
            except subprocess.TimeoutExpired: proc.kill()
        if checked: checked["login"].clear()
        spec.clear()
        with _INSTALL_LOCK: _prune_jobs()


_has_bad_chars = lambda s, extra="": any(ch.isspace() or ord(ch) < 32 or ord(ch) == 127 or ch in extra for ch in s)


def _clean_sub_netloc(raw_host):
    if not isinstance(raw_host, str) or any(ch in raw_host for ch in _SUB_CTRL): return None
    s = raw_host.strip(); m = _SUB_HOST_RE.fullmatch(s) if (s and not _has_bad_chars(s)) else None
    return s if (m and (m.group(1) is None or 1 <= int(m.group(1)) <= 65535)) else None


def _split_netloc_port(netloc):
    m = _SUB_HOST_RE.fullmatch(netloc or "")
    return (netloc[:-(len(m.group(1)) + 1)], int(m.group(1))) if (m and m.group(1) is not None) else (netloc, None)


def _valid_non_default_port(raw_port):
    if raw_port is None or isinstance(raw_port, bool): return None
    try: p = int(raw_port); return p if (1 <= p <= 65535 and p not in (80, 443)) else None
    except (TypeError, ValueError): return None


def _derive_subscription_urls(settings, host_header, forwarded_proto, path, qs):
    settings = settings if isinstance(settings, dict) else {}
    s_dom, hdr = _clean_sub_netloc(str(settings.get("domain") or "")), _clean_sub_netloc(host_header)
    if s_dom:
        if _split_netloc_port(s_dom)[1] is not None: netloc = s_dom
        else:
            raw_sp = settings.get("sub_port"); sp = _valid_non_default_port(raw_sp)
            if sp is not None: netloc = f"{s_dom}:{sp}"
            else:
                try: is_def = raw_sp is not None and not isinstance(raw_sp, bool) and int(raw_sp) in (80, 443)
                except (TypeError, ValueError): is_def = False
                vhp = None if is_def else _valid_non_default_port(_split_netloc_port(hdr)[1])
                netloc = f"{s_dom}:{vhp}" if vhp is not None else s_dom
    else:
        if not hdr: return None, None
        netloc = hdr
    host_only = (netloc[1:].split("]", 1)[0] if netloc.startswith("[") else netloc.split(":", 1)[0]).lower()
    proto = str(forwarded_proto or "").split(",")[0].strip().lower()
    scheme = ("https" if proto == "https" else "http") if host_only in ("localhost", "127.0.0.1", "::1") else "https"
    if not isinstance(path, str) or any(ch in path for ch in _SUB_CTRL): return None, None
    cpath = path.strip()
    if not cpath or _has_bad_chars(cpath): return None, None
    pairs = [] if (not isinstance(qs, str) or any(ch in qs for ch in _SUB_CTRL[:5])) else [(k, v) for k, v in urllib.parse.parse_qsl(qs, keep_blank_values=False) if not _has_bad_chars(k + v, ",")]
    cqs, bpath = urllib.parse.urlencode(pairs), next((cpath[:-len(s)] for s in ("/shadowrocket", "/sr.conf", "/sr", "/clash") if cpath.endswith(s)), cpath)
    sqs = urllib.parse.urlencode([(k, v) for k, v in pairs if k.lower() != "target"])
    return f"{scheme}://{netloc}{cpath}" + (f"?{cqs}" if cqs else ""), f"{scheme}://{netloc}{bpath}" + (f"?{sqs}" if sqs else "")


def _build_sub_url(settings, host_header):
    tok, dom, port = settings.get("sub_token") or get_sub_token(), settings.get("domain") or (host_header or "").split(":")[0] or "localhost", settings.get("sub_port")
    pp = ("" if int(port) in (80, 443) else f":{port}") if port else (":8443" if (":8443" in (host_header or "") or (dom and dom != "localhost" and not (host_header or "").endswith(":443"))) else "")
    return dom, tok, f"https://{dom}{pp}/s/{tok}"


def _valid_host(h):
    if not h or len(h) > 253: return False
    try: _ip.ip_address(h); return True
    except Exception: return re.fullmatch(r"[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)+", h) is not None


def open_firewall(ip, port, proto="TCP"):
    import providers; return providers.open_port(ip, port, proto=proto)[:2]


def port_reachable(host, port, timeout=6):
    try:
        with _socket.create_connection((host, int(port)), timeout=timeout): return True
    except Exception: return False


def _write_status_file(status):
    sp = os.path.join(DATA, "status.json")
    status["_ts"] = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    AtomicJsonStore.dump(sp, status, indent=None)
    _invalidate_raw_cache(sp)


def _sync_status_entry(name, ok, reason=""):
    if not name or not os.path.isdir(DATA): return
    with suppress(OSError):
        st = _load_json("status.json", {}); st = st if isinstance(st, dict) else {}
        e = dict(st.get(name) or {}) if isinstance(st.get(name), dict) else {}
        e["ok"] = bool(ok)
        e.pop("reason", None) if ok else (e.__setitem__("reason", reason) if reason else None)
        st[name] = e; _write_status_file(st)


def verify_node(node):
    r = verify_mod.run(node)
    def _apply(nodes):
        for n in nodes:
            if n.get("name") == node.get("name"):
                n["health"] = r["health"]
                if r.get("exit_ip"): n["exit_ip"], n["exit_country"] = r["exit_ip"], r.get("exit_country", "")
                if r.get("detail"): n["health_detail"] = r["detail"]
        return nodes
    update_nodes(_apply); _sync_status_entry(node.get("name"), r.get("health") == "ok", reason=r.get("health") or ""); render()
    return r


def verify_async(name):
    def _run():
        with suppress(Exception):
            if node := next((n for n in load_nodes() if n.get("name") == name), None): verify_node(node)
    threading.Thread(target=_run, daemon=True).start()


def nodes_with_advice():
    status, usage, iph = _load_json("status.json", {}), _load_json("usage.json", {}), _load_json("iphealth.json", {})
    iph, all_nodes, out = (iph if isinstance(iph, dict) else {}), load_nodes(), []
    for raw in all_nodes:
        n, host = dict(raw), raw.get("host")
        u_data = usage.get(host) if isinstance(usage.get(host), dict) else {}
        ip_info = iph.get(n.get("exit_ip") or host) or iph.get(host)
        ip_info = ip_info if isinstance(ip_info, dict) else None
        if ip_info is not None: n["iphealth"] = ip_info
        if (rday := quota_mod.parse_reset_day(n.get("reset_day") or u_data.get("reset_day") or u_data.get("end"))) is not None: n["reset_day"] = rday
        n.update(advice=advise_mod.advise(n, status.get(n.get("name")), u_data, iphealth=ip_info, nodes=all_nodes),
                 lifecycle=lifecycle_mod.get_lifecycle_state(n), capability=reconcile_mod.node_capability(n))
        out.append(n)
    return out


def _send_bytes(h, code, data, ctype=None, headers=()):
    h.send_response(code)
    if ctype: h.send_header("Content-Type", ctype)
    for k, v in headers: h.send_header(k, v)
    h.send_header("Content-Length", str(len(data))); h.end_headers()
    if data: h.wfile.write(data)


def _serve_snapshot_json(h, filename):
    path = os.path.abspath(os.path.join(DATA, filename))
    try:
        st = os.stat(path); sig = (st.st_dev, st.st_ino, st.st_mtime_ns, st.st_size)
    except FileNotFoundError:
        _invalidate_raw_cache(path); return _err(h, 404, "状态快照尚未生成")
    except OSError:
        _invalidate_raw_cache(path); return _err(h, 503, "状态快照暂不可用")
    with _RAW_JSON_LOCK:
        hit = _RAW_JSON_CACHE.get(path)
        raw = hit[1] if (hit is not None and hit[0] == sig) else None
    if raw is None:
        try:
            raw = Path(path).read_bytes()
            json.loads(raw.decode("utf-8"))
        except FileNotFoundError:
            _invalidate_raw_cache(path); return _err(h, 404, "状态快照尚未生成")
        except (OSError, ValueError):
            _invalidate_raw_cache(path); return _err(h, 503, "状态快照暂不可用")
        with _RAW_JSON_LOCK:
            if len(_RAW_JSON_CACHE) >= 32 and path not in _RAW_JSON_CACHE: _RAW_JSON_CACHE.pop(next(iter(_RAW_JSON_CACHE)), None)
            _RAW_JSON_CACHE[path] = (sig, raw)
    http_utils.send_raw_json(h, 200, raw)


def _nm_call(h, fn, ok_fn=None):
    try: resp = fn(); return h._json(200, ok_fn(resp) if ok_fn else resp)
    except NodeManagerError as e: return _err(h, e.status_code, e.message, **(e.data or {}))


def _qint(q, key, default):
    try: return int((q.get(key) or [str(default)])[0])
    except Exception: return default


def _get_join_script(h, path):
    if not _PUBLIC_RATE_LIMITER.allow(http_utils.extract_client_ip(h) or "local"): return _err(h, 429, "请求过于频繁，请稍后再试")
    tok = path.split("/join/", 1)[1].strip(); info = join_token_mod.verify_token(tok)
    if not info: return _send_bytes(h, 404, b"Error: Token is invalid or expired\n", "text/plain; charset=utf-8")
    base = join_base_url(h.headers.get("Host") or "127.0.0.1")
    if not base: return _err(h, 400, "无效的主控地址")
    script = join_token_mod.generate_install_script(token=tok, server_url=base, role=info.get("role", "exit"), landing=info.get("landing"), port=info.get("port"))
    _send_bytes(h, 200, script.encode("utf-8"), "text/plain; charset=utf-8", (("Cache-Control", "no-store"),))


def _get_user(h, _qs=""):
    user, auth = "", h.headers.get("Authorization", "")
    if auth.startswith("Basic "):
        with suppress(Exception):
            cred = base64.b64decode(auth[6:].strip()).decode("utf-8", errors="ignore")
            user = cred.split(":", 1)[0] if ":" in cred else ""
    if not user and password_mod.CADDYFILE.exists():
        with suppress(Exception):
            raw = password_mod.CADDYFILE.read_text(encoding="utf-8")
            try: _, user, _ = password_mod.inspect_credentials(raw)
            except Exception:
                m = re.search(r"basic_auth\s*\{[^}]*?([A-Za-z0-9_.-]{1,64})\s+\$2[aby]?\$", raw, re.DOTALL)
                user = m.group(1) if m else ""
    return _ok(h, username=user or "admin")


def _get_subscription(h, path, qs):
    cip = http_utils.extract_client_ip(h)
    if not _PUBLIC_RATE_LIMITER.allow(cip or "local"): return _err(h, 429, "请求过于频繁，请稍后再试")
    tok, parts = get_sub_token(), path.split("/")
    req_tok = parts[2] if (path.startswith("/s/") and len(parts) > 2) else ""
    if not tok or not req_tok or not hmac.compare_digest(req_tok, tok):
        logger.log("WARN", "SUB", f"非法订阅请求 (IP={cip})"); return _err(h, 404, "invalid subscription token")
    ua, settings, host_hdr = h.headers.get("User-Agent", "Unknown"), _load_json("settings.json", {}), h.headers.get("Host") or ""
    settings = settings if isinstance(settings, dict) else {}
    cfg_url, sub_url = _derive_subscription_urls(settings, host_hdr, h.headers.get("X-Forwarded-Proto") or "", path, qs)
    resp = subs_mod.SubscriptionEngine.handle_request(
        nodes=load_nodes(), path=path, qs=qs, user_agent=ua, usage_data=_load_json("usage.json", {}),
        direct_domains=settings.get("direct_domains"), panel_domain=settings.get("domain") or host_hdr, config_url=cfg_url, sub_url=sub_url)
    if resp.get("status") == 200:
        logger.log("INFO", "SUB", f"拉取订阅 (IP={cip}, 格式={resp['format']}, 场景={resp['profile']}, UA={ua[:30]}, 节点数={resp['node_count']})")
    h.send_response(resp["status"])
    for hk, hv in resp["headers"]: h.send_header(hk, hv)
    h.end_headers(); h.wfile.write(resp["body"])


def _get_backup(h, _qs=""):
    nodes = load_nodes()
    data = {"ok": True, "exported_at": datetime.datetime.now(datetime.timezone.utc).isoformat(), "node_count": len(nodes),
            "nodes": nodes, "sub_token": get_sub_token(), "links": [subs_mod.node_uri(n) for n in nodes if subs_mod.in_subscription(n)]}
    _send_bytes(h, 200, json.dumps(data, ensure_ascii=False, indent=2).encode("utf-8"), "application/json; charset=utf-8",
                (("Content-Disposition", 'attachment; filename="ladder-nodes-backup.json"'), ("Cache-Control", "no-store")))


def _get_qr(h, qs):
    raw_url = _q(qs, "url") or _build_sub_url(_load_json("settings.json", {}), h.headers.get("Host"))[2]
    with suppress(Exception):
        p = subprocess.run(["qrencode", "-o", "-", "-s", "8", "-m", "2", "-t", "PNG", raw_url], capture_output=True, timeout=5)
        if p.returncode == 0 and p.stdout: return _send_bytes(h, 200, p.stdout, "image/png", (("Cache-Control", "private, no-cache"),))
    static_qr = os.path.join(WEB, "qr-sub.png")
    if os.path.exists(static_qr):
        with suppress(Exception): return _send_bytes(h, 200, Path(static_qr).read_bytes(), "image/png", (("Cache-Control", "private, no-cache"),))
    return _err(h, 404, "QR code unavailable")


def _get_ux_summary(h, qs):
    report = ai_feedback_mod.analyze_ux_episodes(local_diag_mod.read_bounded_jsonl(os.path.join(DATA, "ux_episodes.jsonl"), limit=200))
    fmt, acc = _q(qs, "format").strip().lower(), str(h.headers.get("Accept") or "").lower()
    if fmt == "html" or (fmt != "json" and "text/html" in acc and "application/json" not in acc):
        return _send_bytes(h, 200, ai_feedback_mod.render_ux_summary_html(report, back_href="/").encode("utf-8"),
                           "text/html; charset=utf-8", (("Cache-Control", "no-store"), ("X-Content-Type-Options", "nosniff")))
    return h._json(200, report)


def _get_relay_status(h, _qs=""):
    nodes, status = load_nodes(), _load_json("status.json", {})
    relay = next((n for n in nodes if n.get("role") == "relay"), None)
    exits = [n for n in nodes if n.get("type") != "hysteria2" and n.get("role") not in ("relay", "standalone") and (n.get("exit_country") or "").upper() != "CN"]
    lp, landing = dict((relay or {}).get("landing_policy") or {}), dict((relay or {}).get("landing") or {})
    mk = lambda src: {"host": src["host"], "name": src.get("name") or src["host"], "port": src.get("port", 443)}
    pri = lp.get("primary") or (mk(landing) if landing.get("host") else (mk(exits[0]) if exits else None))
    fb = lp.get("fallback") or (mk(exits[1]) if len(exits) > 1 and pri and exits[1].get("host") != pri.get("host") else None)
    view = lambda c: ({"name": c.get("name"), "host": c.get("host"), "ok": (status.get(c.get("name") or "") or {}).get("ok", True), "ms": (status.get(c.get("name") or "") or {}).get("ms")} if c else None)
    return _ok(h, configured=relay is not None, node=(relay or {}).get("name"), landing_policy=lp, primary=view(pri),
               fallback=view(fb), active_target=lp.get("active_target") or landing.get("host") or (pri or {}).get("host"), auto_failover=bool(pri and fb))


def _get_quota_guard(h, _qs=""):
    usage = _load_json("usage.json", {})
    fresh, ev, stopped, by_host = quota_mod.usage_is_fresh(usage), quota_mod.evaluate_all(usage), quota_mod.stopped_hosts(), {}
    for node in load_nodes():
        if node.get("host"): by_host.setdefault(node["host"], []).append(node)
    guards = []
    for ip, hnodes in by_host.items():
        node, u, raw_u = hnodes[0], ev.get(ip) or quota_mod.evaluate_instance_quota(None), (usage.get(ip) if isinstance(usage.get(ip), dict) else {})
        used, total, pct = (u.get("used_gb") if u.get("used_gb") is not None else raw_u.get("used")), u.get("total_gb"), u.get("percent")
        if total is None and not isinstance(raw_u.get("total"), bool) and raw_u.get("total") is not None:
            with suppress(TypeError, ValueError):
                if math.isfinite(pt := float(raw_u["total"])) and pt > 0: total = pt
        if pct is None and used is not None and total:
            with suppress(TypeError, ValueError):
                if math.isfinite(pu := float(used)) and pu >= 0: pct = round((pu / float(total)) * 100.0, 1)
        guards.append({"ip": ip, "name": node.get("name", ip), "used_gb": used, "total_gb": total, "percent": pct,
                       "status": u.get("status", "unknown"), "stale": not fresh, "source": raw_u.get("source", "cloud_api"),
                       "control_supported": all(quota_mod.supports_quota_control(n) for n in hnodes), "paused": ip in stopped,
                       "reset_day": u.get("reset_day") or quota_mod.parse_reset_day(node.get("reset_day") or raw_u.get("reset_day") or raw_u.get("end"))})
    return _ok(h, watermarks=ev.get("_summary", {}).get("watermarks", {"warning": 75, "tripped": 85}), usage_fresh=fresh, guards=guards)


def _get_job(h, qs, sanitized=False):
    jid = _q(qs, "id")
    if sanitized and not re.fullmatch(r"[a-f0-9]{12}", jid): return _err(h, 400, "任务编号无效")
    j = JOBS.get(jid)
    if not j: return _err(h, 404, "任务状态未知" if sanitized else "job not found")
    if sanitized:
        res = {"state": j.get("state", "unknown"), "step": j.get("step", 0), "stepname": j.get("stepname", ""), "health": (j.get("verify") or {}).get("health", "unknown")}
        if j.get("error"): res.update(error=j["error"], error_code=j.get("error_code", "INSTALL_FAILED"))
        if j.get("delivery"): res["delivery"] = j["delivery"]
        return _ok(h, **res)
    return _ok(h, state=j["state"], step=j.get("step", 0), stepname=j.get("stepname", ""), log=j["log"][-14:],
               **{k: j[k] for k in ("node", "warn", "error", "hint", "verify", "delivery") if j.get(k)})


def _get_settings(h, _qs=""):
    s = _load_json("settings.json", {}); dom, tok, sub_url = _build_sub_url(s, h.headers.get("Host"))
    return _ok(h, version=updater_mod.CURRENT_VERSION, domain=dom, sub_token=tok, sub_url=sub_url, probe_vantage=s.get("probe_vantage"),
               quota_threshold=quota_mod.quota_threshold(), tencent_discovery=True, tencent_configured=os.path.exists(os.path.join(DATA, "tc.json")),
               backup_restore_supported=True, node_check_supported=node_check_bridge.available())


def _get_traffic_stats(h, _qs=""):
    from nodekit import traffic_stats as ts_mod
    return h._json(200, ts_mod.aggregate_all_traffic_stats(_load_json("usage.json", {}), _load_json("traffic_history.json", {}), active_nodes=load_nodes(), breaker_threshold_pct=quota_mod.quota_threshold()))


def _post_password_change(h, body):
    old, new, confirm, req_user = body.get("current"), body.get("new"), body.get("confirm"), body.get("username")
    new_user = req_user.strip() if isinstance(req_user, str) and req_user.strip() else None
    if new_user and not re.fullmatch(r"[A-Za-z0-9_.-]{1,64}", new_user): return _err(h, 400, "用户名格式无效，仅支持 1-64 位字母、数字、下划线、点或横线")
    changing_pw = bool(new or confirm)
    if changing_pw:
        try: ok = (isinstance(old, str) and isinstance(new, str) and isinstance(confirm, str) and new == confirm and (new != old or bool(new_user)) and len(new) >= 12 and len(new.encode()) <= 72 and not any(c in new for c in "\r\n\x00"))
        except UnicodeEncodeError: ok = False
        if not ok: return _err(h, 400, "新密码至少 12 位，两次输入一致且不能与原密码相同")
    elif not isinstance(old, str) or not new_user: return _err(h, 400, "请输入当前密码以验证身份")
    if not _PASSWORD_LOCK.acquire(blocking=False): return _err(h, 409, "密码修改正在进行，请稍后重试")
    try:
        now = time.monotonic()
        while _PASSWORD_ATTEMPTS and _PASSWORD_ATTEMPTS[0] < now - 300: _PASSWORD_ATTEMPTS.popleft()
        if len(_PASSWORD_ATTEMPTS) >= 5: return _err(h, 429, "尝试次数过多，请稍后再试")
        _PASSWORD_ATTEMPTS.append(now)
        with open(password_mod.LOCKFILE, "w", encoding="utf-8") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            cfg = password_mod.CADDYFILE.read_text(encoding="utf-8")
            domain, cur_user, _ = password_mod.inspect_credentials(cfg)
            if "# ownline-managed-password-v1\n" not in cfg or not password_mod.local_login(domain, old, "/change-password", username=cur_user):
                return _err(h, 403, "当前密码不正确或配置不受支持")
            target_user = new_user or cur_user
            password_mod.reset(password_mod.CADDYFILE, new if changing_pw else old, username=target_user)
            INITIAL_PASSWORD_MARKER.unlink(missing_ok=True)
        _PASSWORD_ATTEMPTS.clear()
        return _ok(h, message="凭据已修改，请使用新凭据重新登录", username=target_user)
    except (OSError, RuntimeError, ValueError, subprocess.SubprocessError): return _err(h, 500, "暂时无法确认结果，请先尝试新密码；仍无法登录时在服务器终端检查")
    finally: _PASSWORD_LOCK.release()


def _post_feedback(h, body):
    fb_type = local_diag_mod.redact_text((body.get("type") or "general").strip()[:32])
    msg, raw_diag = (body.get("message") or "").strip(), body.get("diagnostics")
    if not msg:
        if not raw_diag: return _err(h, 400, "反馈内容不能为空")
        msg = "一键现场诊断上报（未填写文字描述）"
    if len(msg) > 4000: return _err(h, 400, "反馈内容过长，请控制在 4000 字以内")
    entry = {"id": str(uuid.uuid4())[:8], "ts": datetime.datetime.now(datetime.timezone.utc).isoformat(), "type": fb_type,
             "message": local_diag_mod.redact_text(msg), "contact": local_diag_mod.redact_text((body.get("contact") or "").strip()[:128]),
             "diagnostics": local_diag_mod.sanitize_feedback_diagnostics(raw_diag)}
    try: local_diag_mod.append_bounded_jsonl(os.path.join(DATA, "feedback.jsonl"), entry, max_lines=500, max_bytes=1024 * 1024)
    except Exception as e: logger.log("ERROR", "FEEDBACK", f"保存反馈失败: {e}"); return _err(h, 500, "反馈写入失败，请稍后重试")
    logger.log("INFO", "FEEDBACK", f"收到新反馈 [{fb_type}]")
    return _ok(h, message="反馈已收到，感谢您的建议与支持！", id=entry["id"])


def _post_quota_reconcile(h, body):
    from nodekit import traffic_stats as ts_mod
    raw_off = body.get("official_gb")
    if isinstance(raw_off, bool) or raw_off in (None, ""): return _err(h, 400, "请输入云控制台账单已用流量（GB）")
    try: official_gb = float(raw_off)
    except (TypeError, ValueError): return _err(h, 400, "流量数值格式无效")
    raw_rday, official_rday = body.get("official_reset_day"), None
    if raw_rday not in (None, ""):
        official_rday = quota_mod.parse_reset_day(raw_rday)
        if official_rday is None: return _err(h, 400, "账单重置日须为 1 到 31 的整数")
    hf = (body.get("host") or "").strip() or None
    usage, history, active = _load_json("usage.json", {}), _load_json("traffic_history.json", {}), load_nodes()
    report = ts_mod.aggregate_all_traffic_stats(usage, history, active_nodes=active, breaker_threshold_pct=quota_mod.quota_threshold())
    nmap = report.get("nodes") if isinstance(report.get("nodes"), dict) else {}
    panel_gb = float((nmap[hf].get("used_gb") if hf and isinstance(nmap.get(hf), dict) else (report.get("total") or {}).get("this_month_gb")) or 0.0)
    cands = ([v.get("reset_day") for k, v in (usage.items() if isinstance(usage, dict) else ()) if not str(k).startswith("_") and isinstance(v, dict) and (not hf or k == hf)] +
             [n.get("reset_day") for n in (active or ()) if isinstance(n, dict) and n.get("reset_day") is not None and (not hf or (n.get("host") or n.get("ip")) == hf)] +
             ([nmap[hf].get("end")] if hf and isinstance(nmap.get(hf), dict) else [v.get("end") for v in nmap.values() if isinstance(v, dict) and v.get("end")]))
    panel_rday = next((r for r in (quota_mod.parse_reset_day(c) for c in cands) if r is not None), None)
    try: return _ok(h, **quota_mod.reconcile_billing(panel_gb, official_gb, panel_reset_day=panel_rday, official_reset_day=official_rday))
    except ValueError as e: return _err(h, 400, str(e))


def _post_domain_change(h, body):
    dom = re.sub(r"^[a-z0-9+.-]+://", "", (body.get("domain") or "").strip().lower()).split("/", 1)[0].split("?", 1)[0].split("#", 1)[0].strip()
    dom = (dom.split(":", 1)[0].strip() if (":" in dom and not dom.startswith("[")) else dom).rstrip(".")
    kw = {"settings_path": os.path.join(DATA, "settings.json"), "qr_out": os.path.join(WEB, "qr-sub.png"),
          "skip_dns_check": bool(body.get("skip_dns_check")) if "skip_dns_check" in body else False, **({} if "skip_dns_check" in body else {"auto_dns_fallback": True})}
    try:
        res = password_mod.change_domain(password_mod.CADDYFILE, dom, **kw)
        logger.log("INFO", "DOMAIN", f"管理域名已切换为 {res['domain']}"); return _ok(h, **res)
    except ValueError as e: return _err(h, 400, str(e))
    except RuntimeError as e: return _err(h, 409, str(e))
    except OSError: return _err(h, 500, "域名切换未能完成，原配置保持不变")


def _post_rotate(h, body):
    msg = "旧订阅地址已失效；已连接的设备不受影响（要踢人请用「更换密钥」）"
    if body.get("dry_run"): return _ok(h, dry_run=True, message=msg, would="作废旧订阅地址并生成新地址")
    try:
        settings = _load_json("settings.json", {}); settings["sub_token"] = secrets.token_hex(32)
        _save_json(os.path.join(DATA, "settings.json"), settings)
        _, _, new_url = _build_sub_url(settings, h.headers.get("Host"))
        with suppress(Exception): subprocess.run(["qrencode", "-o", os.path.join(WEB, "qr-sub.png"), "-s", "12", "-m", "2", new_url], check=False, timeout=10)
        render(); logger.log("WARN", "ADMIN", "已轮换订阅凭据"); return _ok(h, url=new_url, message=msg)
    except Exception as e: return _err(h, 500, str(e))


def _post_restore(h, body):
    inc = body.get("nodes")
    if not isinstance(inc, list) or not inc:
        return _err(h, 400, "备份格式不正确：缺少 nodes 节点数组" if not isinstance(inc, list) else "备份文件中不包含任何节点")
    valid = []
    for item in inc:
        if not isinstance(item, dict) or not item.get("host") or not item.get("port"): return _err(h, 400, "备份含无效节点，未进行恢复")
        valid.append({k: v for k, v in item.items() if k != "quota_control_managed"})
    tok = body.get("sub_token")
    if tok not in (None, "") and (not isinstance(tok, str) or not re.fullmatch(r"[0-9a-fA-F]{8,64}", tok)): return _err(h, 400, "备份中的订阅凭据无效，未进行恢复")
    save_nodes(valid)
    if tok:
        try: settings = _load_json("settings.json", {}); settings["sub_token"] = tok; _save_json(os.path.join(DATA, "settings.json"), settings)
        except Exception: return _err(h, 500, "节点配置已写入，但订阅凭据恢复失败；请检查配置后重试")
    render(); logger.log("WARN", "ADMIN", f"恢复备份成功：还原了 {len(valid)} 个节点")
    return _ok(h, restored_count=len(valid), message=f"已恢复 {len(valid)} 个节点配置，请检查服务器实际状态")


def _post_join_token(h, body):
    raw_role = (body.get("role") or "exit").strip().lower()
    role = raw_role if raw_role in ("exit", "relay", "auto") else "exit"
    port, landing = (int(body["port"]) if body.get("port") else (8443 if role == "relay" else 443)), None
    if role in ("relay", "auto"):
        exits = [n for n in load_nodes() if n.get("role") != "relay" and n.get("type") != "hysteria2" and (n.get("exit_country") or n.get("country") or "").upper() != "CN"]
        lh = (body.get("landing_host") or body.get("landing_name") or "").strip()
        tgt = next((n for n in exits if lh and (n.get("host") == lh or n.get("name") == lh)), None) or (exits[0] if exits else None)
        if tgt and tgt.get("uuid") and tgt.get("pbk") and tgt.get("sid"):
            landing = {"host": tgt["host"], "port": int(tgt.get("port") or 443), "uuid": tgt["uuid"], "sni": tgt.get("sni", "www.apple.com"), "pbk": tgt["pbk"], "sid": tgt["sid"], "name": tgt.get("name", "")}
        if role == "auto": role = "exit"
    rec = join_token_mod.create_token(name=(body.get("name") or "").strip(), role=role, landing=landing, port=port)
    base = join_base_url(h.headers.get("Host") or "127.0.0.1")
    if not base: return _err(h, 400, "无效的主控地址")
    return _ok(h, token=rec["token"], role=rec["role"], name=rec["name"], port=rec.get("port"), landing=rec.get("landing"),
               expires_at=rec["expires_at"], expires_in=int(rec["expires_at"] - rec["created_at"]),
               command=f"curl -fsSL --proto '=https' --proto-redir '=https' {base}/join/{rec['token']} | bash")


def _post_node_join(h, body):
    if not _PUBLIC_RATE_LIMITER.allow(http_utils.extract_client_ip(h) or "local"): return _err(h, 429, "请求过于频繁，请稍后再试")
    info = join_token_mod.consume_token((body.get("token") or "").strip())
    if not info: return _err(h, 403, "入网凭据无效或已过期，请重新生成")
    host = (body.get("host") or "").strip()
    if not host: return _err(h, 400, "缺少节点公网 IP/主机名")
    name, role = (info.get("name") or body.get("name") or "").strip() or f"node-{host.replace('.', '-')}", info.get("role") or body.get("role") or "exit"
    port, landing = int(body.get("port") or info.get("port") or (8443 if role == "relay" else 443)), info.get("landing") or body.get("landing")
    entry = {"name": name, "type": body.get("type") or "vless", "role": role, "host": host, "port": port, "uuid": body.get("uuid", ""),
             "pbk": body.get("pbk", ""), "sid": body.get("sid", ""), "sni": body.get("sni", "www.apple.com"), "network": "tcp",
             "flow": "xtls-rprx-vision", "status": "unknown", "source": "reverse_join", "health": "unknown", "joined_at": int(time.time()),
             "warp_enabled": False, "hy2_enabled": bool(body.get("hy2_password")) if role != "relay" else False}
    if landing:
        entry["landing"] = landing
        if landing.get("host"): entry["health_detail"], entry["exit_ip"] = f"中转：经落地出网，出口 {landing['host']}", landing["host"]
    try: node_manager.add_node(entry)
    except NodeManagerError as e: return _err(h, e.status_code, e.message, **(e.data or {}))
    if body.get("hy2_password") and role != "relay":
        try: node_manager.add_node({"name": f"{name}-HY2", "type": "hysteria2", "role": role, "host": host, "port": port, "password": body["hy2_password"], "obfs_password": body.get("obfs_password", ""), "sni": "www.apple.com", "source": "reverse_join", "enabled": True, "health": "unknown", "joined_at": int(time.time())})
        except Exception as e: logger.log("WARN", "JOIN", f"伴生 HY2 节点纳管跳过: {e}")
    return _ok(h, message=f"节点 {name} 反向自举纳管成功", node=entry)


def _post_probe_vantage(h, body):
    name, nodes = (body.get("name") or body.get("vantage") or "").strip(), load_nodes()
    tgt = next((n for n in nodes if (n.get("name") == name or n.get("host") == name) and (n.get("role") in ("relay", "standalone") or n.get("region_type") == "cn" or (n.get("country") or "").upper() == "CN")), None)
    if not tgt: return _err(h, 400, "未找到指定的国内探测基准节点")
    settings = _load_json("settings.json", {}); settings["probe_vantage"] = tgt["name"]
    _save_json(os.path.join(DATA, "settings.json"), settings); logger.log("INFO", "PROBE", "管理员切换国内探测基准锚点为 [%s]" % tgt["name"])
    with suppress(Exception):
        import probe as probe_mod
        if cn := probe_mod.cn_probe(nodes, preferred_vantage=tgt["name"]):
            status = _load_json("status.json", {})
            for k, v in cn.items():
                if k in status and isinstance(v, dict): status[k].update(v)
            _write_status_file(status)
    return _ok(h, vantage=tgt["name"])


def _post_repair(h, body):
    name, all_bad, nodes = (body.get("name") or "").strip(), bool(body.get("all_bad")), load_nodes()
    if not all_bad and not name: return _err(h, 400, "请指定节点名称或设置 all_bad=true")
    if all_bad:
        targets = [n for n in nodes if n.get("health") not in ("ok", "unknown") and n.get("source") != "external"]
        if not targets: return _ok(h, message="没有已识别为异常的节点", results=[])
    else:
        tgt = next((n for n in nodes if n.get("name") == name), None)
        if not tgt: return _err(h, 404, "没找到这个节点")
        targets = [tgt]
    results = []
    for t in targets:
        r = repair_mod.repair_node(t, master_secret=None); results.append(r)
        if r.get("requires_manual"): logger.log("WARN", "REPAIR", "节点 [%s] 需要人工检查；未执行远程操作" % t.get("name")); continue
        def _apply(ns, _t=t, _r=r):
            for n in ns:
                if n.get("name") == _t.get("name"):
                    n["health"] = _r.get("after") or "ok"
                    for k, rk in (("exit_ip", "exit_ip"), ("health_detail", "detail")):
                        if _r.get(rk): n[k] = _r[rk]
            return ns
        update_nodes(_apply); after = r.get("after") or "ok"; ok = bool(r.get("ok")) or after == "ok"
        _sync_status_entry(t.get("name"), ok, reason="" if ok else after)
        logger.log("INFO" if r.get("ok") else "WARN", "REPAIR", "自愈节点 [%s]: %s -> %s (%s)" % (t.get("name"), r.get("before"), r.get("after"), r.get("detail")))
    if any(not x.get("requires_manual") for x in results): render()
    return _ok(h, all_ok=all(x.get("ok") for x in results), results=results)


def _post_addnode(h, body):
    checked = None
    try:
        if body.get("check_ticket"): checked = CHECKED_TARGETS.take(body["check_ticket"])
        else:
            login = {"host": body.get("ip"), "username": body.get("user") or "root", "ssh_port": body.get("ssh_port") or 22, "password": body.get("pass") or "", "private_key": body.get("private_key") or "", "passphrase": body.get("passphrase") or "", "fingerprint": body.get("fingerprint") or ""}
            resp = node_check_bridge.check(login)
            if not resp.get("ok"): return _err(h, 409, resp.get("message", "请先完成连接和指纹检查"), code=resp.get("code", "CHECK_REQUIRED"), fingerprint=resp.get("fingerprint", ""))
            checked = CHECKED_TARGETS.take(CHECKED_TARGETS.remember(login, resp["result"]))
        ip, name, role, port = checked["identity"][0], str(body.get("name") or "节点-" + checked["identity"][0]).strip(), body.get("role") or "auto", int(body.get("port") or 443)
        if not name or len(name) > 128 or any(ord(c) < 32 for c in name) or role not in ("auto", "exit", "relay") or not 1 <= port <= 65535: raise install_mod.InstallError("节点名称、角色或端口无效")
        existing = load_nodes()
        if any(n.get("name") in (name, name + "-HY2") or n.get("host") == ip for n in existing): raise install_mod.InstallError("该节点名称或服务器已在管理列表中，请先核对")
        if role == "exit" and next((s for s in _load_json("servers.json", {}).get("servers", []) if s.get("ip") == ip), {}).get("region") in ("北京", "广州", "上海", "南京", "成都", "重庆"): raise install_mod.InstallError("中国大陆服务器不能作为直接出口，请选择中转角色")
        landing = body.get("landing") or subs_mod.pick_landing(existing, _load_json("status.json", {}))
        if landing and not landing.get("uuid") and landing.get("link"): landing = links_mod.parse(landing["link"])
        if role == "relay" and not landing: raise install_mod.InstallError("中转必须先指定可用落地节点")
        self_boot = bool(body.get("self_bootstrap", True))
        if self_boot and port in (80, 8443): raise install_mod.InstallError("独立后台保留 80 和 8443 端口，请为代理选择其他端口")
        node, panel_hash = _gen_node(), ""
        if self_boot:
            panel_hash = subprocess.check_output(["caddy", "hash-password"], input=node["initial_password"] + "\n", text=True, timeout=15).strip()
            if not re.fullmatch(password_mod.HASH, panel_hash): raise install_mod.InstallError("管理密码初始化失败")
        jid = uuid.uuid4().hex[:12]
        spec = {"checked_target": checked, "name": name, "port": port, "role": role, "node": node, "landing": landing, "dry_run": bool(body.get("dry_run")),
                "self_bootstrap": self_boot, "panel_hash": panel_hash, "sub_token": secrets.token_hex(32), "control_secret": secrets.token_hex(32), "job_id": uuid.uuid4().hex}
        with _INSTALL_LOCK:
            if any(a.get("state") in ("queued", "running") and a.get("_reservation") and (a["_reservation"][0] == name or a["_reservation"][1] == ip) for a in JOBS.values()): raise install_mod.InstallError("同名节点或目标服务器已有安装任务")
            if any(n.get("name") in (name, name + "-HY2") or n.get("host") == ip for n in load_nodes()): raise install_mod.InstallError("该节点名称或服务器已在管理列表中")
            _prune_jobs()
            JOBS[jid] = {"state": "queued", "step": 0, "stepname": "", "log": [], "_reservation": (name, ip)}
            try: threading.Thread(target=run_job, args=(jid, spec), daemon=True).start()
            except Exception: JOBS.pop(jid, None); raise
        return _ok(h, job=jid)
    except (install_mod.InstallError, ValueError, KeyError, TypeError) as exc:
        if checked: checked["login"].clear()
        return _err(h, 400, str(exc) if isinstance(exc, install_mod.InstallError) else "安装输入无效", code="CHECK_REQUIRED")
    except (OSError, subprocess.SubprocessError, RuntimeError):
        if checked: checked["login"].clear()
        return _err(h, 500, "安装初始化失败，未执行远程安装")


def _post_node_check(h, body):
    if h.headers.get_content_type() != "application/json": return h._json(415, {"ok": False, "code": "INVALID_TYPE", "message": "请使用安全的管理页面。"})
    r = node_check_bridge.check(body)
    if r.get("ok"):
        if (r.get("result") or {}).get("ready_for_install") is True:
            try: r = dict(r, check_ticket=CHECKED_TARGETS.remember(body, r["result"]), expires_in=600)
            except install_mod.InstallError as exc: return _err(h, 400, str(exc))
        return h._json(200, r)
    return h._json(409 if r.get("code") == "HOST_KEY_CONFIRMATION" else 503 if r.get("code") == "UNAVAILABLE" else 400, r)


def _post_verify(h, body):
    name = (body.get("name") or "").strip(); node = next((n for n in load_nodes() if n.get("name") == name), None)
    if not node: return _err(h, 404, "没找到这个节点")
    if node.get("source") == "external": return _err(h, 400, "外部节点无法验证（没有控制权）")
    r = verify_node(node); logger.log("INFO" if r.get("health") == "ok" else "WARN", "VERIFY", "节点 [%s] 手动验真: health=%s, 出口IP=%s" % (name, r.get("health"), r.get("exit_ip") or "-"))
    return _ok(h, result=r)


def _post_tencent_instances(h, body):
    sid, skey = (body.get("secret_id") or "").strip(), (body.get("secret_key") or "").strip()
    if not sid or not skey:
        c = _load_json("tc.json", {})
        if isinstance(c, dict): sid, skey = sid or (c.get("secret_id") or "").strip(), skey or (c.get("secret_key") or "").strip()
    try: return h._json(200, tencent_discovery_mod.discover(sid, skey))
    except tencent_discovery_mod.Problem as e: return _err(h, e.status, e.message)


def _post_ux_episode(h, body):
    try: ep = local_diag_mod.validate_ux_episode(body)
    except ValueError: return _err(h, 400, "invalid ux episode schema")
    try: local_diag_mod.append_bounded_jsonl(os.path.join(DATA, "ux_episodes.jsonl"), dict(ep, ts=datetime.datetime.now(datetime.timezone.utc).isoformat()), max_lines=500, max_bytes=512 * 1024)
    except Exception: return _err(h, 500, "failed to persist ux episode")
    return _ok(h)


def _post_reconcile_apply(h, body):
    try: r = node_manager.reconcile_node((body.get("name") or "").strip(), apply=body.get("dry_run") is False); return h._json(409 if r.get("status") == "unmanaged" else (200 if r.get("ok") else 502), r)
    except NodeManagerError as e: return _err(h, e.status_code, e.message, **(e.data or {}))


def _post_quota_settings(h, body):
    try: quota_mod.save_quota_threshold(body.get("threshold")); return _ok(h, threshold=quota_mod.quota_threshold())
    except ValueError as e: return _err(h, 400, str(e))
    except OSError: return _err(h, 500, "保护阈值保存失败")


def _post_ping(h, _body):
    try: import probe as probe_mod; return _ok(h, status=probe_mod.run_probe_cycle(nodes_path=NODES, out_path=os.path.join(DATA, "status.json"), preferred_vantage=_load_json("settings.json", {}).get("probe_vantage")))
    except Exception as e: return _err(h, 500, str(e))


def _post_resetpw(h, body):
    if not bool(body.get("dry_run")) and body.get("confirm") is not True:
        return _err(h, 409, "重置服务器密码并重启属于高危不可逆操作，必须经用户显式确认 (confirm=true)", code="CONFIRMATION_REQUIRED")
    import providers
    st, msg, extra, who = providers.reset_password((body.get("ip") or "").strip(), dry_run=bool(body.get("dry_run")))
    if st == "dry": return _ok(h, dry_run=True, would=msg, provider=who)
    if st in ("skip", "fail"): return _err(h, 404 if st == "skip" else (403 if "权限" in msg else 500), msg)
    return _ok(h, password=extra.get("password", ""), reboot=extra.get("reboot", False), provider=who)


_GET_PUBLIC = {
    "/ping": lambda h, _qs: _send_bytes(h, 204, b"", headers=(("Cache-Control", "no-store, no-cache, must-revalidate"), ("Access-Control-Allow-Origin", "*"))),
    "/password-gate": lambda h, _qs: _send_bytes(h, 303, b"", headers=(("Location", "/change-password"), ("Cache-Control", "no-store"))) if INITIAL_PASSWORD_MARKER.exists() else _send_bytes(h, 204, b"", headers=(("Cache-Control", "no-store"),)),
    "/password/state": lambda h, _qs: _ok(h, required=INITIAL_PASSWORD_MARKER.exists()),
    "/user": _get_user,
}

_GET_ROUTES = {
    "/backup": _get_backup,
    "/qr": _get_qr,
    "/nodes": lambda h, _qs: h._json(200, nodes_with_advice()),
    "": lambda h, _qs: h._json(200, nodes_with_advice()),
    "/logs": lambda h, qs: (lambda q: _ok(h, logs=logger.read_logs(limit=_qint(q, "limit", 100), level_filter=(q.get("level") or ["ALL"])[0], src_filter=(q.get("src") or ["ALL"])[0])))(urllib.parse.parse_qs(qs)),
    "/syslogs": lambda h, qs: (lambda res: h._json(200 if res.get("ok") else 400, res))(logger.get_syslog((urllib.parse.parse_qs(qs).get("service") or ["sing-box"])[0], lines=_qint(urllib.parse.parse_qs(qs), "lines", 50))),
    "/system/version": lambda h, _qs: h._json(200, updater_mod.get_version_info()),
    "/system/dependencies": lambda h, _qs: h._json(200, updater_mod.get_dependencies_status()),
    "/system/upgrade-status": lambda h, qs: (lambda res: h._json(200 if res.get("ok") else 404, res))(updater_mod.upgrade_status(_q(qs, "id"))),
    "/system/check_update": lambda h, qs: h._json(200, updater_mod.check_update(force=_q(qs, "force", "0").lower() in ("1", "true", "yes"))),
    "/ux/summary": _get_ux_summary,
    "/feedback/analysis": lambda h, _qs: h._json(200, ai_feedback_mod.analyze_feedback_entries(local_diag_mod.read_bounded_jsonl(os.path.join(DATA, "feedback.jsonl"), limit=200), active_nodes=_load_json("nodes.json", []), ux_episodes=local_diag_mod.read_bounded_jsonl(os.path.join(DATA, "ux_episodes.jsonl"), limit=200))),
    "/feedback/summary": lambda h, _qs: h._json(200, ai_feedback_mod.analyze_feedback_entries(local_diag_mod.read_bounded_jsonl(os.path.join(DATA, "feedback.jsonl"), limit=200), active_nodes=_load_json("nodes.json", []), ux_episodes=local_diag_mod.read_bounded_jsonl(os.path.join(DATA, "ux_episodes.jsonl"), limit=200))),
    "/feedback": lambda h, _qs: _ok(h, feedback=local_diag_mod.read_bounded_jsonl(os.path.join(DATA, "feedback.jsonl"), limit=50)[-50:][::-1]),
    "/probe/vantage": lambda h, _qs: _ok(h, vantage=_load_json("settings.json", {}).get("probe_vantage")),
    "/settings": _get_settings,
    "/relay/status": _get_relay_status,
    "/traffic/stats": _get_traffic_stats,
    "/reconcile/status": lambda h, qs: h._json(200, reconcile_mod.inspect_cluster_drift(load_nodes(), target_name=_q(qs, "name").strip() or None)),
    "/quota/guard": _get_quota_guard,
    "/node/job": lambda h, qs: _get_job(h, qs, sanitized=True),
    "/job": lambda h, qs: _get_job(h, qs, sanitized=False),
}

_POST_ROUTES = {
    "/password/change": _post_password_change,
    "/credentials/change": _post_password_change,
    "/system/upgrade": lambda h, b: (lambda r: h._json(200 if r.get("ok") else (409 if "进行中" in r.get("error", "") else 500), r))(updater_mod.trigger_upgrade(target_version=(b.get("target_version") or "").strip() or None)),
    "/system/upgrade-kernel": lambda h, b: (lambda r: h._json(200 if r.get("ok") else (400 if "仅支持" in r.get("error", "") else (409 if "进行中" in r.get("error", "") else 500)), r))(updater_mod.trigger_kernel_upgrade((b.get("component") or "").strip(), dry_run=bool(b.get("dry_run")))),
    "/ux/episode": _post_ux_episode,
    "/feedback": _post_feedback,
    "/node/check": _post_node_check,
    "/tencent/instances": _post_tencent_instances,
    "/reconcile/apply": _post_reconcile_apply,
    "/quota/settings": _post_quota_settings,
    "/quota/reconcile": _post_quota_reconcile,
    "/domain/change": _post_domain_change,
    "/rotate": _post_rotate,
    "/restore": _post_restore,
    "/node/join-token": _post_join_token,
    "/node/join": _post_node_join,
    "/join/register": _post_node_join,
    "/removenode": lambda h, b: _nm_call(h, lambda: node_manager.remove_node((b.get("name") or "").strip(), cleanup_confirmed=b.get("cleanup_confirmed") is True)),
    "/delnode": lambda h, b: _nm_call(h, lambda: node_manager.remove_node((b.get("name") or "").strip(), cleanup_confirmed=b.get("cleanup_confirmed") is True)),
    "/editnode": lambda h, b: _nm_call(h, lambda: node_manager.edit_node((b.get("name") or "").strip(), b), lambda r: {"ok": True, "node": node_manager.get_node(r.get("target_name", (b.get("name") or "").strip()))}),
    "/relay/switch": lambda h, b: _nm_call(h, lambda: node_manager.switch_relay((b.get("name") or "").strip(), (b.get("target") or "").strip())),
    "/relay/bind": lambda h, b: _nm_call(h, lambda: node_manager.bind_relay((b.get("name") or "").strip(), (b.get("target") or "").strip(), (b.get("fallback") or "").strip() or None)),
    "/relay/unbind": lambda h, b: _nm_call(h, lambda: node_manager.unbind_relay((b.get("name") or "").strip())),
    "/relay/auto-pair": lambda h, _b: _nm_call(h, node_manager.auto_pair_relay),
    "/api/relay/auto-pair": lambda h, _b: _nm_call(h, node_manager.auto_pair_relay),
    "/hy2/toggle": lambda h, b: _nm_call(h, lambda: node_manager.toggle_hy2(name=(b.get("name") or "").strip(), host=(b.get("host") or "").strip(), enabled=bool(b.get("enabled")))),
    "/warp/toggle": lambda h, b: _nm_call(h, lambda: node_manager.toggle_warp(name=(b.get("name") or "").strip(), enabled=bool(b.get("enabled")))),
    "/node/warp/toggle": lambda h, b: _nm_call(h, lambda: node_manager.toggle_warp(name=(b.get("name") or "").strip(), enabled=bool(b.get("enabled")))),
    "/ping": _post_ping,
    "/probe/vantage": _post_probe_vantage,
    "/resetpw": _post_resetpw,
    "/render": lambda h, _b: (render(), _ok(h))[1],
    "/verify": _post_verify,
    "/repair": _post_repair,
    "/addnode": _post_addnode,
}


class H(BaseHTTPRequestHandler):
    timeout = 30
    _json = lambda self, code, obj: http_utils.send_json(self, code, obj)
    do_HEAD = lambda self: self.do_GET()
    log_message = lambda self, *args: None

    def do_GET(self):
        path, _, qs = self.path.partition("?")
        path, norm_path = path.rstrip("/"), http_utils.normalize_api_path(path.rstrip("/"))
        if norm_path == "/ping": return _GET_PUBLIC["/ping"](self, qs)
        if norm_path in ("/password-gate", "/password/state", "/user"): return _GET_PUBLIC[norm_path](self, qs)
        if path.startswith("/join/"): return _get_join_script(self, path)
        if INITIAL_PASSWORD_MARKER.exists() and not path.startswith("/s/"): return _err(self, 403, "请先修改初始管理密码")
        if norm_path in ("/status.json", "/servers.json", "/usage.json", "/quota.json", "/traffic_stats.json"): return _serve_snapshot_json(self, norm_path[1:])
        if path.startswith("/s/") or path == "/sub": return _get_subscription(self, path, qs)
        if norm_path in ("/backup", "/qr", "/nodes", "/logs", "/syslogs", "/system/version", "/system/dependencies", "/system/upgrade-status", "/system/check_update", "/ux/summary", "/feedback/analysis", "/feedback/summary", "/feedback", "/probe/vantage", "/settings", "/relay/status", "/traffic/stats", "/reconcile/status", "/quota/guard", "/node/job", "/job") or norm_path == "":
            return _GET_ROUTES[norm_path](self, qs)
        _err(self, 404, "not found")

    def do_POST(self):
        if not http_utils.validate_origin(self): return _err(self, 403, "跨站请求被拒绝")
        norm_path = http_utils.normalize_api_path(self.path.rstrip("/"))
        if INITIAL_PASSWORD_MARKER.exists() and norm_path not in ("/password/change", "/credentials/change", "/node/join", "/join/register"):
            return _err(self, 403, "请先修改初始管理密码")
        res = http_utils.parse_json_body(self, MAX_BODY)
        body = (res[1] if isinstance(res[0], int) else res[0]) if (isinstance(res, tuple) and len(res) == 2) else res
        if body is None: return
        if not isinstance(body, dict): return _err(self, 400, "请求体必须是对象")
        if norm_path in ("/removenode", "/delnode"):
            cleanup_confirmed = body.get("cleanup_confirmed") is True
            return _nm_call(self, lambda: node_manager.remove_node((body.get("name") or "").strip(), cleanup_confirmed=cleanup_confirmed))
        if norm_path == "/resetpw": return _post_resetpw(self, body)
        if norm_path in ("/password/change", "/credentials/change", "/system/upgrade", "/system/upgrade-kernel", "/ux/episode", "/feedback", "/node/check", "/tencent/instances", "/reconcile/apply", "/quota/settings", "/quota/reconcile", "/domain/change", "/rotate", "/restore", "/node/join-token", "/node/join", "/join/register", "/editnode", "/relay/switch", "/relay/bind", "/relay/unbind", "/relay/auto-pair", "/api/relay/auto-pair", "/hy2/toggle", "/warp/toggle", "/node/warp/toggle", "/ping", "/probe/vantage", "/render", "/verify", "/repair", "/addnode"):
            return _POST_ROUTES[norm_path](self, body)
        _err(self, 404, "not found")


def _maybe_exec_ownlined():
    if os.environ.get("OWNLINE_FORCE_PYTHON") == "1":
        return
    if (Path(DATA) / ".force-python-fallback").exists():
        return
    bin_path = Path(__file__).resolve().parent / "ownlined"
    if bin_path.is_file() and not bin_path.is_symlink() and os.access(bin_path, os.X_OK):
        os.execv(str(bin_path), [str(bin_path), "--listen", "127.0.0.1:8099", "--data-dir", DATA])


if __name__ == "__main__":
    _maybe_exec_ownlined()
    HardenedThreadingHTTPServer(("127.0.0.1", 8099), H).serve_forever()
