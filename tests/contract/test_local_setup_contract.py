"""Black-box Go local setup HTTP contract tests."""
from __future__ import annotations

import http.client
import json
import sys
import tempfile
import unittest
import urllib.parse
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from harness import LocalSetupProcess, local_targets  # noqa: E402


def _req(origin: str, method: str, path: str, *, token: str = "", body: dict | None = None, origin_hdr: str | None = None, extra_headers: dict[str, str] | None = None):
    u = urllib.parse.urlsplit(origin)
    conn = http.client.HTTPConnection(u.hostname, u.port, timeout=5.0)
    hdrs = {"Host": u.netloc}
    if token:
        hdrs["Cookie"] = f"ownline_setup_{u.port}={token}"
    if origin_hdr is not None:
        hdrs["Origin"] = origin_hdr
    raw = None
    if body is not None:
        raw = json.dumps(body).encode("utf-8")
        hdrs["Content-Type"] = "application/json"
    if extra_headers:
        hdrs.update(extra_headers)
    try:
        conn.request(method, path, body=raw, headers=hdrs)
        resp = conn.getresponse()
        data = resp.read()
        return resp.status, {k.lower(): v for k, v in resp.getheaders()}, data
    finally:
        conn.close()


class BlackBoxLocalSetupContractTests(unittest.TestCase):
    def test_dual_target_local_setup_http_parity(self):
        for target in local_targets():
            with self.subTest(target=target), tempfile.TemporaryDirectory() as td:
                state_file = Path(td) / "local_agent.json"
                diag_log = Path(td) / "local_diag.jsonl"
                proc = LocalSetupProcess(target, state_file, diag_log)
                with proc as info:
                    origin, token = info["origin"], info["token"]
                    u = urllib.parse.urlsplit(origin)

                    # 1. GET / sets HttpOnly port-scoped ownline_setup_<port> cookie and serves local-setup.html
                    st, hdrs, raw = _req(origin, "GET", "/")
                    self.assertEqual(st, 200, target)
                    self.assertIn(f"ownline_setup_{u.port}=", hdrs.get("set-cookie", ""), target)
                    self.assertIn('id="no-server-guide"', raw.decode("utf-8", "replace"), target)

                    # 2. GET /vault serves local-vault.html
                    st, _, _ = _req(origin, "GET", "/vault")
                    self.assertEqual(st, 200, target)

                    # 3. Unauthorized GET /api/status rejected with 403
                    st, _, _ = _req(origin, "GET", "/api/status")
                    self.assertEqual(st, 403, target)

                    # 4. Authorized GET /api/status returns idle
                    st, _, raw = _req(origin, "GET", "/api/status", token=token)
                    self.assertEqual(st, 200, target)
                    self.assertEqual(json.loads(raw)["state"], "idle", target)

                    # 5. POST without Origin rejected with 403
                    st, _, _ = _req(origin, "POST", "/api/vault/clear", token=token, body={})
                    self.assertEqual(st, 403, target)

                    # 6. POST /api/probe-ports on loopback daemon port
                    st, _, raw = _req(origin, "POST", "/api/probe-ports", token=token, origin_hdr=origin, body={"host": "127.0.0.1", "ports": [u.port]})
                    self.assertEqual(st, 200, target)
                    pr = json.loads(raw)
                    self.assertTrue(pr.get("all_open"), f"{target}: {pr}")
                    self.assertEqual(pr["results"][0]["status"], "open", target)

                    # 7. Vault request -> status -> submit -> handles -> clear
                    st, _, raw = _req(origin, "POST", "/api/vault/request", token=token, origin_hdr=origin, body={"slot": "panel_auth", "label": "contract"})
                    self.assertEqual(st, 201, target)
                    rid = json.loads(raw)["request_id"]

                    st, _, raw = _req(origin, "GET", f"/api/vault/status?id={rid}", token=token)
                    self.assertEqual(st, 200, target)
                    self.assertEqual(json.loads(raw)["state"], "pending", target)

                    st, _, raw = _req(origin, "POST", "/api/vault/submit", token=token, origin_hdr=origin, body={
                        "request_id": rid,
                        "payload": {"username": "admin", "password": "Contract#Password2026"},
                    })
                    self.assertEqual(st, 200, target)
                    handle = json.loads(raw)["handle"]
                    self.assertTrue(handle.startswith("vh_"), target)

                    st, _, raw = _req(origin, "GET", "/api/vault/handles", token=token)
                    self.assertEqual(st, 200, target)
                    self.assertNotIn("Contract#Password2026", raw.decode("utf-8"), target)

                    st, _, raw = _req(origin, "POST", "/api/vault/clear", token=token, origin_hdr=origin, body={})
                    self.assertEqual(st, 200, target)
                    self.assertEqual(json.loads(raw)["cleared"], 1, target)

                    # 8. Capabilities, UX episode & summary (JSON + HTML), diag events
                    st, _, raw = _req(origin, "GET", "/api/capabilities", token=token)
                    self.assertEqual(st, 200, target)
                    self.assertGreaterEqual(len(json.loads(raw)["capabilities"]), 4, target)

                    st, _, _ = _req(origin, "POST", "/api/ux/episode", token=token, origin_hdr=origin, body={"episode": "setup_server", "outcome": "direct_hit"})
                    self.assertEqual(st, 200, target)

                    st, _, raw = _req(origin, "GET", "/api/ux/summary", token=token)
                    self.assertEqual(st, 200, target)
                    self.assertGreaterEqual(json.loads(raw)["episode_count"], 1, target)

                    st, hdrs, _ = _req(origin, "GET", "/api/ux/summary?format=html", token=token)
                    self.assertEqual(st, 200, target)
                    self.assertIn("text/html", hdrs.get("content-type", ""), target)

                    st, _, raw = _req(origin, "GET", "/api/diag/events?limit=20", token=token)
                    self.assertEqual(st, 200, target)
                    self.assertIsInstance(json.loads(raw)["events"], list, target)

                    # 9. POST /api/quit cleanly exits and removes state file
                    st, _, _ = _req(origin, "POST", "/api/quit", token=token, origin_hdr=origin, body={})
                    self.assertEqual(st, 200, target)
                    self.assertEqual(proc.wait_exit(timeout=5.0), 0, target)
                    self.assertFalse(state_file.exists(), f"{target} did not remove state file on /api/quit")


if __name__ == "__main__":
    unittest.main()
