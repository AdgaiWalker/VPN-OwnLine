"""Checked-target capabilities and bounded in-memory installation input."""
import base64, hashlib, http.client, ipaddress, os, re, secrets, socket, ssl, subprocess, tarfile, threading, time
from pathlib import Path
try: import fcntl
except ImportError: fcntl = None

class InstallError(ValueError):
    def __init__(self, message="", *, code=None):
        super().__init__(message); self.code = code

class CheckedTargets:
    def __init__(self, ttl=600, limit=32, clock=time.monotonic):
        self.ttl, self.limit, self.clock = ttl, limit, clock
        self._items, self._lock, self._timer = {}, threading.Lock(), None

    def _schedule(self):
        if self.clock is not time.monotonic or self._timer is not None or not self._items: return
        self._timer = threading.Timer(max(0.01, min(v[0] for v in self._items.values()) - self.clock()), self._purge)
        self._timer.daemon = True; self._timer.start()

    def _purge(self):
        with self._lock: self._timer = None; self._expire(); self._schedule()

    def _expire(self):
        now = self.clock()
        for k in [k for k, v in self._items.items() if v[0] <= now]: del self._items[k]

    @staticmethod
    def identity(result):
        if result.get("ready_for_install") is not True: raise InstallError("服务器未满足安全安装条件，请重新检查")
        addr = ipaddress.ip_address(result["address"])
        if not addr.is_global: raise InstallError("安装目标必须为公网地址")
        fp = "SHA256:" + base64.b64encode(hashlib.sha256(base64.b64decode(result["host_key"], validate=True)).digest()).decode().rstrip("=")
        if fp != result["fingerprint"] or not re.fullmatch(r"[a-f0-9]{32}", result["machine_id"]): raise InstallError("检查结果缺少可信服务器身份")
        if not re.fullmatch(r"(?:ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp(?:256|384|521))", result["host_key_type"]): raise InstallError("服务器 SSH 密钥类型无效")
        return (str(addr), result["fingerprint"], result["machine_id"], result["host_key_type"], result["host_key"])

    def remember(self, login, result):
        try:
            ident = self.identity(result)
            req = {k: login.get(k, "") for k in ("host", "username", "ssh_port", "password", "private_key", "passphrase")}
            req.update(host=ident[0], fingerprint=ident[1], username=result.get("username") or login.get("username") or "root", ssh_port=int(result.get("ssh_port") or login.get("ssh_port") or 22))
            token = secrets.token_hex(32)
            with self._lock:
                self._expire()
                if len(self._items) >= self.limit: raise InstallError("待安装检查过多，请稍后重试")
                self._items[token] = (self.clock() + self.ttl, req, ident); self._schedule()
            return token
        except (KeyError, TypeError, ValueError) as exc:
            if isinstance(exc, InstallError): raise
            raise InstallError("检查结果缺少可信服务器身份") from None

    def take(self, token):
        with self._lock:
            self._expire(); rec = self._items.pop(token, None)
            if not self._items and self._timer is not None: self._timer.cancel(); self._timer = None
        if rec is None: raise InstallError("连接检查已过期或已使用，请重新检查")
        return {"login": rec[1], "identity": rec[2]}

    @staticmethod
    def recheck(checked, checker):
        resp = checker(checked["login"])
        try: cur = CheckedTargets.identity(resp["result"]) if resp.get("ok") else None
        except (KeyError, TypeError, ValueError): cur = None
        if cur != checked["identity"]: raise InstallError("服务器身份或安装条件已变化，未执行安装，请重新检查")
        return resp["result"]

class PinnedHTTPS(http.client.HTTPSConnection):
    def __init__(self, hostname, address, port=8443):
        super().__init__(hostname, port, timeout=10, context=ssl.create_default_context()); self.address = address

    def connect(self):
        sock = socket.create_connection((self.address, self.port), self.timeout)
        try: self.sock = self._context.wrap_socket(sock, server_hostname=self.host)
        except BaseException: sock.close(); raise

def pin_known_host(checked, filename, runner=subprocess.run):
    if fcntl is None: raise InstallError("当前平台不支持 POSIX known_hosts 文件锁")
    path = Path(filename); path.parent.mkdir(parents=True, exist_ok=True)
    address, _, _, kind, key = checked["identity"]
    port = int(checked["login"]["ssh_port"])
    label = address if port == 22 else f"[{address}]:{port}"
    lock_fd = os.open(str(path) + ".lock", os.O_CREAT | os.O_RDWR, 0o600)
    try:
        fcntl.flock(lock_fd, fcntl.LOCK_EX)
        if path.is_symlink(): raise InstallError("管理 SSH 指纹文件无效")
        existing = []
        if path.exists():
            res = runner(["ssh-keygen", "-F", label, "-f", str(path)], capture_output=True, text=True, timeout=5)
            if res.returncode not in (0, 1): raise InstallError("无法核对已有管理 SSH 指纹")
            existing = [ln.split() for ln in res.stdout.splitlines() if ln and not ln.startswith("#")]
        if existing:
            if any(len(f) != 3 or f[1:] != [kind, key] for f in existing): raise InstallError("服务器指纹与管理记录不同，未安装，请人工核对")
            return
        with os.fdopen(os.open(path, os.O_WRONLY | os.O_APPEND | os.O_CREAT | getattr(os, "O_NOFOLLOW", 0), 0o600), "a") as out:
            out.write(f"\n{label} {kind} {key}\n"); out.flush(); os.fsync(out.fileno())
    finally: fcntl.flock(lock_fd, fcntl.LOCK_UN); os.close(lock_fd)

