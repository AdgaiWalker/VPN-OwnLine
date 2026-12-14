#!/usr/bin/env python3
"""Real-binary contract and chaos verification suite (Docker --network none)."""
from __future__ import annotations

import argparse, base64, io, json, subprocess, sys, tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

_LAB_BASE_PY = r'''
import base64, http.client, http.server, json, os, select, shutil, socket, socketserver, ssl, struct, subprocess, sys, tarfile, tempfile, threading, time, urllib.parse
from pathlib import Path

run_cmd = lambda cmd, check=True, timeout=25, input_text=None, env=None: subprocess.run(cmd, input=input_text, capture_output=True, text=True, check=check, timeout=timeout, env=env)
def free_port(host="127.0.0.1"):
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s: s.bind((host, 0)); return s.getsockname()[1]
def wait_tcp(host, port, timeout=10.0):
    dl = time.time() + timeout
    while time.time() < dl:
        try:
            with socket.create_connection((host, port), timeout=0.4): return
        except OSError: time.sleep(0.1)
    raise RuntimeError(f"TCP {host}:{port} not ready")
def start_proc(cmd, log_path, env=None):
    lf = open(log_path, "w", encoding="utf-8"); return subprocess.Popen(cmd, stdout=lf, stderr=subprocess.STDOUT, text=True, env=env), lf
def stop_proc(pt):
    if not pt: return
    p, lf = pt
    if p.poll() is None:
        p.terminate()
        try: p.wait(timeout=5)
        except subprocess.TimeoutExpired: p.kill(); p.wait(timeout=2)
    lf.close()

class _TSrv(socketserver.ThreadingMixIn, socketserver.TCPServer): allow_reuse_address = True; daemon_threads = True
class _THttpSrv(socketserver.ThreadingMixIn, http.server.HTTPServer): allow_reuse_address = True; daemon_threads = True

class _EchoServer:
    def __init__(self, bind_ip="10.203.0.2", port=18080):
        self.bind_ip, self.port, self.hits, self.udp_hits, self.lock, self._httpd, self._udp_sock, self._udp_th, self._stop = bind_ip, port, 0, 0, threading.Lock(), None, None, None, threading.Event()
    def start(self, udp=True):
        par = self
        class H(http.server.BaseHTTPRequestHandler):
            def log_message(self, *a): pass
            def do_GET(self):
                with par.lock: par.hits += 1
                p, peer = urllib.parse.urlparse(self.path), self.client_address[0]
                body, ct = (peer.encode(), "text/plain") if p.path == "/ip" else (json.dumps({"nonce": (urllib.parse.parse_qs(p.query).get("nonce") or [""])[0], "peer_ip": peer}).encode(), "application/json")
                try: self.send_response(200); self.send_header("Content-Type", ct); self.send_header("Content-Length", str(len(body))); self.end_headers(); self.wfile.write(body)
                except (BrokenPipeError, ConnectionResetError): pass
        self._httpd = _THttpSrv((self.bind_ip, self.port), H); threading.Thread(target=self._httpd.serve_forever, daemon=True).start()
        if not udp: return
        self._stop.clear(); s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.bind((self.bind_ip, 19999)); s.settimeout(0.2); self._udp_sock = s
        def loop():
            while not self._stop.is_set():
                try: data, addr = s.recvfrom(4096); self.lock.acquire(); self.udp_hits += 1; self.lock.release(); s.sendto(b"UDP:" + data, addr)
                except socket.timeout: continue
                except OSError: break
        self._udp_th = threading.Thread(target=loop, daemon=True); self._udp_th.start()
    def reset_counts(self):
        with self.lock: self.hits = self.udp_hits = 0
    def stop(self):
        self._stop.set()
        if self._httpd: self._httpd.shutdown(); self._httpd.server_close(); self._httpd = None
        if self._udp_sock: self._udp_sock.close(); self._udp_sock = None
        if self._udp_th: self._udp_th.join(timeout=1.0); self._udp_th = None

class _MockWebshareProxy:
    def __init__(self, listen_ip="10.202.0.2", socks_port=11080, http_port=13128, egress_ip="10.204.0.2", user="wuser", password="wpass"):
        self.listen_ip, self.socks_port, self.http_port, self.egress_ip, self.user, self.password = listen_ip, socks_port, http_port, egress_ip, user, password
        self.socks_tcp_count = self.http_connect_count = self.udp_associate_count = 0; self.lock, self._socks_srv, self._http_srv = threading.Lock(), None, None
    def _dial(self, h, p): u = socket.socket(socket.AF_INET, socket.SOCK_STREAM); u.settimeout(6); u.bind((self.egress_ip, 0)); u.connect((h, p)); return u
    def _relay(self, a, b):
        try:
            while r := select.select([a, b], [], [], 8)[0]:
                for src in r:
                    if not (ch := src.recv(16384)): return
                    (b if src is a else a).sendall(ch)
        except OSError: pass
        finally:
            for s in (a, b):
                try: s.close()
                except OSError: pass
    def start(self, with_http=True):
        par = self
        class SH(socketserver.BaseRequestHandler):
            def handle(self):
                c = self.request; c.settimeout(6); hdr = c.recv(2)
                if len(hdr) < 2 or hdr[0] != 5: return
                ms = c.recv(hdr[1])
                if 2 in ms:
                    c.sendall(b"\x05\x02")
                    if not c.recv(1) or c.recv(c.recv(1)[0]).decode("utf-8", "replace") != par.user or c.recv(c.recv(1)[0]).decode("utf-8", "replace") != par.password: c.sendall(b"\x01\x01"); return
                    c.sendall(b"\x01\x00")
                elif 0 in ms: c.sendall(b"\x05\x00")
                else: c.sendall(b"\x05\xff"); return
                if len(req := c.recv(4)) < 4: return
                _, cmd, _, atyp = req
                dh = socket.inet_ntoa(c.recv(4)) if atyp == 1 else (c.recv(c.recv(1)[0]).decode("utf-8", "replace") if atyp == 3 else (socket.inet_ntop(socket.AF_INET6, c.recv(16)) if atyp == 4 else ""))
                if not dh: c.sendall(b"\x05\x08\x00\x01\x00\x00\x00\x00\x00\x00"); return
                dp = struct.unpack("!H", c.recv(2))[0]
                if cmd == 3:
                    with par.lock: par.udp_associate_count += 1
                    c.sendall(b"\x05\x07\x00\x01\x00\x00\x00\x00\x00\x00"); return
                if cmd != 1: c.sendall(b"\x05\x07\x00\x01\x00\x00\x00\x00\x00\x00"); return
                try: up = par._dial(dh, dp)
                except OSError: c.sendall(b"\x05\x05\x00\x01\x00\x00\x00\x00\x00\x00"); return
                with par.lock: par.socks_tcp_count += 1
                c.sendall(b"\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00"); par._relay(c, up)
        class HH(socketserver.BaseRequestHandler):
            def handle(self):
                c = self.request; c.settimeout(6); buf = b""
                while b"\r\n\r\n" not in buf and len(buf) < 16384:
                    if not (ch := c.recv(4096)): return
                    buf += ch
                head, _, rest = buf.partition(b"\r\n\r\n"); lns = head.decode("latin1").split("\r\n"); first = lns[0].split()
                if len(first) < 3: return
                m, tgt, exp = first[0].upper(), first[1], "Basic " + base64.b64encode(f"{par.user}:{par.password}".encode()).decode()
                if not any(ln.lower().startswith("proxy-authorization:") and ln.split(":", 1)[1].strip() == exp for ln in lns[1:]): c.sendall(b"HTTP/1.1 407 Proxy Authentication Required\r\n\r\n"); return
                if m == "CONNECT": h, _, pt = tgt.rpartition(":"); dh, dp = h.strip("[]"), int(pt)
                else: u = urllib.parse.urlparse(tgt); dh, dp = u.hostname, u.port or 80
                try: up = par._dial(dh, dp)
                except OSError: c.sendall(b"HTTP/1.1 502 Bad Gateway\r\n\r\n"); return
                with par.lock: par.http_connect_count += 1
                if m == "CONNECT":
                    c.sendall(b"HTTP/1.1 200 Connection Established\r\n\r\n")
                    if rest: up.sendall(rest)
                else: up.sendall(f"{m} {(u.path or '/') + (('?' + u.query) if u.query else '')} HTTP/1.1\r\nHost: {dh}:{dp}\r\nConnection: close\r\n\r\n".encode() + rest)
                par._relay(c, up)
        self._socks_srv = _TSrv((self.listen_ip, self.socks_port), SH); threading.Thread(target=self._socks_srv.serve_forever, daemon=True).start()
        if with_http: self._http_srv = _TSrv((self.listen_ip, self.http_port), HH); threading.Thread(target=self._http_srv.serve_forever, daemon=True).start()
    def stop(self):
        for s in (self._socks_srv, self._http_srv):
            if s: s.shutdown(); s.server_close()

def _parse_dns_q(pkt):
    if len(pkt) < 16: return None
    txid, off, labels = struct.unpack("!H", pkt[:2])[0], 12, []
    while off < len(pkt):
        ln = pkt[off]; off += 1
        if ln == 0: break
        if ln >= 0xC0 or off + ln > len(pkt): return None
        labels.append(pkt[off:off + ln].decode("ascii", "replace")); off += ln
    return (txid, ".".join(labels), struct.unpack("!HH", pkt[off:off + 4])[0], off + 4) if off + 4 <= len(pkt) else None

def _build_dns_reply(q, records):
    if not (p := _parse_dns_q(q)): return "", 0, b""
    txid, qname, qtype, qend = p; ql, question = qname.lower().rstrip("."), q[12:qend]
    if qtype == 1 and ql in records: return ql, qtype, struct.pack("!HHHHHH", txid, 0x8180, 1, 1, 0, 0) + question + b"\xc0\x0c\x00\x01\x00\x01\x00\x00\x02\x58\x00\x04" + socket.inet_aton(records[ql])
    if qtype == 16 and (ql in records or ql.endswith(".leakcheck.test")): return ql, qtype, struct.pack("!HHHHHH", txid, 0x8180, 1, 1, 0, 0) + question + struct.pack("!HHHIH", 0xC00C, 16, 1, 60, 12) + b"\x0bok-overseas"
    return ql, qtype, struct.pack("!HHHHHH", txid, 0x8180, 1, 0, 0, 0) + question

class _BaseDohServer:
    def __init__(self, bind_ip, records, cert_tag):
        self.bind_ip, self.records, self.cert_path, self.key_path, self.ca_name = bind_ip, dict(records), f"/tmp/{cert_tag}.crt", f"/tmp/{cert_tag}.key", f"{cert_tag}.crt"
        self._srv, self.queries, self.queried, self.queried_events, self.lock = None, 0, [], [], threading.Lock()
    def prepare_cert(self):
        run_cmd(["openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-keyout", self.key_path, "-out", self.cert_path, "-days", "1", "-subj", f"/CN={self.bind_ip}", "-addext", f"subjectAltName=IP:{self.bind_ip}"])
        os.makedirs("/usr/local/share/ca-certificates", exist_ok=True); shutil.copy(self.cert_path, f"/usr/local/share/ca-certificates/{self.ca_name}")
    def start(self, update_ca=True):
        if not (os.path.exists(self.cert_path) and os.path.exists(self.key_path)): self.prepare_cert()
        if update_ca: run_cmd(["update-ca-certificates"])
        par = self
        class H(http.server.BaseHTTPRequestHandler):
            def log_message(self, *a): pass
            def _wire(self, w):
                qn, qt, resp = _build_dns_reply(w, par.records)
                with par.lock:
                    par.queries += 1
                    if qn: par.queried.append((qn, qt)); par.queried_events.append((self.client_address[0], qn, qt))
                self.send_response(200 if resp else 400); self.send_header("Content-Type", "application/dns-message"); self.send_header("Content-Length", str(len(resp))); self.end_headers(); self.wfile.write(resp)
            def do_POST(self): self._wire(self.rfile.read(int(self.headers.get("Content-Length") or 0)))
            def do_GET(self):
                b = (urllib.parse.parse_qs(urllib.parse.urlparse(self.path).query).get("dns") or [""])[0]
                self._wire(base64.urlsafe_b64decode(b + "=" * ((4 - len(b) % 4) % 4)) if b else b"")
        self._srv = _THttpSrv((self.bind_ip, 443), H)
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); ctx.load_cert_chain(self.cert_path, self.key_path)
        self._srv.socket = ctx.wrap_socket(self._srv.socket, server_side=True); threading.Thread(target=self._srv.serve_forever, daemon=True).start()
    def stop(self):
        if self._srv: self._srv.shutdown(); self._srv.server_close(); self._srv = None

def write_systemctl_shim(path, pid_file, sb_bin, sb_log, *, caddy_home=None, fail_flag=None):
    p = Path(path)
    p.write_text(f"""#!/usr/bin/env python3
import os, signal, socket, subprocess, sys, time
from pathlib import Path
PF, FS, ACT, UNIT = Path({pid_file!r}), {f'Path({fail_flag!r})' if fail_flag else 'None'}, (sys.argv[1] if len(sys.argv)>1 else ""), (sys.argv[2] if len(sys.argv)>2 else "")
def rpid():
    try: return int(PF.read_text().strip())
    except Exception: return None
def alive(p):
    try: return bool(p) and os.kill(p, 0) is None
    except OSError: return False
def stop():
    if alive(p := rpid()):
        os.kill(p, signal.SIGTERM)
        for _ in range(30):
            if not alive(p): break
            time.sleep(0.1)
        if alive(p): os.kill(p, signal.SIGKILL)
    PF.unlink(missing_ok=True)
if {bool(caddy_home)} and UNIT.startswith("caddy"): sys.exit(subprocess.run(["/usr/local/bin/caddy","reload","--config","/etc/caddy/Caddyfile","--adapter","caddyfile"], env=dict(os.environ, HOME={caddy_home!r}), capture_output=True).returncode if ACT=="reload" else 0)
if not UNIT or UNIT.startswith("sing-box"):
    if ACT == "is-active": sys.exit(0 if alive(rpid()) else 3)
    if ACT == "stop": stop(); sys.exit(0)
    if ACT in ("start", "restart"):
        stop()
        if FS and FS.exists(): sys.exit(1)
        PF.write_text(str(subprocess.Popen([{sb_bin!r}, "run", "-c", "/opt/sing-box/config.json"], stdin=subprocess.DEVNULL, stdout=open({sb_log!r}, "w"), stderr=subprocess.STDOUT, close_fds=True, start_new_session=True).pid))
        for _ in range(40):
            try:
                with socket.create_connection(("10.201.0.1", 10443), timeout=0.3): sys.exit(0)
            except OSError: time.sleep(0.1)
        sys.exit(1)
sys.exit(0)
""")
    p.chmod(0o755); return p
'''

