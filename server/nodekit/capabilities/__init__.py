"""Pluggable capability registry, authenticated panel client, and dynamic canary guard."""
import base64, http.client, importlib, importlib.util, ipaddress, json, ssl, urllib.parse
from contextlib import suppress
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Callable, Dict, Optional, Tuple
from ..local_diag import redact_payload

_ALWAYS_SCRUB_KEYS = frozenset({"password", "passwd", "passphrase", "private_key", "secret", "secret_key", "secret_id", "temp_password", "proxy_url", "authorization", "cookie", "current", "new", "confirm"})
_PANEL_AUTH_ERR = "缺少管理面板凭据句柄（请先执行 ownline.py vault request --slot panel_auth）。"

class CapabilityError(ValueError):
    def __init__(self, code, message, status=400, detail=None):
        super().__init__(message); self.code, self.message, self.status, self.detail = code, message, status, detail or {}

@dataclass(frozen=True)
class CapabilitySpec:
    name: str
    title: str
    description: str
    required_slots: Tuple[str, ...]
    params_schema: Dict[str, Any]
    handler: Callable[["CapabilityContext", Dict[str, Any]], Dict[str, Any]]
    supports_dry_run: bool = True

    def metadata(self) -> Dict[str, Any]:
        return {"name": self.name, "title": self.title, "description": self.description, "required_slots": list(self.required_slots), "params_schema": dict(self.params_schema), "supports_dry_run": bool(self.supports_dry_run)}

def schema(**fields) -> Dict[str, Any]:
    return {k: ({"type": v[0], "required": v[1], "default": v[2]} if len(v) > 2 else {"type": v[0], "required": v[1]}) for k, v in fields.items()}

def _is_loopback_host(hostname: str) -> bool:
    host = (hostname or "").strip().lower()
    if host == "localhost": return True
    try: return ipaddress.ip_address(host).is_loopback
    except ValueError: return False

def panel_args(params: Dict[str, Any]) -> Tuple[Optional[str], str, bool]:
    return (params.get("panel_handle") or "").strip() or None, str(params.get("dashboard_url") or "").strip(), bool(params.get("insecure_tls", False))

def require_panel_ok(code: int, res: Any, err_code: str, fallback_msg: str, default_status: int = 502) -> Dict[str, Any]:
    if code == 200 and isinstance(res, dict) and res.get("ok") is True: return res
    msg = (res.get("error") or res.get("message")) if isinstance(res, dict) else None
    raise CapabilityError(err_code, msg or fallback_msg, status=code if code >= 400 else default_status)

def fetch_nodes_or_defer(client, ctx, params, deferred_fields: Dict[str, Any]):
    st, nodes = client.get_json("/api/nodes")
    if ctx.dry_run and params.get("_initial_gate_pending") and st in (303, 403):
        return None, {"ok": True, "dry_run": True, "deferred_until_password_change": True, **deferred_fields}
    if st != 200 or not isinstance(nodes, list): raise CapabilityError("PANEL_NODES_FAILED", "读取节点列表失败。", status=st if st >= 400 else 502)
    return nodes, None

class RemotePanelClient:
    def __init__(self, base_url: str, username: str, password: str, *, insecure_tls: bool = False, timeout: int = 30):
        parsed = urllib.parse.urlsplit(str(base_url or "").strip().rstrip("/"))
        if parsed.scheme not in ("http", "https") or not parsed.hostname or not parsed.netloc: raise CapabilityError("PANEL_INVALID_URL", "管理后台地址无效，必须是合法的 https:// URL。", 400)
        if parsed.scheme == "http" and not _is_loopback_host(parsed.hostname): raise CapabilityError("PANEL_INSECURE_URL", "非本机回环的管理后台仅允许使用 https:// 连接。", 400)
        self.scheme, self.host, self.netloc, self.base_url = parsed.scheme, parsed.hostname, parsed.netloc, f"{parsed.scheme}://{parsed.netloc}"
        self.port, self.insecure_tls, self.timeout = parsed.port or (443 if self.scheme == "https" else 80), bool(insecure_tls), max(2, int(timeout))
        self._username, self._password = str(username or "admin"), str(password or "")
        self._auth_header = "Basic " + base64.b64encode(f"{self._username}:{self._password}".encode("utf-8")).decode("ascii")
        self._ssl_ctx = None if self.scheme != "https" else (ssl._create_unverified_context() if self.insecure_tls else ssl.create_default_context())

    def _raw_request(self, method: str, path: str, body=None, *, use_auth: bool = True, timeout=None) -> Tuple[int, Dict[str, str], bytes]:
        headers = {"Host": self.netloc, "Accept": "application/json", **({"Authorization": self._auth_header} if use_auth and self._auth_header else {})}
        payload = None
        if body is not None:
            payload = json.dumps(body, ensure_ascii=False).encode("utf-8")
            headers.update({"Origin": self.base_url, "Content-Type": "application/json"})
        t = timeout or self.timeout
        conn = http.client.HTTPSConnection(self.host, self.port, context=self._ssl_ctx, timeout=t) if self.scheme == "https" else http.client.HTTPConnection(self.host, self.port, timeout=t)
        try:
            conn.request(method, path if path.startswith("/") else "/" + path, body=payload, headers=headers)
            resp = conn.getresponse(); return resp.status, {k.lower(): v for k, v in resp.getheaders()}, resp.read()
        except (OSError, http.client.HTTPException, ssl.SSLError) as exc:
            raise CapabilityError("PANEL_UNREACHABLE", f"无法连接管理后台: {type(exc).__name__}", 502) from None
        finally:
            with suppress(Exception): conn.close()

    def _request_json(self, method: str, path: str, body=None, *, timeout=None) -> Tuple[int, Any]:
        status, _, raw = self._raw_request(method, path, body=body, use_auth=True, timeout=timeout)
        try: return status, json.loads(raw.decode("utf-8")) if raw else {}
        except ValueError: return status, {"ok": False, "error": "管理后台返回的不是有效 JSON"}

    def get_json(self, path: str, *, timeout=None) -> Tuple[int, Any]: return self._request_json("GET", path, timeout=timeout)
    def post_json(self, path: str, body: dict, *, timeout=None) -> Tuple[int, Any]: return self._request_json("POST", path, body=body, timeout=timeout)
    def get_text(self, path: str, *, use_auth: bool = False, timeout=None) -> Tuple[int, Dict[str, str], str]:
        st, hdrs, raw = self._raw_request("GET", path, use_auth=use_auth, timeout=timeout); return st, hdrs, raw.decode("utf-8", errors="replace")
    def close(self): self._auth_header = self._password = ""

