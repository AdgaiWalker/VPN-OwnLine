"""Black-box test harness driving Python or Go OwnLine binaries without importing implementation modules."""
from __future__ import annotations

import atexit
import http.client
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
_GO_BIN_CACHE: dict[str, Path] = {}
_GO_TEMP_DIR: Path | None = None


def go_available() -> bool:
    return shutil.which("go") is not None


def _ensure_go_bin(cmd_name: str) -> Path:
    global _GO_TEMP_DIR
    if cmd_name in _GO_BIN_CACHE and _GO_BIN_CACHE[cmd_name].is_file():
        return _GO_BIN_CACHE[cmd_name]
    suffix = ".exe" if os.name == "nt" else ""
    prebuilt_dir = os.environ.get("OWNLINE_TEST_BIN_DIR", "").strip()
    if prebuilt_dir:
        candidate = Path(prebuilt_dir) / f"{cmd_name}{suffix}"
        if candidate.is_file() and (os.name == "nt" or os.access(candidate, os.X_OK)):
            _GO_BIN_CACHE[cmd_name] = candidate
            return candidate
    if _GO_TEMP_DIR is None:
        _GO_TEMP_DIR = Path(tempfile.mkdtemp(prefix="ownline-go-contract-"))
        atexit.register(lambda d=_GO_TEMP_DIR: shutil.rmtree(d, ignore_errors=True))
    out = _GO_TEMP_DIR / f"{cmd_name}{suffix}"
    env = dict(os.environ, CGO_ENABLED="0", GOPROXY="off")
    build_cmd = ["go", "build"]
    if (ROOT / "go" / "vendor").is_dir():
        build_cmd.append("-mod=vendor")
    build_cmd.extend(["-o", str(out), f"./cmd/{cmd_name}"])
    res = subprocess.run(
        build_cmd,
        cwd=str(ROOT / "go"),
        env=env,
        capture_output=True,
        text=True,
        timeout=180,
        check=False,
    )
    if res.returncode != 0:
        raise RuntimeError(f"failed to build go ./cmd/{cmd_name}: {res.stderr or res.stdout}")
    _GO_BIN_CACHE[cmd_name] = out
    return out


def active_targets() -> list[str]:
    forced = os.environ.get("OWNLINE_TARGET", "").strip().lower()
    if forced == "python":
        raise RuntimeError("Python control plane was retired in W3; only OWNLINE_TARGET=go is supported")
    if not go_available():
        raise RuntimeError("Go toolchain is required for control-plane contract tests")
    return ["go"]


def local_targets() -> list[str]:
    """Local CLI and local-setup daemon are pure Go since M2 (zero Python local-setup runtime)."""
    if not go_available():
        raise RuntimeError("Go toolchain is required for local_targets() contract tests")
    return ["go"]


def _python_bin() -> str:
    venv_py = ROOT / ".venv" / "bin" / "python"
    return str(venv_py) if venv_py.is_file() else sys.executable


def run_cli(args: list[str], *, target: str = "go", env_extra: dict[str, str] | None = None, timeout: float = 20.0) -> tuple[int, str, str]:
    if target != "go":
        raise ValueError(f"unsupported CLI target {target!r}; local CLI is pure Go")
    env = dict(os.environ)
    if env_extra:
        env.update(env_extra)
    cmd = [str(_ensure_go_bin("ownline")), *args]
    res = subprocess.run(cmd, cwd=str(ROOT), env=env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=timeout, check=False)
    return res.returncode, res.stdout, res.stderr


def _free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