_CONTAINER_SCRIPT = _LAB_BASE_PY + r'''
import ipaddress, random
for d in ("/opt/web", "/opt/web-data", "/opt/sing-box", "/var/log", "/etc/caddy", "/var/lib/ownline"): os.makedirs(d, exist_ok=True)
os.chmod("/opt/web-data", 0o700)
with tarfile.open("/tmp/ownline-src.tgz", "r:gz") as tf: tf.extractall("/opt/web")
sys.path.insert(0, "/opt/web")
from nodekit import provenance, reconcile, remote_config, repair, subscriptions, templates, verify

for a in ("10.201.0.1/32", "10.201.0.2/32", "10.201.0.10/32", "10.202.0.2/32", "10.203.0.2/32", "10.204.0.2/32", "10.205.0.2/32", "1.1.1.1/32", "223.5.5.5/32", "119.29.29.29/32", "114.114.114.114/32"):
    subprocess.run(["ip", "addr", "add", a, "dev", "lo"], capture_output=True, text=True, check=False)
if "camouflage.local" not in (hp := Path("/etc/hosts")).read_text(): hp.write_text(hp.read_text() + "\n10.201.0.10 camouflage.local\n")

def wait_https(sni, ip, port, timeout=8.0):
    ctx, dl = ssl._create_unverified_context(), time.time() + timeout
    while time.time() < dl:
        try:
            c = http.client.HTTPSConnection(sni, port, context=ctx, timeout=1.0)
            c._create_connection = lambda a, timeout=None, *ar: socket.create_connection((ip, port), timeout)
            c.request("GET", "/", headers={"Host": sni}); r = c.getresponse(); r.read(); c.close()
            if r.status == 200: return
        except Exception: time.sleep(0.1)
    raise RuntimeError(f"HTTPS {sni} ({ip}:{port}) not ready")

def gen_reality_pair():
    kv = dict(ln.split(":", 1) for ln in run_cmd(["/usr/local/bin/sing-box", "generate", "reality-keypair"]).stdout.splitlines() if ":" in ln)
    priv, pub = kv.get("PrivateKey", "").strip(), kv.get("PublicKey", "").strip(); assert priv and pub; return priv, pub

def start_cam_caddy(cam_dir, log_path):
    Path(cam_dir, "Caddyfile").write_text('https://camouflage.local:443 {\n  bind 10.201.0.10\n  tls internal\n  respond "ok" 200\n}\n')
    pt = start_proc(["/usr/local/bin/caddy", "run", "--config", os.path.join(cam_dir, "Caddyfile"), "--adapter", "caddyfile"], log_path, env=dict(os.environ, HOME=cam_dir))
    wait_https("camouflage.local", "10.201.0.10", 443, timeout=8); return pt

def https_get_local(path, secret=None):
    c = http.client.HTTPSConnection("localhost", 8443, context=ssl._create_unverified_context(), timeout=5)
    c._create_connection = lambda a, timeout=None, *ar: socket.create_connection(("127.0.0.1", 8443), timeout)
    hdrs = {"Host": "localhost:8443", **({"Authorization": "Basic " + base64.b64encode(f"admin:{secret}".encode()).decode()} if secret else {})}
    c.request("GET", path, headers=hdrs); r = c.getresponse(); rh, body = {k.lower(): v for k, v in r.getheaders()}, r.read().decode("utf-8", "replace"); c.close(); return r.status, rh, body

def port_closed(port):
    try:
        with socket.create_connection(("127.0.0.1", port), timeout=0.6): return False
    except OSError: return True

_curl_proxy = lambda flag, addr, url, t=5.0: ((r := subprocess.run(["curl", "-fsS", "--max-time", str(t), flag, addr, url], capture_output=True, text=True, check=False)).returncode, r.stdout.strip(), r.stderr.strip())
socks5_get = lambda h, p, u, timeout=5.0: _curl_proxy("--socks5-hostname", f"{h}:{p}", u, timeout)
http_proxy_get = lambda h, p, u, timeout=5.0: _curl_proxy("--proxy", f"http://{h}:{p}", u, timeout)
_build_dns_q = lambda qn, qt=1: struct.pack("!HHHHHH", random.randint(1, 65535), 0x0100, 1, 0, 0, 0) + b"".join(bytes([len(x)]) + x.encode("ascii") for x in qn.strip(".").split(".") if x) + b"\x00" + struct.pack("!HH", int(qt), 1)
def _recv_dns_tcp(s):
    if len(hdr := s.recv(2)) < 2: return b""
    ln, buf = struct.unpack("!H", hdr)[0], b""
    while len(buf) < ln and (ch := s.recv(ln - len(buf))): buf += ch
    return buf
def _dns_q(proto, host, port, qn, qt=1, timeout=2.0):
    pkt = _build_dns_q(qn, qt)
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM) if proto == "udp" else socket.create_connection((host, int(port)), timeout=timeout); s.settimeout(timeout)
    try:
        if proto == "udp": s.sendto(pkt, (host, int(port))); return s.recvfrom(4096)[0]
        s.sendall(struct.pack("!H", len(pkt)) + pkt); return _recv_dns_tcp(s)
    except OSError: return b""
    finally: s.close()
def _socks5_dns_tcp_query(ph, pp, dh, dp, qn, qt=1, timeout=3.0):
    pkt, c = _build_dns_q(qn, qt), socket.create_connection((ph, int(pp)), timeout=timeout); c.settimeout(timeout)
    try:
        c.sendall(b"\x05\x01\x00")
        if c.recv(2) != b"\x05\x00": return b""
        c.sendall(b"\x05\x01\x00\x01" + socket.inet_aton(dh) + struct.pack("!H", int(dp)))
        if len(rh := c.recv(10)) < 4 or rh[1] != 0: return b""
        c.sendall(struct.pack("!H", len(pkt)) + pkt); return _recv_dns_tcp(c)
    except OSError: return b""
    finally: c.close()
def _extract_first_a_ip(pkt):
    if not (p := _parse_dns_q(pkt)) or len(pkt) < 12: return ""
    off = p[3]
    for _ in range(struct.unpack("!H", pkt[6:8])[0]):
        if off >= len(pkt): break
        if pkt[off] & 0xC0 == 0xC0: off += 2
        else:
            while off < len(pkt) and pkt[off] != 0: off += 1 + pkt[off]
            off += 1
        if off + 10 > len(pkt): break
        rtype, _, _, rdlen = struct.unpack("!HHIH", pkt[off:off + 10]); off += 10
        if off + rdlen > len(pkt): break
        if rtype == 1 and rdlen == 4: return socket.inet_ntoa(pkt[off:off + 4])
        off += rdlen
    return ""
def socks5_try_udp_associate(ph, pp, target_ip="10.203.0.2", target_port=19999, timeout=1.0):
    tcp = socket.create_connection((ph, pp), timeout=4); tcp.settimeout(4)
    try:
        tcp.sendall(b"\x05\x01\x00"); assert tcp.recv(2) == b"\x05\x00"
        tcp.sendall(b"\x05\x03\x00\x01\x00\x00\x00\x00\x00\x00"); resp = tcp.recv(10)
        if len(resp) < 4 or resp[1] != 0: return "rejected_handshake"
        bp, udp = struct.unpack("!H", resp[8:10])[0], socket.socket(socket.AF_INET, socket.SOCK_DGRAM); udp.settimeout(timeout)
        try:
            try: atyp = b"\x01" + socket.inet_aton(target_ip)
            except OSError: b = str(target_ip).encode("ascii"); atyp = b"\x03" + bytes([len(b)]) + b
            udp.sendto(b"\x00\x00\x00" + atyp + struct.pack("!H", target_port) + b"ping", (ph, bp or pp))
            try: return f"unexpected_reply:{udp.recvfrom(2048)[0]!r}"
            except socket.timeout: return "dropped_or_rejected"
        finally: udp.close()
    finally: tcp.close()

OVERSEAS_RECORDS = {d: ("10.201.0.10" if d == "camouflage.local" else "10.203.0.2") for d in ("camouflage.local", "echo.overseas.test", "api.openai.com", "hijack-plain.overseas.test", "hijack-warp.overseas.test", "hijack-ai.openai.com", "hijack-isp.overseas.test", "udp-blocked.overseas.test")}
U1, U2 = "11111111-1111-4111-8111-111111111111", "33333333-3333-4333-8333-333333333333"
HY2_CFG = {"port": 10443, "password": "hy2-pw-1", "obfs_password": "obfs-pw-1", "sni": "camouflage.local"}
ISP_SK = {"type": "socks", "server": "10.202.0.2", "server_port": 11080, "username": "wuser", "password": "wpass"}

def make_single_mihomo_yaml(node, mixed_port, pub1, external_controller=None, dns_port=None, profile=None):
    t = subscriptions.render_clash_yaml([node] if isinstance(node, dict) else node, profile=profile or ("lite" if isinstance(node, dict) else "office"))
    t = t.replace("mixed-port: 7890", f"mixed-port: {mixed_port}", 1).replace("listen: 127.0.0.1:1053", f"listen: 127.0.0.1:{dns_port if dns_port is not None else free_port()}", 1).replace("http://www.gstatic.com/generate_204", "http://10.203.0.2:18080/ip")
    return t.replace("ipv6: false", f"ipv6: false\nexternal-controller: {external_controller}", 1).replace("interval: 120", "interval: 1") if external_controller else t

class _UdpCanary:
    def __init__(self, endpoints, mode):
        self.endpoints, self.mode, self.hits, self.lock, self._socks, self._threads, self._stop = endpoints, mode, [], threading.Lock(), [], [], threading.Event()
    def start(self):
        self._stop.clear()
        for ip, port in self.endpoints:
            s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1); s.bind((ip, port)); s.settimeout(0.2); self._socks.append(s)
            def _serve(ep=(ip, port), sock=s):
                while not self._stop.is_set():
                    try: data, addr = sock.recvfrom(4096)
                    except socket.timeout: continue
                    except OSError: break
                    if self.mode == "dns":
                        p = _parse_dns_q(data); qn, qt = (p[1].lower().rstrip("."), p[2]) if p else ("", 0)
                        with self.lock: self.hits.append((ep[0], qn, qt))
                        reply = _build_dns_reply(data, {})[2]
                    else:
                        with self.lock: self.hits.append((ep[1], data))
                        reply = b"STUN:" + data
                    if reply:
                        try: sock.sendto(reply, addr)
                        except OSError: pass
            t = threading.Thread(target=_serve, daemon=True); t.start(); self._threads.append(t)
    def reset_counts(self):
        with self.lock: self.hits.clear()
    def stop(self):
        self._stop.set()
        for s in self._socks:
            try: s.close()
            except OSError: pass
        self._socks.clear()
        for t in self._threads: t.join(timeout=1.0)
        self._threads.clear()

def _measure_leak(rule_args, tag, echo, probe_fn):
    pcap = f"/tmp/leak_{tag}.pcap"; run_cmd(["iptables", "-I", "OUTPUT", *rule_args]); td_p = None
    try:
        time.sleep(0.3); echo.reset_counts()
        td_p = subprocess.Popen(["tcpdump", "-i", "lo", "-U", "-nn", "-w", pcap, "dst host 10.203.0.2 and dst port 18080"], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True)
        time.sleep(0.4); probe_fn(); time.sleep(0.2); assert echo.hits == 0 and echo.udp_hits == 0
    finally:
        if td_p: td_p.terminate(); td_p.wait(timeout=4)
        run_cmd(["iptables", "-D", "OUTPUT", *rule_args])
    assert not run_cmd(["tcpdump", "-r", pcap, "-nn"], check=False).stdout.strip().splitlines(), tag

def run_suite_1(priv1, pub1, priv2, pub2):
    cert, key = remote_config.generate_self_signed_cert_pem("camouflage.local"); Path("/opt/sing-box/hy2.crt").write_text(cert); Path("/opt/sing-box/hy2.key").write_text(key)
    ex = lambda **kw: templates.exit_config(10443, U1, "camouflage.local", priv1, "abcd1234", **kw)
    hy2_n, w_wg, w_sk = {"type": "hysteria2", **HY2_CFG}, {"server": "10.201.0.99", "server_port": 2408, "private_key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", "local_address": ["172.16.0.2/32"]}, {"type": "socks", "server": "127.0.0.1", "server_port": 40000}
    isp_u, isp_h = {**ISP_SK, "udp": True}, {**ISP_SK, "type": "http", "server_port": 13128}
    l1 = {"host": "10.201.0.1", "port": 10443, "uuid": U1, "pbk": pub1, "sid": "abcd1234", "sni": "camouflage.local"}
    l2 = {**l1, "host": "10.201.0.3", "uuid": "22222222-2222-4222-8222-222222222222", "sid": "abcd5678"}
    b = {"name": "n", "role": "exit", "port": 10443, "uuid": U1, "sni": "camouflage.local", "sid": "abcd1234"}
    cases = [("exit_direct", ex(), b, None), ("exit_direct_hy2", ex(hy2=HY2_CFG), {**b, "hy2_enabled": True}, hy2_n), ("exit_warp_wg_hy2", ex(hy2=HY2_CFG, warp=w_wg), {**b, "hy2_enabled": True, "warp_enabled": True, "warp": w_wg}, hy2_n), ("exit_warp_socks", ex(warp=w_sk), {**b, "warp_enabled": True, "warp": w_sk}, None), ("exit_isp_socks_noudp", ex(hy2=HY2_CFG, isp=ISP_SK), {**b, "hy2_enabled": True, "isp": ISP_SK}, hy2_n), ("exit_isp_socks_udp", ex(isp=isp_u), {**b, "isp": isp_u}, None), ("exit_isp_http", ex(isp=isp_h), {**b, "isp": isp_h}, None), ("relay_single", templates.relay_config(10444, U2, "camouflage.local", priv2, "ef123456", l1), {"name": "r", "role": "relay", "port": 10444, "uuid": U2, "sni": "camouflage.local", "sid": "ef123456", "landing": l1}, None), ("relay_dual", templates.relay_config(10444, U2, "camouflage.local", priv2, "ef123456", l1, fallback_landing=l2), {"name": "r2", "role": "relay", "port": 10444, "uuid": U2, "sni": "camouflage.local", "sid": "ef123456", "landing": l1, "fallback_landing": l2}, None)]
    with tempfile.TemporaryDirectory() as td:
        for lbl, cfg, node, hn in cases:
            p = Path(td) / f"{lbl}.json"; p.write_text(json.dumps(cfg))
            assert run_cmd(["/usr/local/bin/sing-box", "check", "-c", str(p)], check=False).returncode == 0, lbl
            if lbl != "relay_dual": assert not reconcile.diff_configs(cfg, reconcile.build_desired_config(node, remote_config.extract_live_params(cfg, fallback_node=node), hy2_node=hn), redact=True), lbl
    return {"ok": True, "checked_configs": len(cases)}

def run_suite_2():
    Path("/opt/web/index.html").write_text("<html>OwnLine-Phase4</html>")
    Path("/opt/web-data/nodes.json").write_text(json.dumps([{"name": "test-exit", "health": "ok", "role": "exit", "source": "external", "host": "198.51.100.1", "port": 443, "uuid": U1, "pbk": "PUB", "sid": "abcd1234", "sni": "camouflage.local"}]))
    Path("/opt/web-data/settings.json").write_text(json.dumps({"sub_token": "phase4token123456"})); Path("/opt/web-data/status.json").write_text("{}")
    tmpl = Path("/opt/web/install.sh").read_text().split('cat > "$CADDY_STAGED" << CADDYEOF\n', 1)[1].split("\nCADDYEOF", 1)[0]
    pw_hash = run_cmd(["/usr/local/bin/caddy", "hash-password"], input_text="phase4-secret\n").stdout.strip()
    Path("/etc/caddy/Caddyfile").write_text(tmpl.replace("$SETUP_JOB", "phase4").replace("$PASS_HASH", pw_hash).replace("${DOMAIN}", "localhost").replace("$TLS_DIRECTIVE", "tls internal") + "\n")
    assert run_cmd(["/usr/local/bin/caddy", "validate", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"], check=False).returncode == 0
    ap_cmd = ["/opt/web/ownlined", "--listen", "127.0.0.1:8099", "--data-dir", "/opt/web-data", "--no-scheduler"] if (os.environ.get("OWNLINE_PHASE4_ENGINE") == "go" and os.path.isfile("/opt/web/ownlined")) else ["python3", "/opt/web/admin.py"]
    ap, cp = start_proc(ap_cmd, "/tmp/suite2-admin.log"), None
    try:
        wait_tcp("127.0.0.1", 8099); ch = Path("/tmp/suite2-caddy-home"); ch.mkdir(exist_ok=True)
        cp = start_proc(["/usr/local/bin/caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"], "/tmp/suite2-caddy.log", env=dict(os.environ, HOME=str(ch)))
        wait_tcp("127.0.0.1", 8443); assert port_closed(80)
        dl = time.time() + 5.0
        while True:
            try: st, hdrs, _ = https_get_local("/"); break
            except (ssl.SSLError, OSError):
                if time.time() >= dl: raise
                time.sleep(0.1)
        assert st == 401 and "server" not in hdrs and hdrs.get("x-content-type-options") == "nosniff" and hdrs.get("x-frame-options") == "DENY" and hdrs.get("referrer-policy") == "no-referrer"
        assert https_get_local("/sub")[0] == 404 and https_get_local("/s/phase4token123456")[0] == 200
        st_sr, _, body_sr = https_get_local("/s/phase4token123456/shadowrocket"); assert st_sr == 200
        tun = [ln for ln in body_sr.splitlines() if ln.startswith("tun-excluded-routes")]
        assert len(tun) == 1 and "10.0.0.0/8" not in tun[0] and "server:https://" not in body_sr
        for exp in ("[General]", "dns-server = https://223.5.5.5/dns-query", "fallback-dns-server = https://223.5.5.5/dns-query", "dns-direct-system = false", "udp-policy-not-supported-behaviour = REJECT", "use-local-host-item-for-proxy = false", "hijack-dns = :53", "AND,((PROTOCOL,UDP),(DEST-PORT,3478)),REJECT-NO-DROP", "GEOIP,CN,DIRECT,no-resolve", "FINAL,PROXY,dns-failed"): assert exp in body_sr, exp
        assert https_get_local("/api/reconcile/status", "phase4-secret")[0] == 200 and json.loads(https_get_local("/api/reconcile/status", "phase4-secret")[2]).get("unmanaged_count") == 1
        assert json.loads(https_get_local("/api/nodes", "phase4-secret")[2])[0]["capability"]["mode"] == "external"
        return {"ok": True, "port80_closed": True, "server_header_stripped": True, "shadowrocket_conf_ok": True}
    finally: stop_proc(cp); stop_proc(ap)

def run_suite_3(pub1):
    nodes = [{"name": "sv-exit", "host": "10.201.0.1", "port": 10443, "uuid": U1, "pbk": pub1, "sid": "abcd1234", "sni": "camouflage.local", "role": "exit", "health": "ok", "isp": {"type": "socks", "server": "10.202.0.2", "server_port": 11080}}, {"name": "sv-exit-HY2", "type": "hysteria2", "host": "10.201.0.1", "port": 10443, "password": "hy2-pw-1", "obfs_password": "obfs-pw-1", "sni": "camouflage.local", "role": "exit", "health": "ok"}, {"name": "bj-relay", "host": "10.201.0.2", "port": 10444, "uuid": U2, "pbk": pub1, "sid": "ef123456", "sni": "camouflage.local", "role": "relay", "health": "ok"}]
    profiles = ("all", "pro", "office", "lite", "direct")
    with tempfile.TemporaryDirectory() as td:
        shutil.copy("/etc/mihomo/geoip.metadb", os.path.join(td, "geoip.metadb"))
        for prof in profiles:
            yp = Path(td) / f"{prof}.yaml"; yp.write_text(subscriptions.render_clash_yaml(nodes, profile=prof))
            assert run_cmd(["/usr/local/bin/mihomo", "-t", "-d", td, "-f", str(yp)], check=False).returncode == 0, prof
    return {"ok": True, "validated_profiles": list(profiles)}

def run_suites_4_5_6(priv1, pub1, priv2, pub2):
    echo, doh, isp_proxy = _EchoServer(), _BaseDohServer("1.1.1.1", OVERSEAS_RECORDS, "p4-doh"), _MockWebshareProxy()
    echo.start(); doh.start(); isp_proxy.start()
    cam_dir, mh_dir = tempfile.mkdtemp(prefix="p4-cam-"), tempfile.mkdtemp(prefix="p4-mh-"); shutil.copy("/etc/mihomo/geoip.metadb", os.path.join(mh_dir, "geoip.metadb"))
    cam_proc = exit_proc = relay_proc = sb_cli = mh_proc = None
    try:
        cam_proc = start_cam_caddy(cam_dir, "/tmp/cam-caddy.log"); isp_ht = {**ISP_SK, "type": "http", "server_port": 13128}
        vless_n = {"name": "sv-vless", "host": "10.201.0.1", "port": 10443, "uuid": U1, "pbk": pub1, "sid": "abcd1234", "sni": "camouflage.local", "role": "exit", "health": "ok", "isp": ISP_SK}
        hy2_n = {"name": "sv-hy2", "type": "hysteria2", "host": "10.201.0.1", "port": 10443, "password": "hy2-pw-1", "obfs_password": "obfs-pw-1", "sni": "camouflage.local", "role": "exit", "health": "ok"}
        relay_n = {"name": "bj-relay", "host": "10.201.0.2", "port": 10444, "uuid": U2, "pbk": pub2, "sid": "ef123456", "sni": "camouflage.local", "role": "relay", "health": "ok", "landing": vless_n}
        Path("/opt/sing-box/config.json").write_text(json.dumps(templates.exit_config(10443, U1, "camouflage.local", priv1, "abcd1234", hy2=HY2_CFG, isp=ISP_SK)))
        exit_proc = start_proc(["/usr/local/bin/sing-box", "run", "-c", "/opt/sing-box/config.json"], "/tmp/sb-exit.log"); wait_tcp("10.201.0.1", 10443)
        Path("/tmp/sb-relay.json").write_text(json.dumps(templates.relay_config(10444, U2, "camouflage.local", priv2, "ef123456", vless_n)))
        relay_proc = start_proc(["/usr/local/bin/sing-box", "run", "-c", "/tmp/sb-relay.json"], "/tmp/sb-relay.log"); wait_tcp("10.201.0.2", 10444)
        for tag, node in (("vless", vless_n), ("hy2", hy2_n)):
            mp = free_port(); Path(mh_dir, f"{tag}.yaml").write_text(make_single_mihomo_yaml(node, mp, pub1))
            mh_proc = start_proc(["/usr/local/bin/mihomo", "-d", mh_dir, "-f", os.path.join(mh_dir, f"{tag}.yaml")], f"/tmp/mh-{tag}.log"); wait_tcp("127.0.0.1", mp)
            rc, out, err = socks5_get("127.0.0.1", mp, f"http://10.203.0.2:18080/echo?nonce=p4_{tag}"); assert rc == 0 and json.loads(out) == {"nonce": f"p4_{tag}", "peer_ip": "10.204.0.2"}, (tag, rc, out, err)
            stop_proc(mh_proc); mh_proc = None
        srp = free_port(); Path("/tmp/sb-cli-relay.json").write_text(json.dumps(verify._client_cfg(relay_n, srp)))
        sb_cli = start_proc(["/usr/local/bin/sing-box", "run", "-c", "/tmp/sb-cli-relay.json"], "/tmp/sb-cli-r.log"); wait_tcp("127.0.0.1", srp)
        assert json.loads(socks5_get("127.0.0.1", srp, "http://10.203.0.2:18080/echo?nonce=p4_relay")[1]) == {"nonce": "p4_relay", "peer_ip": "10.204.0.2"}; stop_proc(sb_cli); sb_cli = None
        sep = free_port(); Path("/tmp/sb-cli-exit.json").write_text(json.dumps(verify._client_cfg(vless_n, sep)))
        sb_cli = start_proc(["/usr/local/bin/sing-box", "run", "-c", "/tmp/sb-cli-exit.json"], "/tmp/sb-cli-e.log"); wait_tcp("127.0.0.1", sep)
        isp_proxy.udp_associate_count = 0; echo.reset_counts(); socks5_try_udp_associate("127.0.0.1", sep); assert isp_proxy.udp_associate_count == 0 and echo.udp_hits == 0
        def _probe_sep(tag):
            for i in range(5): assert socks5_get("127.0.0.1", sep, f"http://10.203.0.2:18080/echo?nonce={tag}_{i}", timeout=1.5)[0] != 0
            socks5_try_udp_associate("127.0.0.1", sep)
        _measure_leak(["-d", "10.202.0.2", "-p", "tcp", "--dport", "11080", "-j", "REJECT", "--reject-with", "tcp-reset"], "socks_rst", echo, lambda: _probe_sep("socks_rst"))
        _measure_leak(["-d", "10.202.0.2", "-p", "tcp", "--dport", "11080", "-j", "DROP"], "socks_drop", echo, lambda: _probe_sep("socks_drop"))
        stop_proc(exit_proc); Path("/opt/sing-box/config.json").write_text(json.dumps(templates.exit_config(10443, U1, "camouflage.local", priv1, "abcd1234", isp=isp_ht)))
        exit_proc = start_proc(["/usr/local/bin/sing-box", "run", "-c", "/opt/sing-box/config.json"], "/tmp/sb-exit-http.log"); wait_tcp("10.201.0.1", 10443)
        assert json.loads(socks5_get("127.0.0.1", sep, "http://10.203.0.2:18080/echo?nonce=p4_http")[1]) == {"nonce": "p4_http", "peer_ip": "10.204.0.2"} and isp_proxy.http_connect_count >= 1
        _measure_leak(["-d", "10.202.0.2", "-p", "tcp", "--dport", "13128", "-j", "REJECT", "--reject-with", "tcp-reset"], "http_rst", echo, lambda: _probe_sep("http_rst"))
        for p in (sb_cli, relay_proc, exit_proc): stop_proc(p)
        sb_cli = relay_proc = exit_proc = None
        Path("/opt/sing-box/config.json").write_text(json.dumps(templates.exit_config(10443, U1, "camouflage.local", priv1, "abcd1234", hy2=HY2_CFG)))
        exit_proc = start_proc(["/usr/local/bin/sing-box", "run", "-c", "/opt/sing-box/config.json"], "/tmp/sb-exit-chaos.log"); wait_tcp("10.201.0.1", 10443)
        run_cmd(["tc", "qdisc", "del", "dev", "lo", "root"], check=False)
        for cmd in (["tc", "qdisc", "add", "dev", "lo", "root", "handle", "1:", "prio", "bands", "4"], ["tc", "qdisc", "add", "dev", "lo", "parent", "1:4", "handle", "40:", "netem", "delay", "180ms", "30ms", "loss", "25%"], ["tc", "filter", "add", "dev", "lo", "protocol", "ip", "parent", "1:0", "prio", "4", "u32", "match", "ip", "dport", "10443", "0xffff", "flowid", "1:4"]): assert run_cmd(cmd, check=False).returncode == 0
        try:
            shp = free_port(); Path("/tmp/sb-cli-hy2.json").write_text(json.dumps(verify._client_cfg(hy2_n, shp)))
            sb_cli = start_proc(["/usr/local/bin/sing-box", "run", "-c", "/tmp/sb-cli-hy2.json"], "/tmp/sb-cli-h.log"); wait_tcp("127.0.0.1", shp)
            assert any((r := socks5_get("127.0.0.1", shp, f"http://10.203.0.2:18080/echo?nonce=chaos_{i}", timeout=6))[0] == 0 and json.loads(r[1]).get("nonce") == f"chaos_{i}" for i in range(4))
            stop_proc(sb_cli); sb_cli = None
        finally: run_cmd(["tc", "qdisc", "del", "dev", "lo", "root"], check=False)
        mp_fb, mc_fb = free_port(), free_port(); Path(mh_dir, "fallback.yaml").write_text(make_single_mihomo_yaml([vless_n, hy2_n], mp_fb, pub1, external_controller=f"127.0.0.1:{mc_fb}"))
        mh_proc = start_proc(["/usr/local/bin/mihomo", "-d", mh_dir, "-f", os.path.join(mh_dir, "fallback.yaml")], "/tmp/mh-fb.log"); wait_tcp("127.0.0.1", mp_fb)
        blk = ["-d", "10.201.0.1", "-p", "tcp", "--dport", "10443", "-j", "REJECT", "--reject-with", "tcp-reset"]; run_cmd(["iptables", "-I", "OUTPUT", *blk])
        try: assert any((time.sleep(0.5) or True) and (r := socks5_get("127.0.0.1", mp_fb, "http://10.203.0.2:18080/echo?nonce=failover", timeout=3))[0] == 0 and json.loads(r[1]).get("nonce") == "failover" for _ in range(15))
        finally: run_cmd(["iptables", "-D", "OUTPUT", *blk]); stop_proc(mh_proc); mh_proc = None
        orig_urls, orig_cc = verify.PROBE_URLS, verify.country_of; verify.PROBE_URLS, verify.country_of = ("http://10.203.0.2:18080/ip",), (lambda ip: "US")
        secret = bytes.fromhex("ab" * 32); os.makedirs("/etc/sing-box", exist_ok=True); os.makedirs("/tmp/p4-bin", exist_ok=True); stop_proc(exit_proc); exit_proc = None
        write_systemctl_shim("/tmp/p4-bin/systemctl", "/tmp/p4-sb.pid", "/usr/local/bin/sing-box", "/tmp/sb-managed.log", fail_flag="/tmp/p4-fail-start")
        Path("/tmp/p4-fail-start").unlink(missing_ok=True); run_cmd(["/tmp/p4-bin/systemctl", "start", "sing-box"])
        pp = Path(provenance.PROVENANCE_PATH_LINUX); pp.write_text(json.dumps(provenance.sign_provenance("sv-1", provenance.compute_config_sha256(Path("/opt/sing-box/config.json").read_bytes()), secret), indent=2), encoding="utf-8"); pp.chmod(0o600)
        benv = dict(os.environ, PATH="/tmp/p4-bin:" + os.environ.get("PATH", ""))
        ex_bash = lambda n, cmd, timeout=15: subprocess.run(["bash", "-c", cmd], env=benv, capture_output=True, text=True, timeout=timeout)
        vn = {"name": "sv-exit", "host": "10.201.0.1", "port": 10443, "uuid": U1, "pbk": pub1, "sid": "abcd1234", "sni": "camouflage.local", "role": "exit", "source": "builtin", "local": True, "provenance_id": "sv-1"}
        assert verify.run(vn)["health"] == "ok"; run_cmd(["/tmp/p4-bin/systemctl", "stop", "sing-box"]); assert verify.run(vn)["health"] == "port"
        r_ok = repair.repair_node(vn, execute_remote_fn=ex_bash, verifier=verify.run, sleep_fn=lambda _: time.sleep(0.3), master_secret=secret); assert r_ok.get("ok") is True and r_ok.get("after") == "ok"
        run_cmd(["/tmp/p4-bin/systemctl", "stop", "sing-box"]); Path("/tmp/p4-fail-start").write_text("1")
        assert repair.repair_node(vn, execute_remote_fn=ex_bash, verifier=verify.run, sleep_fn=lambda _: time.sleep(0.3), master_secret=secret).get("ok") is False
        Path("/tmp/p4-fail-start").unlink(missing_ok=True); run_cmd(["/tmp/p4-bin/systemctl", "stop", "sing-box"], check=False); verify.PROBE_URLS, verify.country_of = orig_urls, orig_cc
        return {"ok": True, "suite4": {"socks_tcp": isp_proxy.socks_tcp_count, "http_connect": isp_proxy.http_connect_count, "udp_escaped": isp_proxy.udp_associate_count}, "suite5": {"native_leak_bytes": 0, "modes_tested": ["socks_rst", "socks_drop", "http_rst"]}, "suite6": {"chaos_method": "tc_netem", "hy2_under_loss": True, "reality_to_hy2_failover": True, "repair_recovery_ok": True, "repair_fail_honest": True}}
    finally:
        if os.path.exists("/tmp/p4-bin/systemctl"): subprocess.run(["/tmp/p4-bin/systemctl", "stop", "sing-box"], check=False, capture_output=True)
        for p in (mh_proc, sb_cli, relay_proc, exit_proc, cam_proc): stop_proc(p)
        isp_proxy.stop(); doh.stop(); echo.stop(); shutil.rmtree(cam_dir, ignore_errors=True); shutil.rmtree(mh_dir, ignore_errors=True)

def run_suite_7(priv1, pub1):
    import grp, pwd, stat; sys.path.insert(0, "/opt/web/deploy"); import release as rel
    node = {"name": "sv-exit", "host": "localhost", "port": 10443, "uuid": U1, "pbk": pub1, "priv": priv1, "sid": "abcd1234", "sni": "camouflage.local", "role": "exit", "source": "builtin", "local": True}
    Path("/opt/sing-box").chmod(0o755); sb_cfg = Path("/opt/sing-box/config.json"); sb_cfg.write_text(json.dumps(templates.exit_config(10443, U1, "camouflage.local", priv1, "abcd1234"), indent=2), encoding="utf-8"); os.chown(sb_cfg, 0, 0); sb_cfg.chmod(0o644)
    Path("/opt/web/index.html").write_text("<html>OwnLine-Suite7</html>"); Path("/opt/web-data/nodes.json").write_text(json.dumps([node])); Path("/opt/web-data/settings.json").write_text(json.dumps({"sub_token": "suite7token123456"})); Path("/opt/web-data/status.json").write_text("{}")
    pw = run_cmd(["/usr/local/bin/caddy", "hash-password"], input_text="suite7-secret\n").stdout.strip()
    legacy_caddy = f'# ownline-setup-job:suite7\n(app) {{\n\tredir /p / 308\n\tredir /p/* / 308\n\thandle /s/* {{\n\t\treverse_proxy 127.0.0.1:8099\n\t}}\n\thandle /join/* {{\n\t\treverse_proxy 127.0.0.1:8099\n\t}}\n\t@blocked path /sub*\n\thandle @blocked {{\n\t\trespond 404\n\t}}\n\thandle_path /api/* {{\n\t\tbasic_auth {{\n\t\t\tadmin {pw}\n\t\t}}\n\t\treverse_proxy 127.0.0.1:8099\n\t}}\n\t@sensitive path /tc.json /nodes.json /retired-nodes-*.json\n\thandle @sensitive {{\n\t\trespond 404\n\t}}\n\t@pubjson path /status.json /servers.json /usage.json /quota.json\n\thandle @pubjson {{\n\t\tbasic_auth {{\n\t\t\tadmin {pw}\n\t\t}}\n\t\theader Cache-Control "no-store"\n\t\troot * /opt/web-data\n\t\tfile_server\n\t}}\n\thandle {{\n\t\tbasic_auth {{\n\t\t\tadmin {pw}\n\t\t}}\n\t\theader Cache-Control "no-store"\n\t\troot * /opt/web\n\t\tfile_server\n\t}}\n}}\n\n:80 {{\n\tredir https://localhost:8443{{uri}} 308\n}}\n\nhttps://localhost:8443 {{\n\ttls internal\n\timport app\n}}\n'
    cp = Path("/etc/caddy/Caddyfile"); cp.write_text(legacy_caddy); os.chown(cp, 0, 0); cp.chmod(0o644)
    udir = Path("/tmp/suite7-units"); shutil.rmtree(udir, ignore_errors=True); udir.mkdir(parents=True)
    for u, body in (("admin.service", "[Service]\nExecStart=/usr/bin/python3 /opt/web/admin.py\n"), ("caddy.service", "[Service]\nUser=root\nExecStart=/usr/local/bin/caddy run --config /etc/caddy/Caddyfile\n"), ("sing-box.service", "[Service]\nUser=root\nExecStart=/opt/sing-box/sing-box run -c /opt/sing-box/config.json\n")): (udir / u).write_text(body)
    sys_cmds = []
    hrun = lambda cmd, **kw: (sys_cmds.append(list(cmd)), subprocess.CompletedProcess(cmd, 0, "", ""))[1] if (cmd and cmd[0] == "systemctl") else subprocess.run(cmd, **kw)
    qflag = Path("/var/lib/ownline/quota-paused"); qflag.unlink(missing_ok=True)
    sync_kw = dict(unit_dir=udir, caddyfile=cp, singbox_dir="/opt/sing-box", singbox_log="/var/log/sing-box.log", quota_pause_flag=qflag, caddy_lib_dir="/var/lib/caddy", caddy_bin="/usr/local/bin/caddy", singbox_bin="/opt/sing-box/sing-box")
    ap = cp_p = None
    try:
        res = rel.sync_host_config("/opt/web", runner=hrun, ensure_accounts=True, **sync_kw)
        assert res["changed"] and res["caddyfile_updated"] and res["units_updated"] == ["admin.service", "caddy.service", "sing-box.service"]
        assert "ConditionPathExists=!/var/lib/ownline/quota-paused" in (sbu := (udir / "sing-box.service").read_text()) and "User=sing-box" in sbu
        assert stat.S_IMODE(sb_cfg.stat().st_mode) == 0o640 and grp.getgrgid(sb_cfg.stat().st_gid).gr_name == "sing-box"
        assert stat.S_IMODE(Path("/var/log/sing-box.log").stat().st_mode) == 0o640 and pwd.getpwuid(Path("/var/log/sing-box.log").stat().st_uid).pw_name == "sing-box"
        assert run_cmd(["su", "-s", "/bin/sh", "sing-box", "-c", "/opt/sing-box/sing-box check -c /opt/sing-box/config.json"], check=False).returncode == 0
        assert stat.S_IMODE(cp.stat().st_mode) == 0o640 and grp.getgrgid(cp.stat().st_gid).gr_name == "caddy" and ":80 {" not in cp.read_text() and "handle_errors {" in cp.read_text()
        ap = start_proc(["python3", "/opt/web/admin.py"], "/tmp/suite7-admin.log"); wait_tcp("127.0.0.1", 8099)
        cp_p = start_proc(["su", "-s", "/bin/sh", "caddy", "-c", "HOME=/var/lib/caddy XDG_DATA_HOME=/var/lib/caddy/.local/share XDG_CONFIG_HOME=/var/lib/caddy/.config /usr/local/bin/caddy run --config /etc/caddy/Caddyfile --adapter caddyfile"], "/tmp/suite7-caddy.log"); wait_tcp("127.0.0.1", 8443)
        assert port_closed(80) and https_get_local("/")[0] == 401 and "server" not in https_get_local("/")[1] and https_get_local("/", "suite7-secret")[0] == 200 and "OwnLine-Suite7" in https_get_local("/", "suite7-secret")[2]
        stop_proc(cp_p); stop_proc(ap); cp_p = ap = None
        qflag.write_text("1"); (udir / "sing-box.service").write_text("[Service]\nUser=root\n"); sys_cmds.clear()
        assert rel.sync_host_config("/opt/web", runner=hrun, ensure_accounts=False, **sync_kw)["quota_paused"] and ["systemctl", "stop", "sing-box"] in sys_cmds and ["systemctl", "restart", "sing-box"] not in sys_cmds
        qflag.unlink(missing_ok=True); cust = "custom.example.com {\n\trespond 200\n}\n"; cp.write_text(cust)
        assert rel.sync_host_config("/opt/web", runner=hrun, ensure_accounts=False, **sync_kw)["caddyfile_skipped_custom"] and cp.read_text() == cust
        cp.write_text(legacy_caddy); cp.chmod(0o644); old_u = "[Service]\nUser=root\n"; (udir / "caddy.service").write_text(old_u); failed = False
        try: rel.sync_host_config("/opt/web", runner=lambda cmd, **kw: (_ for _ in ()).throw(subprocess.CalledProcessError(1, cmd)) if cmd == ["systemctl", "restart", "caddy"] else hrun(cmd, **kw), ensure_accounts=False, **sync_kw)
        except subprocess.CalledProcessError: failed = True
        assert failed and (udir / "caddy.service").read_text() == old_u and cp.read_text() == legacy_caddy
        return {"ok": True, "nonroot_singbox_check": True, "unprivileged_caddy_401_stealth": True, "port80_closed": True, "quota_paused_respected": True, "custom_caddyfile_skipped": True, "rollback_restored": True}
    finally: qflag.unlink(missing_ok=True); stop_proc(cp_p); stop_proc(ap); shutil.rmtree(udir, ignore_errors=True)

def run_suite_6_dns(priv1, pub1):
    echo = _EchoServer(); echo.start()
    ov_doh, cn_doh = _BaseDohServer("1.1.1.1", OVERSEAS_RECORDS, "p4-doh"), _BaseDohServer("223.5.5.5", {"cn.qq.com": "10.203.0.2"}, "p4-cn-doh")
    ov_doh.prepare_cert(); cn_doh.prepare_cert(); run_cmd(["update-ca-certificates"]); ov_doh.start(update_ca=False); cn_doh.start(update_ca=False)
    cn_udp53, stun_c = _UdpCanary([("223.5.5.5", 53), ("119.29.29.29", 53), ("114.114.114.114", 53)], "dns"), _UdpCanary([("10.203.0.2", 3478), ("10.203.0.2", 19302)], "stun")
    cn_udp53.start(); stun_c.start(); isp_proxy = _MockWebshareProxy(); isp_proxy.start()
    wp = free_port(); warp_proxy = _MockWebshareProxy("127.0.0.1", wp, free_port(), "10.205.0.2", "warpu", "warpp"); warp_proxy.start()
    cam_dir, mh_dir = tempfile.mkdtemp(prefix="p4-s6-cam-"), tempfile.mkdtemp(prefix="p4-s6-mh-"); shutil.copy("/etc/mihomo/geoip.metadb", os.path.join(mh_dir, "geoip.metadb"))
    cam_proc = exit_proc = mh_proc = sb_cli = None
    try:
        cam_proc = start_cam_caddy(cam_dir, "/tmp/s6-cam-caddy.log")
        base = {"name": "sv-exit", "host": "10.201.0.1", "port": 10443, "uuid": U1, "pbk": pub1, "sid": "abcd1234", "sni": "camouflage.local", "role": "exit", "health": "ok"}
        wcfg = {"type": "socks", "server": "127.0.0.1", "server_port": wp}
        specs = [("plain", templates.exit_config(10443, U1, "camouflage.local", priv1, "abcd1234"), dict(base), "10.203.0.2", "10.203.0.2"), ("warp", templates.exit_config(10443, U1, "camouflage.local", priv1, "abcd1234", warp=wcfg), dict(base, warp_enabled=True, warp=wcfg), "10.203.0.2", "10.205.0.2"), ("isp", templates.exit_config(10443, U1, "camouflage.local", priv1, "abcd1234", isp=ISP_SK), dict(base, isp=ISP_SK), "10.204.0.2", "10.204.0.2")]
        results, fnet = {}, ipaddress.ip_network("198.18.0.0/16")
        for mname, ecfg, mnode, exp_echo, exp_ai in specs:
            Path("/opt/sing-box/config.json").write_text(json.dumps(ecfg))
            exit_proc = start_proc(["/usr/local/bin/sing-box", "run", "-c", "/opt/sing-box/config.json"], f"/tmp/s6-sb-{mname}.log"); wait_tcp("10.201.0.1", 10443)
            mp, mdp = free_port(), free_port(); mcp = os.path.join(mh_dir, f"{mname}.yaml"); Path(mcp).write_text(make_single_mihomo_yaml(mnode, mp, pub1, dns_port=mdp, profile="all"))
            mh_proc = start_proc(["/usr/local/bin/mihomo", "-d", mh_dir, "-f", mcp], f"/tmp/s6-mh-{mname}.log"); wait_tcp("127.0.0.1", mp); wait_tcp("127.0.0.1", mdp)
            db, ev0 = ov_doh.queries, len(ov_doh.queried_events)
            assert socks5_get("127.0.0.1", mp, "http://echo.overseas.test:18080/ip")[:2] == (0, exp_echo) and socks5_get("127.0.0.1", mp, "http://api.openai.com:18080/ip")[:2] == (0, exp_ai) and http_proxy_get("127.0.0.1", mp, "http://echo.overseas.test:18080/ip")[:2] == (0, exp_echo)
            ldom = f"n{random.randint(100000, 999999)}_{mname}.leakcheck.test"
            for qn in (ldom, "cn.qq.com"):
                for qt in (1, 28, 16, 65):
                    ru, rt = _dns_q("udp", "127.0.0.1", mdp, qn, qt), _dns_q("tcp", "127.0.0.1", mdp, qn, qt)
                    if qn == ldom and qt == 1:
                        for pkt in (ru, rt): assert (fip := _extract_first_a_ip(pkt)) and ipaddress.ip_address(fip) in fnet
                    elif qn == ldom and qt == 16: assert b"ok-overseas" in ru and b"ok-overseas" in rt
            assert (ldom, 16) in ov_doh.queried and (ldom, 16) not in cn_doh.queried and (ldom, 65) not in cn_doh.queried and not cn_udp53.hits
            stun_blk = False
            if mname == "plain":
                echo.reset_counts(); stun_c.reset_counts(); assert "UDP:ping" in socks5_try_udp_associate("127.0.0.1", mp, "10.203.0.2", 19999) and echo.udp_hits >= 1
                for sp in (3478, 19302): socks5_try_udp_associate("127.0.0.1", mp, "10.203.0.2", sp, timeout=0.5)
                assert not stun_c.hits; stun_blk = True
            scp = free_port(); spath = f"/tmp/s6-sb-cli-{mname}.json"; Path(spath).write_text(json.dumps(verify._client_cfg(mnode, scp)))
            sb_cli = start_proc(["/usr/local/bin/sing-box", "run", "-c", spath], f"/tmp/s6-sb-cli-{mname}.log"); wait_tcp("127.0.0.1", scp); hb = ov_doh.queries
            for hd in (("hijack-warp.overseas.test", "hijack-ai.openai.com") if mname == "warp" else (f"hijack-{mname}.overseas.test",)): assert _extract_first_a_ip(_socks5_dns_tcp_query("127.0.0.1", scp, "8.8.8.8", 53, hd)) == "10.203.0.2"
            assert ov_doh.queries > hb; udp_zero = False
            if mname == "isp":
                echo.reset_counts(); socks5_try_udp_associate("127.0.0.1", scp, "udp-blocked.overseas.test", 19999, timeout=0.5); time.sleep(0.1)
                assert "udp-blocked.overseas.test" not in [q for q, _ in ov_doh.queried] and echo.udp_hits == 0; udp_zero = True
            stop_proc(sb_cli); sb_cli = None; mevs = ov_doh.queried_events[ev0:]
            if mname == "isp":
                for dom in ("echo.overseas.test", "api.openai.com", "hijack-isp.overseas.test"): assert (ips := [ip for ip, q, _ in mevs if q == dom]) and all(ip == "10.204.0.2" for ip in ips)
            elif mname == "warp":
                for dom, ok_ips in (("api.openai.com", {"10.205.0.2"}), ("hijack-warp.overseas.test", {"127.0.0.1", "1.1.1.1"}), ("hijack-ai.openai.com", {"10.205.0.2"})): assert (ips := [ip for ip, q, _ in mevs if q == dom]) and all(ip in ok_ips for ip in ips)
            assert ov_doh.queries > db
            results[mname] = {"echo_ip": exp_echo, "ai_ip": exp_ai, "http_proxy_ip": exp_echo, "overseas_doh_delta": ov_doh.queries - db, "sb_hijack_ok": True, "stun_udp_blocked": stun_blk, "udp_zero_doh_waste": udp_zero}
            if mname != "isp": stop_proc(mh_proc); stop_proc(exit_proc); mh_proc = exit_proc = None
        def _probe_dns_drop():
            for dom in ("echo.overseas.test", "api.openai.com"): assert socks5_get("127.0.0.1", mp, f"http://{dom}:18080/ip", timeout=1.5)[0] != 0
            for qn in (f"drop{random.randint(100000, 999999)}.leakcheck.test", "cn.qq.com"):
                for qt in (1, 28, 16): _dns_q("udp", "127.0.0.1", mdp, qn, qt, 1.0); _dns_q("tcp", "127.0.0.1", mdp, qn, qt, 1.0)
        _measure_leak(["-d", "10.202.0.2", "-p", "tcp", "--dport", "11080", "-j", "DROP"], "suite6_dns_drop", echo, _probe_dns_drop)
        stop_proc(mh_proc); stop_proc(exit_proc); mh_proc = exit_proc = None
        assert not cn_udp53.hits and not [(q, t) for q, t in cn_doh.queried if not (q == "cn.qq.com" or q.endswith(".cn.qq.com"))] and ov_doh.queries > 0
        return {"ok": True, "modes": results, "cn_udp53_leaks": 0, "cn_doh_non_cn_leaks": 0, "cn_doh_queries": cn_doh.queries, "overseas_doh_queries": ov_doh.queries, "isp_drop_native_leak_bytes": 0}
    finally:
        for p in (sb_cli, mh_proc, exit_proc, cam_proc): stop_proc(p)
        for s in (warp_proxy, isp_proxy, stun_c, cn_udp53, cn_doh, ov_doh, echo): s.stop()
        shutil.rmtree(cam_dir, ignore_errors=True); shutil.rmtree(mh_dir, ignore_errors=True)

priv1, pub1 = gen_reality_pair(); priv2, pub2 = gen_reality_pair()
ONLY, suites_out = os.environ.get("OWNLINE_PHASE4_SUITE", "all"), {}
if ONLY == "all":
    suites_out.update(suite1_singbox_reconcile=run_suite_1(priv1, pub1, priv2, pub2), suite2_caddy_stealth_admin=run_suite_2(), suite3_mihomo_profiles=run_suite_3(pub1), suites4_5_6_dataplane_chaos=run_suites_4_5_6(priv1, pub1, priv2, pub2))
if ONLY in ("all", "suite6_dns_antileak_e2e"): suites_out["suite6_dns_antileak_e2e"] = run_suite_6_dns(priv1, pub1)
if ONLY in ("all", "suite7_hot_upgrade_host_sync"): suites_out["suite7_hot_upgrade_host_sync"] = run_suite_7(priv1, pub1)
print("PHASE4_REPORT_JSON:" + json.dumps({"ok": True, "suites": suites_out}, ensure_ascii=False))
'''


