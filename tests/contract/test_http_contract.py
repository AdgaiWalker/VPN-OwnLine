"""Black-box HTTP control-plane contract tests (zero imports of server/nodekit)."""
from __future__ import annotations

import http.client
import json
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from harness import ControlPlaneProcess, active_targets  # noqa: E402


def _req(host: str, port: int, method: str, path: str, body: str | None = None, headers: dict[str, str] | None = None) -> tuple[int, dict[str, str], bytes]:
    conn = http.client.HTTPConnection(host, port, timeout=5.0)
    hdrs = {"Host": f"{host}:{port}"}
    if headers:
        hdrs.update(headers)
    if body is not None and "Content-Type" not in hdrs:
        hdrs["Content-Type"] = "application/json"
    try:
        conn.request(method, path, body=body.encode("utf-8") if body is not None else None, headers=hdrs)
        resp = conn.getresponse()
        raw = resp.read()
        resp_hdrs = {k.lower(): v for k, v in resp.getheaders()}
        return resp.status, resp_hdrs, raw
    finally:
        conn.close()


class BlackBoxHTTPContractTests(unittest.TestCase):
    def test_core_http_parity_headers_and_redlines(self):
        for target in active_targets():
            with self.subTest(target=target), tempfile.TemporaryDirectory() as td:
                data_dir = Path(td)
                with ControlPlaneProcess(target, data_dir) as (host, port):
                    # 1. Dual /api/* and bare prefix parity on /ping
                    for path in ("/ping", "/api/ping"):
                        st, hdrs, _ = _req(host, port, "GET", path)
                        self.assertEqual(st, 204, f"{target} {path}")
                        self.assertEqual(hdrs.get("access-control-allow-origin"), "*")
                        self.assertIn("no-store", hdrs.get("cache-control", ""))

                    # 2. Password state & gate when no initial password marker
                    for path in ("/password/state", "/api/password/state"):
                        st, hdrs, raw = _req(host, port, "GET", path)
                        self.assertEqual(st, 200, f"{target} {path}")
                        payload = json.loads(raw.decode("utf-8"))
                        self.assertTrue(payload.get("ok"))
                        self.assertFalse(payload.get("required"))
                        self.assertEqual(hdrs.get("x-content-type-options"), "nosniff")
                        self.assertEqual(hdrs.get("x-frame-options"), "DENY")
                        self.assertEqual(hdrs.get("referrer-policy"), "no-referrer")
                        self.assertIn("no-store", hdrs.get("cache-control", ""))

                    st, _, _ = _req(host, port, "GET", "/password-gate")
                    self.assertEqual(st, 204)

                    # 3. /nodes and /status.json parity
                    for path in ("/nodes", "/api/nodes"):
                        st, _, raw = _req(host, port, "GET", path)
                        self.assertEqual(st, 200, f"{target} {path}")
                        self.assertIsInstance(json.loads(raw.decode("utf-8")), list)

                    # Missing status.json returns 404; once written returns 200 on both bare and /api/*
                    st, _, _ = _req(host, port, "GET", "/status.json")
                    self.assertEqual(st, 404, f"{target} missing /status.json should be 404")
                    (data_dir / "status.json").write_text('{"ok": true, "nodes": []}', encoding="utf-8")
                    for path in ("/status.json", "/api/status.json"):
                        st, _, raw = _req(host, port, "GET", path)
                        self.assertEqual(st, 200, f"{target} {path}")
                        self.assertTrue(json.loads(raw.decode("utf-8")).get("ok"))

                    # 4. Expanded read-only endpoints parity (/api/* and bare)
                    for base, required_keys in (
                        ("/settings", ("ok", "version", "quota_threshold")),
                        ("/relay/status", ("ok", "configured", "auto_failover")),
                        ("/quota/guard", ("ok", "watermarks", "usage_fresh", "guards")),
                        ("/system/version", ("ok", "version", "app")),
                        ("/probe/vantage", ("ok", "vantage")),
                        ("/ux/summary", ("ok", "episode_count", "friction_signals", "experience_scorecard")),
                        ("/feedback", ("ok", "feedback")),
                    ):
                        for path in (base, f"/api{base}"):
                            st, hdrs, raw = _req(host, port, "GET", path)
                            self.assertEqual(st, 200, f"{target} {path}")
                            self.assertEqual(hdrs.get("x-content-type-options"), "nosniff", f"{target} {path}")
                            payload = json.loads(raw.decode("utf-8"))
                            self.assertTrue(payload.get("ok"), f"{target} {path}: {payload}")
                            for key in required_keys:
                                self.assertIn(key, payload, f"{target} {path} missing key {key}")

                    # 5. /feedback POST with secret redaction & GET verification
                    st, _, raw = _req(
                        host,
                        port,
                        "POST",
                        "/api/feedback",
                        json.dumps({
                            "type": "bug",
                            "message": "err AKIDCONTRACTSECRET9988 password=ContractPass99 isp=198.51.100.8:8080:webu:webpass456 raw=webu2:webpass789@198.51.100.9:8081",
                            "diagnostics": {"secret_key": "raw-diag-secret", "version": "v0.9.4"},
                        }),
                    )
                    self.assertEqual(st, 200, f"{target} POST /api/feedback: {raw}")
                    self.assertTrue(json.loads(raw.decode("utf-8")).get("ok"))

                    st, _, raw = _req(host, port, "GET", "/api/feedback")
                    self.assertEqual(st, 200, f"{target} GET /api/feedback")
                    fb_text = raw.decode("utf-8")
                    self.assertNotIn("AKIDCONTRACTSECRET9988", fb_text, f"{target} leaked AKID in /feedback")
                    self.assertNotIn("ContractPass99", fb_text, f"{target} leaked password in /feedback")
                    self.assertNotIn("webpass456", fb_text, f"{target} leaked webshare host:port:user:pass in /feedback")
                    self.assertNotIn("webpass789", fb_text, f"{target} leaked user:pass@host:port in /feedback")
                    self.assertNotIn("raw-diag-secret", fb_text, f"{target} leaked diagnostics secret in /feedback")
                    self.assertIn("[REDACTED]", fb_text, f"{target} missing redaction marker")

                    # 6. Cross-site POST rejected with 403
                    st, _, _ = _req(host, port, "POST", "/api/resetpw", "{}", headers={"Sec-Fetch-Site": "cross-site"})
                    self.assertEqual(st, 403)

                    # 7. Non-object JSON body rejected with 400
                    st, _, _ = _req(host, port, "POST", "/resetpw", "[]")
                    self.assertEqual(st, 400)

                    # 8. Destructive action confirmation redlines
                    st, _, raw = _req(host, port, "POST", "/resetpw", "{}")
                    self.assertEqual(st, 409)
                    self.assertEqual(json.loads(raw.decode("utf-8")).get("code"), "CONFIRMATION_REQUIRED")

                    st, _, _ = _req(host, port, "POST", "/removenode", json.dumps({"name": "demo"}))
                    self.assertNotEqual(st, 200)

                    # 9. Unknown route returns 404 JSON
                    st, _, raw = _req(host, port, "GET", "/nonexistent-route-xyz")
                    self.assertEqual(st, 404)
                    self.assertFalse(json.loads(raw.decode("utf-8")).get("ok"))

                    # 10. Initial password marker enforces 403 gate and 303 redirect
                    (data_dir / ".initial-password-required").write_text("1", encoding="utf-8")
                    st, _, raw = _req(host, port, "GET", "/api/password/state")
                    self.assertEqual(st, 200)
                    self.assertTrue(json.loads(raw.decode("utf-8")).get("required"))
                    st, hdrs, _ = _req(host, port, "GET", "/password-gate")
                    self.assertEqual(st, 303)
                    self.assertEqual(hdrs.get("location"), "/change-password")
                    st, _, _ = _req(host, port, "GET", "/api/nodes")
                    self.assertEqual(st, 403)


if __name__ == "__main__":
    unittest.main()
