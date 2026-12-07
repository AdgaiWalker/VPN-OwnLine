"""Cross-platform local control engine CLI & structured JSON tool interface."""
import argparse, getpass, http.client, importlib.util, io, json, os, re, subprocess, sys, time, urllib.parse, webbrowser
from contextlib import suppress
from pathlib import Path
from server.nodekit import local_diag, runtime_paths, system_updater
from server.nodekit.capabilities import CapabilityError, CapabilityRegistry
from server.nodekit.installations import emit_bundle
from server.nodekit.local_vault import SUPPORTED_SLOTS, VaultError
from server.nodekit.topology_plan import INTENT_PRESETS, assert_plan_has_no_raw_secrets, build_intent_blueprint

ROOT = runtime_paths.bundle_root()
_PEM_HEADER_RE = re.compile(r"-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----")

class CliError(RuntimeError):
    def __init__(self, code, message, exit_code=1, detail=None):
        super().__init__(message)
        self.code, self.message, self.exit_code, self.detail = code, message, exit_code, detail or {}

def default_state_path(root=None):
    ov = os.environ.get("OWNLINE_LOCAL_STATE", "").strip()
    return Path(ov) if ov else runtime_paths.writable_state_dir(root) / "local_agent.json"

def is_gui_available():
    if os.environ.get("OWNLINE_HEADLESS", "").strip() == "1":
        return False
    disp = bool(os.environ.get("DISPLAY") or os.environ.get("WAYLAND_DISPLAY"))
    if sys.platform == "darwin" or sys.platform.startswith("win"):
        return not (bool(os.environ.get("SSH_CONNECTION") or os.environ.get("SSH_TTY")) and not disp)
    return disp

class LocalDaemonClient:
    def __init__(self, origin, token, timeout=30):
        p = urllib.parse.urlparse(origin)
        if p.scheme != "http" or p.hostname not in ("127.0.0.1", "localhost") or not p.port:
            raise CliError("DAEMON_INVALID_ORIGIN", "本地守护进程地址无效。")
        self.origin, self.host_header, self.port, self.token, self.timeout = origin.rstrip("/"), p.netloc, p.port, token, timeout

    def _request(self, method, path, body=None, timeout=None):
        conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=timeout or self.timeout)
        hdrs = {"Host": self.host_header, "Cookie": "ownline_setup=" + self.token}
        raw = None
        if body is not None:
            raw = json.dumps(body, ensure_ascii=False).encode("utf-8")
            hdrs.update({"Origin": self.origin, "Content-Type": "application/json"})
        try:
            conn.request(method, path, body=raw, headers=hdrs)
            resp = conn.getresponse()
            data = resp.read()
        except OSError as exc:
            raise CliError("DAEMON_UNREACHABLE", f"无法连接本地守护进程: {exc}") from None
        finally:
            conn.close()
        try:
            parsed = json.loads(data.decode("utf-8")) if data else {}
        except ValueError:
            parsed = {"message": data.decode("utf-8", errors="replace")}
        return resp.status, parsed

    def get_json(self, path, timeout=None):
        return self._request("GET", path, timeout=timeout)

    def post_json(self, path, body, timeout=None):
        return self._request("POST", path, body=body, timeout=timeout)

def _read_state(state_path):
    p = Path(state_path)
    if not p.is_file():
        return None
    with suppress(Exception):
        d = json.loads(p.read_text(encoding="utf-8"))
        if isinstance(d, dict) and d.get("origin") and d.get("token"):
            return d
    return None

def _connect_existing(state_path):
    info = _read_state(state_path)
    if not info:
        return None
    cli = LocalDaemonClient(info["origin"], info["token"], timeout=2)
    with suppress(CliError):
        if cli.get_json("/api/status", timeout=1.5)[0] == 200:
            cli.timeout = 90
            return cli
    return None

