"""Evergreen · OwnLine 系统版本与平滑升级控制器。"""
import json, os, re, secrets, shutil, ssl, subprocess, sys, threading, time, urllib.error, urllib.request
from pathlib import Path

# Keep standalone assignment: deployed v0.9.2-v0.9.5 deploy/release.py AST parser requires ast.Name + ast.Constant.
CURRENT_VERSION = "v0.9.7"
REPO_NAME = "AdgaiWalker/VPN-OwnLine"
CACHE_TTL = 3600
GITHUB_API_URL = f"https://api.github.com/repos/{REPO_NAME}/releases/latest"
_CACHE_LOCK, _CACHE = threading.Lock(), {"ts": 0, "data": None}
_UPGRADE_LOCK, _UPGRADING = threading.Lock(), False


def _build_ssl_context():
    try:
        import certifi
        if (ca := certifi.where()) and os.path.isfile(ca):
            return ssl.create_default_context(cafile=ca)
    except Exception: pass
    return ssl.create_default_context()


def _release_stamp(base_dir=None):
    try:
        v = json.loads(((Path(base_dir) if base_dir else Path(__file__).resolve().parent.parent) / ".release.json").read_text(encoding="utf-8"))
        return v if isinstance(v, dict) and re.fullmatch(r"[0-9a-f]{64}", str(v.get("release_id", ""))) else {}
    except (OSError, ValueError): return {}


_RUNNING_RELEASE = _release_stamp()
_upgrade_status_path = lambda job_id: Path(os.environ.get("LADDER_DATA", "/opt/web-data")) / ".upgrade-jobs" / (job_id + ".json") if isinstance(job_id, str) and re.fullmatch(r"[0-9a-f]{32}", job_id) else None


def upgrade_status(job_id):
    if (path := _upgrade_status_path(job_id)) is None: return {"ok": False, "error": "无效的升级任务"}
    try: st = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, ValueError): return {"ok": False, "error": "升级任务状态不可用"}
    if sys.platform.startswith("linux") and st.get("status") == "running" and time.time() - st.get("started_at", time.time()) > 30:
        try:
            out = subprocess.run(["systemctl", "show", "--property=LoadState", "--property=ActiveState", "ownline-upgrade-" + job_id], capture_output=True, text=True, timeout=3).stdout
            fields = dict(ln.split("=", 1) for ln in out.splitlines() if "=" in ln)
            if fields.get("LoadState") and fields.get("ActiveState") in ("inactive", "failed"):
                latest = json.loads(path.read_text(encoding="utf-8"))
                if latest.get("status") == "running": latest["status"] = "failed"
                return latest
        except (OSError, ValueError, subprocess.SubprocessError): pass
    return st


def _write_upgrade_status(job_id, status, target):
    path = _upgrade_status_path(job_id)
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    tmp = path.with_suffix(".tmp")
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump({"ok": True, "status": status, "target_version": target, "started_at": time.time()}, f)
    os.chmod(tmp, 0o600); os.replace(tmp, path)


def parse_version_tuple(v_str):
    m = re.match(r"^(\d+)\.(\d+)(?:\.(\d+))?", str(v_str).strip().lstrip("vV")) if v_str else None
    return (int(m.group(1)), int(m.group(2)), int(m.group(3) or 0)) if m else (0, 0, 0)


is_newer_version = lambda latest, current=CURRENT_VERSION: parse_version_tuple(latest) > parse_version_tuple(current)


def get_commit_hash(base_dir=None):
    try: return subprocess.check_output(["git", "rev-parse", "--short", "HEAD"], cwd=base_dir or str(Path(__file__).resolve().parent.parent.parent), stderr=subprocess.DEVNULL, timeout=2).decode("utf-8").strip()
    except Exception: return None


def get_version_info(base_dir=None):
    import platform
    rel, sb_ver = _release_stamp(base_dir) if base_dir else _RUNNING_RELEASE, None
    try:
        m = re.search(r"sing-box version ([\d.]+)", subprocess.check_output(["sing-box", "version"], stderr=subprocess.DEVNULL, timeout=1).decode("utf-8", errors="ignore"))
        sb_ver = m.group(1) if m else None
    except Exception: pass
    return {"ok": True, "version": CURRENT_VERSION, "commit": get_commit_hash(base_dir=base_dir) or "release", "release_id": rel.get("release_id", ""), "app": "Evergreen · OwnLine", "os": platform.platform(), "arch": platform.machine(), "python": platform.python_version(), "singbox": sb_ver or "1.11+"}


def _classify_fetch_error(exc):
    if isinstance(exc, urllib.error.HTTPError):
        return "GitHub API 请求频次受限，请稍后再试" if exc.code == 403 else f"上游接口响应异常 ({exc.code})"
    reason = getattr(exc, "reason", None) if isinstance(exc, urllib.error.URLError) else exc
    if isinstance(reason, ssl.SSLError) or "CERTIFICATE_VERIFY_FAILED" in str(reason or ""):
        return "安全连接证书校验失败，请检查系统时间或网络代理后重试"
    if isinstance(reason, TimeoutError) or "timed out" in str(reason or "").lower():
        return "连接更新服务超时，请检查网络后重试"
    return "暂时无法连接 GitHub 检查更新，请检查网络后稍后重试"


