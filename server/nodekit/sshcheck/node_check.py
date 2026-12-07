"""Read-only SSH inspection for adding a node to an existing management server."""
import json, re, sys
from .problem import Problem
from .transport import SSH, credentials, normalize

NODE_PROBE = r'''
import json, os, platform, subprocess
from pathlib import Path
os_info = {}
try:
 for l in Path('/etc/os-release').read_text().splitlines():
  if '=' in l: k, v = l.split('=', 1); os_info[k] = v.strip('"')
except OSError: pass
paths = ('/opt/sing-box', '/opt/sing-box/sing-box', '/opt/sing-box/config.json', '/etc/systemd/system/sing-box.service', '/lib/systemd/system/sing-box.service', '/usr/lib/systemd/system/sing-box.service')
try: mid = Path('/etc/machine-id').read_text().strip()
except OSError: mid = ''
try:
 p = subprocess.run(['systemctl', 'is-active', 'sing-box'], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True, timeout=5)
 svc = p.stdout.strip() if p.returncode in (0, 3, 4) else 'unknown'
except (OSError, subprocess.SubprocessError): svc = 'unknown'
is_root, sudo_ok = os.geteuid() == 0, False
if not is_root:
 try: sudo_ok = subprocess.run(['sudo', '-n', 'true'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=5).returncode == 0
 except (OSError, subprocess.SubprocessError): pass
print(json.dumps({'os': os_info.get('ID', ''), 'version': os_info.get('VERSION_ID', ''), 'architecture': platform.machine(), 'root': is_root, 'sudo_nopasswd': sudo_ok, 'systemd': Path('/run/systemd/system').exists(), 'existing_singbox': any(Path(p).exists() for p in paths), 'machine_id': mid, 'singbox_service': svc}))
'''


def _probe_once(target, secret):
    ssh = SSH(target, secret)
    try:
        info = ssh.python(NODE_PROBE, timeout=20)
        if (not isinstance(info, dict) or any(type(info.get(k)) is not bool for k in ("root", "systemd", "existing_singbox"))
                or ("sudo_nopasswd" in info and type(info["sudo_nopasswd"]) is not bool)):
            raise ValueError("invalid probe state")
        sudo_nopasswd = bool(info.get("sudo_nopasswd", False))
        can_elevate = info["root"] or sudo_nopasswd
        for key in ("os", "version", "architecture", "singbox_service", "machine_id"):
            if not isinstance(info.get(key), str) or not re.fullmatch(r"[A-Za-z0-9._-]{0,64}", info[key]):
                raise ValueError("invalid probe value")
        svc = info["singbox_service"] if info["singbox_service"] in ("active", "inactive", "failed", "unknown", "activating", "deactivating") else "unknown"
        existing = info["existing_singbox"] or svc in ("active", "failed", "activating", "deactivating")
        try:
            ver = tuple(int(p) for p in info["version"].split("."))
        except ValueError:
            ver = ()
        supported = (info["os"] == "ubuntu" and ver >= (22, 4)) or (info["os"] == "debian" and ver >= (12,))
        ready = (supported and info["architecture"] in ("x86_64", "aarch64", "arm64") and can_elevate
                 and info["systemd"] and not existing and svc == "inactive" and bool(re.fullmatch(r"[a-f0-9]{32}", info["machine_id"])))
        msg = "只读检查完成；尚未安装。" if can_elevate else "当前账号没有 root 或免密 sudo 权限；请改用 root，或使用云商默认带免密权限的账号（如 ubuntu）。"
        return {
            "target": target["host"], "address": target["address"], "ssh_port": target["ssh_port"], "username": target["username"],
            "fingerprint": ssh.fingerprint, "host_key_type": ssh.host_key.get_name(), "host_key": ssh.host_key.get_base64(),
            "machine_id": info["machine_id"], "os": info["os"], "version": info["version"], "architecture": info["architecture"],
            "root": info["root"], "sudo_nopasswd": sudo_nopasswd, "privileged": can_elevate, "systemd": info["systemd"],
            "existing_singbox": existing, "singbox_service": svc, "ready_for_install": bool(ready), "message": msg,
        }
    except (KeyError, TypeError, ValueError):
        raise Problem("REMOTE_RESPONSE_INVALID", "服务器返回的检查结果无效。") from None
    finally:
        ssh.close()


def check(body, allowed_targets=()):
    target, secret = normalize(body, allowed_targets), credentials(body)
    auto_user = bool(body.get("auto_user")) and target["username"] == "root"
    first_problem = first_result = None
    try:
        first_result = _probe_once(target, secret)
        if not auto_user or first_result.get("privileged"):
            return first_result
    except Problem as exc:
        if not auto_user or exc.code not in ("SSH_AUTH_FAILED", "REMOTE_CHECK_FAILED", "REMOTE_RESPONSE_INVALID"):
            raise
        first_problem = exc
    pinned_fp = (first_result and first_result.get("fingerprint")) or target["fingerprint"]
    for alt_user in ("ubuntu", "debian"):
        try:
            alt_res = _probe_once(dict(target, username=alt_user, fingerprint=pinned_fp), secret)
            if alt_res.get("privileged"):
                return alt_res
        except Problem as alt_exc:
            if alt_exc.code in ("HOST_KEY_CONFIRMATION", "HOST_KEY_CHANGED"):
                raise
    if first_problem is not None:
        raise first_problem
    return first_result


def main():
    try:
        body = json.load(sys.stdin)
        if not isinstance(body, dict):
            raise Problem("INVALID_BODY", "请求内容必须是对象。")
        result = {"ok": True, "result": check(body)}
    except Problem as exc:
        result = {"ok": False, "code": exc.code, "message": exc.message}
        if exc.code == "HOST_KEY_CONFIRMATION" and isinstance(exc.detail, dict):
            result["fingerprint"] = exc.detail.get("fingerprint", "")
    except Exception:
        result = {"ok": False, "code": "CHECK_FAILED", "message": "连接检查未完成，请检查后重试。"}
    print(json.dumps(result, ensure_ascii=False))


if __name__ == "__main__":
    main()