def ensure_daemon(state_path=None, *, autostart=True, diag_log=None, timeout=10.0):
    target = Path(state_path) if state_path is not None else default_state_path()
    cli = _connect_existing(target)
    if cli is not None:
        return cli
    if not autostart:
        raise CliError("DAEMON_NOT_RUNNING", "本地守护进程未运行，请先执行 python3 ownline.py serve 或 ui。")
    target.parent.mkdir(parents=True, exist_ok=True)
    cmd = ([sys.executable, "serve", "--state-file", str(target)] if runtime_paths.is_frozen()
           else [sys.executable, "-B", "-m", "server.local_setup", "--no-browser", "--state-file", str(target)])
    if diag_log is not None:
        cmd.extend(["--diag-log", str(diag_log)])
    kw = {"cwd": str(ROOT), "stdin": subprocess.DEVNULL, "stdout": subprocess.DEVNULL, "stderr": subprocess.DEVNULL, "close_fds": True}
    if os.name == "nt":
        kw["creationflags"] = getattr(subprocess, "CREATE_NEW_PROCESS_GROUP", 0) | getattr(subprocess, "DETACHED_PROCESS", 0)
    else:
        kw["start_new_session"] = True
    proc, deadline = subprocess.Popen(cmd, **kw), time.monotonic() + max(1.0, float(timeout))
    while time.monotonic() < deadline:
        cli = _connect_existing(target)
        if cli is not None:
            return cli
        if proc.poll() is not None:
            raise CliError("DAEMON_START_FAILED", f"本地守护进程启动失败 (exit={proc.returncode})。")
        time.sleep(0.05)
    raise CliError("DAEMON_START_TIMEOUT", "等待本地守护进程就绪超时。")

def _read_plain(prompt_text, prompt_fn):
    if prompt_fn is input:
        sys.stderr.write(prompt_text)
        sys.stderr.flush()
        return sys.stdin.readline().rstrip("\r\n")
    return prompt_fn(prompt_text)

def _prompt_slot_tty(slot, *, target_hint="", username="root", ssh_port=22, dashboard_url="", prompt_fn=input, secret_prompt_fn=getpass.getpass):
    if slot == "ssh":
        host = str(target_hint or "").strip() or _read_plain("目标服务器公网 IP 或域名: ", prompt_fn).strip()
        if not host:
            raise VaultError("VAULT_SSH_HOST_REQUIRED", "未填写服务器地址。")
        raw = secret_prompt_fn("SSH 密码 (或输入 key:/私钥文件路径，或粘贴私钥): ")
        if not raw:
            raise VaultError("VAULT_CANCELLED", "已取消输入。")
        base = {"host": host, "username": username or "root", "ssh_port": int(ssh_port or 22)}
        if raw.startswith("key:") or _PEM_HEADER_RE.search(raw):
            if raw.startswith("key:"):
                kp = Path(raw[4:].strip()).expanduser()
                if not kp.is_file():
                    raise VaultError("VAULT_SSH_KEY_INVALID", f"私钥文件不存在: {kp}")
                key_text = kp.read_text(encoding="utf-8")
            else:
                key_text = raw
            pp = secret_prompt_fn("私钥口令 (无口令直接回车): ")
            return {**base, "private_key": key_text, **({"passphrase": pp} if pp else {})}
        return {**base, "password": raw}
    if slot == "tencent_api":
        return {"secret_id": secret_prompt_fn("腾讯云只读 SecretId: ").strip(), "secret_key": secret_prompt_fn("腾讯云只读 SecretKey: ").strip()}
    if slot == "webshare_isp":
        return {"proxy_url": secret_prompt_fn("Webshare 静态住宅代理串 (curl / ip:port:user:pass / URL): ").strip()}
    if slot == "panel_auth":
        return {"dashboard_url": dashboard_url or target_hint or "", "username": username or "admin", "password": secret_prompt_fn("管理面板密码: ")}
    raise VaultError("VAULT_SLOT_UNSUPPORTED", f"不支持的凭据类型: {slot}")

