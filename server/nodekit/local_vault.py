"""In-memory blind credential vault issuing opaque handles for local Agents."""
import copy, ipaddress, re, secrets, threading, time, urllib.parse
from .links import LinkError, parse_isp_proxy

SUPPORTED_SLOTS = ("ssh", "tencent_api", "webshare_isp", "panel_auth")
_PEM_H = re.compile(r"-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----")
_PEM_F = re.compile(r"-----END (?:[A-Z0-9]+ )?PRIVATE KEY-----")


class VaultError(ValueError):
    def __init__(self, code, message, status=400):
        super().__init__(message)
        self.code, self.message, self.status = code, message, status


def _has_ctrl(s):
    return any(ord(ch) < 32 or ord(ch) == 127 for ch in s)


def _clean_meta(val, code, msg, *, max_len=256):
    s = str(val or "")
    if len(s) > max_len or _has_ctrl(s):
        raise VaultError(code, msg, 400)
    return s


def _mask_secret_id(v):
    t = str(v or "").strip()
    return f"{t[:4]}****{t[-4:]}" if len(t) >= 10 else "****"


def _parse_port(val, code, msg):
    try: port = int(val)
    except (TypeError, ValueError): port = 0
    if not 1 <= port <= 65535: raise VaultError(code, msg)
    return port


def _validate_ssh(p):
    host = str(p.get("host") or "").strip()
    if not host or len(host) > 253 or any(ch.isspace() or ord(ch) < 32 or ord(ch) == 127 for ch in host):
        raise VaultError("VAULT_SSH_HOST_REQUIRED", "请填写有效的服务器公网 IP 或域名。")
    raw_u = str(p.get("username") or "root")
    if _has_ctrl(raw_u): raise VaultError("VAULT_SSH_USER_INVALID", "SSH 用户名包含非法控制字符。")
    user = raw_u.strip() or "root"
    if not re.fullmatch(r"[a-zA-Z_][a-zA-Z0-9_-]{0,31}", user): raise VaultError("VAULT_SSH_USER_INVALID", "SSH 用户名格式无效。")
    port = _parse_port(p.get("ssh_port", 22), "VAULT_SSH_PORT_INVALID", "SSH 端口必须为 1-65535。")
    pw, key, pp = str(p.get("password") or ""), str(p.get("private_key") or "").strip(), str(p.get("passphrase") or "")
    if len(pw) > 4096 or len(key) > 65536 or len(pp) > 4096: raise VaultError("VAULT_CREDENTIAL_TOO_LARGE", "凭据内容超过允许大小。")
    if bool(pw) == bool(key): raise VaultError("VAULT_SSH_CREDENTIAL_REQUIRED", "请在密码和 SSH 私钥中选择一种填写。")
    if pw and _PEM_H.search(pw): raise VaultError("VAULT_SSH_KEY_INVALID", "检测到截断的 SSH 私钥头，请完整粘贴 PEM 私钥内容。")
    if key and (not _PEM_H.search(key) or not _PEM_F.search(key)): raise VaultError("VAULT_SSH_KEY_INVALID", "请粘贴完整的 PEM 格式 SSH 私钥。")
    sec = {"host": host, "username": user, "ssh_port": port, **({"private_key": key, **({"passphrase": pp} if pp else {})} if key else {"password": pw})}
    return sec, {"host": host, "username": user, "ssh_port": port, "auth_type": "private_key" if key else "password"}


def _validate_tencent(p):
    sid, skey = str(p.get("secret_id") or "").strip(), str(p.get("secret_key") or "").strip()
    if not sid or not skey: raise VaultError("VAULT_TENCENT_REQUIRED", "请同时输入腾讯云 SecretId 与 SecretKey。")
    if len(sid) > 256 or len(skey) > 256: raise VaultError("VAULT_CREDENTIAL_TOO_LARGE", "腾讯云密钥长度超过限制。")
    return {"secret_id": sid, "secret_key": skey}, {"secret_id_masked": _mask_secret_id(sid)}


