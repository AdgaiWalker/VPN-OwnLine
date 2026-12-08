"""Cross-platform redacted local diagnostic JSONL log and code-driven event registry."""
from datetime import datetime, timedelta, timezone
import json, marshal, os, re, threading
from pathlib import Path
from . import runtime_paths

TZ_CN, MAX_LOG_BYTES = timezone(timedelta(hours=8)), 2 * 1024 * 1024
_EVENT_SPECS = (
    ("local_ui_started", "lifecycle", "info", "启动本地安装与盲签守护进程"), ("local_ui_stopped", "lifecycle", "info", "关闭本地守护进程并清空内存凭据"),
    ("local_cli_doctor", "diagnostics", "info", "运行本地环境与构建自检"), ("local_env_bootstrapped", "lifecycle", "info", "自动创建或补齐本地锁定虚拟环境依赖"),
    ("local_env_bootstrap_failed", "lifecycle", "error", "本地锁定虚拟环境依赖自举失败"), ("local_update_checked", "update", "info", "检查远端系统版本更新"),
    ("vault_request_created", "vault", "info", "创建盲签凭据输入请求"), ("vault_submitted", "vault", "info", "用户凭据已存入本机内存并生成不透明句柄"),
    ("vault_cancelled", "vault", "warn", "用户取消盲签凭据输入"), ("vault_consumed", "vault", "info", "一次性消耗内存凭据句柄"),
    ("vault_expired", "vault", "warn", "盲签请求或内存句柄到期并清除"), ("vault_cleared", "vault", "info", "清空指定或全部内存凭据句柄"),
    ("vault_tty_fallback", "vault", "info", "无图形桌面环境下启用终端隐身输入回退"), ("ssh_check_started", "ssh_check", "info", "开始检测目标服务器 SSH 连通性与系统条件"),
    ("ssh_check_passed", "ssh_check", "info", "目标服务器身份、环境与 SSH 预检通过"), ("ssh_check_failed", "ssh_check", "error", "目标服务器 SSH 预检或连接未通过"),
    ("ssh_fingerprint_prompted", "ssh_check", "warn", "需要人工核对首次连接的服务器 SSH 指纹"), ("tencent_lookup_started", "cloud_discovery", "info", "开始通过只读 API 查询腾讯云轻量与 CVM 实例"),
    ("tencent_lookup_done", "cloud_discovery", "info", "完成腾讯云轻量与 CVM 实例列表读取"), ("tencent_lookup_failed", "cloud_discovery", "error", "读取腾讯云轻量与 CVM 实例列表失败"),
    ("install_started", "install", "info", "用户已确认目标并触发首次安装任务"), ("install_stage_changed", "install", "info", "安装任务进入下一阶段"),
    ("install_done", "install", "info", "首次安装与交付验收全部通过"), ("install_attention", "install", "error", "安装或交付验收未完成，等待人工核查"),
    ("fallback_ui_opened", "ui", "info", "打开本机图形回退界面"), ("capability_started", "capability", "info", "开始执行可插拔能力模块"),
    ("capability_succeeded", "capability", "info", "可插拔能力模块执行完成"), ("capability_failed", "capability", "error", "可插拔能力模块执行失败"),
    ("topology_plan_started", "topology", "info", "开始执行声明式拓扑编排计划"), ("topology_plan_completed", "topology", "info", "声明式拓扑编排计划全部完成"),
    ("topology_plan_failed", "topology", "error", "声明式拓扑编排在某一步骤中止"), ("ux_episode_recorded", "ui", "info", "记录脱敏用户意图回合与按需显现闭环指标"),
)
EVENT_REGISTRY = {c: {"stage": st, "severity": sv, "summary": sm} for c, st, sv, sm in _EVENT_SPECS}

UX_EPISODE_TYPES = frozenset({"connect_device", "setup_server", "ops_workspace", "redline_confirm"})
UX_SURFACES = frozenset({"dashboard", "local_setup", "local_vault", "change_password"})
UX_PLATFORMS = frozenset({"macos", "ios", "windows", "android", "linux", "webview", "unknown"})
UX_DEFAULTS = frozenset({"none", "scheme_clash", "scheme_sr", "scheme_flclash", "clipboard_copy", "qr_open", "ssh_direct", "tencent_api", "reverse_join"})
UX_TRIGGERS = frozenset({"zero_node_redirect", "scheme_timeout_hub", "clipboard_manual_fallback", "missing_host_guide", "missing_pwd_guide", "firewall_guide", "auth_guide", "tc_subaccount_guide", "ai_prompt_copied", "encrypted_key_passphrase", "alt_client_selected"})
UX_FRICTIONS = frozenset({"fast_pierce_ops", "peek_and_bail", "rage_click", "mode_thrash", "dead_click", "hesitation_3s", "repeat_manual_toggle"})
UX_INFRA_CODES = frozenset({"none", "ssh_timeout", "ssh_auth_failed", "invalid_key", "host_key_untrusted", "tc_api_error", "network_offline", "clipboard_denied", "scheme_unhandled", "server_5xx"})
UX_REDLINES = frozenset({"none", "ssh_fingerprint", "node_install", "isp_mount", "sub_rotate", "node_delete", "quota_save", "account_update", "domain_bind", "system_upgrade", "feedback_submit", "password_reset", "backup_restore"})
UX_OUTCOMES = frozenset({"direct_hit", "recovered", "fallback_used", "completed", "cancelled", "abandoned"})