def run_vault_request(slot, *, label="", target_hint="", username=None, ssh_port=22, dashboard_url="", mode="auto",
                      timeout=300, no_browser=False, client=None, state_path=None, diag_log=None,
                      open_browser_fn=webbrowser.open, prompt_fn=input, secret_prompt_fn=getpass.getpass, poll_interval=0.25):
    if slot not in SUPPORTED_SLOTS:
        raise VaultError("VAULT_SLOT_UNSUPPORTED", f"不支持的凭据类型: {slot}")
    resolved = ("browser" if is_gui_available() else "tty") if mode == "auto" else mode
    cli = client or ensure_daemon(state_path=state_path, autostart=True, diag_log=diag_log)
    code, req = cli.post_json("/api/vault/request", {"slot": slot, "label": label, "target_hint": target_hint, "ttl": max(5, int(timeout))})
    if code not in (200, 201):
        raise CliError(req.get("code", "VAULT_REQUEST_FAILED"), req.get("message", "创建凭据请求失败。"))
    req_id = req["request_id"]
    if resolved == "tty":
        with suppress(Exception):
            local_diag.emit_event("vault_tty_fallback", {"slot": slot}, log_path=diag_log)
        payload = None
        try:
            payload = _prompt_slot_tty(slot, target_hint=target_hint, username=username, ssh_port=ssh_port,
                                       dashboard_url=dashboard_url, prompt_fn=prompt_fn, secret_prompt_fn=secret_prompt_fn)
            sc, res = cli.post_json("/api/vault/submit", {"request_id": req_id, "payload": payload})
            if sc != 200:
                raise CliError(res.get("code", "VAULT_SUBMIT_FAILED"), res.get("message", "提交凭据失败。"))
            return {"ok": True, "mode": "tty", **{k: res[k] for k in ("handle", "slot", "summary", "expires_in_seconds")}}
        except BaseException:
            with suppress(Exception):
                cli.post_json("/api/vault/cancel", {"request_id": req_id})
            raise
        finally:
            if isinstance(payload, dict):
                payload.clear()
    if not no_browser:
        with suppress(Exception):
            open_browser_fn(req["vault_url"])
    sys.stderr.write(f"请在本机浏览器页面完成凭据输入: {req['vault_url']}\n")
    sys.stderr.flush()
    deadline = time.monotonic() + max(1, int(timeout))
    while time.monotonic() < deadline:
        sc, st = cli.get_json("/api/vault/status?id=" + urllib.parse.quote(req_id, safe=""), timeout=10)
        if sc != 200:
            raise CliError(st.get("code", "VAULT_STATUS_ERROR"), st.get("message", "读取凭据状态失败。"))
        if st.get("state") == "submitted":
            return {"ok": True, "mode": "browser", **{k: st[k] for k in ("handle", "slot", "summary")}}
        if st.get("state") == "cancelled":
            raise CliError("VAULT_CANCELLED", "用户已取消凭据输入。")
        if st.get("state") == "expired":
            raise CliError("VAULT_REQUEST_EXPIRED", "凭据输入已超时。")
        time.sleep(min(poll_interval, max(0.05, deadline - time.monotonic())))
    with suppress(Exception):
        cli.post_json("/api/vault/cancel", {"request_id": req_id})
    raise CliError("VAULT_REQUEST_TIMEOUT", "等待用户完成凭据输入超时。")

def run_doctor(*, check_update=False, state_path=None, diag_log=None):
    py_ok = sys.version_info >= (3, 10)
    deps = {m: importlib.util.find_spec(m) is not None for m in ("paramiko", "bcrypt")}
    web_files = {n: (ROOT / "web" / n).is_file() for n in ("index.html", "local-setup.html", "local-vault.html")}
    bundle_ready = False
    with suppress(Exception):
        buf = io.BytesIO()
        emit_bundle(ROOT / "server", buf)
        bundle_ready = buf.tell() > 0
    try:
        import certifi
        ca_ok = bool(certifi.where() and Path(certifi.where()).is_file())
    except Exception:
        ca_ok = not runtime_paths.is_frozen()
    vinfo = system_updater.get_version_info(base_dir=ROOT)
    r_state = Path(state_path) if state_path is not None else default_state_path()
    r_diag = Path(diag_log) if diag_log is not None else local_diag.default_log_path()
    result = {
        "ok": py_ok and all(deps.values()) and all(web_files.values()) and bundle_ready,
        "platform": sys.platform, "python": ".".join(map(str, sys.version_info[:3])), "python_ok": py_ok,
        "frozen": runtime_paths.is_frozen(), "gui_available": is_gui_available(),
        "dependencies": deps, "web_bundles": web_files, "bundle_ready": bundle_ready, "ca_bundle_ready": ca_ok,
        "version": vinfo.get("version"), "commit": vinfo.get("commit"),
        "daemon_running": _connect_existing(r_state) is not None, "diag_log": str(r_diag),
        **({"update": system_updater.check_update()} if check_update else {}),
    }
    with suppress(Exception):
        local_diag.emit_event("local_cli_doctor", {k: result[k] for k in ("ok", "frozen", "bundle_ready", "ca_bundle_ready", "platform", "gui_available")}, log_path=r_diag)
    return result

