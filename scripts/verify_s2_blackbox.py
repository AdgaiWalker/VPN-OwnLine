#!/usr/bin/env python3
"""Stage S2 black-box verification in isolated ownline-phase4-lab container (--network none)."""
from __future__ import annotations

import argparse, base64, io, json, subprocess, sys, tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

_CONTAINER_SCRIPT = r'''
import base64, fcntl, http.client, http.server, json, os, pty, select, shutil, socket, socketserver, ssl, struct, subprocess, sys, tarfile, tempfile, termios, threading, time, urllib.parse
from pathlib import Path

for d in ("/opt/ownline-repo", "/opt/web", "/opt/web-data", "/opt/sing-box", "/etc/caddy", "/etc/sing-box", "/tmp/s2-caddy-home", "/tmp/s2-site", "/tmp/s2-bin"):
    os.makedirs(d, exist_ok=True)
os.chmod("/opt/web-data", 0o700)
with tarfile.open("/tmp/ownline-s2-src.tgz", "r:gz") as tf:
    tf.extractall("/opt/ownline-repo")

sys.path.insert(0, "/opt/ownline-repo/deploy")
import runtime_manifest  # noqa: E402
runtime_manifest.install_runtime("/opt/ownline-repo", "/opt/web")
if not os.path.exists("/opt/sing-box/sing-box"):
    shutil.copy2("/usr/local/bin/sing-box", "/opt/sing-box/sing-box")
    os.chmod("/opt/sing-box/sing-box", 0o755)

sys.path.insert(0, "/opt/web")
from nodekit import provenance, templates  # noqa: E402

def run_cmd(cmd, *, check=True, timeout=30, input_text=None, env=None):
    return subprocess.run(cmd, input=input_text, capture_output=True, text=True, check=check, timeout=timeout, env=env)

for addr in ("10.201.0.1/32", "10.201.0.10/32", "10.202.0.2/32", "10.203.0.2/32", "10.204.0.2/32", "1.1.1.1/32"):
    subprocess.run(["ip", "addr", "add", addr, "dev", "lo"], capture_output=True, text=True, check=False)
hosts_p = Path("/etc/hosts")
if "camouflage.local" not in hosts_p.read_text():
    hosts_p.write_text(hosts_p.read_text() + "\n10.201.0.10 camouflage.local\n")

Path("/tmp/s2-site/sitecustomize.py").write_text(
    "try:\n from nodekit import verify\n verify.PROBE_URLS = ('http://10.203.0.2:18080/ip',)\n verify.country_of = lambda ip: 'US' if ip else ''\nexcept Exception: pass\n",
    encoding="utf-8",
)

cam_dir = tempfile.mkdtemp(prefix="s2-cam-")
cert_p, key_p = os.path.join(cam_dir, "cert.pem"), os.path.join(cam_dir, "key.pem")
run_cmd(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=camouflage.local", "-keyout", key_p, "-out", cert_p])
cam_lf = open("/tmp/s2-cam.log", "w", encoding="utf-8")
cam_proc = subprocess.Popen(["openssl", "s_server", "-accept", "10.201.0.10:443", "-cert", cert_p, "-key", key_p, "-www", "-quiet"], stdin=subprocess.DEVNULL, stdout=cam_lf, stderr=subprocess.STDOUT)

class EchoHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_GET(self):
        raw = self.client_address[0].encode("ascii")
        self.send_response(200); self.send_header("Content-Type", "text/plain"); self.send_header("Content-Length", str(len(raw))); self.end_headers(); self.wfile.write(raw)

echo_srv = socketserver.ThreadingTCPServer(("10.203.0.2", 18080), EchoHandler)
threading.Thread(target=echo_srv.serve_forever, daemon=True).start()

WS_USER, WS_PASS, TEMP_PWD, NEW_PANEL_PWD, SUB_TOKEN = "wsuser-bb-91", "wspass-bb-secret-99", "temp-blackbox-init-7788", "UserChosenPanel!2026bb", "b2c3d4e5" * 8

class Socks5Proxy:
    def __init__(self): self.tcp_hits, self.lock, self.srv = 0, threading.Lock(), None
    def start(self):
        par = self
        class H(socketserver.BaseRequestHandler):
            def handle(self):
                c = self.request; c.settimeout(6); hdr = c.recv(2)
                if len(hdr) < 2 or hdr[0] != 5 or 2 not in c.recv(hdr[1]): c.sendall(b"\x05\xff"); return
                c.sendall(b"\x05\x02")
                if not c.recv(1) or c.recv(c.recv(1)[0]).decode("utf-8", "replace") != WS_USER or c.recv(c.recv(1)[0]).decode("utf-8", "replace") != WS_PASS:
                    c.sendall(b"\x01\x01"); return
                c.sendall(b"\x01\x00"); req = c.recv(4)
                if len(req) < 4: return
                _, cmd, _, atyp = req
                if atyp == 1: dh = socket.inet_ntoa(c.recv(4))
                elif atyp == 3: dh = c.recv(c.recv(1)[0]).decode("utf-8", "replace")
                else: c.sendall(b"\x05\x08\x00\x01\x00\x00\x00\x00\x00\x00"); return
                dp = struct.unpack("!H", c.recv(2))[0]
                if cmd != 1: c.sendall(b"\x05\x07\x00\x01\x00\x00\x00\x00\x00\x00"); return
                up = socket.socket(socket.AF_INET, socket.SOCK_STREAM); up.settimeout(6); up.bind(("10.204.0.2", 0)); up.connect((dh, dp))
                with par.lock: par.tcp_hits += 1
                c.sendall(b"\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00")
                try:
                    while r := select.select([c, up], [], [], 8)[0]:
                        for s in r:
                            if not (ch := s.recv(16384)): return
                            (up if s is c else c).sendall(ch)
                finally: c.close(); up.close()
        socketserver.ThreadingTCPServer.allow_reuse_address = True
        self.srv = socketserver.ThreadingTCPServer(("10.202.0.2", 11080), H); self.srv.daemon_threads = True
        threading.Thread(target=self.srv.serve_forever, daemon=True).start()

ws_proxy = Socks5Proxy(); ws_proxy.start()

class LocalDohServer:
    def __init__(self, bind_ip="1.1.1.1", port=443):
        self.bind_ip, self.port, self._srv, self.queries = bind_ip, port, None, 0
    @staticmethod
    def _dns_reply(q):
        if len(q) < 16: return b""
        txid, off, labels = struct.unpack("!H", q[:2])[0], 12, []
        while off < len(q) and (ln := q[off]):
            labels.append(q[off + 1 : off + 1 + ln].decode("ascii", "replace")); off += 1 + ln
        qtype = struct.unpack("!H", q[off + 1 : off + 3])[0]
        question = q[12 : off + 5]
        if qtype == 1 and ".".join(labels) == "camouflage.local":
            return struct.pack("!HHHHHH", txid, 0x8180, 1, 1, 0, 0) + question + b"\xc0\x0c\x00\x01\x00\x01\x00\x00\x02\x58\x00\x04" + socket.inet_aton("10.201.0.10")
        return struct.pack("!HHHHHH", txid, 0x8180, 1, 0, 0, 0) + question
    def start(self):
        run_cmd(["openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-keyout", "/tmp/s2-doh.key", "-out", "/tmp/s2-doh.crt", "-days", "1", "-subj", "/CN=1.1.1.1", "-addext", "subjectAltName=IP:1.1.1.1"])
        os.makedirs("/usr/local/share/ca-certificates", exist_ok=True)
        shutil.copy("/tmp/s2-doh.crt", "/usr/local/share/ca-certificates/s2-doh.crt")
        run_cmd(["update-ca-certificates"])
        parent = self
        class H(http.server.BaseHTTPRequestHandler):
            def log_message(self, *a): pass
            def _reply(self, raw):
                parent.queries += 1; resp = parent._dns_reply(raw)
                self.send_response(200 if resp else 400); self.send_header("Content-Type", "application/dns-message"); self.send_header("Content-Length", str(len(resp))); self.end_headers(); self.wfile.write(resp)
            def do_POST(self): self._reply(self.rfile.read(int(self.headers.get("Content-Length") or 0)))
            def do_GET(self):
                b = (urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query).get("dns") or [""])[0]
                self._reply(base64.urlsafe_b64decode(b + "=" * ((4 - len(b) % 4) % 4)) if b else b"")
        class S(socketserver.ThreadingMixIn, http.server.HTTPServer): allow_reuse_address = True; daemon_threads = True
        self._srv = S((self.bind_ip, self.port), H)
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); ctx.load_cert_chain("/tmp/s2-doh.crt", "/tmp/s2-doh.key")
        self._srv.socket = ctx.wrap_socket(self._srv.socket, server_side=True)
        threading.Thread(target=self._srv.serve_forever, daemon=True).start()
    def stop(self):
        if self._srv: self._srv.shutdown(); self._srv.server_close()

doh_srv = LocalDohServer(); doh_srv.start()

shim = Path("/tmp/s2-bin/systemctl")
shim.write_text("""#!/usr/bin/env python3
import os, signal, socket, subprocess, sys, time
from pathlib import Path
act, unit = (sys.argv[1] if len(sys.argv) > 1 else ""), (sys.argv[2] if len(sys.argv) > 2 else "")
def alive(pf):
    try: pid = int(pf.read_text().strip()); os.kill(pid, 0); return pid
    except Exception: return None
if unit.startswith("caddy"):
    sys.exit(subprocess.run(["/usr/local/bin/caddy", "reload", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"], env=dict(os.environ, HOME="/tmp/s2-caddy-home"), capture_output=True).returncode if act == "reload" else 0)
if unit.startswith("sing-box"):
    pf = Path("/tmp/s2-sb.pid")
    if act == "is-active": sys.exit(0 if alive(pf) else 3)
    if act in ("stop", "restart", "start"):
        if old := alive(pf):
            try:
                os.kill(old, signal.SIGTERM)
                for _ in range(30): os.kill(old, 0); time.sleep(0.1)
            except OSError: pass
            pf.unlink(missing_ok=True)
        if act == "stop": sys.exit(0)
        lf = open("/tmp/s2-singbox.log", "w", encoding="utf-8")
        proc = subprocess.Popen(["/opt/sing-box/sing-box", "run", "-c", "/opt/sing-box/config.json"], stdin=subprocess.DEVNULL, stdout=lf, stderr=subprocess.STDOUT, close_fds=True, start_new_session=True)
        pf.write_text(str(proc.pid))
        for _ in range(40):
            try:
                with socket.create_connection(("10.201.0.1", 10443), timeout=0.3): sys.exit(0)
            except OSError: time.sleep(0.1)
        sys.exit(1)
sys.exit(0)
""")
shim.chmod(0o755); shutil.copy2(str(shim), "/usr/local/bin/systemctl")

kp = run_cmd(["/opt/sing-box/sing-box", "generate", "reality-keypair"]).stdout
priv1 = [ln.split(":", 1)[1].strip() for ln in kp.splitlines() if ln.startswith("PrivateKey:")][0]
pub1 = [ln.split(":", 1)[1].strip() for ln in kp.splitlines() if ln.startswith("PublicKey:")][0]
uuid1 = "11111111-1111-4111-8111-111111111111"
Path("/opt/sing-box/config.json").write_text(json.dumps(templates.exit_config(port=10443, uuid=uuid1, sni="camouflage.local", private_key=priv1, sid="abcd1234"), indent=2), encoding="utf-8")
ms = provenance.load_master_secret(data_dir="/opt/web-data", create=True)
Path(provenance.PROVENANCE_PATH_LINUX).write_text(json.dumps(provenance.sign_provenance("sv-blackbox-1", provenance.compute_config_sha256(Path("/opt/sing-box/config.json").read_bytes()), ms), indent=2), encoding="utf-8")
Path(provenance.PROVENANCE_PATH_LINUX).chmod(0o600)
run_cmd(["systemctl", "start", "sing-box"])

Path("/opt/web-data/nodes.json").write_text(json.dumps([{"name": "美西黑盒节点", "type": "vless", "role": "exit", "host": "10.201.0.1", "port": 10443, "uuid": uuid1, "pbk": pub1, "sid": "abcd1234", "sni": "camouflage.local", "source": "builtin", "local": True, "provenance_id": "sv-blackbox-1", "health": "ok"}], ensure_ascii=False, indent=2), encoding="utf-8")
Path("/opt/web-data/settings.json").write_text(json.dumps({"sub_token": SUB_TOKEN}), encoding="utf-8")
Path("/opt/web-data/status.json").write_text("{}", encoding="utf-8")
Path("/opt/web-data/.initial-password-required").write_text("1", encoding="utf-8")

caddy_tmpl = Path("/opt/ownline-repo/deploy/install.sh").read_text().split('cat > "$CADDY_STAGED" << CADDYEOF\n', 1)[1].split("\nCADDYEOF", 1)[0]
caddy_env = dict(os.environ, HOME="/tmp/s2-caddy-home", PATH="/tmp/s2-bin:" + os.environ.get("PATH", ""))
pw_hash = run_cmd(["/usr/local/bin/caddy", "hash-password"], input_text=TEMP_PWD + "\n", env=caddy_env).stdout.strip()
Path("/etc/caddy/Caddyfile").write_text(caddy_tmpl.replace("$SETUP_JOB", "s2blackbox").replace("$PASS_HASH", pw_hash).replace("${DOMAIN}", "localhost").replace("$TLS_DIRECTIVE", "tls internal") + "\n", encoding="utf-8")
assert run_cmd(["/usr/local/bin/caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"], env=caddy_env, check=False).returncode == 0

admin_proc = subprocess.Popen(["python3", "/opt/web/admin.py"], env=dict(caddy_env, PYTHONPATH="/tmp/s2-site:/opt/web"), stdout=open("/tmp/s2-admin.log", "w"), stderr=subprocess.STDOUT)
caddy_proc = subprocess.Popen(["/usr/local/bin/caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"], env=caddy_env, stdout=open("/tmp/s2-caddy.log", "w"), stderr=subprocess.STDOUT)

def wait_tcp(host, port, timeout=10):
    dl = time.time() + timeout
    while time.time() < dl:
        try:
            with socket.create_connection((host, port), timeout=0.5): return
        except OSError: time.sleep(0.1)
    raise RuntimeError(f"port {host}:{port} not ready")

daemon_proc = None
try:
    wait_tcp("127.0.0.1", 8099); wait_tcp("127.0.0.1", 8443)
    ssl_ctx = ssl._create_unverified_context()
    pre_status = None
    for _ in range(20):
        try:
            c = http.client.HTTPSConnection("localhost", 8443, context=ssl_ctx, timeout=5)
            c.request("POST", "/api/editnode", body=b'{"name":"test"}', headers={"Host": "localhost:8443", "Origin": "https://localhost:8443", "Content-Type": "application/json", "Authorization": "Basic " + base64.b64encode(f"admin:{TEMP_PWD}".encode()).decode()})
            r = c.getresponse(); r.read(); c.close(); pre_status = r.status; break
        except ssl.SSLError: time.sleep(0.15)
    assert pre_status in (303, 403), f"expected 303/403 before password rotation, got {pre_status}"

    Path("/tmp/s2-daemon.py").write_text(json.dumps({"TEMP_PWD": TEMP_PWD, "SUB_TOKEN": SUB_TOKEN}))
    runner_code = "import json, sys; from pathlib import Path; sys.path.insert(0, '/opt/ownline-repo'); from server import local_setup; cfg = json.loads(Path('/tmp/s2-daemon.py').read_text()); srv = local_setup.create_server(0, session=type('S', (), {'status': lambda self: {'state': 'done', 'delivery': {'kind': 'standalone', 'dashboard_url': 'https://localhost:8443/', 'username': 'admin', 'temp_password': cfg['TEMP_PWD'], 'sub_token': cfg['SUB_TOKEN']}}})(), diag_log='/tmp/s2-local-diag.jsonl'); local_setup._write_state_file('/tmp/s2-local-state.json', srv); srv.serve_forever()"
    daemon_proc = subprocess.Popen(["python3", "-c", runner_code], stdout=open("/tmp/s2-local-daemon.log", "w"), stderr=subprocess.STDOUT)
    for _ in range(50):
        if Path("/tmp/s2-local-state.json").is_file(): break
        time.sleep(0.1)
    assert Path("/tmp/s2-local-state.json").is_file()

    cli_env = dict(os.environ, OWNLINE_LOCAL_STATE="/tmp/s2-local-state.json", OWNLINE_DIAG_LOG="/tmp/s2-local-diag.jsonl", OWNLINE_HEADLESS="1")
    captured = []
    def run_cli(args, tty_secret=None):
        cmd = ["python3", "/opt/ownline-repo/ownline.py", *args]
        if tty_secret is None:
            p = subprocess.run(cmd, env=cli_env, cwd="/opt/ownline-repo", capture_output=True, text=True, timeout=60)
            captured.append((p.stdout, p.stderr)); return p.returncode, p.stdout, p.stderr
        mfd, sfd = pty.openpty()
        p = subprocess.Popen(cmd, env=cli_env, cwd="/opt/ownline-repo", stdin=sfd, stdout=subprocess.PIPE, stderr=sfd, preexec_fn=lambda: (os.setsid(), fcntl.ioctl(sfd, termios.TIOCSCTTY, 0)), text=True)
        os.close(sfd); buf, sent, dl = b"", False, time.time() + 20
        try:
            while time.time() < dl:
                if select.select([mfd], [], [], 0.1)[0]:
                    try: buf += os.read(mfd, 4096)
                    except OSError: pass
                if not sent and (b":" in buf or b"\xff" in buf or len(buf) > 4):
                    os.write(mfd, (tty_secret + "\n").encode()); sent = True
                if p.poll() is not None: break
            if p.poll() is None: p.kill(); raise TimeoutError(f"CLI TTY timeout for {args}")
            out, err = p.communicate(timeout=5)
        finally: os.close(mfd)
        pty_s = buf.decode("utf-8", "replace"); captured.append((out, pty_s + (err or "")))
        return p.returncode, out, pty_s

    rc, out, err = run_cli(["doctor", "--json"]); doc = json.loads(out)
    assert rc in (0, 1) and doc["python_ok"] and doc["daemon_running"] and all(doc["web_bundles"].values()), (out, err)
    rc, out, _ = run_cli(["cap", "list", "--json"]); assert rc == 0
    assert {"panel-password", "residential-isp", "relay-expand", "topology-verify"}.issubset({c["name"] for c in json.loads(out)["capabilities"]})
    rc, out, err = run_cli(["vault", "request", "--slot", "panel_auth", "--hint", "https://localhost:8443/", "--json"], tty_secret=NEW_PANEL_PWD); assert rc == 0, (out, err)
    h_new = json.loads(out)["handle"]
    rc, out, err = run_cli(["vault", "request", "--slot", "webshare_isp", "--json"], tty_secret=f'curl --proxy "socks5://{WS_USER}:{WS_PASS}@10.202.0.2:11080"'); assert rc == 0, (out, err)
    plan_json = json.dumps({"panel": {"insecure_tls": True}, "rotate_initial_password": {"new_panel_handle": h_new}, "residential_isp": {"isp_handle": json.loads(out)["handle"]}, "relay": {"method": "reverse_join", "role": "relay", "name": "北京黑盒中继-01"}, "verify": {"quick": False, "check_subscription": True}}, ensure_ascii=False)

    assert run_cli(["apply", "--plan-json", plan_json, "--dry-run", "--json"])[0] == 0
    assert Path("/opt/web-data/.initial-password-required").exists()
    rc, out, err = run_cli(["apply", "--plan-json", plan_json, "--json"]); assert rc == 0, (out, err)
    applied = json.loads(out); assert applied["ok"] and not Path("/opt/web-data/.initial-password-required").exists() and ws_proxy.tcp_hits >= 1
    steps = {s["capability"]: s["result"] for s in applied["steps"]}
    assert steps["residential-isp"]["exit_ip"] == "10.204.0.2" and steps["relay-expand"]["join_command"].startswith("curl ") and steps["topology-verify"]["drifted_count"] == 0 and steps["topology-verify"]["subscription"]["clash_ok"]

    c2 = http.client.HTTPSConnection("localhost", 8443, context=ssl_ctx, timeout=5)
    c2.request("GET", f"/s/{SUB_TOKEN}/clash", headers={"Host": "localhost:8443"})
    sr = c2.getresponse(); clash_yaml = sr.read().decode("utf-8"); c2.close(); assert sr.status == 200
    with tempfile.TemporaryDirectory() as td:
        shutil.copy("/etc/mihomo/geoip.metadb", os.path.join(td, "geoip.metadb"))
        cf = Path(td) / "sub.yaml"; cf.write_text(clash_yaml, encoding="utf-8")
        assert run_cmd(["/usr/local/bin/mihomo", "-t", "-d", td, "-f", str(cf)], check=False).returncode == 0

    for pwd, expect in ((TEMP_PWD, 401), (NEW_PANEL_PWD, 200)):
        c3 = http.client.HTTPSConnection("localhost", 8443, context=ssl_ctx, timeout=5)
        c3.request("GET", "/api/nodes", headers={"Host": "localhost:8443", "Authorization": "Basic " + base64.b64encode(f"admin:{pwd}".encode()).decode()})
        assert c3.getresponse().status == expect; c3.close()

    for cmd in (["logs", "--limit", "50", "--json"], ["vault", "clear", "--json"], ["stop", "--json"]):
        assert run_cli(cmd)[0] == 0

    corpus = Path("/tmp/s2-local-diag.jsonl").read_text(encoding="utf-8") + "\n" + "\n".join(o + "\n" + e for o, e in captured)
    leaked = [s for s in (TEMP_PWD, NEW_PANEL_PWD, WS_USER, WS_PASS, SUB_TOKEN) if s in corpus or base64.b64encode(s.encode()).decode() in corpus]
    assert not leaked, f"secret canaries leaked: {leaked}"
    print("S2_BLACKBOX_REPORT:" + json.dumps({"ok": True, "initial_gate_enforced_403": True, "password_rotated_caddy_reloaded": True, "isp_socks_tcp_hits": ws_proxy.tcp_hits, "isp_verified_exit_ip": steps["residential-isp"]["exit_ip"], "reconcile_drifted_count": 0, "mihomo_subscription_valid": True, "leaked_secrets": 0}, ensure_ascii=False))
finally:
    subprocess.run(["systemctl", "stop", "sing-box"], check=False, capture_output=True)
    for proc in (daemon_proc, caddy_proc, admin_proc, cam_proc):
        if proc and proc.poll() is None:
            proc.terminate()
            try: proc.wait(timeout=3)
            except subprocess.TimeoutExpired: proc.kill()
    echo_srv.shutdown(); echo_srv.server_close(); doh_srv.stop()
    if ws_proxy.srv: ws_proxy.srv.shutdown(); ws_proxy.srv.server_close()
'''


