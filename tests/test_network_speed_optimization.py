"""Offline unit and property tests for VPN data-plane speed & routing optimizations."""
from __future__ import annotations

from pathlib import Path
import subprocess
import sys
import unittest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "server"))

from nodekit import ai_domains, join_token, links, net_tune, reconcile, remote_config, subscriptions, templates  # noqa: E402

try:
    from hypothesis import given, settings, strategies as st  # type: ignore

    HAS_HYPOTHESIS = True
except ImportError:
    HAS_HYPOTHESIS = False


def _exit_node(name: str, host: str = "198.51.100.10", **kw):
    base = {
        "name": name,
        "host": host,
        "port": 443,
        "role": "exit",
        "source": "builtin",
        "health": "ok",
        "exit_country": "US",
        "uuid": "11111111-1111-4111-8111-111111111111",
        "pbk": "PUBKEY_TEST_1234",
        "sid": "abcd1234",
        "sni": "www.apple.com",
    }
    base.update(kw)
    return base


class NetworkSpeedOptimizationTests(unittest.TestCase):
    def test_net_tune_sysctl_conf_and_shell_snippet(self):
        conf = net_tune.render_sysctl_conf()
        for needle in (
            "net.core.default_qdisc = fq",
            "net.ipv4.tcp_congestion_control = bbr",
            "net.core.rmem_max = 16777216",
            "net.core.wmem_max = 16777216",
            "net.ipv4.tcp_rmem = 4096 131072 16777216",
            "net.ipv4.tcp_wmem = 4096 131072 16777216",
            "net.ipv4.tcp_mtu_probing = 1",
            "net.ipv4.tcp_fastopen = 3",
            "net.ipv4.tcp_slow_start_after_idle = 0",
            "net.ipv4.tcp_notsent_lowat = 16384",
        ):
            self.assertIn(needle, conf)

        snippet = net_tune.render_tune_shell_snippet()
        self.assertIn("modprobe tcp_bbr", snippet)
        self.assertIn(net_tune.SYSCTL_CONF_PATH, snippet)
        self.assertIn("sysctl -p", snippet)

    def test_tune_node_network_live_apply_and_unmanaged_refusal(self):
        calls = []

        def ok_runner(cmd, **kwargs):
            calls.append(cmd)
            out = (
                "net.ipv4.tcp_congestion_control = bbr\n"
                "net.core.default_qdisc = fq\n"
                "net.core.rmem_max = 16777216\n"
                "net.core.wmem_max = 16777216\n"
                "net.ipv4.tcp_fastopen = 3\n"
                "net.ipv4.tcp_slow_start_after_idle = 0\n"
            )
            return subprocess.CompletedProcess(cmd, 0, stdout=out, stderr="")

        res = net_tune.tune_node_network({"name": "us-1", "host": "198.51.100.10", "source": "builtin"}, runner=ok_runner)
        self.assertTrue(res["ok"])
        self.assertEqual(len(calls), 1)
        self.assertEqual(res["live"]["net.ipv4.tcp_congestion_control"], "bbr")
        self.assertEqual(res["live"]["net.core.rmem_max"], "16777216")

        for unmanaged in (
            {"name": "ext", "host": "198.51.100.2", "source": "external"},
            {"name": "rj", "host": "198.51.100.3", "source": "reverse_join"},
            {"name": "win", "host": "198.51.100.4", "os": "windows"},
            {"name": "pending", "host": "198.51.100.5", "cleanup_pending": True},
        ):
            before = len(calls)
            bad = net_tune.tune_node_network(unmanaged, runner=ok_runner)
            self.assertFalse(bad["ok"])
            self.assertEqual(len(calls), before)

    def test_provisioners_include_high_bdp_tuning(self):
        install_sh = (ROOT / "deploy" / "install.sh").read_text(encoding="utf-8")
        addnode_sh = (ROOT / "server" / "addnode.sh").read_text(encoding="utf-8")
        join_sh = join_token.generate_install_script("a" * 64, "https://panel.example.com", role="exit")

        for label, text in (("install.sh", install_sh), ("addnode.sh", addnode_sh), ("join_token", join_sh)):
            for needle in (
                "net.core.default_qdisc = fq",
                "net.ipv4.tcp_congestion_control = bbr",
                "net.core.rmem_max = 16777216",
                "net.core.wmem_max = 16777216",
                "net.ipv4.tcp_slow_start_after_idle = 0",
            ):
                self.assertIn(needle, text, f"{label} missing {needle}")

        self.assertIn('"tcp_fast_open": true', join_sh)
        self.assertIn('"up_mbps": 200', join_sh)
        self.assertIn('"down_mbps": 500', join_sh)

    def test_templates_and_reconcile_roundtrip_transport_tuning(self):
        base = dict(port=443, uuid="11111111-1111-4111-8111-111111111111", sni="www.apple.com", private_key="PRIV", sid="abcd1234")
        cfg_def = templates.exit_config(hy2=dict(port=443, password="pw", obfs_password="obfs", sni="www.bing.com"), **base)
        self.assertTrue(cfg_def["inbounds"][0]["tcp_fast_open"])
        self.assertEqual(cfg_def["inbounds"][1]["up_mbps"], 200)
        self.assertEqual(cfg_def["inbounds"][1]["down_mbps"], 500)
        self.assertTrue(cfg_def["dns"]["independent_cache"])

        cfg_custom = templates.exit_config(
            hy2=dict(port=443, password="pw", obfs_password="obfs", sni="www.bing.com", up_mbps=300, down_mbps=1000),
            **base,
        )
        self.assertEqual(cfg_custom["inbounds"][1]["up_mbps"], 300)
        self.assertEqual(cfg_custom["inbounds"][1]["down_mbps"], 1000)

        live_params = remote_config.extract_live_params(cfg_custom)
        desired = reconcile.build_desired_config(
            {"name": "us-1", "host": "198.51.100.10", "port": 443, "uuid": base["uuid"], "sni": base["sni"], "sid": base["sid"], "role": "exit", "hy2_enabled": True},
            live_params,
        )
        self.assertEqual(reconcile.diff_configs(cfg_custom, desired), [])

        land1 = dict(host="198.51.100.10", port=443, uuid="22222222-2222-4222-8222-222222222222", sni="www.apple.com", pbk="PUB1", sid="11112222")
        land2 = dict(host="198.51.100.20", port=443, uuid="33333333-3333-4333-8333-333333333333", sni="www.bing.com", pbk="PUB2", sid="33334444")
        rcfg = templates.relay_config(landing=land1, fallback_landing=land2, **base)
        self.assertTrue(rcfg["outbounds"][0]["tcp_fast_open"])
        self.assertTrue(rcfg["outbounds"][1]["tcp_fast_open"])
        urltest = rcfg["outbounds"][2]
        self.assertEqual(urltest["tolerance"], 30)
        self.assertEqual(urltest["idle_timeout"], "15m")
        self.assertFalse(urltest["interrupt_exist_connections"])

    def test_clash_yaml_and_hy2_uri_speed_optimizations(self):
        vless_n = _exit_node("us-vless")
        hy2_n = {
            "name": "us-hy2",
            "type": "hysteria2",
            "health": "ok",
            "host": "198.51.100.12",
            "port": 443,
            "password": "PW",
            "sni": "www.bing.com",
            "obfs_password": "OBFS",
        }
        yaml_str = subscriptions.render_clash_yaml([vless_n, hy2_n])
        for needle in (
            "unified-delay: true",
            "tcp-concurrent: true",
            "keep-alive-idle: 15",
            "keep-alive-interval: 15",
            "    - 223.6.6.6",
            "    - https://223.6.6.6/dns-query",
            '    up: "100 Mbps"',
            '    down: "300 Mbps"',
            "    fast-open: true",
            "    tfo: true",
            "    lazy: true",
            "    interval: 120",
            "    tolerance: 50",
            "DOMAIN-SUFFIX,steamcontent.com,DIRECT",
            "DOMAIN-SUFFIX,baidupcs.com,DIRECT",
        ):
            self.assertIn(needle, yaml_str)
        self.assertNotIn("119.29.29.29", yaml_str)

        ai_set = set(ai_domains.AI_DOMAIN_SUFFIXES)
        self.assertEqual(set(subscriptions.DOMESTIC_DIRECT_SUFFIXES) & ai_set, set())
        self.assertIn("fastopen=1", links.build_hy2(hy2_n))

    def test_pick_landing_prefers_cn_reachable_and_lowest_cn_ms(self):
        a = _exit_node("a-overseas-fast", host="198.51.100.1")
        b = _exit_node("b-cn-fast", host="198.51.100.2")
        c = _exit_node("c-cn-blocked", host="198.51.100.3")
        d = _exit_node("d-disabled", host="198.51.100.4", enabled=False)
        e = _exit_node("e-cleanup", host="198.51.100.5", cleanup_pending=True)
        status = {
            "a-overseas-fast": {"ok": True, "ms": 20, "cn_ok": True, "cn_ms": 240},
            "b-cn-fast": {"ok": True, "ms": 90, "cn_ok": True, "cn_ms": 115},
            "c-cn-blocked": {"ok": True, "ms": 10, "cn_ok": False, "cn_ms": 0},
            "d-disabled": {"ok": True, "ms": 5, "cn_ok": True, "cn_ms": 10},
            "e-cleanup": {"ok": True, "ms": 5, "cn_ok": True, "cn_ms": 10},
        }
        picked = subscriptions.pick_landing([a, b, c, d, e], status)
        self.assertIsNotNone(picked)
        self.assertEqual(picked["host"], "198.51.100.2")


