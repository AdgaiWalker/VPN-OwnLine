"""templates 单元测试：全离网，纯断言。

重点是 2026-10-27 新加的 Hysteria2 可选入站——它以前不在模板里，
导致硅谷的真实配置生成不出来，模板和线上悄悄脱节。
"""
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from nodekit import templates as T

ok = 0

BASE = dict(port=443, uuid="11111111-1111-4111-8111-111111111111",
            sni="www.apple.com", private_key="PRIV", sid="87370495")
HY2 = dict(port=443, password="p@ss", obfs_password="obfs", sni="www.bing.com")


def check(name, cond, extra=""):
    global ok
    assert cond, "失败: %s %s" % (name, extra)
    ok += 1
    print("  OK " + name)


# --- 出口：不带 HY2 ---
c = T.exit_config(**BASE)
check("出口只有 1 个 inbound", len(c["inbounds"]) == 1)
check("出口 inbound 是 vless", c["inbounds"][0]["type"] == "vless")
check("出口出站只有 direct", [o["type"] for o in c["outbounds"]] == ["direct"])
check(
    "直连出口注入 DoH DNS 与 bootstrap-dns",
    c["dns"]["servers"][0]["tag"] == "exit-dns"
    and c["dns"]["servers"][0]["type"] == "https"
    and c["dns"]["servers"][1] == {"tag": "bootstrap-dns", "type": "local"}
    and c["dns"]["final"] == "exit-dns"
    and c["dns"]["strategy"] == "ipv4_only",
)
check(
    "直连出口注入防泄漏 route 规则",
    c["route"]["default_domain_resolver"] == {"server": "bootstrap-dns", "strategy": "ipv4_only"}
    and {"action": "sniff"} in c["route"]["rules"]
    and {"protocol": "dns", "action": "hijack-dns"} in c["route"]["rules"]
    and {"action": "resolve", "server": "exit-dns", "strategy": "ipv4_only"} in c["route"]["rules"]
    and c["route"]["rules"][-1] == {"outbound": "direct"}
    and c["route"]["final"] == "direct",
)

# --- 出口：带 HY2 ---
c2 = T.exit_config(hy2=HY2, **BASE)
check("带 HY2 有 2 个 inbound", len(c2["inbounds"]) == 2)
hy = c2["inbounds"][1]
check("第二个 inbound 是 hysteria2", hy["type"] == "hysteria2")
check("HY2 和 Reality 共用端口号", hy["listen_port"] == 443)
check("HY2 密码正确", hy["users"][0]["password"] == "p@ss")
check("HY2 混淆类型 salamander", hy["obfs"]["type"] == "salamander")
check("HY2 混淆密码正确", hy["obfs"]["password"] == "obfs")
check("HY2 ALPN 是 h3", hy["tls"]["alpn"] == ["h3"])
check("HY2 用自签证书路径", hy["tls"]["certificate_path"].endswith("hy2.crt"))
check("HY2 有上下行带宽提示", hy["up_mbps"] and hy["down_mbps"])

# --- 出口：带 ISP 静态住宅链式代理 (3x-ui 同款能力 + 防 DNS/UDP 泄漏) ---
ISP = dict(server="198.51.100.22", server_port=1080, username="att_user", password="att_password", type="socks")
c_isp = T.exit_config(isp=ISP, **BASE)
check("带 ISP 包含 socks 出口", any(o.get("tag") == "isp-out" and o.get("type") == "socks" for o in c_isp["outbounds"]))
check("带 ISP 出口服务器正确", c_isp["outbounds"][0]["server"] == "198.51.100.22")
check("带 ISP 出口端口正确", c_isp["outbounds"][0]["server_port"] == 1080)
check("带 ISP 出口认证信息正确", c_isp["outbounds"][0]["username"] == "att_user" and c_isp["outbounds"][0]["password"] == "att_password")
check("带 ISP 注入 sniff 与 hijack-dns 规则", {"action": "sniff"} in c_isp["route"]["rules"] and {"protocol": "dns", "action": "hijack-dns"} in c_isp["route"]["rules"])
check("带 ISP 默认拒绝上游不支持的 UDP 防止 code=7 报错", {"network": "udp", "action": "reject"} in c_isp["route"]["rules"])
isp_rules = c_isp["route"]["rules"]
check(
    "带 ISP 先拒绝非 DNS UDP 再执行 isp-dns resolve（且均在 hijack-dns 之后）",
    isp_rules.index({"protocol": "dns", "action": "hijack-dns"})
    < isp_rules.index({"network": "udp", "action": "reject"})
    < isp_rules.index({"action": "resolve", "server": "isp-dns", "strategy": "ipv4_only"}),
)
check("带 ISP 路由规则指向 isp-out 且设置 final", {"outbound": "isp-out"} in c_isp["route"]["rules"] and c_isp["route"]["final"] == "isp-out")
check("带 ISP 注入 sing-box 1.14 DoH DNS 并走 isp-out", c_isp["dns"]["servers"][0]["type"] == "https" and c_isp["dns"]["servers"][0]["detour"] == "isp-out" and c_isp["dns"]["strategy"] == "ipv4_only")
check(
    "带 ISP 注入 bootstrap-dns 与 default_domain_resolver 及 resolve 规则",
    c_isp["dns"]["servers"][1] == {"tag": "bootstrap-dns", "type": "local"}
    and c_isp["route"]["default_domain_resolver"] == {"server": "bootstrap-dns", "strategy": "ipv4_only"}
    and {"action": "resolve", "server": "isp-dns", "strategy": "ipv4_only"} in c_isp["route"]["rules"],
)
check("validate 接受 ISP 静态住宅出口", T.validate(c_isp) == [])