class ControlPlaneProcess:
    """Starts Go ownlined as an isolated external process."""

    def __init__(self, target: str, data_dir: Path, startup_timeout: float = 10.0) -> None:
        self.target = target
        self.data_dir = Path(data_dir)
        self.startup_timeout = startup_timeout
        self.port = _free_port()
        self._proc: subprocess.Popen | None = None

    def __enter__(self) -> tuple[str, int]:
        if self.target != "go":
            raise ValueError(f"unsupported control-plane target {self.target!r}; control plane is pure Go since W3")
        self.data_dir.mkdir(parents=True, exist_ok=True)
        env = dict(os.environ, LADDER_DATA=str(self.data_dir))
        cmd = [str(_ensure_go_bin("ownlined")), "--listen", f"127.0.0.1:{self.port}", "--data-dir", str(self.data_dir), "--web-dir", str(self.data_dir / "_web"), "--no-scheduler"]
        self._proc = subprocess.Popen(cmd, cwd=str(ROOT), env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        deadline = time.monotonic() + self.startup_timeout
        while time.monotonic() < deadline:
            if self._proc.poll() is not None:
                out, err = self._proc.communicate(timeout=2)
                rc = self._proc.returncode
                self.__exit__(None, None, None)
                raise RuntimeError(f"{self.target} server exited early ({rc}): {err or out}")
            try:
                conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=1.0)
                conn.request("GET", "/ping")
                resp = conn.getresponse()
                resp.read()
                conn.close()
                if resp.status == 204:
                    return "127.0.0.1", self.port
            except OSError:
                time.sleep(0.05)
        self.__exit__(None, None, None)
        raise TimeoutError(f"timed out waiting for {self.target} control plane on port {self.port}")

    def __exit__(self, exc_type, exc, tb) -> None:
        if self._proc is not None:
            if self._proc.poll() is None:
                self._proc.terminate()
                try:
                    self._proc.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    self._proc.kill()
                    self._proc.wait(timeout=2)
            for stream in (self._proc.stdout, self._proc.stderr):
                if stream is not None and not stream.closed:
                    try:
                        stream.close()
                    except OSError:
                        pass
        self._proc = None


class LocalSetupProcess:
    """Starts Go ownline serve for black-box local-setup HTTP contract testing."""

    def __init__(self, target: str, state_file: Path, diag_log: Path, startup_timeout: float = 10.0) -> None:
        self.target = target
        self.state_file = Path(state_file)
        self.diag_log = Path(diag_log)
        self.startup_timeout = startup_timeout
        self._proc: subprocess.Popen | None = None

    def __enter__(self) -> dict:
        import json
        env = dict(os.environ, OWNLINE_LOCAL_STATE=str(self.state_file), OWNLINE_DIAG_LOG=str(self.diag_log), OWNLINE_HEADLESS="1", OWNLINE_SKIP_SKILL_AUTOSETUP="1")
        if self.target != "go":
            raise ValueError(f"unsupported local_setup target {self.target!r}; local setup is pure Go since M2")
        cmd = [str(_ensure_go_bin("ownline")), "serve", "--force-new", "--port", "0", "--state-file", str(self.state_file), "--diag-log", str(self.diag_log)]
        self._proc = subprocess.Popen(cmd, cwd=str(ROOT), env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        deadline = time.monotonic() + self.startup_timeout
        while time.monotonic() < deadline:
            if self._proc.poll() is not None:
                out, err = self._proc.communicate(timeout=2)
                rc = self._proc.returncode
                self.__exit__(None, None, None)
                raise RuntimeError(f"{self.target} local_setup exited early ({rc}): {err or out}")
            if self.state_file.is_file():
                try:
                    info = json.loads(self.state_file.read_text(encoding="utf-8"))
                    if isinstance(info, dict) and info.get("origin") and info.get("token"):
                        return info
                except ValueError:
                    pass
            time.sleep(0.05)
        self.__exit__(None, None, None)
        raise TimeoutError(f"timed out waiting for {self.target} local_setup state file")

    def wait_exit(self, timeout: float = 5.0) -> int:
        if self._proc is None:
            return 0
        return self._proc.wait(timeout=timeout)

    def __exit__(self, exc_type, exc, tb) -> None:
        if self._proc is not None:
            if self._proc.poll() is None:
                self._proc.terminate()
                try:
                    self._proc.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    self._proc.kill()
                    self._proc.wait(timeout=2)
            for stream in (self._proc.stdout, self._proc.stderr):
                if stream is not None and not stream.closed:
                    try:
                        stream.close()
                    except OSError:
                        pass
        self._proc = None