SECRET_KEY_TOKENS = ("password", "passwd", "passphrase", "private_key", "secret", "secret_id", "secret_key", "token", "auth", "authorization", "cookie", "credential", "temp_password", "sub_token", "proxy_url", "isp_proxy", "raw_input")
_SECRET_EXACT_KEYS, _SAFE_META_KEYS = frozenset(SECRET_KEY_TOKENS), frozenset({"auth_type", "credential_type", "token_ttl"})
_SECRET_SUBSTRS = ("password", "passwd", "passphrase", "private_key", "secret", "cookie", "credential", "sub_token", "proxy_url", "isp_proxy", "raw_input")
_FEEDBACK_DROP_KEYS = frozenset({"ip", "client_ip", "host", "exit_ip", "server", "sub_url", "sub_token"})

_REDACT_RULES = (
    (re.compile(r"-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----[\s\S]*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|\Z)"), "[REDACTED]"),
    (re.compile(r"\b(Basic|Bearer)\s+[^\s\"';,]{4,}", re.I), r"\1 [REDACTED]"),
    (re.compile(r"([a-zA-Z][a-zA-Z0-9+.-]*://)([^\s/@'\"]+):([^\s/@'\"]+)@"), r"\1[REDACTED]@"),
    (re.compile(r"(?<![A-Za-z0-9+.-]://)\b([^\s:@'\"/]{1,64}):([^\s:@'\"/]{1,128})@([A-Za-z0-9.-]+:\d{1,5})\b"), r"[REDACTED]@\3"),
    (re.compile(r"\b((?:\d{1,3}\.){3}\d{1,3}|[A-Za-z0-9.-]+\.[A-Za-z]{2,}):(\d{1,5}):([^\s:'\"]+):([^\s'\"]+)"), r"\1:\2:[REDACTED]"),
    (re.compile(r"\bAKID[A-Za-z0-9]{10,}\b"), "[REDACTED]"),
    (re.compile(r"(?i)\b(?:vless|vmess|ss|ssr|trojan|hysteria2|socks5h?)://[^\s\"']+"), "[REDACTED]"),
    (re.compile(r"(/s/)[A-Za-z0-9_%-]{8,}"), r"\1[REDACTED]"),
    (re.compile(r'(?i)((?:\\?["\'])?\b(?:password|passwd|passphrase|secret_key|secret_id|secretkey|secretid|secret|private_key|temp_password|sub_token|token)\b(?:\\?["\'])?\s*[=:]\s*)(?:\\?["\'])?([^\s,;\'"}\]]{1,256})(?:\\?["\'])?'), r"\1[REDACTED]"),
)
_LOG_LOCK, _JSONL_CACHE_LOCK, _JSONL_CACHE, _JSONL_CACHE_MAX = threading.Lock(), threading.Lock(), {}, 64
_UX_ENUM_SPEC = (("episode", UX_EPISODE_TYPES, None), ("surface", UX_SURFACES, "dashboard"), ("platform", UX_PLATFORMS, "unknown"), ("default_attempt", UX_DEFAULTS, "none"), ("infra_code", UX_INFRA_CODES, "none"), ("redline", UX_REDLINES, "none"), ("outcome", UX_OUTCOMES, None))
_UX_MS_SPEC = (("ui_ms", 3_600_000), ("net_ms", 600_000), ("hesitation_ms", 600_000), ("cls_milli", 10_000))
_repo_root = lambda: runtime_paths.bundle_root()
default_log_path = lambda root=None: Path(os.environ.get("OWNLINE_DIAG_LOG", "").strip()) if os.environ.get("OWNLINE_DIAG_LOG", "").strip() else runtime_paths.writable_state_dir(root) / "local_diag.jsonl"
_is_secret_key = lambda key: bool(low := str(key).strip().lower()) and low not in _SAFE_META_KEYS and (low in _SECRET_EXACT_KEYS or any(p in _SECRET_EXACT_KEYS for p in re.split(r"[-_.\s]+", low) if p) or any(t in low for t in _SECRET_SUBSTRS))


def _invalidate_jsonl_cache(path_str):
    abs_p = os.path.abspath(str(path_str))
    with _JSONL_CACHE_LOCK:
        for k in [k for k in _JSONL_CACHE if k[0] == abs_p]:
            _JSONL_CACHE.pop(k, None)