def _validate_isp(p):
    raw_url = str(p.get("proxy_url") or "").strip()
    if raw_url:
        try: parsed = parse_isp_proxy(raw_url)
        except LinkError as exc: raise VaultError("VAULT_ISP_INVALID", str(exc)) from None
    else:
        host, proto = str(p.get("host") or "").strip(), str(p.get("protocol") or "socks").strip().lower()
        if not host or any(ch.isspace() or ord(ch) < 32 or ord(ch) == 127 for ch in host):
            raise VaultError("VAULT_ISP_INVALID", "请粘贴 Webshare 代理串或填写有效代理主机。")
        port = _parse_port(p.get("port") or 0, "VAULT_ISP_INVALID", "住宅代理端口必须为 1-65535。")
        if proto not in ("socks", "socks5", "http", "https"): raise VaultError("VAULT_ISP_INVALID", "住宅代理协议仅支持 socks5 或 http。")
        parsed = {"type": "socks" if "socks" in proto else "http", "server": host, "server_port": port}
        raw_u = str(p.get("username") or "")
        if _has_ctrl(raw_u): raise VaultError("VAULT_ISP_INVALID", "代理用户名包含非法控制字符。")
        if raw_u.strip(): parsed["username"] = raw_u.strip()
        if str(p.get("password") or ""): parsed["password"] = str(p.get("password"))
    if _has_ctrl(str(parsed.get("username") or "")): raise VaultError("VAULT_ISP_INVALID", "代理用户名包含非法控制字符。")
    scheme = "socks5" if parsed["type"] == "socks" else "http"
    uinfo = f"{urllib.parse.quote(parsed.get('username', ''), safe='')}:{urllib.parse.quote(parsed.get('password', ''), safe='')}@" if (parsed.get("username") or parsed.get("password")) else ""
    return dict(parsed, proxy_url=f"{scheme}://{uinfo}{parsed['server']}:{parsed['server_port']}"), {"host": parsed["server"], "port": parsed["server_port"], "protocol": parsed["type"], "has_auth": bool(uinfo)}


def _validate_panel(p):
    pw = str(p.get("password") or "")
    if not pw: raise VaultError("VAULT_PANEL_PASSWORD_REQUIRED", "请输入管理面板密码。")
    if len(pw) > 4096: raise VaultError("VAULT_CREDENTIAL_TOO_LARGE", "密码长度超过限制。")
    raw_u = str(p.get("username") or "admin")
    if _has_ctrl(raw_u): raise VaultError("VAULT_PANEL_USER_INVALID", "面板用户名包含非法控制字符。")
    user, url = raw_u.strip() or "admin", str(p.get("dashboard_url") or "").strip()
    if url:
        pu = urllib.parse.urlparse(url); h = (pu.hostname or "").strip().lower()
        try: is_loop = h == "localhost" or (bool(h) and ipaddress.ip_address(h).is_loopback)
        except ValueError: is_loop = False
        if not (pu.scheme == "https" or (pu.scheme == "http" and is_loop)) or not pu.netloc:
            raise VaultError("VAULT_DASHBOARD_URL_INVALID", "管理后台地址必须为有效的 https:// URL。")
    return {"dashboard_url": url, "username": user, "password": pw}, {"dashboard_url": url, "username": user}


_VALIDATORS = {"ssh": _validate_ssh, "tencent_api": _validate_tencent, "webshare_isp": _validate_isp, "panel_auth": _validate_panel}


def _validate_and_summarize(slot, payload):
    if not isinstance(payload, dict): raise VaultError("VAULT_PAYLOAD_INVALID", "凭据输入格式无效。")
    if slot not in _VALIDATORS: raise VaultError("VAULT_SLOT_UNSUPPORTED", f"不支持的凭据类型: {slot}")
    return _VALIDATORS[slot](payload)


