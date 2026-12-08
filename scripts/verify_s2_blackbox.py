#!/usr/bin/env python3
"""Stage S2 black-box verification in isolated ownline-phase4-lab container (--network none)."""
from __future__ import annotations

import argparse, base64, io, json, sys, tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
if str(Path(__file__).resolve().parent) not in sys.path: sys.path.insert(0, str(Path(__file__).resolve().parent))
from verify_real_binaries import _LAB_BASE_PY, _run_lab_docker  # noqa: E402

_CONTAINER_SCRIPT = _LAB_BASE_PY + r'''
import fcntl, pty, termios
for d in ("/opt/ownline-repo", "/opt/web", "/opt/web-data", "/opt/sing-box", "/etc/caddy", "/etc/sing-box", "/tmp/s2-caddy-home", "/tmp/s2-site", "/tmp/s2-bin"): os.makedirs(d, exist_ok=True)
os.chmod("/opt/web-data", 0o700)
with tarfile.open("/tmp/ownline-s2-src.tgz", "r:gz") as tf: tf.extractall("/opt/ownline-repo")
sys.path.insert(0, "/opt/ownline-repo/deploy")
import runtime_manifest; runtime_manifest.install_runtime("/opt/ownline-repo", "/opt/web")
if not os.path.exists("/opt/sing-box/sing-box"): shutil.copy2("/usr/local/bin/sing-box", "/opt/sing-box/sing-box"); os.chmod("/opt/sing-box/sing-box", 0o755)
sys.path.insert(0, "/opt/web")
from nodekit import provenance, templates

for addr in ("10.201.0.1/32", "10.201.0.10/32", "10.202.0.2/32", "10.203.0.2/32", "10.204.0.2/32", "1.1.1.1/32"):
    subprocess.run(["ip", "addr", "add", addr, "dev", "lo"], capture_output=True, text=True, check=False)
if "camouflage.local" not in (hp := Path("/etc/hosts")).read_text(): hp.write_text(hp.read_text() + "\n10.201.0.10 camouflage.local\n")
Path("/tmp/s2-site/sitecustomize.py").write_text("try:\n from nodekit import verify\n verify.PROBE_URLS = ('http://10.203.0.2:18080/ip',)\n verify.country_of = lambda ip: 'US' if ip else ''\nexcept Exception: pass\n", encoding="utf-8")

cam_dir = tempfile.mkdtemp(prefix="s2-cam-")
cert_p, key_p = os.path.join(cam_dir, "cert.pem"), os.path.join(cam_dir, "key.pem")
run_cmd(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2", "-subj", "/CN=camouflage.local", "-keyout", key_p, "-out", cert_p])
cam_proc = subprocess.Popen(["openssl", "s_server", "-accept", "10.201.0.10:443", "-cert", cert_p, "-key", key_p, "-www", "-quiet"], stdin=subprocess.DEVNULL, stdout=open("/tmp/s2-cam.log", "w"), stderr=subprocess.STDOUT)

WS_USER, WS_PASS, TEMP_PWD, NEW_PANEL_PWD, SUB_TOKEN = "wsuser-bb-91", "wspass-bb-secret-99", "temp-blackbox-init-7788", "UserChosenPanel!2026bb", "b2c3d4e5" * 8
echo_srv, ws_proxy, doh_srv = _EchoServer(), _MockWebshareProxy(user=WS_USER, password=WS_PASS), _BaseDohServer("1.1.1.1", {"camouflage.local": "10.201.0.10"}, "s2-doh")
echo_srv.start(udp=False); ws_proxy.start(with_http=False); doh_srv.start()
shutil.copy2(str(write_systemctl_shim("/tmp/s2-bin/systemctl", "/tmp/s2-sb.pid", "/opt/sing-box/sing-box", "/tmp/s2-singbox.log", caddy_home="/tmp/s2-caddy-home")), "/usr/local/bin/systemctl")

kv = dict(ln.split(":", 1) for ln in run_cmd(["/opt/sing-box/sing-box", "generate", "reality-keypair"]).stdout.splitlines() if ":" in ln)
priv1, pub1, uuid1 = kv["PrivateKey"].strip(), kv["PublicKey"].strip(), "11111111-1111-4111-8111-111111111111"
Path("/opt/sing-box/config.json").write_text(json.dumps(templates.exit_config(port=10443, uuid=uuid1, sni="camouflage.local", private_key=priv1, sid="abcd1234"), indent=2), encoding="utf-8")
ms = provenance.load_master_secret(data_dir="/opt/web-data", create=True)
Path(provenance.PROVENANCE_PATH_LINUX).write_text(json.dumps(provenance.sign_provenance("sv-blackbox-1", provenance.compute_config_sha256(Path("/opt/sing-box/config.json").read_bytes()), ms), indent=2), encoding="utf-8")
Path(provenance.PROVENANCE_PATH_LINUX).chmod(0o600); run_cmd(["systemctl", "start", "sing-box"])
Path("/opt/web-data/nodes.json").write_text(json.dumps([{"name": "美西黑盒节点", "type": "vless", "role": "exit", "host": "10.201.0.1", "port": 10443, "uuid": uuid1, "pbk": pub1, "sid": "abcd1234", "sni": "camouflage.local", "source": "builtin", "local": True, "provenance_id": "sv-blackbox-1", "health": "ok"}], ensure_ascii=False, indent=2), encoding="utf-8")
Path("/opt/web-data/settings.json").write_text(json.dumps({"sub_token": SUB_TOKEN}), encoding="utf-8")
Path("/opt/web-data/status.json").write_text("{}", encoding="utf-8"); Path("/opt/web-data/.initial-password-required").write_text("1", encoding="utf-8")

caddy_tmpl = Path("/opt/ownline-repo/deploy/install.sh").read_text().split('cat > "$CADDY_STAGED" << CADDYEOF\n', 1)[1].split("\nCADDYEOF", 1)[0]
caddy_env = dict(os.environ, HOME="/tmp/s2-caddy-home", PATH="/tmp/s2-bin:" + os.environ.get("PATH", ""))
pw_hash = run_cmd(["/usr/local/bin/caddy", "hash-password"], input_text=TEMP_PWD + "\n", env=caddy_env).stdout.strip()
Path("/etc/caddy/Caddyfile").write_text(caddy_tmpl.replace("$SETUP_JOB", "s2blackbox").replace("$PASS_HASH", pw_hash).replace("${DOMAIN}", "localhost").replace("$TLS_DIRECTIVE", "tls internal") + "\n", encoding="utf-8")
assert run_cmd(["/usr/local/bin/caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"], env=caddy_env, check=False).returncode == 0
admin_proc = subprocess.Popen(["python3", "/opt/web/admin.py"], env=dict(caddy_env, PYTHONPATH="/tmp/s2-site:/opt/web"), stdout=open("/tmp/s2-admin.log", "w"), stderr=subprocess.STDOUT)
caddy_proc = subprocess.Popen(["/usr/local/bin/caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"], env=caddy_env, stdout=open("/tmp/s2-caddy.log", "w"), stderr=subprocess.STDOUT)

daemon_proc = None
try:
    wait_tcp("127.0.0.1", 8099); wait_tcp("127.0.0.1", 8443); ssl_ctx = ssl._create_unverified_context(); pre_status = None
    for _ in range(20):
        try:
            c = http.client.HTTPSConnection("localhost", 8443, context=ssl_ctx, timeout=5)
            c.request("POST", "/api/editnode", body=b'{"name":"test"}', headers={"Host": "localhost:8443", "Origin": "https://localhost:8443", "Content-Type": "application/json", "Authorization": "Basic " + base64.b64encode(f"admin:{TEMP_PWD}".encode()).decode()})
            r = c.getresponse(); r.read(); c.close(); pre_status = r.status; break
        except ssl.SSLError: time.sleep(0.15)
    assert pre_status in (303, 403), f"expected 303/403 before password rotation, got {pre_status}"
    Path("/tmp/s2-daemon.py").write_text(json.dumps({"TEMP_PWD": TEMP_PWD, "SUB_TOKEN": SUB_TOKEN}))
    daemon_proc = subprocess.Popen(["python3", "-c", "import json, sys; from pathlib import Path; sys.path.insert(0, '/opt/ownline-repo'); from server import local_setup; cfg = json.loads(Path('/tmp/s2-daemon.py').read_text()); srv = local_setup.create_server(0, session=type('S', (), {'status': lambda self: {'state': 'done', 'delivery': {'kind': 'standalone', 'dashboard_url': 'https://localhost:8443/', 'username': 'admin', 'temp_password': cfg['TEMP_PWD'], 'sub_token': cfg['SUB_TOKEN']}}})(), diag_log='/tmp/s2-local-diag.jsonl'); local_setup._write_state_file('/tmp/s2-local-state.json', srv); srv.serve_forever()"], stdout=open("/tmp/s2-local-daemon.log", "w"), stderr=subprocess.STDOUT)
    for _ in range(50):
        if Path("/tmp/s2-local-state.json").is_file(): break
        time.sleep(0.1)
    assert Path("/tmp/s2-local-state.json").is_file()
    cli_env, captured = dict(os.environ, OWNLINE_LOCAL_STATE="/tmp/s2-local-state.json", OWNLINE_DIAG_LOG="/tmp/s2-local-diag.jsonl", OWNLINE_HEADLESS="1"), []
    def run_cli(args, tty_secret=None):
        cmd = ["python3", "/opt/ownline-repo/ownline.py", *args]
        if tty_secret is None:
            p = subprocess.run(cmd, env=cli_env, cwd="/opt/ownline-repo", capture_output=True, text=True, timeout=60); captured.append((p.stdout, p.stderr)); return p.returncode, p.stdout, p.stderr
        mfd, sfd = pty.openpty()
        p = subprocess.Popen(cmd, env=cli_env, cwd="/opt/ownline-repo", stdin=sfd, stdout=subprocess.PIPE, stderr=sfd, preexec_fn=lambda: (os.setsid(), fcntl.ioctl(sfd, termios.TIOCSCTTY, 0)), text=True)
        os.close(sfd); buf, sent, dl = b"", False, time.time() + 20
        try:
            while time.time() < dl:
                if select.select([mfd], [], [], 0.1)[0]:
                    try: buf += os.read(mfd, 4096)
                    except OSError: pass
                if not sent and (b":" in buf or b"\xff" in buf or len(buf) > 4): os.write(mfd, (tty_secret + "\n").encode()); sent = True
                if p.poll() is not None: break
            if p.poll() is None: p.kill(); raise TimeoutError(f"CLI TTY timeout for {args}")
            out, err = p.communicate(timeout=5)
        finally: os.close(mfd)
        pty_s = buf.decode("utf-8", "replace"); captured.append((out, pty_s + (err or ""))); return p.returncode, out, pty_s

    rc, out, err = run_cli(["doctor", "--json"]); doc = json.loads(out); assert rc in (0, 1) and doc["python_ok"] and doc["daemon_running"] and all(doc["web_bundles"].values()), (out, err)
    rc, out, _ = run_cli(["cap", "list", "--json"]); assert rc == 0 and {"panel-password", "residential-isp", "relay-expand", "topology-verify"}.issubset({c["name"] for c in json.loads(out)["capabilities"]})
    rc, out, err = run_cli(["vault", "request", "--slot", "panel_auth", "--hint", "https://localhost:8443/", "--json"], tty_secret=NEW_PANEL_PWD); assert rc == 0, (out, err); h_new = json.loads(out)["handle"]
    rc, out, err = run_cli(["vault", "request", "--slot", "webshare_isp", "--json"], tty_secret=f'curl --proxy "socks5://{WS_USER}:{WS_PASS}@10.202.0.2:11080"'); assert rc == 0, (out, err)
    plan_json = json.dumps({"panel": {"insecure_tls": True}, "rotate_initial_password": {"new_panel_handle": h_new}, "residential_isp": {"isp_handle": json.loads(out)["handle"]}, "relay": {"method": "reverse_join", "role": "relay", "name": "北京黑盒中继-01"}, "verify": {"quick": False, "check_subscription": True}}, ensure_ascii=False)
    assert run_cli(["apply", "--plan-json", plan_json, "--dry-run", "--json"])[0] == 0 and Path("/opt/web-data/.initial-password-required").exists()
    rc, out, err = run_cli(["apply", "--plan-json", plan_json, "--json"]); assert rc == 0, (out, err)
    applied = json.loads(out); assert applied["ok"] and not Path("/opt/web-data/.initial-password-required").exists() and ws_proxy.socks_tcp_count >= 1
    steps = {s["capability"]: s["result"] for s in applied["steps"]}
    assert steps["residential-isp"]["exit_ip"] == "10.204.0.2" and steps["relay-expand"]["join_command"].startswith("curl ") and steps["topology-verify"]["drifted_count"] == 0 and steps["topology-verify"]["subscription"]["clash_ok"]

    c2 = http.client.HTTPSConnection("localhost", 8443, context=ssl_ctx, timeout=5); c2.request("GET", f"/s/{SUB_TOKEN}/clash", headers={"Host": "localhost:8443"})
    sr = c2.getresponse(); clash_yaml = sr.read().decode("utf-8"); c2.close(); assert sr.status == 200
    with tempfile.TemporaryDirectory() as td:
        shutil.copy("/etc/mihomo/geoip.metadb", os.path.join(td, "geoip.metadb")); cf = Path(td) / "sub.yaml"; cf.write_text(clash_yaml, encoding="utf-8")
        assert run_cmd(["/usr/local/bin/mihomo", "-t", "-d", td, "-f", str(cf)], check=False).returncode == 0
    for pwd, expect in ((TEMP_PWD, 401), (NEW_PANEL_PWD, 200)):
        c3 = http.client.HTTPSConnection("localhost", 8443, context=ssl_ctx, timeout=5)
        c3.request("GET", "/api/nodes", headers={"Host": "localhost:8443", "Authorization": "Basic " + base64.b64encode(f"admin:{pwd}".encode()).decode()})
        assert c3.getresponse().status == expect; c3.close()
    for cmd in (["logs", "--limit", "50", "--json"], ["vault", "clear", "--json"], ["stop", "--json"]): assert run_cli(cmd)[0] == 0
    corpus = Path("/tmp/s2-local-diag.jsonl").read_text(encoding="utf-8") + "\n" + "\n".join(o + "\n" + e for o, e in captured)
    assert not (leaked := [s for s in (TEMP_PWD, NEW_PANEL_PWD, WS_USER, WS_PASS, SUB_TOKEN) if s in corpus or base64.b64encode(s.encode()).decode() in corpus]), f"secret canaries leaked: {leaked}"
    print("S2_BLACKBOX_REPORT:" + json.dumps({"ok": True, "initial_gate_enforced_403": True, "password_rotated_caddy_reloaded": True, "isp_socks_tcp_hits": ws_proxy.socks_tcp_count, "isp_verified_exit_ip": steps["residential-isp"]["exit_ip"], "reconcile_drifted_count": 0, "mihomo_subscription_valid": True, "leaked_secrets": 0}, ensure_ascii=False))
finally:
    subprocess.run(["systemctl", "stop", "sing-box"], check=False, capture_output=True)
    for proc in (daemon_proc, caddy_proc, admin_proc, cam_proc):
        if proc and proc.poll() is None:
            proc.terminate()
            try: proc.wait(timeout=3)
            except subprocess.TimeoutExpired: proc.kill()
    echo_srv.stop(); doh_srv.stop(); ws_proxy.stop()
'''