def _emit_output(payload, as_json):
    print(payload if (not as_json and isinstance(payload, str)) else json.dumps(payload, ensure_ascii=False, indent=2))

def build_parser():
    p = argparse.ArgumentParser(prog="ownline", description="Evergreen OwnLine cross-platform local orchestration engine.")
    p.add_argument("--json", action="store_true")
    sub = p.add_subparsers(dest="command", required=True)
    def add(name, h, *args, parent=sub, j=True):
        sp = parent.add_parser(name, help=h)
        for a, kw in args:
            sp.add_argument(a, **kw)
        if j:
            sp.add_argument("--json", action="store_true")
        return sp
    add("doctor", "检查本机环境与依赖", ("--check-update", {"action": "store_true"}), ("--ensure-deps", {"action": "store_true"}))
    add("update-check", "检查最新软件版本", ("--force", {"action": "store_true"}))
    for nm, h, extra in (("ui", "启动本机回退安装页面", (("--no-browser", {"action": "store_true"}),)), ("serve", "仅启动本机守护进程", ())):
        add(nm, h, ("--port", {"type": int, "default": 0}), *extra, ("--force-new", {"action": "store_true"}), ("--state-file", {"default": None}), ("--diag-log", {"default": None}), j=False)
    add("stop", "关闭本机守护进程并清空凭据")
    vsub = sub.add_parser("vault", help="盲签凭据库").add_subparsers(dest="vault_cmd", required=True)
    add("request", "发起盲签凭据输入", ("--slot", {"required": True, "choices": SUPPORTED_SLOTS}), ("--label", {"default": ""}),
        ("--hint", {"default": ""}), ("--user", {"default": None}), ("--port", {"type": int, "default": 22}), ("--dashboard-url", {"default": ""}),
        ("--mode", {"choices": ("auto", "browser", "tty"), "default": "auto"}), ("--timeout", {"type": int, "default": 300}), ("--no-browser", {"action": "store_true"}), parent=vsub)
    add("list", "列出凭据摘要", parent=vsub)
    add("clear", "清空凭据句柄", ("--handle", {"default": None}), parent=vsub)
    add("check", "执行 SSH 预检", ("--vault-handle", {"required": True}), ("--fingerprint", {"default": ""}), ("--host", {"default": ""}), ("--user", {"default": ""}), ("--port", {"type": int, "default": 0}))
    add("tencent-instances", "查询腾讯云公网实例", ("--vault-handle", {"required": True}), ("--product", {"default": "all", "choices": ("all", "cvm", "lighthouse")}))
    add("install", "触发首台服务器安装", ("--check-token", {"required": True}), ("--confirm", {"action": "store_true"}))
    add("status", "查询本地安装状态")
    add("logs", "查看本地诊断日志", ("--limit", {"type": int, "default": 30}))
    add("events", "输出诊断事件注册表", ("--markdown", {"action": "store_true"}))
    csub = sub.add_parser("cap", help="可插拔能力模块").add_subparsers(dest="cap_cmd", required=True)
    add("list", "列出可用能力", parent=csub)
    add("run", "执行能力模块", ("name", {}), ("--param", {"action": "append", "default": []}), ("--params-json", {"default": ""}), ("--dry-run", {"action": "store_true"}), parent=csub)
    ag = add("apply", "执行拓扑编排计划", ("--dry-run", {"action": "store_true"})).add_mutually_exclusive_group(required=True)
    ag.add_argument("--plan"); ag.add_argument("--plan-json")
    pg = add("plan", "映射拓扑编排蓝图").add_mutually_exclusive_group(required=True)
    pg.add_argument("--intent"); pg.add_argument("--list", action="store_true")
    return p

