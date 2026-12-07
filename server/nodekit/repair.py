"""节点远程操作与安全真自愈模块。"""
from __future__ import annotations

import base64, shlex, subprocess, time
from typing import Any, Callable, Dict, List, Optional
from . import provenance as prov_mod, verify as verify_mod

CTL_KEY, KNOWN_HOSTS, BIN = "/root/.ssh/node_ctl", "/opt/sing-box/known_hosts", "/opt/sing-box/sing-box"
_HEADER_PREFIXES = ("State ", "State\t", "Netid ", "Netid\t", "Proto ", "Proto\t")


def execute_remote(node: Dict[str, Any], cmd_str: str, runner: Callable = subprocess.run, timeout: int = 30):
    if prov_mod.is_windows(node):
        raise RuntimeError("Windows 受控分支已冻结，拒绝执行远程命令")
    host = node.get("host", "")
    if node.get("local") is True or host in ("127.0.0.1", "localhost", "198.51.100.12"):
        return runner(["bash", "-c", cmd_str], capture_output=True, text=True, timeout=timeout)
    user = node.get("ssh_user") or "root"
    base = verify_mod.ssh_cmd(user, host, timeout=timeout, port=node.get("ssh_port") or 22)
    b64 = base64.b64encode(cmd_str.encode("utf-8")).decode("ascii")
    return runner(base + [f"echo {b64} | base64 -d | {'bash' if user == 'root' else 'sudo -n bash'}"], capture_output=True, text=True, timeout=timeout)


def _res(name: str, before: str, detail: str, steps: List[str], *, ok: bool = False, after: Optional[str] = None) -> Dict[str, Any]:
    return {"name": name, "before": before, "after": after or before, "ok": ok, "requires_manual": not ok, "detail": detail, "steps": steps}


def _check_port(node: Dict[str, Any], exec_fn: Callable, steps: List[str]) -> Optional[str]:
    port = int(node.get("port") or 443)
    try:
        out = getattr(exec_fn(node, f"ss -lptn -H 'sport = :{port}' 2>/dev/null || netstat -tulpn 2>/dev/null | grep ':{port} ' || true", timeout=10), "stdout", "") or ""
        lines = [ln.strip() for ln in out.splitlines() if ln.strip() and not ln.lstrip().startswith(_HEADER_PREFIXES)]
        if not lines:
            steps.append(f"端口诊断: 端口 :{port} 处于空闲状态")
        elif all("sing-box" in ln for ln in lines):
            steps.append(f"端口诊断: 端口 :{port} 由现有 sing-box 进程持有")
        else:
            steps.append(f"端口冲突: 端口 :{port} 被其他外部进程占用")
            return f"端口 :{port} 被非 sing-box 进程占用，为防止影响系统其他业务，已安全终止自愈"
    except Exception as e:
        steps.append(f"端口检测异常: {e}")
    return None


def _check_syntax_or_rollback(node: Dict[str, Any], exec_fn: Callable, master_secret, snapshot, steps: List[str]):
    cfg = prov_mod.config_path(node)
    cmd = f"if [ ! -x {shlex.quote(BIN)} ]; then echo NO_BIN; elif [ ! -f {shlex.quote(cfg)} ]; then echo NO_CFG; elif ! {shlex.quote(BIN)} check -c {shlex.quote(cfg)}; then echo SYNTAX_ERR; else echo SYNTAX_OK; fi"
    try:
        chk = exec_fn(node, cmd, timeout=12)
        out = (getattr(chk, "stdout", "") or "").strip()
        if getattr(chk, "returncode", -1) == 0 and "SYNTAX_OK" in out:
            steps.append("配置检查通过: sing-box 配置语法校验无误")
            return snapshot
        if "SYNTAX_ERR" in out:
            from . import remote_config
            if remote_config.rollback_config(node, master_secret=master_secret, execute_remote_fn=exec_fn):
                ok, _, new_snap = prov_mod.verify_target(node, exec_fn, master_secret)
                if ok:
                    steps.append("已从签名验证通过的配置和存证备份成对恢复")
                    return new_snap
    except Exception:
        pass
    return None