def _run_lab_docker(image: str, preamble: str, script: str, marker: str, extra_args: tuple[str, ...] = ()):
    proc = subprocess.run(["docker", "run", "--rm", *extra_args, "-i", "--network", "none", "--cap-add", "NET_ADMIN", image, "python3", "-"], input=preamble + script, text=True, capture_output=True, check=False, timeout=240)
    if proc.returncode != 0: sys.stderr.write(proc.stdout + proc.stderr); return proc.returncode or 1, None
    report = next((json.loads(ln[len(marker):]) for ln in proc.stdout.splitlines() if ln.startswith(marker)), None)
    if not report or not report.get("ok"): sys.stderr.write(proc.stdout + proc.stderr); return 1, None
    return 0, report


def _build_bundle(ownlined_bin: str | None = None) -> bytes:
    buf, filt = io.BytesIO(), (lambda ti: None if "__pycache__" in ti.name or ti.name.endswith(".pyc") else ti)
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        for p in sorted((ROOT / "server").glob("*.py")): tf.add(p, arcname=p.relative_to(ROOT / "server"))
        for d in ("nodekit", "providers"):
            if (src := ROOT / "server" / d).exists(): tf.add(src, arcname=d, filter=filt)
        for h in ("index.html", "change-password.html"):
            if (p := ROOT / "web" / h).exists(): tf.add(p, arcname=h)
        tf.add(ROOT / "deploy" / "install.sh", arcname="install.sh"); tf.add(ROOT / "deploy", arcname="deploy", filter=filt)
        if ownlined_bin and Path(ownlined_bin).is_file():
            tf.add(ownlined_bin, arcname="ownlined")
    return buf.getvalue()