def _parse_kv_params(items, params_json):
    merged = {}
    if params_json:
        try:
            loaded = json.loads(params_json)
        except ValueError as exc:
            raise CliError("INVALID_PARAMS_JSON", f"--params-json 不是合法 JSON: {exc}") from None
        if not isinstance(loaded, dict):
            raise CliError("INVALID_PARAMS_JSON", "--params-json 必须是 JSON 对象。")
        merged.update(loaded)
    for raw_item in items or []:
        if "=" not in raw_item:
            raise CliError("INVALID_PARAM_FORMAT", f"参数格式无效 `{raw_item}`，应为 KEY=VALUE。")
        key, raw_val = raw_item.split("=", 1)
        key, vs = key.strip(), raw_val.strip()
        if not key:
            raise CliError("INVALID_PARAM_FORMAT", f"参数名不能为空: `{raw_item}`。")
        low = vs.lower()
        if low in ("true", "false", "null"):
            val = {"true": True, "false": False, "null": None}[low]
        elif re.fullmatch(r"-?\d+", vs):
            val = int(vs)
        elif vs.startswith(("{", "[")):
            try:
                val = json.loads(vs)
            except ValueError:
                val = raw_val
        else:
            val = raw_val
        merged[key] = val
    return merged

def _emit_post_result(code, res, default_code):
    if code != 200 or not isinstance(res, dict) or res.get("ok") is not True:
        ec = res.get("code", default_code) if isinstance(res, dict) else default_code
        _emit_output({"ok": False, "code": ec, **(res if isinstance(res, dict) else {})}, True)
        return 2 if ec == "HOST_KEY_CONFIRMATION" else 1
    _emit_output(res, True)
    return 0

def _cmd_vault(args, ctx):
    if args.vault_cmd == "request":
        res = run_vault_request(args.slot, label=args.label, target_hint=args.hint, username=args.user, ssh_port=args.port,
                                dashboard_url=args.dashboard_url, mode=args.mode, timeout=args.timeout, no_browser=args.no_browser,
                                state_path=ctx["state_path"], diag_log=ctx["diag_log"], prompt_fn=ctx["prompt_fn"], secret_prompt_fn=ctx["secret_prompt_fn"])
        _emit_output(res, True)
        return 0
    cli = _connect_existing(ctx["state_path"] or default_state_path())
    if args.vault_cmd == "list":
        _emit_output({"ok": True, "handles": (cli.get_json("/api/vault/handles")[1].get("handles", []) if cli else [])}, True)
        return 0
    cleared = 0
    if cli:
        c, d = cli.post_json("/api/vault/clear", {"handle": args.handle})
        if c == 200:
            cleared = d.get("cleared", 0)
    _emit_output({"ok": True, "cleared": cleared}, True)
    return 0

