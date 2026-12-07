"""In-memory lifecycle for a single local first-installation session."""
import threading, time
from .installations import CheckedTargets, InstallError
from .local_setup_progress import STAGES
from .sshcheck.problem import Problem

_REASONS = {
    "SSH_TIMEOUT": "服务器响应超时", "SSH_UNAVAILABLE": "SSH 连接不可用",
    "SSH_AUTH_FAILED": "SSH 认证失败", "HOST_KEY_CHANGED": "服务器指纹发生变化",
    "DELIVERY_TLS_CERT": "HTTPS 证书尚未签发，请确认云安全组已放行 80/TCP 与 8443/TCP 端口",
    "DELIVERY_UNREACHABLE": "管理端口暂不可达，请确认云安全组已放行 8443/TCP 与 80/TCP 端口",
}
_STAGE_ORDER = tuple(STAGES)


class LocalSetupSession:
    def __init__(self, checker, installer, clock=time.monotonic):
        self._checker, self._installer, self._clock = checker, installer, clock
        self._targets, self._lock = CheckedTargets(), threading.Lock()
        self._state, self._history, self._finished = {"state": "idle"}, [], None

    def report(self, stage):
        with self._lock:
            if self._state["state"] == "running" and stage in STAGES and (
                not self._history or _STAGE_ORDER.index(stage) > _STAGE_ORDER.index(self._history[-1][0])
            ):
                self._history.append((stage, self._clock()))

    def check(self, login):
        with self._lock:
            if self._state["state"] == "running":
                raise InstallError("安装正在进行，请等待原任务结束")
        result = self._checker(login)
        return {"result": result, "check_token": self._targets.remember(login, result)} if result.get("ready_for_install") else {"result": result}

    def start(self, token):
        with self._lock:
            if self._state["state"] != "idle":
                raise InstallError("已有安装任务，请查看原任务状态")
            checked = self._targets.take(token)
            self._state, self._history = {"state": "running"}, [("recheck", self._clock())]
        try:
            threading.Thread(target=self._run, args=(checked,), daemon=True).start()
        except RuntimeError:
            checked["login"].clear()
            with self._lock:
                self._state, self._finished = {"state": "attention", "error_code": "INSTALL_FAILED", "message": "无法启动安装任务，请重新检查。"}, self._clock()
            raise InstallError("无法启动安装任务，请重新检查") from None

    def _run(self, checked):
        try:
            CheckedTargets.recheck(checked, lambda login: {"ok": True, "result": self._checker(login)})
            result = self._installer(checked, self.report)
            if not isinstance(result, dict) or result.get("verified") is not True:
                raise InstallError("安装结果尚未通过完整验收")
            with self._lock:
                self._state, self._finished = {"state": "done", "delivery": result["delivery"]}, self._clock()
        except Exception as exc:
            raw = getattr(exc, "code", None) if isinstance(exc, (Problem, InstallError)) else None
            code = raw if raw in _REASONS else "INSTALL_FAILED"
            with self._lock:
                self._state = {"state": "attention", "error_code": code,
                               "message": f"在“{STAGES[self._history[-1][0]]}”阶段未完成：{_REASONS.get(code, '执行或验收未通过')}。请检查服务器原任务；不要重复安装。"}
                self._finished = self._clock()
        finally:
            checked["login"].clear()

    def status(self):
        with self._lock:
            result = dict(self._state)
            if self._history:
                now = self._finished if self._finished is not None else self._clock()
                stage, started = self._history[-1]
                result.update(
                    stage=stage, stage_label=STAGES[stage], elapsed_seconds=max(0, int(now - self._history[0][1])),
                    stage_elapsed_seconds=max(0, int(now - started)),
                    stages=[
                        {"code": c, "label": STAGES[c],
                         "elapsed_seconds": max(0, int((self._history[i + 1][1] if i + 1 < len(self._history) else now) - b)),
                         "state": "done" if i + 1 < len(self._history) or result["state"] == "done" else result["state"]}
                        for i, (c, b) in enumerate(self._history)
                    ],
                )
            return result