def _verify_delivery(candidate, address, password, connection_factory):
    domain, token = address.replace(".", "-") + ".sslip.io", candidate.get("sub_token")
    if candidate.get("domain") != domain or not token: raise InstallError("独立后台交付信息无效")
    if not re.fullmatch(r"[a-f0-9]{64}", token): raise InstallError("独立后台订阅凭据无效")
    auth = "Basic " + base64.b64encode(("admin:" + password).encode()).decode()
    for path, headers, expected in (("/change-password", {}, 401), ("/change-password", {"Authorization": auth}, 200), ("/s/" + token, {}, 200)):
        conn = connection_factory(domain, address)
        try:
            conn.request("GET", path, headers=headers); resp = conn.getresponse()
            if resp.status != expected: raise InstallError("独立后台登录或订阅验收未通过")
            if path.startswith("/s/") and not resp.read(1000000): raise InstallError("独立后台订阅为空")
        finally: conn.close()
    base = f"https://{domain}:8443"
    return {"kind": "standalone", "dashboard_url": base + "/", "username": "admin", "temp_password": password, "sub_token": token, "direct_sub_url": base + "/s/" + token}

def verify_delivery(candidate, address, password, connection_factory=PinnedHTTPS, *, attempts=10, pause=2, sleep=time.sleep):
    last_kind = "other"
    for attempt in range(attempts):
        try: return _verify_delivery(candidate, address, password, connection_factory)
        except ssl.SSLError: last_kind = "tls"
        except (OSError, http.client.HTTPException): last_kind = "net"
        except InstallError:
            if attempt + 1 == attempts: raise
            last_kind = "other"
        if attempt + 1 == attempts:
            if last_kind == "tls": raise InstallError("独立后台 HTTPS 证书尚未签发，请确认云安全组已放行 80/TCP 与 8443/TCP 端口", code="DELIVERY_TLS_CERT") from None
            if last_kind == "net": raise InstallError("独立后台管理端口暂不可达，请确认云安全组已放行 8443/TCP 与 80/TCP 端口", code="DELIVERY_UNREACHABLE") from None
            raise InstallError("独立后台 TLS、登录或订阅验收未通过，请核对管理入口") from None
        sleep(pause)
    raise InstallError("独立后台验收未通过")

def emit_bundle(server_directory, output):
    server = Path(server_directory)
    project, web = (server.parent, server.parent / "web") if (server.parent / "server/admin.py").is_file() else (server, server)
    cands = [(p, "server/" + p.name) for pat in ("*.py", "*.sh") for p in server.glob(pat)]
    for d, pref in ((server / "nodekit", "server/nodekit"), (server / "providers", "server/providers"), (project / "deploy", "deploy"), (project / "scripts", "scripts"), (web / "assets", "web/assets")):
        cands += [(p, pref + "/" + p.relative_to(d).as_posix()) for p in (d.rglob("*") if d.exists() else ()) if "__pycache__" not in p.parts and p.suffix != ".pyc" and p.is_file()]
    cands += [(web / n, "web/" + n) for n in ("index.html", "change-password.html", "backup-crypto.js", "icon.png", "qr-sub.png") if (web / n).is_file()]
    cands.append((project / "requirements.lock", "requirements.lock"))
    if not {"server/admin.py", "server/bootstrap_target.py", "deploy/install.sh", "deploy/upgrade.sh", "requirements.lock"}.issubset({n for _, n in cands}):
        raise InstallError("当前安装缺少完整后台发布资源，请先更新主控")
    with tarfile.open(fileobj=output, mode="w|gz") as arc:
        for path, name in sorted(cands, key=lambda item: item[1]):
            if path.is_symlink() or not path.is_file(): raise InstallError("发布资源不完整或包含符号链接")
            arc.add(path, arcname=name, recursive=False)

if __name__ == "__main__":
    import sys
    if len(sys.argv) != 3 or sys.argv[1] != "bundle": raise SystemExit("usage: installations.py bundle SERVER_DIRECTORY")
    emit_bundle(sys.argv[2], sys.stdout.buffer)