if HAS_HYPOTHESIS:

    class PickLandingPropertyTests(unittest.TestCase):
        @settings(max_examples=50, deadline=None, derandomize=True)
        @given(
            ms_a=st.integers(min_value=1, max_value=500),
            ms_b=st.integers(min_value=1, max_value=500),
            cn_a=st.integers(min_value=1, max_value=500),
            cn_b=st.integers(min_value=1, max_value=500),
        )
        def test_prop_pick_landing_minimizes_cn_ms_among_reachable(self, ms_a, ms_b, cn_a, cn_b):
            na = _exit_node("exit-a", host="198.51.100.1")
            nb = _exit_node("exit-b", host="198.51.100.2")
            blocked = _exit_node("exit-blocked", host="198.51.100.3")
            status = {
                "exit-a": {"ok": True, "ms": ms_a, "cn_ok": True, "cn_ms": cn_a},
                "exit-b": {"ok": True, "ms": ms_b, "cn_ok": True, "cn_ms": cn_b},
                "exit-blocked": {"ok": True, "ms": 1, "cn_ok": False, "cn_ms": 0},
            }
            picked = subscriptions.pick_landing([blocked, nb, na], status)
            self.assertIsNotNone(picked)
            self.assertNotEqual(picked["host"], "198.51.100.3")
            expected = "198.51.100.1" if cn_a <= cn_b else "198.51.100.2"
            self.assertEqual(picked["host"], expected)


if __name__ == "__main__":
    unittest.main()