def main() -> int:
    p = argparse.ArgumentParser(description="Run Phase 4 real-binary Docker chaos lab verification.")
    p.add_argument("--image", default="ownline-phase4-lab:latest"); p.add_argument("--suite", default="all", choices=("all", "suite6_dns_antileak_e2e", "suite7_hot_upgrade_host_sync")); p.add_argument("--engine", default="go", choices=("go", "python")); p.add_argument("--ownlined", default=None); p.add_argument("--json", action="store_true")
    a = p.parse_args()
    pre = f"import base64, os, pathlib\nos.environ['OWNLINE_PHASE4_SUITE'] = {a.suite!r}\nos.environ['OWNLINE_PHASE4_ENGINE'] = {a.engine!r}\npathlib.Path('/tmp/ownline-src.tgz').write_bytes(base64.b64decode({base64.b64encode(_build_bundle(a.ownlined)).decode('ascii')!r}))\n"
    rc, report = _run_lab_docker(a.image, pre, _CONTAINER_SCRIPT, "PHASE4_REPORT_JSON:", ("--pull=never", "--cap-add", "NET_RAW"))
    if rc != 0 or not report: return rc or 1
    if a.json: print(json.dumps(report, ensure_ascii=False, indent=2)); return 0
    s = report["suites"]
    if "suite1_singbox_reconcile" in s:
        s1, s2, s3, s456 = s["suite1_singbox_reconcile"], s["suite2_caddy_stealth_admin"], s["suite3_mihomo_profiles"], s["suites4_5_6_dataplane_chaos"]
        print(f"[PASS] Suite 1: sing-box 1.14.4 check + reconcile ({s1['checked_configs']} configs)\n[PASS] Suite 2: caddy 2.10.2 stealth + admin.py (port80_closed={s2['port80_closed']}, server_header_stripped={s2['server_header_stripped']}, sr_conf={s2.get('shadowrocket_conf_ok')})\n[PASS] Suite 3: mihomo v1.19.34 -t profiles={','.join(s3['validated_profiles'])}\n[PASS] Suite 4: E2E mihomo+sing-box -> ISP SOCKS5/HTTP & UDP blocked (udp_escaped={s456['suite4']['udp_escaped']})\n[PASS] Suite 5: iptables + tcpdump fail-closed proof (native_leak_bytes={s456['suite5']['native_leak_bytes']}, modes={','.join(s456['suite5']['modes_tested'])})\n[PASS] Suite 6: chaos ({s456['suite6']['chaos_method']}) HY2+failover + real verify/repair (honest_fail={s456['suite6']['repair_fail_honest']})")
    if "suite6_dns_antileak_e2e" in s:
        sd = s["suite6_dns_antileak_e2e"]
        print(f"[PASS] Suite 6 (DNS Anti-Leak): modes={','.join(sd['modes'].keys())}, cn_udp53_leaks={sd['cn_udp53_leaks']}, cn_doh_non_cn_leaks={sd['cn_doh_non_cn_leaks']}, overseas_doh_queries={sd['overseas_doh_queries']}, isp_drop_native_leak_bytes={sd['isp_drop_native_leak_bytes']}")
    if "suite7_hot_upgrade_host_sync" in s:
        s7 = s["suite7_hot_upgrade_host_sync"]
        print(f"[PASS] Suite 7: hot-upgrade host sync (nonroot_singbox={s7['nonroot_singbox_check']}, caddy_401_stealth={s7['unprivileged_caddy_401_stealth']}, quota_paused={s7['quota_paused_respected']}, rollback={s7['rollback_restored']})")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
