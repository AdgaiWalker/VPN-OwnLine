"""Offline unit and integration tests for P0 novice UX enhancements and harness cleanup."""
from __future__ import annotations

import gc
import http.client
import json
import socket
import subprocess
import tempfile
import threading
import unittest
import warnings
from pathlib import Path

from server.local_setup import _PORT_ERROR_CODES, create_server
from tests.contract.harness import ControlPlaneProcess

ROOT = Path(__file__).resolve().parents[1]


def _run_node_eval(js_code: str) -> dict:
    proc = subprocess.run(
        ["node", "-e", js_code],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
        timeout=15,
        check=False,
    )
    if proc.returncode != 0:
        raise AssertionError(f"node exited {proc.returncode}: {proc.stderr or proc.stdout}")
    return json.loads(proc.stdout)


class P0SetupInputJsTests(unittest.TestCase):
    def test_parse_server_bundle_multiline_cloud_text(self):
        script = r"""
const fs = require('node:fs');
const vm = require('node:vm');
const ctx = { window: {} };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync('web/src/js/00-setup-input.js', 'utf8'), ctx);

const cnBundle = ctx.parseServerBundle([
  '实例名称：新加坡轻量',
  '内网IP：10.0.8.12',
  '公网IP：203.0.113.42',
  '用户名：ubuntu',
  'SSH端口：2222',
  '初始密码：S3cure#Cloud99',
].join('\n'));

const sshCmdBundle = ctx.parseServerBundle('ssh -p 2200 ops@198.51.100.25\nPassword: MyStrong#Pass2026');
const maskedBundle = ctx.parseServerBundle('公网IP: 203.0.113.10\n密码: ******\n用户名: root');
const plainIp = ctx.parseServerBundle('203.0.113.10');
const keyOnly = ctx.parseServerBundle('-----BEGIN OPENSSH PRIVATE KEY-----\nabc123\n-----END OPENSSH PRIVATE KEY-----');
const keyAndHost = ctx.parseServerBundle('公网IP: 198.51.100.77\n-----BEGIN OPENSSH PRIVATE KEY-----\nabc123\n-----END OPENSSH PRIVATE KEY-----');

console.log(JSON.stringify({ cnBundle, sshCmdBundle, maskedBundle, plainIp, keyOnly, keyAndHost }));
"""
        out = _run_node_eval(script)
        cn = out["cnBundle"]
        self.assertTrue(cn["isBundle"])
        self.assertEqual(cn["host"], "203.0.113.42")
        self.assertEqual(cn["username"], "ubuntu")
        self.assertEqual(cn["port"], 2222)
        self.assertEqual(cn["password"], "S3cure#Cloud99")
        self.assertEqual(cn["normalizedAddress"], "ubuntu@203.0.113.42:2222")

        ssh_cmd = out["sshCmdBundle"]
        self.assertTrue(ssh_cmd["isBundle"])
        self.assertEqual(ssh_cmd["host"], "198.51.100.25")
        self.assertEqual(ssh_cmd["username"], "ops")
        self.assertEqual(ssh_cmd["port"], 2200)
        self.assertEqual(ssh_cmd["password"], "MyStrong#Pass2026")

        masked = out["maskedBundle"]
        self.assertTrue(masked["isBundle"])
        self.assertEqual(masked["host"], "203.0.113.10")
        self.assertEqual(masked["password"], "")

        self.assertFalse(out["plainIp"]["isBundle"])
        self.assertEqual(out["plainIp"]["host"], "203.0.113.10")

        self.assertFalse(out["keyOnly"]["isBundle"])
        self.assertTrue(out["keyOnly"]["privateKey"].startswith("-----BEGIN OPENSSH PRIVATE KEY-----"))

        self.assertTrue(out["keyAndHost"]["isBundle"])
        self.assertEqual(out["keyAndHost"]["host"], "198.51.100.77")
        self.assertTrue(out["keyAndHost"]["privateKey"].startswith("-----BEGIN OPENSSH PRIVATE KEY-----"))

    def test_validate_password_strength_matches_err_weak_password(self):
        script = r"""
const fs = require('node:fs');
const vm = require('node:vm');
const ctx = { window: {} };
vm.createContext(ctx);
vm.runInContext(fs.readFileSync('web/src/js/00-setup-input.js', 'utf8'), ctx);

const samples = {
  shortPwd: ctx.validatePasswordStrength('Ab1!short'),
  blocklistShort: ctx.validatePasswordStrength('12345678'),
  blocklistAdmin: ctx.validatePasswordStrength('admin1234567'),
  blocklistPass: ctx.validatePasswordStrength('password1234'),
  repeated: ctx.validatePasswordStrength('aaaaaaaaaaaa'),
  sequential: ctx.validatePasswordStrength('abcdefghijkl'),
  digitsOnly12: ctx.validatePasswordStrength('839201948271'),
  ownlineWeak: ctx.validatePasswordStrength('ownline12345'),
  fairStrong: ctx.validatePasswordStrength('nebula998877'),
  veryStrong: ctx.validatePasswordStrength('K9#mP2$vL7@qR4xW'),
};
console.log(JSON.stringify(samples));
"""
        out = _run_node_eval(script)
        for weak_key in ("shortPwd", "blocklistShort", "blocklistAdmin", "blocklistPass", "repeated", "sequential", "digitsOnly12", "ownlineWeak"):
            res = out[weak_key]
            self.assertFalse(res["ok"], f"{weak_key} should be rejected")
            self.assertEqual(res["code"], "ERR_WEAK_PASSWORD")
            self.assertEqual(res["level"], "weak")
            self.assertTrue(len(res["reasons"]) >= 1)
            self.assertTrue(bool(res["message"]))

        self.assertTrue(out["fairStrong"]["ok"])
        self.assertEqual(out["fairStrong"]["code"], "")
        self.assertIn(out["fairStrong"]["level"], ("fair", "strong"))

        self.assertTrue(out["veryStrong"]["ok"])
        self.assertEqual(out["veryStrong"]["code"], "")
        self.assertEqual(out["veryStrong"]["level"], "strong")
        self.assertEqual(out["veryStrong"]["score"], 4)

    def test_local_setup_paste_assist_populates_host_and_credential(self):
        script = r"""
const fs = require('node:fs');
const vm = require('node:vm');
function mk() {
  return {
    hidden: false, open: false, disabled: false, value: '', textContent: '', type: 'password',
    dataset: {}, children: [], events: {}, attributes: {},
    setAttribute(n, v) { this.attributes[n] = v; },
    getAttribute(n) { return this.attributes[n] || ''; },
    removeAttribute(n) { delete this.attributes[n]; },
    addEventListener(n, fn) { this.events[n] = fn; },
    focus() { this.focused = true; },
    appendChild(c) { this.children.push(c); },
    replaceChildren(...r) { this.children = r; },
  };
}
const html = fs.readFileSync('web/local-setup.html', 'utf8');
const els = Object.fromEntries([...html.matchAll(/<[^>]+id="([^"]+)"[^>]*>/g)].map((m) => [
  m[1], { ...mk(), hidden: /\bhidden\b/.test(m[0]), open: /\bopen\b/.test(m[0]), disabled: /\bdisabled\b/.test(m[0]) },
]));
els['ssh-prompt'].textContent = 'brief';
els.connection.elements = { host: { ...mk(), value: '' }, password: els['ssh-credential'], passphrase: els['ssh-passphrase'] };
els['tencent-credentials'].elements = { secret_id: els['tencent-secret-id'], secret_key: els['tencent-secret-key'] };
const ctx = {
  AbortController, URL, navigator: { clipboard: { writeText: async () => {} } },
  document: { getElementById: (k) => els[k], body: { appendChild() {} }, execCommand: () => false, createElement: () => ({ ...mk(), style: {}, select() {}, remove() {} }) },
  setTimeout() { return 1; }, clearTimeout() {},
  fetch: async () => ({ ok: true, json: async () => ({ state: 'idle' }) }),
};
vm.createContext(ctx);
for (const f of ['00-setup-input.js', 'local-setup.js']) vm.runInContext(fs.readFileSync('web/src/js/' + f, 'utf8'), ctx);
let prevented = false;
els.connection.elements.host.events.paste({
  clipboardData: { getData: () => '公网IP: 203.0.113.55\n用户名: ubuntu\n端口: 2222\n密码: MyPaste#Pass2026' },
  preventDefault() { prevented = true; },
});
console.log(JSON.stringify({
  prevented,
  host: els.connection.elements.host.value,
  password: els['ssh-credential'].value,
  status: els.status.textContent,
}));
"""
        out = _run_node_eval(script)
        self.assertTrue(out["prevented"])
        self.assertEqual(out["host"], "ubuntu@203.0.113.55:2222")
        self.assertEqual(out["password"], "MyPaste#Pass2026")
        self.assertIn("已从粘贴文本自动填入", out["status"])
        self.assertNotIn("MyPaste#Pass2026", out["status"])