def _build_bundle() -> bytes:
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        tf.add(ROOT / "ownline.py", arcname="ownline.py")
        tf.add(ROOT / "requirements.lock", arcname="requirements.lock")
        for folder in ("server", "web", "deploy", "scripts", "skills"):
            if (src := ROOT / folder).exists():
                tf.add(src, arcname=folder, filter=lambda ti: None if ("__pycache__" in ti.name or ti.name.endswith(".pyc") or ".ops-private" in ti.name) else ti)
    return buf.getvalue()


def main() -> int:
    p = argparse.ArgumentParser(description="Run Stage S2 isolated Docker black-box verification.")
    p.add_argument("--image", default="ownline-phase4-lab:latest"); p.add_argument("--json", action="store_true")
    args = p.parse_args()
    runner = f"import base64, pathlib\npathlib.Path('/tmp/ownline-s2-src.tgz').write_bytes(base64.b64decode({base64.b64encode(_build_bundle()).decode('ascii')!r}))\n" + _CONTAINER_SCRIPT
    proc = subprocess.run(["docker", "run", "--rm", "--network", "none", "--cap-add", "NET_ADMIN", "-i", args.image, "python3", "-"], input=runner, capture_output=True, text=True, timeout=240)
    if proc.returncode != 0:
        sys.stderr.write(proc.stdout + proc.stderr); return proc.returncode
    marker = "S2_BLACKBOX_REPORT:"
    report = next((json.loads(ln[len(marker):]) for ln in proc.stdout.splitlines() if ln.startswith(marker)), None)
    if report is None:
        sys.stderr.write(proc.stdout + proc.stderr); return 1
    print(json.dumps(report, ensure_ascii=False, indent=2) if args.json else f"OK: S2 Docker black-box verification passed: {json.dumps(report, ensure_ascii=False)}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
