"""Black-box HTTP control-plane contract tests (zero imports of server/nodekit)."""
from __future__ import annotations

import http.client
import base64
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
                            "message": "err AKIDCONTRACTSECRET9988 password=ContractPass99 isp=198.51.100.8:8080:webu:webpass456 raw=webu2:webpass789@198.51.100.9:8081 br=198.51.100.10:8080:webb:br[1]pw",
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
                    self.assertNotIn("br[1]pw", fb_text, f"{target} leaked bracketed proxy password in /feedback")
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
                    st, _, raw = _req(host, port, "GET", "/api/user")
                    self.assertEqual(st, 200, f"{target} /api/user should be exempt under initial password marker")
                    self.assertTrue(json.loads(raw.decode("utf-8")).get("ok"))
                    st, _, _ = _req(host, port, "POST", "/api/rotate", "{}")
                    self.assertEqual(st, 403, f"{target} POST /api/rotate must be blocked under initial password marker")

    def test_m3_batch_abc_subscriptions_join_and_27_field_nodes_parity(self):
        sub_tok = "a1b2c3d4e5f60718293a4b5c6d7e8f90" * 2
        # Realistic 27-field walker-sv layout: VLESS omits "enabled" (must default True) + companion HY2 sharing group_id
        seed_nodes = [
            {
                "name": "US-SV-1",
                "host": "203.0.113.10",
                "port": 443,
                "role": "exit",
                "group_id": "grp-sv-01",
                "local": True,
                "hy2_enabled": True,
                "warp_enabled": False,
                "uuid": "11111111-1111-4111-8111-111111111111",
                "pbk": "testPublicKeyBase64Value",
                "sid": "abcd1234",
                "sni": "www.apple.com",
                "exit_ip": "203.0.113.10",
                "exit_country": "US",
                "health": "ok",
                "health_detail": "ok",
                "provenance_id": "203.0.113.10",
                "quota_control_managed": True,
                "source": "managed",
                "ssh_user": "root",
            },
            {
                "name": "US-SV-1-HY2",
                "host": "203.0.113.10",
                "port": 443,
                "role": "exit",
                "type": "hysteria2",
                "group_id": "grp-sv-01",
                "local": True,
                "enabled": True,
                "password": "hy2-password-demo",
                "obfs_password": "hy2-obfs-demo",
                "sni": "www.apple.com",
                "exit_ip": "203.0.113.10",
                "exit_country": "US",
                "health": "ok",
            },
        ]
        for target in active_targets():
            with self.subTest(target=target), tempfile.TemporaryDirectory() as td:
                data_dir = Path(td)
                (data_dir / "nodes.json").write_text(json.dumps(seed_nodes), encoding="utf-8")
                (data_dir / "settings.json").write_text(json.dumps({"domain": "v.example.com", "sub_token": sub_tok, "sub_port": 8443}), encoding="utf-8")
                (data_dir / "usage.json").write_text(json.dumps({"_ts": "2026-12-14T00:00:00Z", "203.0.113.10": {"used": 12.5, "total": 1000.0}}), encoding="utf-8")
                (data_dir / "servers.json").write_text(json.dumps({"servers": [{"ip": "203.0.113.10", "region": "硅谷"}]}), encoding="utf-8")
                (data_dir / "quota.json").write_text(json.dumps({"ok": True}), encoding="utf-8")
                (data_dir / "traffic_stats.json").write_text(json.dumps({"ok": True}), encoding="utf-8")

                with ControlPlaneProcess(target, data_dir) as (host, port):
                    # 1. Subscriptions (/s/<token>, clash, shadowrocket) + invalid token 404
                    st, _, _ = _req(host, port, "GET", "/s/deadbeef")
                    self.assertEqual(st, 404, f"{target} bad sub token must be 404")

                    st, hdrs, raw = _req(host, port, "GET", f"/s/{sub_tok}")
                    self.assertEqual(st, 200, f"{target} /s/<tok>")
                    self.assertTrue(len(raw.strip()) > 20, f"{target} empty v2ray sub (omitted enabled bug?)")

                    st, _, raw = _req(host, port, "GET", f"/s/{sub_tok}/clash")
                    self.assertEqual(st, 200, f"{target} /s/<tok>/clash")
                    text = raw.decode("utf-8")
                    self.assertIn("proxies:", text, f"{target} clash missing proxies")
                    self.assertIn("US-SV-1", text, f"{target} clash missing VLESS node with omitted enabled")

                    st, _, raw = _req(host, port, "GET", f"/s/{sub_tok}/shadowrocket")
                    self.assertEqual(st, 200, f"{target} /s/<tok>/shadowrocket")
                    decoded = base64.b64decode(raw.strip()).decode("utf-8")
                    self.assertIn("vless://", decoded, f"{target} shadowrocket must receive a parseable URI list")

                    # 2. Batch A read-only routes
                    for path in ("/api/servers.json", "/api/quota.json", "/api/usage.json", "/api/traffic_stats.json", "/api/traffic/stats", "/api/logs", "/api/feedback/summary", "/api/feedback/analysis", "/api/reconcile/status", "/api/system/dependencies"):
                        st, _, raw = _req(host, port, "GET", path)
                        self.assertEqual(st, 200, f"{target} GET {path}: {raw[:120]}")

                    st, hdrs, raw = _req(host, port, "GET", "/api/qr")
                    if target == "go":
                        self.assertEqual(st, 200, f"{target} GET /api/qr must work without qrencode")
                        self.assertTrue(raw.startswith(b"\x89PNG"), f"{target} /api/qr must return PNG")
                    else:
                        self.assertIn(st, (200, 404), f"{target} GET /api/qr")
                        if st == 200:
                            self.assertTrue(raw.startswith(b"\x89PNG"), f"{target} /api/qr must return PNG")

                    # 3. Batch B writes: /rotate (dry_run + real), /quota/settings, /quota/reconcile, /render
                    st, _, raw = _req(host, port, "POST", "/api/rotate", json.dumps({"dry_run": True}))
                    self.assertEqual(st, 200, f"{target} rotate dry_run")
                    self.assertTrue(json.loads(raw)["dry_run"])

                    st, _, raw = _req(host, port, "POST", "/api/rotate", "{}")
                    self.assertEqual(st, 200, f"{target} rotate live")
                    self.assertIn("/s/", json.loads(raw)["url"])

                    st, _, raw = _req(host, port, "POST", "/api/quota/settings", json.dumps({"threshold": 80}))
                    self.assertEqual(st, 200, f"{target} quota/settings")
                    self.assertEqual(json.loads(raw)["threshold"], 80)

                    st, _, raw = _req(host, port, "POST", "/api/quota/reconcile", json.dumps({"official_gb": 15.0}))
                    self.assertEqual(st, 200, f"{target} quota/reconcile")
                    self.assertTrue(json.loads(raw)["ok"])

                    st, _, raw = _req(host, port, "POST", "/api/render", "{}")
                    self.assertEqual(st, 200, f"{target} render")

                    # 4. Batch C: join token -> GET /join/<tok> -> POST /join/register (one-time consume)
                    st, _, raw = _req(host, port, "POST", "/api/node/join-token", json.dumps({"name": "JP-Join-1", "role": "exit"}))
                    self.assertEqual(st, 200, f"{target} join-token: {raw}")
                    jtok = json.loads(raw)["token"]
                    self.assertEqual(len(jtok), 64)

                    st, _, raw = _req(host, port, "GET", f"/join/{jtok}")
                    self.assertEqual(st, 200, f"{target} GET /join/<tok>")
                    self.assertIn("#!/usr/bin/env bash", raw.decode("utf-8"))

                    st, _, raw = _req(host, port, "POST", "/join/register", json.dumps({
                        "token": jtok, "host": "198.51.100.77", "port": 443,
                        "uuid": "22222222-2222-4222-8222-222222222222",
                        "pbk": "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG",
                        "sid": "1234abcd",
                    }))
                    self.assertEqual(st, 200, f"{target} POST /join/register: {raw}")
                    # Replay must fail with 404 JOIN_TOKEN_EXPIRED
                    st, _, _ = _req(host, port, "POST", "/join/register", json.dumps({"token": jtok, "host": "198.51.100.77"}))
                    self.assertEqual(st, 404, f"{target} join token replay must return 404")

    def test_api_contract_route_index_and_redline_drift(self):
        repo_root = Path(__file__).resolve().parents[2]
        if str(repo_root) not in sys.path:
            sys.path.insert(0, str(repo_root))
        from scripts.sync_contracts import _validate_api_contract

        contract_text = (repo_root / "contracts" / "api-contract.yaml").read_text(encoding="utf-8")
        self.assertEqual(_validate_api_contract(contract_text), [])

        # Missing implemented route must fail.
        missing_diag = contract_text.replace("    - method: POST\n      path: /node/diagnose\n", "", 1)
        self.assertNotEqual(missing_diag, contract_text)
        errs = _validate_api_contract(missing_diag)
        self.assertTrue(any("POST /node/diagnose" in e and "missing route" in e for e in errs), errs)

        # Stale route (including non-GET/POST methods like DELETE) must fail.
        stale_del = contract_text + "    - method: DELETE\n      path: /nodes\n"
        errs = _validate_api_contract(stale_del)
        self.assertTrue(any("DELETE /nodes" in e and "stale route" in e for e in errs), errs)

        # Renamed authenticated_routes section must fail.
        renamed_sec = contract_text.replace("  authenticated_routes:", "  auth_routes:", 1)
        errs = _validate_api_contract(renamed_sec)
        self.assertTrue(any("http.authenticated_routes" in e for e in errs), errs)

        # Drifted confirmation redline metadata must fail.
        bad_redline = contract_text.replace('requires_field: "cleanup_confirmed"', 'requires_field: "force"', 1)
        self.assertNotEqual(bad_redline, contract_text)
        errs = _validate_api_contract(bad_redline)
        self.assertTrue(any("cleanup_confirmed" in e for e in errs), errs)

        # Delegated /s/device/* POST routes must be recognized as live (not stale).
        self.assertIn("path: /s/device/claim", contract_text)
        self.assertEqual(
            [e for e in _validate_api_contract(contract_text) if "/s/device/claim" in e],
            [],
        )


if __name__ == "__main__":
    unittest.main()