def redact_text(text):
    out = text if isinstance(text, str) else str(text)
    for pat, repl in (_REDACT_RULES if out else ()):
        out = pat.sub(repl, out)
    return out


def redact_payload(obj, _depth=0):
    if _depth > 8: return "[REDACTED]"
    if obj is None or isinstance(obj, (bool, int, float)): return obj
    if isinstance(obj, (str, bytes)): return redact_text(obj if isinstance(obj, str) else obj.decode("utf-8", errors="replace"))
    if isinstance(obj, dict): return {str(k): ("[REDACTED]" if _is_secret_key(str(k)) else redact_payload(v, _depth + 1)) for k, v in obj.items()}
    if isinstance(obj, (list, tuple, set)): return [redact_payload(it, _depth + 1) for it in list(obj)[:100]]
    return redact_text(str(obj))


def _chmod_0600(path):
    if os.name == "posix":
        try: os.chmod(path, 0o600)
        except OSError: pass


def emit_event(event, detail=None, *, log_path=None, severity=None):
    if event not in EVENT_REGISTRY: raise ValueError(f"unregistered diagnostic event: {event}")
    meta = EVENT_REGISTRY[event]
    sev = severity if severity in ("info", "warn", "error") else meta["severity"]
    safe = redact_payload(detail) if isinstance(detail, dict) else ({"message": redact_text(detail)} if detail is not None else {})
    record = {"ts": datetime.now(TZ_CN).isoformat(timespec="seconds"), "event": event, "stage": meta["stage"], "severity": sev, "detail": safe}
    target, line = Path(log_path) if log_path is not None else default_log_path(), json.dumps(record, ensure_ascii=False) + "\n"
    with _LOG_LOCK:
        target.parent.mkdir(parents=True, exist_ok=True)
        try:
            if target.exists() and target.stat().st_size >= MAX_LOG_BYTES:
                bak = target.with_name(target.name + ".1")
                if bak.exists(): bak.unlink()
                target.replace(bak)
        except OSError: pass
        with os.fdopen(os.open(str(target), os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o600), "a", encoding="utf-8") as fh:
            fh.write(line)
        _chmod_0600(target)
    _invalidate_jsonl_cache(target)
    return record


def _tail_lines_from_eof(path, max_lines):
    need = max_lines + 1
    with open(path, "rb") as fh:
        fh.seek(0, os.SEEK_END)
        pos, chunks, nl_count = fh.tell(), [], 0
        while pos > 0 and nl_count < need:
            step = min(8192, pos)
            pos -= step
            fh.seek(pos)
            buf = fh.read(step)
            chunks.append(buf)
            nl_count += buf.count(b"\n")
    raw = b"".join(reversed(chunks)).decode("utf-8", errors="replace").splitlines()
    return raw[-max_lines:]


def _read_jsonl_tail(path, limit, max_limit, *, use_lock=False, redact=False):
    abs_p = os.path.abspath(os.fspath(path))
    bounded = min(max(int(limit), 1), max_limit)
    try:
        st = os.stat(abs_p)
        sig = (st.st_dev, st.st_ino, st.st_mtime_ns, st.st_size)
    except OSError:
        _invalidate_jsonl_cache(abs_p)
        return []
    ck = (abs_p, bounded, bool(redact))
    with _JSONL_CACHE_LOCK:
        hit = _JSONL_CACHE.get(ck)
        if hit is not None and hit[0] == sig:
            return marshal.loads(hit[1])
    try:
        if use_lock:
            with _LOG_LOCK: raw_lines = _tail_lines_from_eof(abs_p, bounded * 2)
        else:
            raw_lines = _tail_lines_from_eof(abs_p, bounded * 2)
    except OSError:
        return []
    out = []
    for ln in raw_lines:
        if ln.strip():
            try:
                item = json.loads(ln)
                if isinstance(item, dict): out.append(redact_payload(item) if redact else item)
            except ValueError: pass
    result = out[-bounded:]
    try:
        blob = marshal.dumps(result)
        with _JSONL_CACHE_LOCK:
            if len(_JSONL_CACHE) >= _JSONL_CACHE_MAX and ck not in _JSONL_CACHE:
                _JSONL_CACHE.pop(next(iter(_JSONL_CACHE)), None)
            _JSONL_CACHE[ck] = (sig, blob)
    except ValueError:
        pass
    return result