class CapabilityContext:
    def __init__(self, *, vault, session=None, emit_diag=None, dry_run=False, panel_client_factory=RemotePanelClient):
        self.vault, self.session, self._emit_diag, self.dry_run, self._panel_client_factory = vault, session, emit_diag, bool(dry_run), panel_client_factory
        self._borrowed_dicts, self._borrowed_secrets, self._clients = [], set(), []

    def emit(self, event: str, detail=None, severity=None):
        if self._emit_diag: self._emit_diag(event, self.scrub_output(detail or {}), severity=severity)

    def register_secret(self, value: Optional[str]):
        if not isinstance(value, str) or len(value.strip()) < 4: return
        text = value.strip(); self._borrowed_secrets.add(text)
        quoted = urllib.parse.quote(text, safe="")
        if quoted != text and len(quoted) >= 4: self._borrowed_secrets.add(quoted)
        b64 = base64.b64encode(text.encode("utf-8")).decode("ascii")
        if len(b64) >= 8: self._borrowed_secrets.add(b64)

    def borrow(self, handle: str, expected_slot: str, *, consume: bool = False) -> Dict[str, Any]:
        if not handle or not isinstance(handle, str): raise CapabilityError("VAULT_HANDLE_REQUIRED", f"缺少 {expected_slot} 凭据句柄。", 400)
        secret = self.vault.borrow(handle.strip(), expected_slot=expected_slot, consume=consume)
        self._borrowed_dicts.append(secret)
        for key in ("password", "private_key", "passphrase", "secret_key", "secret_id", "proxy_url") + (("username",) if expected_slot == "webshare_isp" else ()):
            if secret.get(key): self.register_secret(str(secret[key]))
        return secret

    def _resolve_panel(self, panel_handle: Optional[str], dashboard_url: str, *, need_secret: bool):
        if panel_handle:
            handle = str(panel_handle).strip()
            if need_secret: data = self.borrow(handle, "panel_auth"); pwd = data.get("password") or ""
            else:
                desc = self.vault.describe(handle)
                if desc.get("slot") != "panel_auth": raise CapabilityError("VAULT_SLOT_MISMATCH", "panel_handle 不是 panel_auth 凭据句柄。", 400)
                data, pwd = desc.get("summary") or {}, ""
            url = (dashboard_url or data.get("dashboard_url") or "").strip().rstrip("/")
            if not url: raise CapabilityError("PANEL_URL_REQUIRED", "缺少管理后台 HTTPS 地址（dashboard_url）。", 400)
            return url, data.get("username") or "admin", pwd, "vault", handle
        st = self.session.status() if self.session is not None else {}
        delivery = st.get("delivery") if st.get("state") == "done" else None
        if isinstance(delivery, dict) and delivery.get("temp_password"):
            url = (dashboard_url or delivery.get("dashboard_url") or "").strip().rstrip("/")
            if url or need_secret:
                pwd = str(delivery["temp_password"])
                if need_secret: self.register_secret(pwd)
                return url, delivery.get("username") or "admin", pwd, "install_delivery", ""
        raise CapabilityError("PANEL_AUTH_REQUIRED", _PANEL_AUTH_ERR, 400)

    def resolve_panel_target(self, panel_handle: Optional[str] = None, *, dashboard_url: str = "") -> Dict[str, Any]:
        url, user, _, source, handle = self._resolve_panel(panel_handle, dashboard_url, need_secret=False)
        return {"dashboard_url": url, "username": user, "source": source, "handle": handle}

    def borrow_panel(self, panel_handle: Optional[str] = None, *, dashboard_url: str = "", insecure_tls: bool = False) -> Tuple[RemotePanelClient, Dict[str, Any]]:
        url, user, pwd, source, _ = self._resolve_panel(panel_handle, dashboard_url, need_secret=True)
        client = self._panel_client_factory(url, user, pwd, insecure_tls=insecure_tls); self._clients.append(client)
        return client, {"dashboard_url": url, "username": user, "source": source}

    def store_panel_session(self, dashboard_url: str, username: str, password: str, *, label: str = "当前管理后台") -> Dict[str, Any]:
        self.register_secret(password)
        return self.vault.put_direct("panel_auth", {"dashboard_url": dashboard_url, "username": username, "password": password}, label=label)

    def _scrub_walk(self, obj, depth=0):
        if depth > 12: return "[REDACTED]"
        if obj is None or isinstance(obj, (bool, int, float)): return obj
        if isinstance(obj, dict): return {str(k): ("[REDACTED]" if str(k).strip().lower() in _ALWAYS_SCRUB_KEYS else self._scrub_walk(v, depth + 1)) for k, v in obj.items()}
        if isinstance(obj, (list, tuple, set)): return [self._scrub_walk(item, depth + 1) for item in obj]
        out = obj.decode("utf-8", errors="replace") if isinstance(obj, bytes) else str(obj)
        for canary in sorted(self._borrowed_secrets, key=len, reverse=True):
            if canary and canary in out: out = out.replace(canary, "[REDACTED]")
        return out

    def scrub_output(self, obj: Any) -> Any: return self._scrub_walk(redact_payload(obj))

    def close(self):
        for items, method in ((self._borrowed_dicts, "clear"), (self._clients, "close")):
            for obj in items:
                with suppress(Exception): getattr(obj, method)()
            items.clear()
        self._borrowed_secrets.clear()

