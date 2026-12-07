"""Automated tests for delivery contract and deep link URL generation."""
import json
from pathlib import Path
import sys
import unittest
from unittest.mock import MagicMock

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "server"))
import admin
from nodekit import links
from nodekit.subscriptions import SubscriptionUserInfo, subscription_userinfo


class DeliveryContractTests(unittest.TestCase):
    def test_build_deep_links_format(self):
        sub_url = "https://43.153.56.137:8443/s/test_token_12345"
        node_name = "香港专线-01"
        res = links.build_deep_links(sub_url, name=node_name)

        self.assertIn("shadowrocket", res)
        self.assertIn("shadowrocket_config", res)
        self.assertIn("clash", res)

        # Shadowrocket contract: shadowrocket://add/sub://<base64>?title=<encoded_name>
        sr = res["shadowrocket"]
        self.assertTrue(sr.startswith("shadowrocket://add/sub://"))
        self.assertIn("title=%E9%A6%99%E6%B8%AF%E4%B8%93%E7%BA%BF-01", sr)

        # Shadowrocket managed config contract: shadowrocket://config/add/<encoded_url_with_shadowrocket>
        sr_cfg = res["shadowrocket_config"]
        self.assertTrue(sr_cfg.startswith("shadowrocket://config/add/"))
        self.assertTrue(sr_cfg.endswith("%2Fshadowrocket"))

        # Clash contract: clash://install-config?url=<encoded_url_with_clash>&name=<encoded_name>
        cl = res["clash"]
        self.assertTrue(cl.startswith("clash://install-config?url="))
        self.assertIn("%2Fclash", cl)
        self.assertIn("name=%E9%A6%99%E6%B8%AF%E4%B8%93%E7%BA%BF-01", cl)

    def test_build_deep_links_empty_safety(self):
        res = links.build_deep_links("")
        self.assertEqual(res, {"shadowrocket": "", "shadowrocket_config": "", "clash": ""})

    def test_subscription_userinfo_formatting(self):
        info = SubscriptionUserInfo(
            upload=1024,
            download=204800,
            total=1073741824,
            expire=1794700800,
        )
        formatted = info.format()
        self.assertEqual(formatted, "upload=1024; download=204800; total=1073741824; expire=1794700800")

        parsed = SubscriptionUserInfo.parse(formatted)
        self.assertIsNotNone(parsed)
        self.assertEqual(parsed.download, 204800)
        self.assertEqual(parsed.total, 1073741824)
        self.assertEqual(parsed.expire, 1794700800)

    def test_admin_job_delivery_payload_schema(self):
        jid = "feedbeef1234"
        delivery_obj = {
            "dashboard_url": "https://43.153.56.137:8443/",
            "username": "admin",
            "temp_password": "test_initial_pwd_123",
            "sub_token": "a1b2c3d4e5f60718293a4b5c6d7e8f90",
            "direct_sub_url": "https://43.153.56.137:8443/s/a1b2c3d4e5f60718293a4b5c6d7e8f90",
            "deep_links": links.build_deep_links("https://43.153.56.137:8443/s/a1b2c3d4e5f60718293a4b5c6d7e8f90", name="HK-Node"),
        }
        admin.JOBS[jid] = {
            "state": "done",
            "step": 4,
            "stepname": "安装就绪",
            "log": ["done"],
            "delivery": delivery_obj,
        }

        # Mock admin handler to test /api/node/job and /api/job
        handler = MagicMock()
        captured = {}

        def fake_json(status, data):
            captured["status"] = status
            captured["data"] = data

        handler._json = fake_json
        handler.headers = {}

        # 1. Dual prefix test: /node/job and /api/node/job
        handler.path = f"/api/node/job?id={jid}"
        admin.H.do_GET(handler)
        self.assertEqual(captured["status"], 200)
        self.assertIn("delivery", captured["data"])
        self.assertEqual(captured["data"]["delivery"]["dashboard_url"], "https://43.153.56.137:8443/")

        # 2. Dual prefix test: /job and /api/job
        handler.path = f"/api/job?id={jid}"
        admin.H.do_GET(handler)
        self.assertEqual(captured["status"], 200)
        self.assertIn("delivery", captured["data"])
        self.assertEqual(captured["data"]["delivery"]["username"], "admin")
        self.assertIn("shadowrocket", captured["data"]["delivery"]["deep_links"])

    def test_tencent_instances_contract_and_dual_prefix(self):
        fake_result = {
            "ok": True,
            "regions_scanned": 12,
            "instances": [
                {
                    "id": "lhins-test01",
                    "name": "HK-Lighthouse-01",
                    "region": "ap-hongkong",
                    "region_name": "中国香港",
                    "public_ip": "43.153.56.137",
                    "ip": "43.153.56.137",
                    "status": "RUNNING",
                    "state": "RUNNING",
                    "os": "Ubuntu 22.04 LTS",
                    "bundle": "1核1G-30Mbps",
                    "firewall_ready": True,
                }
            ],
            "incomplete_regions": [],
        }

        handler = MagicMock()
        captured = {}

        def fake_json(status, data):
            captured["status"] = status
            captured["data"] = data

        handler._json = fake_json
        handler.headers = {"Content-Type": "application/json"}
        handler._origin_ok.return_value = True

        from unittest.mock import patch
        with patch.object(admin.tencent_discovery_mod, "discover", return_value=fake_result) as mock_disc, \
             patch.object(admin.http_utils, "parse_json_body", return_value=(200, {"secret_id": "AKIDtest", "secret_key": "skeytest"})):
            # Test /api/tencent/instances
            handler.path = "/api/tencent/instances"
            admin.H.do_POST(handler)
            self.assertEqual(captured["status"], 200)
            self.assertTrue(captured["data"]["ok"])
            self.assertEqual(len(captured["data"]["instances"]), 1)
            inst = captured["data"]["instances"][0]
            self.assertEqual(inst["bundle"], "1核1G-30Mbps")
            self.assertEqual(inst["public_ip"], "43.153.56.137")
            self.assertTrue(inst["firewall_ready"])

    def test_tencent_instances_fallback_to_server_tc_json(self):
        import tempfile
        import os

        with tempfile.TemporaryDirectory() as tmpdir:
            tc_path = os.path.join(tmpdir, "tc.json")
            with open(tc_path, "w", encoding="utf-8") as f:
                json.dump({"secret_id": "SAVED_ID", "secret_key": "SAVED_KEY"}, f)

            orig_data = admin.DATA
            admin.DATA = tmpdir
            try:
                handler = MagicMock()
                captured = {}
                handler._json = lambda status, data: captured.update({"status": status, "data": data})
                handler.headers = {"Content-Type": "application/json"}
                handler._origin_ok.return_value = True

                from unittest.mock import patch
                with patch.object(admin.tencent_discovery_mod, "discover", return_value={"ok": True, "instances": []}) as mock_disc, \
                     patch.object(admin.http_utils, "parse_json_body", return_value=(200, {})):
                    handler.path = "/api/tencent/instances"
                    admin.H.do_POST(handler)

                    self.assertEqual(captured["status"], 200)
                    mock_disc.assert_called_once_with("SAVED_ID", "SAVED_KEY")

                # Also verify /api/settings reports tencent_configured: True
                handler.path = "/api/settings"
                admin.H.do_GET(handler)
                self.assertEqual(captured["status"], 200)
                self.assertTrue(captured["data"]["tencent_configured"])
            finally:
                admin.DATA = orig_data

    def test_admin_subscription_shadowrocket_and_crlf_guard(self):
        import io
        import tempfile
        import os
        from unittest.mock import patch

        tok = "testsubtoken1234567890"
        sample_nodes = [
            {
                "name": "us-1",
                "health": "ok",
                "role": "exit",
                "exit_country": "US",
                "host": "198.51.100.10",
                "port": 443,
                "uuid": "11111111-1111-4111-8111-111111111111",
                "pbk": "PUB",
                "sid": "abcd1234",
                "sni": "www.apple.com",
            }
        ]

        def call_sub(req_path, headers, settings_obj):
            handler = MagicMock()
            sent = {"status": None, "headers": []}
            wbuf = io.BytesIO()
            handler.path = req_path
            handler.headers = headers
            handler.wfile = wbuf
            handler.send_response = lambda code: sent.__setitem__("status", code)
            handler.send_header = lambda k, v: sent["headers"].append((k, v))
            handler.end_headers = lambda: None
            with tempfile.TemporaryDirectory() as tmpdir:
                orig_data = admin.DATA
                admin.DATA = tmpdir
                try:
                    with open(os.path.join(tmpdir, "settings.json"), "w", encoding="utf-8") as f:
                        json.dump(settings_obj, f)
                    with patch.object(admin, "get_sub_token", return_value=tok), \
                         patch.object(admin, "load_nodes", return_value=sample_nodes):
                        admin.H.do_GET(handler)
                finally:
                    admin.DATA = orig_data
            return sent["status"], dict(sent["headers"]), wbuf.getvalue().decode("utf-8")

        st, hdrs, body = call_sub(
            f"/s/{tok}/shadowrocket?profile=pro",
            {"Host": "panel.example.com:8443", "User-Agent": "Shadowrocket/2.2.0"},
            {"domain": "panel.example.com", "direct_domains": ["corp.example.net"]},
        )
        self.assertEqual(st, 200)
        self.assertIn("ownline-shadowrocket.conf", hdrs.get("Content-Disposition", ""))
        self.assertTrue(body.startswith("#!MANAGED-CONFIG https://panel.example.com:8443/s/testsubtoken1234567890/shadowrocket?profile=pro interval=43200 strict=false\n"))
        self.assertIn("AI-Sticky = select, PROXY, policy-path=https://panel.example.com:8443/s/testsubtoken1234567890?profile=pro, update-interval=43200", body)
        self.assertIn("DOMAIN-SUFFIX,corp.example.net,DIRECT", body)
        self.assertIn("[Host]\nlocalhost = 127.0.0.1\n", body)
        self.assertNotIn("server:https://", body)

        # Bare /s/<token> with Shadowrocket UA still returns base64
        st_b64, hdrs_b64, body_b64 = call_sub(
            f"/s/{tok}",
            {"Host": "panel.example.com:8443", "User-Agent": "Shadowrocket/2.2.0"},
            {},
        )
        self.assertEqual(st_b64, 200)
        self.assertIn("subscription.txt", hdrs_b64.get("Content-Disposition", ""))
        self.assertNotIn("[General]", body_b64)

        # Localhost without TLS proxy defaults to http, with X-Forwarded-Proto=https uses https
        st_loc, _, body_loc = call_sub(
            f"/s/{tok}/sr",
            {"Host": "127.0.0.1:8080", "User-Agent": "Shadowrocket/2.2.0"},
            {},
        )
        self.assertEqual(st_loc, 200)
        self.assertIn("#!MANAGED-CONFIG http://127.0.0.1:8080/s/testsubtoken1234567890/sr ", body_loc)

        st_tls, _, body_tls = call_sub(
            f"/s/{tok}/sr",
            {"Host": "127.0.0.1:8080", "X-Forwarded-Proto": "https", "User-Agent": "Shadowrocket/2.2.0"},
            {},
        )
        self.assertEqual(st_tls, 200)
        self.assertIn("#!MANAGED-CONFIG https://127.0.0.1:8080/s/testsubtoken1234567890/sr ", body_tls)

        # CRLF injection in Host header and query string must never inject directives
        st_crlf, _, body_crlf = call_sub(
            f"/s/{tok}/shadowrocket?profile=pro&evil=1\r\nInjected=2",
            {"Host": "evil.com\r\n#!MANAGED-CONFIG http://attacker.invalid", "User-Agent": "Shadowrocket/2.2.0"},
            {},
        )
        self.assertEqual(st_crlf, 200)
        self.assertNotIn("attacker.invalid", body_crlf)
        self.assertNotIn("Injected=2", body_crlf)
        self.assertNotIn("#!MANAGED-CONFIG", body_crlf)

    def test_derive_subscription_urls_prefers_settings_domain_over_host_header(self):
        # Spoofed Host header must not override configured settings["domain"]
        cfg1, sub1 = admin._derive_subscription_urls(
            {"domain": "panel.example.com", "sub_port": 8443},
            "evil.attacker.com",
            "https",
            "/s/tok/shadowrocket",
            "profile=pro",
        )
        self.assertEqual(cfg1, "https://panel.example.com:8443/s/tok/shadowrocket?profile=pro")
        self.assertEqual(sub1, "https://panel.example.com:8443/s/tok?profile=pro")

        cfg2, sub2 = admin._derive_subscription_urls(
            {"domain": "panel.example.com:9443"},
            "127.0.0.1:8099",
            "http",
            "/s/tok/shadowrocket",
            "profile=pro",
        )
        self.assertEqual(cfg2, "https://panel.example.com:9443/s/tok/shadowrocket?profile=pro")
        self.assertEqual(sub2, "https://panel.example.com:9443/s/tok?profile=pro")

        # Explicit standard sub_port (443) must not inherit non-standard Host port
        cfg3, sub3 = admin._derive_subscription_urls(
            {"domain": "panel.example.com", "sub_port": 443},
            "127.0.0.1:8099",
            "http",
            "/s/tok/sr",
            "",
        )
        self.assertEqual(cfg3, "https://panel.example.com/s/tok/sr")
        self.assertEqual(sub3, "https://panel.example.com/s/tok")

        # Empty settings["domain"] falls back cleanly to validated Host header
        cfg4, sub4 = admin._derive_subscription_urls(
            {},
            "fallback.example.com:8443",
            "https",
            "/s/tok/shadowrocket",
            "profile=all",
        )
        self.assertEqual(cfg4, "https://fallback.example.com:8443/s/tok/shadowrocket?profile=all")
        self.assertEqual(sub4, "https://fallback.example.com:8443/s/tok?profile=all")

        # Invalid/empty both returns (None, None)
        self.assertEqual(
            admin._derive_subscription_urls({}, "evil.com\r\nbad", "https", "/s/tok/sr", ""),
            (None, None),
        )


if __name__ == "__main__":
    unittest.main()