def _build_bundle() -> bytes:
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        for f in ("ownline.py", "requirements.lock"): tf.add(ROOT / f, arcname=f)
        for d in ("server", "web", "deploy", "scripts", "skills"):
            if (src := ROOT / d).exists(): tf.add(src, arcname=d, filter=lambda ti: None if ("__pycache__" in ti.name or ti.name.endswith(".pyc") or ".ops-private" in ti.name) else ti)
    return buf.getvalue()


def main() -> int:
    p = argparse.ArgumentParser(description="Run Stage S2 isolated Docker black-box verification.")
    p.add_argument("--image", default="ownline-phase4-lab:latest"); p.add_argument("--json", action="store_true"); args = p.parse_args()
    pre = f"import base64, pathlib\npathlib.Path('/tmp/ownline-s2-src.tgz').write_bytes(base64.b64decode({base64.b64encode(_build_bundle()).decode('ascii')!r}))\n"
    rc, report = _run_lab_docker(args.image, pre, _CONTAINER_SCRIPT, "S2_BLACKBOX_REPORT:")
    if rc != 0 or not report: return rc or 1
    print(json.dumps(report, ensure_ascii=False, indent=2) if args.json else f"OK: S2 Docker black-box verification passed: {json.dumps(report, ensure_ascii=False)}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