def check_update(force=False, mock_fetcher=None, current=CURRENT_VERSION):
    now = time.time()
    with _CACHE_LOCK:
        if not force and _CACHE["data"] and (now - _CACHE["ts"] < CACHE_TTL):
            return dict(_CACHE["data"], cached=True)
    err = lambda msg: {"ok": False, "error": msg, "current_version": current, "has_update": False}
    payload = None
    try:
        if mock_fetcher:
            payload = mock_fetcher()
        else:
            req = urllib.request.Request(GITHUB_API_URL, headers={"User-Agent": f"Evergreen-OwnLine/{current}", "Accept": "application/vnd.github.v3+json"})
            with urllib.request.urlopen(req, timeout=5, context=_build_ssl_context()) as resp:
                if resp.status == 200: payload = json.loads(resp.read().decode("utf-8"))
    except Exception as e:
        return err(f"检查更新失败: {e}" if mock_fetcher else _classify_fetch_error(e))
    if not isinstance(payload, dict) or not payload: return err("未获取到有效的发布信息")
    tag = payload.get("tag_name") or payload.get("name") or ""
    result = {"ok": True, "current_version": current, "latest_version": tag or current, "has_update": is_newer_version(tag, current=current), "changelog": (payload.get("body") or "").strip(), "published_at": payload.get("published_at") or "", "release_url": payload.get("html_url") or f"https://github.com/{REPO_NAME}/releases", "cached": False}
    with _CACHE_LOCK: _CACHE.update(ts=now, data=result)
    return result


is_upgrading = lambda: _UPGRADING


def reset_upgrade_state_for_tests():
    global _UPGRADING
    _UPGRADING = False


def _find_upgrade_script(script_path):
    if script_path: return script_path
    for c in (str(Path(__file__).resolve().parent.parent / "deploy/upgrade.sh"), os.path.abspath(os.path.join(os.path.dirname(__file__), "../../deploy/upgrade.sh"))):
        res = Path(c).parent
        if os.path.isfile(c) and os.access(c, os.X_OK) and (res / "release.py").is_file() and (res / "runtime_manifest.py").is_file():
            return c
    return None


def trigger_upgrade(target_version=None, script_path=None, runner=None):
    global _UPGRADING
    if not _UPGRADE_LOCK.acquire(blocking=False):
        return {"ok": False, "error": "升级任务已在进行中，请勿重复操作"}
    try:
        if _UPGRADING: return {"ok": False, "error": "升级任务已在进行中，请勿重复操作"}
        _UPGRADING = True
    finally: _UPGRADE_LOCK.release()
    def _abort(msg):
        global _UPGRADING
        with _UPGRADE_LOCK: _UPGRADING = False
        return {"ok": False, "error": msg}

    script = _find_upgrade_script(script_path)
    if runner:
        try: return {"ok": True, "status": "upgrading", "target_version": target_version or "latest", "detail": runner(script, target_version)}
        except Exception as e: return _abort(f"启动升级失败: {e}")
    if not script or not os.path.exists(script):
        return _abort("未找到有效的升级执行脚本 (deploy/upgrade.sh)")
    try:
        cmd, job_id, target = ["bash", script] + ([str(target_version)] if target_version else []), secrets.token_hex(16), target_version or "latest"
        _write_upgrade_status(job_id, "running", target)
        sdir = str(_upgrade_status_path(job_id).parent)
        env = dict(os.environ, OWNLINE_UPGRADE_JOB_ID=job_id, OWNLINE_UPGRADE_STATUS_DIR=sdir)
        if sys.platform.startswith("linux") and script_path is None:
            if not (srun := shutil.which("systemd-run")): raise RuntimeError("缺少 systemd-run，无法独立运行升级任务")
            cmd = [srun, f"--unit=ownline-upgrade-{job_id}", "--wait", "--collect", f"--setenv=OWNLINE_UPGRADE_JOB_ID={job_id}", f"--setenv=OWNLINE_UPGRADE_STATUS_DIR={sdir}", "--"] + cmd
        proc = subprocess.Popen(cmd, start_new_session=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, close_fds=True, env=env)
        def _mon():
            global _UPGRADING
            try:
                proc.wait()
                if upgrade_status(job_id).get("status") == "running": _write_upgrade_status(job_id, "failed", target)
            finally:
                with _UPGRADE_LOCK: _UPGRADING = False
        threading.Thread(target=_mon, daemon=True).start()
        return {"ok": True, "status": "upgrading", "target_version": target, "job_id": job_id, "message": "升级任务已在后台启动，服务将自动平滑重载"}
    except Exception as e:
        return _abort(f"无法启动升级脚本: {e}")
