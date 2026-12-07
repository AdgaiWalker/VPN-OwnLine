"""Direct, pinned SSH installation from a local source checkout."""
import io, secrets, shlex
import bcrypt
from .installations import InstallError, emit_bundle, verify_delivery
from .local_setup_progress import StageReader
from .sshcheck.transport import SSH, credentials, normalize

VERIFY = (
    "import json,sys,subprocess;sys.path.insert(0,'/opt/web');from nodekit import verify;from pathlib import Path;"
    "services=all(subprocess.run(['systemctl','is-active','--quiet',s]).returncode==0 for s in ('admin','caddy','sing-box'));"
    "nodes=json.loads(Path('/opt/web-data/nodes.json').read_text());results=[verify.run(n) for n in nodes if n.get('local') is True];"
    "print(json.dumps({'ok':services and len(results)>=2 and all(r.get('health')=='ok' for r in results)}))"
)
_GUARD = (
    "set -eu\nfor p in /opt/web /opt/web-data /opt/sing-box /etc/caddy/Caddyfile /var/lib/ownline-installer; do [ ! -e \"$p\" ] && [ ! -L \"$p\" ] || exit 3; done\n"
    "for s in caddy sing-box admin; do for d in /etc/systemd/system /lib/systemd/system /usr/lib/systemd/system; do [ ! -e \"$d/$s.service\" ] && [ ! -L \"$d/$s.service\" ] || exit 3; done; systemctl is-active --quiet \"$s\" && exit 3; done\n"
)


def _wrap_sudo(command, use_sudo):
    return ("sudo -n bash -c " + shlex.quote(command)) if use_sudo else command


def install(checked, source, on_progress=None):
    login, identity = checked["login"], checked["identity"]
    use_sudo, report = (login.get("username") or "root") != "root", on_progress or (lambda stage: None)
    report("connect")
    ssh = SSH(normalize(login), credentials(login))
    jid, password, token = secrets.token_hex(16), secrets.token_urlsafe(24), secrets.token_hex(32)
    directory, domain = "/tmp/ownline-local-" + jid, identity[0].replace(".", "-") + ".sslip.io"
    try:
        if ssh.run(_wrap_sudo(f"set -eu\ntest \"$(cat /etc/machine-id)\" = '{identity[2]}'\nmkdir /run/ownline-local-install.lock\n", use_sudo))[0]:
            raise InstallError("目标身份变化或已有安装任务，未安装")
        result = None
        try:
            report("upload")
            stream = io.BytesIO()
            emit_bundle(source / "server", stream)
            if ssh.run(f"umask 077; mkdir '{directory}' && tar xzf - -C '{directory}'", stream.getvalue(), timeout=120)[0]:
                raise InstallError("源码传输未完成")
            payload = "\n".join((jid, token, bcrypt.hashpw(password.encode(), bcrypt.gensalt()).decode(), domain, identity[0])) + "\n"
            report("preflight")
            if ssh.run(_wrap_sudo(f"{_GUARD}bash '{directory}/deploy/install.sh' --setup-stdin", use_sudo), payload.encode(), timeout=1800, on_stdout=StageReader(report))[0]:
                raise InstallError("目标安装未完成，请检查原服务器状态")
            report("server_verify")
            if (ssh.python(VERIFY, timeout=180, sudo=True) if use_sudo else ssh.python(VERIFY, timeout=180)).get("ok") is not True:
                raise InstallError("服务端代理验收未通过")
            report("delivery_verify")
            result = {"verified": True, "delivery": verify_delivery({"domain": domain, "sub_token": token}, identity[0], password)}
        finally:
            if result is not None:
                report("cleanup")
            try:
                pfx = "sudo -n " if use_sudo else ""
                if ssh.run(f"{pfx}rm -rf '{directory}'; {pfx}rmdir /run/ownline-local-install.lock", timeout=20)[0]:
                    raise InstallError("临时安装文件清理未完成")
            except Exception:
                if result is not None:
                    raise
        return result
    finally:
        ssh.close()
