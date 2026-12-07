"""Run the optional SSH preflight worker with bounded, private IPC."""
import json, os, subprocess, sys
from pathlib import Path

CUR_DIR = Path(__file__).resolve().parent
PYTHON = Path(sys.executable if sys.executable and os.access(sys.executable, os.X_OK) else "/usr/bin/python3")


def _get_worker():
    return next((c for c in (CUR_DIR / "sshcheck/node_check.py", Path("/opt/web/nodekit/sshcheck/node_check.py"), Path("/opt/ownline-nodecheck/sshcheck/node_check.py")) if c.is_file()), None)


def _get_deps_dir():
    return next((c for c in (Path("/opt/ownline-nodecheck/deps"), CUR_DIR / "deps") if (c / "paramiko/__init__.py").is_file()), None)


def available():
    if not _get_worker():
        return False
    try:
        import paramiko  # noqa: F401
        return True
    except ImportError:
        return _get_deps_dir() is not None


def check(body):
    worker = _get_worker() if available() else None
    if not worker:
        return {"ok": False, "code": "UNAVAILABLE", "message": "连接检查暂不可用。"}
    pkg_dir, deps_dir = worker.parent.parent, _get_deps_dir()
    pp = ":".join([str(pkg_dir)] + ([str(deps_dir)] if deps_dir else []) + ([os.environ["PYTHONPATH"]] if os.environ.get("PYTHONPATH") else []))
    try:
        payload = json.dumps(body, ensure_ascii=False)
        if len(payload.encode("utf-8")) > 150000:
            return {"ok": False, "code": "BODY_TOO_LARGE", "message": "登录信息过长。"}
    except (TypeError, UnicodeError, ValueError):
        return {"ok": False, "code": "INVALID_BODY", "message": "登录信息格式不正确。"}
    try:
        proc = subprocess.run(
            [str(PYTHON), "-m", "sshcheck.node_check"], cwd=str(pkg_dir), input=payload, text=True,
            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=45, check=False,
            env={"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "PYTHONPATH": pp, "PYTHONNOUSERSITE": "1", "LANG": "C.UTF-8"},
        )
        if proc.returncode != 0 or len(proc.stdout) > 16384:
            raise ValueError("worker failed")
        result = json.loads(proc.stdout)
        if not isinstance(result, dict) or type(result.get("ok")) is not bool:
            raise ValueError("worker result invalid")
        return result
    except (OSError, ValueError, subprocess.SubprocessError):
        return {"ok": False, "code": "UNAVAILABLE", "message": "连接检查暂不可用。"}