def _cmd_dispatch(args, ctx):
    cmd, sp, dl = args.command, ctx["state_path"], ctx["diag_log"]
    if cmd == "doctor":
        res = run_doctor(check_update=args.check_update, state_path=sp, diag_log=dl)
        _emit_output(res, True); return 0 if res["ok"] else 1
    if cmd == "update-check":
        res = system_updater.check_update(force=args.force)
        with suppress(Exception):
            local_diag.emit_event("local_update_checked", {"ok": bool(res.get("ok")), "has_update": bool(res.get("has_update"))}, log_path=dl)
        _emit_output(res, True); return 0 if res.get("ok") else 1
    if cmd in ("ui", "serve"):
        from server import local_setup
        ls = ["--port", str(args.port)]
        if cmd == "serve" or getattr(args, "no_browser", False): ls.append("--no-browser")
        if getattr(args, "force_new", False): ls.append("--force-new")
        for fl, v in (("--state-file", sp or getattr(args, "state_file", None)), ("--diag-log", dl or getattr(args, "diag_log", None))):
            if v is not None: ls.extend([fl, str(v)])
        return int(local_setup.main(ls) or 0)
    if cmd == "stop":
        code, res = ensure_daemon(state_path=sp, autostart=False).post_json("/api/quit", {})
        _emit_output({"ok": code == 200, **res}, True); return 0 if code == 200 else 1
    if cmd == "vault":
        return _cmd_vault(args, ctx)
    if cmd == "check":
        body = {"vault_handle": args.vault_handle, **{k: v for k, v in (("fingerprint", args.fingerprint), ("host", args.host), ("username", args.user), ("ssh_port", args.port)) if v}}
        code, res = ensure_daemon(state_path=sp, autostart=False).post_json("/api/check", body)
        if code != 200:
            ec = res.get("code", "CHECK_FAILED")
            _emit_output({"ok": False, "code": ec, **res}, True); return 2 if ec == "HOST_KEY_CONFIRMATION" else 1
        _emit_output({"ok": bool(res.get("check_token")), **res}, True); return 0 if res.get("check_token") else 1
    if cmd == "tencent-instances":
        code, res = ensure_daemon(state_path=sp, autostart=False).post_json("/api/tencent/instances", {"vault_handle": args.vault_handle, **({"product": args.product} if args.product != "all" else {})})
        _emit_output({"ok": code == 200, **res}, True); return 0 if code == 200 else 1
    if cmd == "install":
        if not args.confirm:
            raise CliError("CONFIRM_REQUIRED", "触发安装必须显式传入 --confirm。")
        code, res = ensure_daemon(state_path=sp, autostart=False).post_json("/api/install", {"check_token": args.check_token, "confirm": True})
        _emit_output({"ok": code in (200, 202), **res}, True); return 0 if code in (200, 202) else 1
    if cmd == "status":
        cli = _connect_existing(sp or default_state_path())
        if cli is None:
            _emit_output({"ok": True, "state": "idle", "daemon_running": False}, True); return 0
        code, res = cli.get_json("/api/status")
        _emit_output({"ok": code == 200, "daemon_running": True, **res}, True); return 0 if code == 200 else 1
    if cmd == "logs":
        _emit_output({"ok": True, "events": local_diag.read_recent_events(args.limit, log_path=dl)}, True); return 0
    if cmd == "events":
        print(local_diag.render_events_markdown(), end="") if (args.markdown and not ctx["as_json"]) else _emit_output({"ok": True, "events": local_diag.EVENT_REGISTRY}, True)
        return 0
    if cmd == "cap":
        if args.cap_cmd == "list":
            _emit_output({"ok": True, "capabilities": CapabilityRegistry.discover().list_specs()}, True); return 0
        params = _parse_kv_params(args.param, args.params_json)
        assert_plan_has_no_raw_secrets(params)
        code, res = ensure_daemon(state_path=sp, autostart=True, diag_log=dl).post_json("/api/capabilities/run", {"name": args.name, "params": params, "dry_run": bool(args.dry_run)}, timeout=180)
        return _emit_post_result(code, res, "CAPABILITY_FAILED")
    if cmd == "plan":
        _emit_output({"ok": True, "presets": INTENT_PRESETS} if args.list else build_intent_blueprint(args.intent), True); return 0
    if cmd == "apply":
        try:
            plan = json.loads(Path(args.plan).read_text(encoding="utf-8")) if args.plan else json.loads(args.plan_json)
        except (OSError, ValueError) as exc:
            raise CliError("INVALID_PLAN", f"无法解析拓扑编排计划 JSON: {exc}") from None
        assert_plan_has_no_raw_secrets(plan)
        code, res = ensure_daemon(state_path=sp, autostart=True, diag_log=dl).post_json("/api/topology/apply", {"plan": plan, "dry_run": bool(args.dry_run)}, timeout=180)
        return _emit_post_result(code, res, "TOPOLOGY_APPLY_FAILED")
    return 1

def main(argv=None, *, state_path=None, diag_log=None, prompt_fn=input, secret_prompt_fn=getpass.getpass):
    args = build_parser().parse_args(argv)
    ctx = {"state_path": state_path, "diag_log": diag_log, "prompt_fn": prompt_fn, "secret_prompt_fn": secret_prompt_fn, "as_json": bool(getattr(args, "json", False))}
    try:
        return _cmd_dispatch(args, ctx)
    except (CapabilityError, VaultError, CliError) as exc:
        err = {"ok": False, "code": getattr(exc, "code", "CLI_ERROR"), "message": getattr(exc, "message", str(exc)), **({"detail": exc.detail} if getattr(exc, "detail", None) else {})}
        _emit_output(err, True)
        return 2 if err["code"] == "HOST_KEY_CONFIRMATION" else getattr(exc, "exit_code", 1)

if __name__ == "__main__":
    raise SystemExit(main())