class ProbePortsEndpointTests(unittest.TestCase):
    def setUp(self):
        self.server = create_server(0)
        self.thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        self.thread.start()
        self.headers = {
            "Cookie": "ownline_setup=" + self.server.guard.token,
            "Origin": self.server.guard.origin,
            "Content-Type": "application/json",
        }

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=3)

    def _post(self, payload: dict, headers: dict | None = None) -> tuple[int, dict]:
        conn = http.client.HTTPConnection("127.0.0.1", self.server.server_port, timeout=5)
        try:
            conn.request("POST", "/api/probe-ports", body=json.dumps(payload), headers=headers if headers is not None else self.headers)
            resp = conn.getresponse()
            raw = resp.read()
            return resp.status, json.loads(raw.decode("utf-8"))
        finally:
            conn.close()

    def test_probe_ports_requires_session_and_validates_input(self):
        st_unauth, _ = self._post({"host": "127.0.0.1"}, headers={"Content-Type": "application/json"})
        self.assertEqual(st_unauth, 403)
        st_bad_host, _ = self._post({"host": "bad host with spaces"})
        self.assertEqual(st_bad_host, 400)
        st_bad_port, _ = self._post({"host": "127.0.0.1", "ports": [{"port": 70000, "proto": "tcp"}]})
        self.assertEqual(st_bad_port, 400)

    def test_probe_ports_against_loopback_tcp_and_udp_listeners(self):
        tcp_srv = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        tcp_srv.bind(("127.0.0.1", 0))
        tcp_srv.listen(4)
        open_tcp_port = tcp_srv.getsockname()[1]

        closed_sock = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        closed_sock.bind(("127.0.0.1", 0))
        closed_tcp_port = closed_sock.getsockname()[1]
        closed_sock.close()

        udp_echo = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        udp_echo.bind(("127.0.0.1", 0))
        udp_echo.settimeout(2.0)
        open_udp_port = udp_echo.getsockname()[1]

        udp_silent = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
        udp_silent.bind(("127.0.0.1", 0))
        silent_udp_port = udp_silent.getsockname()[1]

        stop_flag = threading.Event()

        def _accept_tcp():
            tcp_srv.settimeout(0.2)
            while not stop_flag.is_set():
                try:
                    c, _ = tcp_srv.accept()
                    c.close()
                except OSError:
                    continue

        def _serve_udp_echo():
            while not stop_flag.is_set():
                try:
                    data, addr = udp_echo.recvfrom(128)
                    udp_echo.sendto(data, addr)
                except OSError:
                    continue

        t_tcp = threading.Thread(target=_accept_tcp, daemon=True)
        t_udp = threading.Thread(target=_serve_udp_echo, daemon=True)
        t_tcp.start()
        t_udp.start()
        try:
            status, body = self._post(
                {
                    "host": "127.0.0.1",
                    "timeout": 0.25,
                    "ports": [
                        {"port": open_tcp_port, "proto": "tcp"},
                        {"port": closed_tcp_port, "proto": "tcp"},
                        {"port": open_udp_port, "proto": "udp"},
                        {"port": silent_udp_port, "proto": "udp"},
                    ],
                }
            )
        finally:
            stop_flag.set()
            tcp_srv.close()
            udp_echo.close()
            udp_silent.close()
            t_tcp.join(timeout=2)
            t_udp.join(timeout=2)

        self.assertEqual(status, 200)
        self.assertEqual(body["probe_source"], "local_host")
        self.assertTrue(body["uncertain"])
        self.assertTrue(bool(body["caveat"]))
        self.assertFalse(body["all_open"])

        by_key = {(r["port"], r["proto"]): r for r in body["results"]}
        self.assertEqual(by_key[(open_tcp_port, "tcp")]["status"], "open")
        self.assertTrue(by_key[(open_tcp_port, "tcp")]["reachable"])
        self.assertTrue(by_key[(open_tcp_port, "tcp")]["firewall_open"])
        self.assertFalse(by_key[(open_tcp_port, "tcp")]["uncertain"])
        self.assertIsNone(by_key[(open_tcp_port, "tcp")]["error_code"])
        self.assertEqual(by_key[(open_tcp_port, "tcp")]["display_label"], "已连通")

        self.assertEqual(by_key[(closed_tcp_port, "tcp")]["status"], "closed")
        self.assertFalse(by_key[(closed_tcp_port, "tcp")]["reachable"])
        self.assertTrue(by_key[(closed_tcp_port, "tcp")]["firewall_open"])
        self.assertFalse(by_key[(closed_tcp_port, "tcp")]["uncertain"])
        self.assertIsNone(by_key[(closed_tcp_port, "tcp")]["error_code"])
        self.assertEqual(by_key[(closed_tcp_port, "tcp")]["display_label"], "防火墙已放行(未监听)")

        self.assertEqual(by_key[(open_udp_port, "udp")]["status"], "open")
        self.assertTrue(by_key[(open_udp_port, "udp")]["reachable"])
        self.assertTrue(by_key[(open_udp_port, "udp")]["firewall_open"])
        self.assertFalse(by_key[(open_udp_port, "udp")]["uncertain"])

        self.assertEqual(by_key[(silent_udp_port, "udp")]["status"], "uncertain")
        self.assertFalse(by_key[(silent_udp_port, "udp")]["reachable"])
        self.assertIsNone(by_key[(silent_udp_port, "udp")]["firewall_open"])
        self.assertTrue(by_key[(silent_udp_port, "udp")]["uncertain"])

    def test_account_modal_rejects_weak_common_password(self):
        script = r"""
const fs = require('node:fs');
const vm = require('node:vm');
const els = {
  'settings-curr-pass': { value: 'OldStrong#Pass123' },
  'settings-username': { value: '' },
  'settings-new-pass': { value: 'password1234' },
  'settings-confirm-pass': { value: 'password1234' },
  'settings-status': { textContent: '', style: {} },
  'settings-btn-save': { disabled: false },
};
let fetched = false;
const ctx = {
  window: {},
  isZh: () => true,
  document: { getElementById: (id) => els[id] || null },
  fetch: async () => { fetched = true; return { ok: true, json: async () => ({ ok: true }) }; },
  setTimeout() { return 1; },
};
vm.createContext(ctx);
vm.runInContext(fs.readFileSync('web/src/js/00-setup-input.js', 'utf8'), ctx);
vm.runInContext(fs.readFileSync('web/src/js/02-account.js', 'utf8'), ctx);
ctx.window.ownlineSaveCredentials({ preventDefault() {} }).then(() => {
  console.log(JSON.stringify({ fetched, status: els['settings-status'].textContent }));
});
"""
        out = _run_node_eval(script)
        self.assertFalse(out["fetched"])
        self.assertIn("常见弱口令", out["status"])

    def test_port_error_codes_align_with_contracts_errors_json(self):
        errors_doc = json.loads((ROOT / "contracts" / "errors.json").read_text(encoding="utf-8"))["errors"]
        for (_port, _proto), code in _PORT_ERROR_CODES.items():
            self.assertIn(code, errors_doc)
            self.assertTrue(errors_doc[code]["uncertain"])


class HarnessResourceWarningTests(unittest.TestCase):
    def test_control_plane_process_emits_zero_resource_warnings(self):
        with tempfile.TemporaryDirectory() as tmp:
            with warnings.catch_warnings(record=True) as caught:
                warnings.simplefilter("always", ResourceWarning)
                with ControlPlaneProcess("python", Path(tmp)) as (host, port):
                    conn = http.client.HTTPConnection(host, port, timeout=2.0)
                    try:
                        conn.request("GET", "/ping")
                        resp = conn.getresponse()
                        resp.read()
                        self.assertEqual(resp.status, 204)
                    finally:
                        conn.close()
                gc.collect()
            res_warnings = [w for w in caught if issubclass(w.category, ResourceWarning)]
            self.assertEqual(res_warnings, [], f"unexpected ResourceWarning(s): {[str(w.message) for w in res_warnings]}")


if __name__ == "__main__":
    unittest.main()