def repair_node(node: Dict[str, Any], runner: Callable = subprocess.run, verifier: Callable = verify_mod.run, sleep_fn: Callable = time.sleep, master_secret: Optional[str | bytes] = None, execute_remote_fn: Optional[Callable] = None) -> Dict[str, Any]:
    name, before, steps = node.get("name", "unknown"), node.get("health", "unknown"), []
    if node.get("source") == "external":
        return _res(name, before, "外部节点没有 SSH 控制权限，无法自愈修复", ["检查权限：外部节点无控制权限，跳过"])
    if node.get("source") == "reverse_join":
        return _res(name, before, "免密反向接入节点未向主控授权 SSH 控制权，请在目标机人工检查，未执行停止或重启。", ["检查权限：免密反向接入节点仅支持观测与订阅，跳过远程自愈"])
    if prov_mod.is_windows(node):
        return _res(name, before, "Windows 受控分支已冻结，请在服务器上人工检查，未执行停止或重启。", ["目标系统识别: Windows Server（受控分支已冻结，未执行远程命令）"])

    exec_fn = execute_remote_fn or (lambda n, cmd, **kw: execute_remote(n, cmd, runner=runner, **kw))
    verified, prov_reason, snapshot = prov_mod.verify_target(node, exec_fn, master_secret)
    steps.append("目标系统识别: Linux")
    if not verified:
        steps.append(f"独占存证核验失败: {prov_reason}")
        return _res(name, before, "无法确认服务由本项目独占；请在服务器上人工检查，未执行停止或重启。", steps)

    steps.append("独占存证校验通过: 签名有效，确认为本项目纳管的 sing-box 独占服务")
    if conflict := _check_port(node, exec_fn, steps):
        return _res(name, before, conflict, steps)
    if (snapshot := _check_syntax_or_rollback(node, exec_fn, master_secret, snapshot, steps)) is None:
        return _res(name, before, "无法确认配置及签名备份有效，未盲目执行重启", steps)

    steps.append("执行安全重启: 下发系统守护进程复活指令")
    try:
        if getattr(exec_fn(node, prov_mod.guarded_script(node, snapshot, "systemctl daemon-reload && systemctl restart sing-box && systemctl is-active sing-box"), timeout=20), "returncode", -1) != 0:
            steps.append("服务重启返回非零状态码")
            return _res(name, before, "sing-box 服务重启失败，请检查系统守护日志", steps)
        steps.append("服务重启成功: 守护进程处于 active 运行状态")
    except Exception as e:
        return _res(name, before, f"执行重启命令时通信异常: {e}", steps)

    sleep_fn(2)
    try:
        vr = verifier(node)
        h = vr.get("health") if isinstance(vr, dict) else "unknown"
        if h == "ok" or (isinstance(vr, dict) and vr.get("ok") is True and h in ("ok", "unknown", None, "")):
            steps.append(f"真实健康探测通过: 节点连通就绪，落地出口 IP 为 {(vr.get('exit_ip') if isinstance(vr, dict) else None) or node.get('host')}")
            return _res(name, before, "自愈成功：独占签名验证通过，sing-box 服务已安全重启并恢复就绪", steps, ok=True, after="ok")
        err = (vr.get("detail") or vr.get("error") if isinstance(vr, dict) else "") or "健康状态未达标"
        steps.append(f"真实健康探测未达标: {err}")
        return _res(name, before, f"服务已重启，但节点健康探测未通过: {err}", steps, after=h if h and h != "unknown" else before)
    except Exception as e:
        steps.append(f"探活校验异常: {e}")
        return _res(name, before, f"服务已重启，但在后续探活阶段发生异常: {e}", steps)