class CapabilityRegistry:
    def __init__(self, specs: Optional[Dict[str, CapabilitySpec]] = None): self._specs: Dict[str, CapabilitySpec] = dict(specs or {})

    @classmethod
    def discover(cls, package_dir=None) -> "CapabilityRegistry":
        default_dir = Path(__file__).resolve().parent
        target_dir = Path(package_dir) if package_dir is not None else default_dir
        is_default, specs = target_dir.resolve() == default_dir.resolve(), {}
        if not target_dir.is_dir(): return cls(specs)
        for path in sorted(target_dir.glob("*.py")):
            if path.stem.startswith("_") or path.stem.endswith("_tests"): continue
            if is_default: mod = importlib.import_module(f"{__name__}.{path.stem}")
            else:
                spec = importlib.util.spec_from_file_location(f"_ownline_cap_plugin_{path.stem}", str(path))
                if spec is None or spec.loader is None: continue
                mod = importlib.util.module_from_spec(spec); spec.loader.exec_module(mod)
            cap = getattr(mod, "CAPABILITY", None)
            if isinstance(cap, CapabilitySpec): specs[cap.name] = cap
        return cls(specs)

    def register(self, spec: CapabilitySpec):
        if not isinstance(spec, CapabilitySpec): raise TypeError("spec must be CapabilitySpec")
        self._specs[spec.name] = spec

    def list_specs(self): return [self._specs[name].metadata() for name in sorted(self._specs)]

    def get(self, name: str) -> CapabilitySpec:
        if name not in self._specs: raise CapabilityError("CAPABILITY_NOT_FOUND", f"未找到能力模块: {name}", 404)
        return self._specs[name]

    def execute(self, name: str, params: Optional[Dict[str, Any]], *, ctx: CapabilityContext) -> Dict[str, Any]:
        spec = self.get(name); ctx.emit("capability_started", {"name": spec.name, "dry_run": ctx.dry_run})
        try:
            clean = ctx.scrub_output(spec.handler(ctx, dict(params or {})))
            ctx.emit("capability_succeeded", {"name": spec.name, "dry_run": ctx.dry_run}); return clean
        except CapabilityError as exc:
            ctx.emit("capability_failed", {"name": spec.name, "code": exc.code}, severity="error")
            raise CapabilityError(exc.code, ctx.scrub_output(exc.message), status=exc.status, detail=ctx.scrub_output(exc.detail)) from None
        except Exception as exc:
            from ..local_vault import VaultError
            if isinstance(exc, VaultError): ctx.emit("capability_failed", {"name": spec.name, "code": exc.code}, severity="error"); raise
            ctx.emit("capability_failed", {"name": spec.name, "code": "CAPABILITY_INTERNAL_ERROR"}, severity="error")
            raise CapabilityError("CAPABILITY_EXECUTION_FAILED", "能力执行未完成，请查看本地诊断日志。", 500) from None
        finally: ctx.close()