c_isp_http = T.exit_config(isp=dict(ISP, type="http", udp=True), **BASE)
check("HTTP ISP 即使传 udp=True 仍强制拒绝 UDP", {"network": "udp", "action": "reject"} in c_isp_http["route"]["rules"])

c_isp_udp = T.exit_config(isp=dict(ISP, type="socks", udp=True), **BASE)
check("显式支持 UDP 的 SOCKS5 ISP 允许放行 UDP", {"network": "udp", "action": "reject"} not in c_isp_udp["route"]["rules"] and c_isp_udp["route"]["final"] == "isp-out")

# --- 出口：带 Cloudflare WARP 免费清洁出网 (0元洗白) ---
WARP = dict(private_key="WARP_PRIV_KEY", local_address=["172.16.0.2/32"])
c_warp = T.exit_config(warp=WARP, **BASE)
check("带 WARP 包含 wireguard 端点", any(e.get("tag") == "warp-out" and e.get("type") == "wireguard" for e in c_warp.get("endpoints", [])))
check("带 WARP 私钥传递正确", c_warp["endpoints"][0]["private_key"] == "WARP_PRIV_KEY")
check("带 WARP 路由包含 AI 分流规则", any("openai" in r.get("domain_keyword", []) and r.get("outbound") == "warp-out" for r in c_warp["route"]["rules"]))
check(
    "带 WARP 注入 warp-dns/exit-dns/bootstrap-dns 与 AI DNS 路由",
    [s["tag"] for s in c_warp["dns"]["servers"]] == ["exit-dns", "warp-dns", "bootstrap-dns"]
    and c_warp["dns"]["servers"][1]["detour"] == "warp-out"
    and c_warp["dns"]["final"] == "exit-dns"
    and c_warp["dns"]["strategy"] == "ipv4_only"
    and any("openai" in r.get("domain_keyword", []) and r.get("server") == "warp-dns" for r in c_warp["dns"]["rules"])
    and c_warp["route"]["default_domain_resolver"] == {"server": "bootstrap-dns", "strategy": "ipv4_only"}
    and {"protocol": "dns", "action": "hijack-dns"} in c_warp["route"]["rules"]
    and any(
        r.get("type") == "logical"
        and r.get("mode") == "or"
        and r.get("action") == "resolve"
        and r.get("server") == "warp-dns"
        and r.get("strategy") == "ipv4_only"
        and len(r.get("rules") or []) == 2
        and "openai" in (r["rules"][0].get("domain_keyword") or [])
        and "openai.com" in (r["rules"][1].get("domain_suffix") or [])
        for r in c_warp["route"]["rules"]
    )
    and sum(1 for r in c_warp["route"]["rules"] if r.get("action") == "resolve" and r.get("server") == "warp-dns") == 1
    and {"action": "resolve", "server": "exit-dns", "strategy": "ipv4_only"} in c_warp["route"]["rules"]
    and c_warp["route"]["final"] == "direct",
)
check("validate 接受 WARP 清洁出网配置", T.validate(c_warp) == [])

c_warp_socks = T.exit_config(warp=dict(type="socks", server="127.0.0.1", server_port=40000), **BASE)
check(
    "WARP SOCKS 模式同样具备完整防泄漏 DNS 与路由",
    any(o.get("tag") == "warp-out" and o.get("type") == "socks" for o in c_warp_socks["outbounds"])
    and [s["tag"] for s in c_warp_socks["dns"]["servers"]] == ["exit-dns", "warp-dns", "bootstrap-dns"]
    and {"action": "resolve", "server": "exit-dns", "strategy": "ipv4_only"} in c_warp_socks["route"]["rules"]
    and T.validate(c_warp_socks) == [],
)

# --- 中转：单落地 ---
LAND = dict(host="1.2.3.4", port=443, uuid="22222222-2222-4222-8222-222222222222",
            sni="www.apple.com", pbk="PUB", sid="abcd1234")
r = T.relay_config(landing=LAND, **BASE)
check("中转有 landing 出站", any(o.get("tag") == "landing" for o in r["outbounds"]))
check("中转 route 全走 landing", r["route"]["rules"] == [{"outbound": "landing"}])
check("中转 landing 用 reality", r["outbounds"][0]["tls"]["reality"]["public_key"] == "PUB")

# --- 中转：双落地自愈容灾 (urltest) ---
FALLBACK_LAND = dict(host="5.6.7.8", port=8443, uuid="33333333-3333-4333-8333-333333333333",
                     sni="www.microsoft.com", pbk="PUB2", sid="02974b90")
r_dual = T.relay_config(landing=LAND, fallback_landing=FALLBACK_LAND, **BASE)
check("双落地中转包含 landing-primary 出站", any(o.get("tag") == "landing-primary" for o in r_dual["outbounds"]))
check("双落地中转包含 landing-fallback 出站", any(o.get("tag") == "landing-fallback" for o in r_dual["outbounds"]))
check("双落地中转包含 auto-landing urltest 出站", any(o.get("type") == "urltest" and o.get("tag") == "auto-landing" for o in r_dual["outbounds"]))
check("双落地中转 route 路由指向 auto-landing", r_dual["route"]["rules"] == [{"outbound": "auto-landing"}])
check("validate 接受双落地中转配置", T.validate(r_dual) == [])

# --- validate ---
check("validate 接受出口配置", T.validate(c) == [])
check("validate 接受带 HY2 的配置", T.validate(c2) == [])
check("validate 接受中转配置", T.validate(r) == [])
bad = {"inbounds": [], "outbounds": []}
check("validate 拒绝空 inbound", len(T.validate(bad)) > 0)

print("通过 %d 项" % ok)