class BlindVault:
    def __init__(self, *, default_ttl=600, request_ttl=300, max_handles=32, max_requests=64, clock=time.monotonic, on_event=None):
        self.default_ttl, self.request_ttl = max(1, int(default_ttl)), max(1, int(request_ttl))
        self.max_handles, self.max_requests = max(1, int(max_handles)), max(1, int(max_requests))
        self._clock, self._on_event, self._lock, self._requests, self._handles = clock, on_event, threading.Lock(), {}, {}

    def _run(self, fn):
        events = []
        try:
            with self._lock: events.extend(self._purge_locked()); return fn(events)
        finally:
            for name, detail in (events if self._on_event else ()):
                try: self._on_event(name, detail)
                except Exception: pass

    def _purge_locked(self):
        now, events = self._clock(), []
        for rid, req in list(self._requests.items()):
            if req["state"] == "pending" and req["expires_at"] <= now:
                req["state"] = "expired"; events.append(("vault_expired", {"kind": "request", "slot": req["slot"], "request_id": rid}))
            elif req["state"] != "pending" and now - req["updated_at"] > max(self.request_ttl, 600): del self._requests[rid]
        for h, e in list(self._handles.items()):
            if e["expires_at"] <= now:
                e["secret"].clear(); del self._handles[h]; events.append(("vault_expired", {"kind": "handle", "slot": e["slot"]}))
        return events

    def _store_handle_locked(self, slot, secret, summary, ev, *, label="", ttl=None):
        if len(self._handles) >= self.max_handles: raise VaultError("VAULT_FULL", "内存凭据数量已达上限，请先清理闲置句柄。", 429)
        ttl_s, h, now = max(1, int(ttl)) if ttl is not None else self.default_ttl, "vh_" + secrets.token_urlsafe(18), self._clock()
        self._handles[h] = {"handle": h, "slot": slot, "label": str(label or ""), "secret": secret, "summary": summary, "created_at": now, "expires_at": now + ttl_s}
        ev.append(("vault_submitted", {"slot": slot, "handle": h, "summary": copy.deepcopy(summary)}))
        return h, ttl_s

    def _fmt_req(self, req):
        out = {"request_id": req["request_id"], "slot": req["slot"], "label": req["label"], "target_hint": req["target_hint"], "state": req["state"], "expires_in_seconds": max(0, int(req["expires_at"] - self._clock())) if req["state"] == "pending" else 0}
        return {**out, "handle": req["handle"], "summary": copy.deepcopy(req["summary"])} if req["state"] == "submitted" else out

    def _fmt_handle(self, e, now):
        return {"handle": e["handle"], "slot": e["slot"], "label": e["label"], "summary": copy.deepcopy(e["summary"]), "expires_in_seconds": max(0, int(e["expires_at"] - now))}

    def _get(self, store, key, code, msg):
        if (val := store.get(key)) is None: raise VaultError(code, msg, 404)
        return val

    def create_request(self, slot, *, label="", target_hint="", ttl=None):
        if slot not in SUPPORTED_SLOTS: raise VaultError("VAULT_SLOT_UNSUPPORTED", f"不支持的凭据类型: {slot}")
        lbl = _clean_meta(label, "VAULT_LABEL_INVALID", "标签包含非法控制字符或长度超限。")
        hint = _clean_meta(target_hint, "VAULT_HINT_INVALID", "目标提示包含非法控制字符或长度超限。")
        req_ttl, rid = max(1, int(ttl)) if ttl is not None else self.request_ttl, "vr_" + secrets.token_urlsafe(16)
        def _op(ev):
            if len(self._requests) >= self.max_requests:
                raise VaultError("VAULT_REQUESTS_FULL", "凭据输入请求数量已达上限，请稍后再试。", 429)
            now = self._clock()
            self._requests[rid] = {"request_id": rid, "slot": slot, "label": lbl, "target_hint": hint, "state": "pending", "handle": None, "summary": None, "expires_at": now + req_ttl, "updated_at": now}
            ev.append(("vault_request_created", {"slot": slot, "request_id": rid}))
            return {"request_id": rid, "slot": slot, "label": lbl, "target_hint": hint, "state": "pending", "expires_in_seconds": req_ttl}
        return self._run(_op)

    def submit_request(self, request_id, payload, *, handle_ttl=None):
        def _op(ev):
            req = self._get(self._requests, request_id, "VAULT_REQUEST_NOT_FOUND", "凭据输入请求不存在或已失效。")
            if req["state"] == "expired": raise VaultError("VAULT_REQUEST_EXPIRED", "凭据输入请求已超时，请重新发起。", 410)
            if req["state"] != "pending": raise VaultError("VAULT_REQUEST_NOT_PENDING", "该凭据输入请求已完成或已取消。", 409)
            secret, summary = _validate_and_summarize(req["slot"], payload)
            handle, ttl_s = self._store_handle_locked(req["slot"], secret, summary, ev, label=req["label"], ttl=handle_ttl)
            req.update(state="submitted", handle=handle, summary=copy.deepcopy(summary), updated_at=self._clock())
            return {"handle": handle, "slot": req["slot"], "summary": copy.deepcopy(summary), "expires_in_seconds": ttl_s}
        return self._run(_op)

    def cancel_request(self, request_id):
        def _op(ev):
            req = self._get(self._requests, request_id, "VAULT_REQUEST_NOT_FOUND", "凭据输入请求不存在或已失效。")
            if req["state"] == "pending":
                req.update(state="cancelled", updated_at=self._clock()); ev.append(("vault_cancelled", {"slot": req["slot"], "request_id": request_id}))
            return self._fmt_req(req)
        return self._run(_op)

    def request_status(self, request_id):
        return self._run(lambda _: self._fmt_req(self._get(self._requests, request_id, "VAULT_REQUEST_NOT_FOUND", "凭据输入请求不存在或已失效。")))

    def put_direct(self, slot, payload, *, label="", ttl=None):
        if slot not in SUPPORTED_SLOTS: raise VaultError("VAULT_SLOT_UNSUPPORTED", f"不支持的凭据类型: {slot}")
        lbl = _clean_meta(label, "VAULT_LABEL_INVALID", "标签包含非法控制字符或长度超限。")
        secret, summary = _validate_and_summarize(slot, payload)
        def _op(ev):
            handle, ttl_s = self._store_handle_locked(slot, secret, summary, ev, label=lbl, ttl=ttl)
            return {"handle": handle, "slot": slot, "summary": copy.deepcopy(summary), "expires_in_seconds": ttl_s}
        return self._run(_op)

    def describe(self, handle):
        return self._run(lambda _: self._fmt_handle(self._get(self._handles, handle, "VAULT_HANDLE_INVALID", "凭据句柄无效或已过期，请重新输入。"), self._clock()))

    def borrow(self, handle, *, expected_slot=None, consume=False):
        def _op(ev):
            e = self._get(self._handles, handle, "VAULT_HANDLE_INVALID", "凭据句柄无效或已过期，请重新输入。")
            if expected_slot and e["slot"] != expected_slot: raise VaultError("VAULT_SLOT_MISMATCH", f"凭据类型不匹配：需要 {expected_slot}，收到 {e['slot']}。", 400)
            sec = dict(e["secret"])
            if consume:
                slot = e["slot"]; e["secret"].clear(); del self._handles[handle]; ev.append(("vault_consumed", {"slot": slot, "handle": handle}))
            return sec
        return self._run(_op)

    def list_handles(self):
        return self._run(lambda _: [self._fmt_handle(e, self._clock()) for e in self._handles.values()])

    def clear(self, handle=None):
        def _op(ev):
            if handle is not None:
                if (e := self._handles.pop(handle, None)) is None: return 0
                slot = e["slot"]; e["secret"].clear(); ev.append(("vault_cleared", {"scope": "single", "slot": slot, "cleared": 1})); return 1
            cleared = len(self._handles)
            for e in self._handles.values(): e["secret"].clear()
            self._handles.clear()
            for req in self._requests.values():
                if req["state"] == "pending": req.update(state="cancelled", updated_at=self._clock())
            ev.append(("vault_cleared", {"scope": "all", "cleared": cleared})); return cleared
        return self._run(_op)