read_recent_events = lambda limit=50, *, log_path=None: _read_jsonl_tail(log_path if log_path is not None else default_log_path(), limit, 200, redact=True)
read_bounded_jsonl = lambda path, *, limit=200: _read_jsonl_tail(path, limit, 500, use_lock=True)
render_events_markdown = lambda: "\n".join([
    "# 本地诊断事件注册表 (Local Diagnostic Event Registry)", "",
    "> 单一事实源：由 `server/nodekit/local_diag.py` (`EVENT_REGISTRY`) 代码驱动生成；新增或调整事件后须同步更新本文档，离线门禁强制校验完全一致。", "",
    "| 事件代码 (`event`) | 所属阶段 (`stage`) | 级别 (`severity`) | 语义说明 |", "| :--- | :--- | :--- | :--- |",
    *(f"| `{c}` | `{m['stage']}` | `{m['severity']}` | {m['summary']} |" for c, m in EVENT_REGISTRY.items()), "",
])


def _check_enum(val, allowed, default=None, field_name="field"):
    if val in (None, "") and default is not None: return default
    if not isinstance(val, str) or val not in allowed: raise ValueError(f"invalid {field_name}: {val!r}")
    return val


def _check_enum_list(items, allowed, field_name="list", max_len=8):
    if items is None: return []
    if not isinstance(items, (list, tuple)): raise ValueError(f"{field_name} must be a list")
    out = []
    for it in items:
        if not isinstance(it, str) or it not in allowed: raise ValueError(f"invalid {field_name} item: {it!r}")
        if it not in out:
            out.append(it)
            if len(out) >= max_len: break
    return out


def _check_bounded_ms(val, max_val, field_name="ms"):
    if val is None: return 0
    if isinstance(val, bool) or not isinstance(val, (int, float)): raise ValueError(f"{field_name} must be numeric")
    parsed = int(round(float(val)))
    if parsed < 0: raise ValueError(f"{field_name} must be >= 0")
    return min(parsed, max_val)


def validate_ux_episode(raw):
    if not isinstance(raw, dict): raise ValueError("ux episode payload must be an object")
    out = {k: _check_enum(raw.get(k), allowed, default=d, field_name=k) for k, allowed, d in _UX_ENUM_SPEC}
    out["triggers"] = _check_enum_list(raw.get("triggers"), UX_TRIGGERS, field_name="triggers")
    out["frictions"] = _check_enum_list(raw.get("frictions"), UX_FRICTIONS, field_name="frictions")
    for k, cap in _UX_MS_SPEC: out[k] = _check_bounded_ms(raw.get(k), cap, field_name=k)
    return out


def _strip_network_identifiers(obj, _depth=0):
    if _depth > 6: return None
    if isinstance(obj, dict):
        return {str(k): _strip_network_identifiers(v, _depth + 1) for k, v in obj.items() if str(k).lower() not in _FEEDBACK_DROP_KEYS and not _is_secret_key(str(k))}
    return [_strip_network_identifiers(it, _depth + 1) for it in obj[:30]] if isinstance(obj, list) else obj


def sanitize_feedback_diagnostics(diag):
    if not isinstance(diag, dict): return {}
    valid_eps = []
    for ep in (diag["ux_episodes"][-20:] if isinstance(diag.get("ux_episodes"), list) else ()):
        try: valid_eps.append(validate_ux_episode(ep))
        except ValueError: pass
    redacted = redact_payload(_strip_network_identifiers(diag))
    redacted = redacted if isinstance(redacted, dict) else {}
    if valid_eps: redacted["ux_episodes"] = valid_eps
    else: redacted.pop("ux_episodes", None)
    if len(json.dumps(redacted, ensure_ascii=False)) > 16384:
        minimal = {k: redacted[k] for k in ("version", "commit", "os", "arch", "platform", "node_count", "nodes") if k in redacted}
        if valid_eps: minimal["ux_episodes"] = valid_eps[-10:]
        return minimal
    return redacted


def append_bounded_jsonl(path, record, *, max_lines=500, max_bytes=1024 * 1024):
    target, line = Path(path), json.dumps(record, ensure_ascii=False) + "\n"
    with _LOG_LOCK:
        target.parent.mkdir(parents=True, exist_ok=True)
        with os.fdopen(os.open(str(target), os.O_RDWR | os.O_CREAT, 0o600), "r+", encoding="utf-8", errors="replace") as fh:
            try: import fcntl; fcntl.flock(fh, fcntl.LOCK_EX)
            except (ImportError, OSError): fcntl = None
            try:
                fh.seek(0, os.SEEK_END)
                existing = (([ln for ln in (fh.seek(0) or fh.readlines()) if ln.strip()] if fh.tell() > 0 else []) + [line])[-max_lines:]
                while len(existing) > 1 and sum(len(x.encode("utf-8")) for x in existing) > max_bytes: existing.pop(0)
                fh.seek(0); fh.writelines(existing); fh.truncate()
            finally:
                if fcntl is not None:
                    try: fcntl.flock(fh, fcntl.LOCK_UN)
                    except OSError: pass
        _chmod_0600(target)
    _invalidate_jsonl_cache(target)
