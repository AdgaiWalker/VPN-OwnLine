"""subscriptions 单元测试：全离网，纯断言。"""
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from nodekit import subscriptions as S

ok = 0


def check(name, cond, extra=""):
    global ok
    assert cond, "失败: %s %s" % (name, extra)
    ok += 1
    print("  OK " + name)


def node(name, **kw):
    base = {
        "name": name, "health": "ok", "role": "exit", "source": "builtin",
        "exit_country": "US", "host": "1.2.3.4", "port": 443,
        "uuid": "11111111-1111-4111-8111-111111111111",
        "pbk": "PUB", "sid": "abcd1234", "sni": "www.apple.com",
    }
    base.update(kw)
    return base


# 订阅过滤
for health in ("ok", "unknown", None):
    check("health=%s 进订阅" % health, S.in_subscription({"health": health}))
for health in ("port", "tls", "proxy", "role_mismatch", "landing", "blocked", "timeout"):
    check("health=%s 不进订阅" % health, not S.in_subscription({"health": health}))

# 禁用与到期自动剔除（防止停机黑洞故障）
check("enabled=False 不进订阅", not S.in_subscription({"health": "ok", "enabled": False}))
check("enabled=True 进订阅", S.in_subscription({"health": "ok", "enabled": True}))
check("已过期节点自动剔除", not S.in_subscription({"health": "ok", "expire_at": "2020-01-01T00:00:00Z"}))
check("未到期节点正常保留", S.in_subscription({"health": "ok", "expire_at": "2099-01-01T00:00:00Z"}))
check("时间戳格式已过期剔除", not S.in_subscription({"health": "ok", "expire_at": 1500000000}, now_ts=1700000000))
check("时间戳格式未过期保留", S.in_subscription({"health": "ok", "expire_at": 1900000000}, now_ts=1700000000))

# 自动借道：选最快、排除不可用/国内/中转/外部/缺字段
fast = node("fast")
slow = node("slow")
cn = node("cn", exit_country="CN")
bad = node("bad", health="port")
relay = node("relay", role="relay")
external = node("external", source="external")
missing = node("missing", pbk="")
status = {"fast": {"ms": 80}, "slow": {"ms": 300}, "cn": {"ms": 20},
          "bad": {"ms": 10}, "relay": {"ms": 5}, "external": {"ms": 1},
          "missing": {"ms": 2}}
picked = S.pick_landing([slow, fast, cn, bad, relay, external, missing], status)
check("选最快的可用海外出口", picked and picked["host"] == "1.2.3.4", picked)
check("借道参数完整", picked and set(picked) == {"host", "port", "uuid", "pbk", "sid", "sni"}, picked)
check("没有候选返回 None", S.pick_landing([cn, bad, relay, external], status) is None)
check("空列表不崩", S.pick_landing([], {}) is None)

# ---------- 内置订阅生成（V2Ray Base64 + Clash YAML） ----------
hy2_node = {
    "name": "硅谷-HY2", "type": "hysteria2", "health": "ok",
    "host": "198.51.100.12", "port": 443, "password": "PW", "sni": "www.bing.com",
    "obfs_password": "OBFS",
}
all_nodes = [fast, hy2_node, bad]  # bad 会被过滤

b64 = S.render_v2ray_base64(all_nodes)
check("Base64 输出非空", bool(b64), b64)
import base64 as _b64
import urllib.parse as _u
decoded = _b64.b64decode(b64).decode("utf-8")
check("Base64 解码过滤了 bad 节点（只剩 2 条）", len(decoded.strip().splitlines()) == 2, decoded)
check("Base64 解码含 vless://", "vless://" in decoded, decoded)
check("Base64 解码含 hysteria2://", "hysteria2://" in decoded, decoded)

yaml_str = S.render_clash_yaml(all_nodes)
check("Clash YAML 输出非空", bool(yaml_str), yaml_str)
check("Clash YAML 包含 fast 与 硅谷-HY2", "fast" in yaml_str and "硅谷-HY2" in yaml_str, yaml_str)
check("Clash YAML 过滤了 bad 节点", "bad" not in yaml_str, yaml_str)
check("Clash YAML 含 type: hysteria2", "type: hysteria2" in yaml_str, yaml_str)
check("Clash YAML 含 type: vless", "type: vless" in yaml_str, yaml_str)
check("Clash YAML 含 url-test 自动选择", "type: url-test" in yaml_str, yaml_str)

# 测试分客群 profile 适配
# 1. office 模式
yaml_office = S.render_clash_yaml(all_nodes, profile="office")
check("office 模式包含安全办公分组", "🛡️ 安全办公" in yaml_office, yaml_office)
check("office 模式包含微信精确后缀直连规则且无宽泛 keyword", "DOMAIN-SUFFIX,weixin.qq.com,DIRECT" in yaml_office and "DOMAIN-KEYWORD,wechat,DIRECT" not in yaml_office, yaml_office)

# 2. lite 模式
yaml_lite = S.render_clash_yaml(all_nodes, profile="lite")
check("lite 模式包含智能优选单分组", "🚀 智能优选" in yaml_lite, yaml_lite)
check("lite 模式隐藏了节点选择多选组", "节点选择" not in yaml_lite, yaml_lite)

# 3. direct 模式（纯直连过滤中继）
nodes_with_relay = [fast, relay, hy2_node]
yaml_direct = S.render_clash_yaml(nodes_with_relay, profile="direct")
check("direct 模式过滤掉了中继节点", "relay" not in yaml_direct, yaml_direct)
check("direct 模式保留了直连出口", "fast" in yaml_direct, yaml_direct)

b64_direct = S.render_v2ray_base64(nodes_with_relay, profile="direct")
decoded_direct = _b64.b64decode(b64_direct).decode("utf-8")
check("Base64 direct 模式过滤中继只留出口", "relay" not in decoded_direct and "fast" in decoded_direct, decoded_direct)

# 4. 到期动态预警名称（订阅即通知中心）
now = 1762905600.0  # 基准时间
n_normal = node("硅谷出口")
n_safe = node("远期出口", expire_at=now + 86400 * 15)
n_warn = node("临期出口", expire_at=now + 86400 * 3)
n_urgent = node("明到期出口", expire_at=now + 86400 * 1)
n_exp = node("过期出口", expire_at=now - 100)

check("无到期时间原样展示", S.format_display_name(n_normal, now_ts=now) == "硅谷出口")
check("远期节点原样展示", S.format_display_name(n_safe, now_ts=now) == "远期出口")
check("3天到期前缀报警", S.format_display_name(n_warn, now_ts=now) == "【剩3天到期】临期出口")
check("1天到期最高危报警", S.format_display_name(n_urgent, now_ts=now) == "【⚠️明天到期!】明到期出口")
check("过期节点前缀标记", S.format_display_name(n_exp, now_ts=now) == "【已过期】过期出口")

# 在 Clash 与 Base64 中验证动态报警前缀注入
clash_warn = S.render_clash_yaml([n_warn], now_ts=now)
check("Clash 中包含【剩3天到期】", "【剩3天到期】临期出口" in clash_warn)

v2ray_warn = S.render_v2ray_base64([n_warn], now_ts=now)
decoded_warn = _b64.b64decode(v2ray_warn).decode("utf-8")
check("Base64 中解码包含【剩3天到期】", "【剩3天到期】临期出口" in _u.unquote(decoded_warn))

# 5. 流量 85% 熔断安全锁过滤（防止产生超额账单扣费）
node_safe_quota = node("未超标节点", host="1.1.1.1")
node_tripped_quota = node("超标85%中转机", host="2.2.2.2")
node_safe_quota["quota_control_managed"] = True
node_tripped_quota["quota_control_managed"] = True
usage_mock = {
    "_ts": __import__("datetime").datetime.now(__import__("datetime").timezone.utc).isoformat(),
    "1.1.1.1": {"used": 200.0, "total": 500.0},
    "2.2.2.2": {"used": 450.0, "total": 500.0},
}
check("未超标节点正常进订阅", S.in_subscription(node_safe_quota, usage_data=usage_mock))
check("超标85%节点自动熔断剔除", not S.in_subscription(node_tripped_quota, usage_data=usage_mock))

quota_nodes = [node_safe_quota, node_tripped_quota]
clash_quota = S.render_clash_yaml(quota_nodes, usage_data=usage_mock)
check("Clash 中保留未超标节点", "未超标节点" in clash_quota)
check("Clash 中自动熔断剔除超标节点", "超标85%中转机" not in clash_quota)

v2ray_quota = S.render_v2ray_base64(quota_nodes, usage_data=usage_mock)
decoded_quota = _b64.b64decode(v2ray_quota).decode("utf-8")
check("Base64 中保留未超标节点", "未超标节点" in _u.unquote(decoded_quota))
check("Base64 中自动熔断剔除超标节点", "超标85%中转机" not in _u.unquote(decoded_quota))

mixed_managed = node("同机受控记录", host="2.2.2.2")
mixed_managed["quota_control_managed"] = True
mixed_unverified = node("同机未确认记录", host="2.2.2.2")
mixed_nodes = [mixed_managed, mixed_unverified]
mixed_clash = S.render_clash_yaml(mixed_nodes, usage_data=usage_mock)
check("混合归属时 Clash 保留所有记录", "同机受控记录" in mixed_clash and "同机未确认记录" in mixed_clash)
mixed_b64 = _u.unquote(_b64.b64decode(S.render_v2ray_base64(mixed_nodes, usage_data=usage_mock)).decode())
check("混合归属时 Base64 保留所有记录", "同机受控记录" in mixed_b64 and "同机未确认记录" in mixed_b64)

# Subscription-Userinfo 响应头测试
u_hdr = S.subscription_userinfo(usage_mock)
check("Subscription-Userinfo 头部生成成功", bool(u_hdr))
check("Subscription-Userinfo 包含 upload", "upload=0" in u_hdr)
check("Subscription-Userinfo 包含精确 download 字节", "download=" + str(int(650.0 * 1024 * 1024 * 1024)) in u_hdr)
check("Subscription-Userinfo 包含精确 total 字节", "total=" + str(int(1000.0 * 1024 * 1024 * 1024)) in u_hdr)

usage_with_expire = {
    "1.1.1.1": {"used": 10.0, "total": 100.0, "expire": "2026-11-12"},
    "2.2.2.2": {"used": 20.0, "total": 100.0, "expire": "2027-10-24"},
}
u_exp_hdr = S.subscription_userinfo(usage_with_expire)
check("带到期日期的 Subscription-Userinfo 包含 expire 时间戳", "expire=" in u_exp_hdr)
check("空或无效用量返回 None", S.subscription_userinfo(None) is None and S.subscription_userinfo({}) is None)

# AI 分流组测试（按 01-PRD 客户端仅支持 Shadowrocket / Clash / FL Clash，不输出 sing-box JSON）
check("Clash 中包含 🤖 AI 业务 分组", "🤖 AI 业务" in yaml_str)
check("Clash 中包含 openai 规则路由至 AI 分组", "DOMAIN-KEYWORD,openai,🤖 AI 业务" in yaml_str)
ai_idx = yaml_str.find('name: "🤖 AI 业务"')
ai_block = yaml_str[ai_idx:yaml_str.find('name: "节点选择"', ai_idx)] if ai_idx != -1 else ""
check("AI 分组排除自动选择 (防跨国漂移封号)", "自动选择" not in ai_block)
check("AI 分组排除故障转移 (防跨国切流封号)", "故障转移" not in ai_block)
check("Clash 中包含 deepseek 国内直连规则", "DOMAIN-SUFFIX,deepseek.com,DIRECT" in yaml_str)
check("Clash 顶部包含受控节点 IP 直连豁免规则", "IP-CIDR,1.2.3.4/32,DIRECT,no-resolve" in yaml_str)
check("已移除废弃的 Sing-box 客户端配置导出函数", not hasattr(S, "render_singbox_json"))

# 7. 人话专线命名与出海真实流量过滤测试
n_bj = node("北京", role="relay", host="198.51.100.10")
n_sv = node("硅谷", role="exit", host="203.0.113.10")
n_sg = node("新加坡", role="exit", host="203.0.113.20")
check("北京中继人话专线化", "北京专线 ➔ 🇺🇸 硅谷" in S.format_display_name(n_bj))
n_bj_sa = node("北京", role="standalone", host="198.51.100.10")
check("北京独立服务器人话显示", "国内独立服务器" in S.format_display_name(n_bj_sa))
check("硅谷直连人话专线化", "硅谷直连" in S.format_display_name(n_sv))

real_usage = {
    "203.0.113.10": {"used": 155.5, "total": 512.0},
    "203.0.113.20": {"used": 1.2, "total": 1024.0},
    "198.51.100.10": {"used": 0.7, "total": 500.0},
}
u_filtered = S.subscription_userinfo(real_usage, nodes=[n_bj, n_sv, n_sg])
# 仅统计 155.5 + 1.2 = 156.7 GB，而不是加上中继机的 157.4 GB；总额 512 + 1024 = 1536 GB，而不是 2036 GB
check("Subscription-Userinfo 过滤掉国内中继跳板流量", "download=" + str(int(156.7 * 1024 * 1024 * 1024)) in u_filtered)
check("Subscription-Userinfo 总额仅统计境外出口", "total=" + str(int(1536.0 * 1024 * 1024 * 1024)) in u_filtered)

# 验证智能策略组：自动测速容差与故障转移 fallback
check("Clash 自动选择包含 50ms 防抖容差", "tolerance: 50" in yaml_str)
check("Clash 包含 🛡️ 故障转移 fallback 策略组", 'name: "🛡️ 故障转移"' in yaml_str and "type: fallback" in yaml_str)
check("office 安全办公采用 fallback 保障 IP 连续性", 'name: "🛡️ 安全办公"' in yaml_office and "type: fallback" in yaml_office)

# 8. SubscriptionEngine 端到端请求与协议探测测试
eng = S.SubscriptionEngine
check("探测 User-Agent 为 Clash -> clash", eng.detect_format("/s/token", {}, "ClashForWindows/0.20.0") == "clash")
check("探测 User-Agent 为 Mihomo -> clash", eng.detect_format("/s/token", {}, "Mihomo/1.18.0") == "clash")
check("探测 target=clash -> clash", eng.detect_format("/s/token", {"target": ["clash"]}, "curl/7.68.0") == "clash")
check("探测 path 结尾为 /clash -> clash", eng.detect_format("/s/token/clash", {}, "Shadowrocket/2.2.0") == "clash")
check("默认回退为 base64", eng.detect_format("/s/token", {}, "Shadowrocket/2.2.0") == "base64")

resp_clash = eng.handle_request(all_nodes, "/s/token/clash", "", "ClashForWindows/0.20.0", usage_data=real_usage)
check("SubscriptionEngine 处理 Clash 返回 200", resp_clash["status"] == 200)
check("SubscriptionEngine 返回 Clash Content-Type", any(h == ("Content-Type", "text/yaml; charset=utf-8") for h in resp_clash["headers"]))
check("SubscriptionEngine 返回正确节点数", resp_clash["node_count"] == 2)

resp_b64 = eng.handle_request(all_nodes, "/s/token", "", "Shadowrocket/2.2.0", usage_data=real_usage)
check("SubscriptionEngine 处理 Base64 返回 200", resp_b64["status"] == 200)
check("SubscriptionEngine 返回 Base64 Content-Type", any(h == ("Content-Type", "text/plain; charset=utf-8") for h in resp_b64["headers"]))

resp_sb = eng.handle_request(all_nodes, "/s/token/singbox", "", "curl/7.0.0")
check("SubscriptionEngine 拦截 singbox 请求并返回 404", resp_sb["status"] == 404)

# 9. links.build_link 统一封装测试
from nodekit import links as L
check("build_link vless 节点输出正确", L.build_link(fast).startswith("vless://"))
check("build_link hy2 节点输出正确", L.build_link(hy2_node).startswith("hysteria2://"))

# 10. Phase 1 零 DNS 泄漏 + 国内直连 + ISP 非 UDP 控制
check("Clash DNS 开启 respect-rules 防止境外域名走国内 DNS 泄漏", "respect-rules: true" in yaml_str)
check("Clash DNS 配置 proxy-server-nameserver 与 direct-nameserver", "proxy-server-nameserver:" in yaml_str and "direct-nameserver:" in yaml_str)
nameserver_idx = yaml_str.find("\n  nameserver:\n")
nameserver_block = yaml_str[nameserver_idx:nameserver_idx + 80] if nameserver_idx != -1 else ""
check("Clash 默认 nameserver 为境外 DoH", "https://1.1.1.1/dns-query" in nameserver_block)
for prof_name, prof_yaml in (("pro/all", yaml_str), ("lite", yaml_lite), ("office", yaml_office)):
    check(f"{prof_name} 包含 codebuddy.ai 国内直连", "DOMAIN-SUFFIX,codebuddy.ai,DIRECT" in prof_yaml)
    check(f"{prof_name} 包含 .cn 尾缀直连", "DOMAIN-SUFFIX,cn,DIRECT" in prof_yaml)
check("AI 分流补全 gemini/perplexity/cursor 域名", "DOMAIN-SUFFIX,gemini.google.com,🤖 AI 业务" in yaml_str and "DOMAIN-SUFFIX,cursor.com,🤖 AI 业务" in yaml_str)

fast_isp = node("fast-isp", isp={"type": "socks", "server": "198.51.100.2", "server_port": 6297})
yaml_isp = S.render_clash_yaml([fast, fast_isp])
check("无 ISP 的 VLESS 节点保持 udp: true", "    udp: true" in "\n".join(S.clash_proxy_lines(fast)))
check("挂载非 UDP ISP 的 VLESS 节点渲染 udp: false", "    udp: false" in "\n".join(S.clash_proxy_lines(fast_isp)))
fast_isp_udp = node("fast-isp-udp", isp={"type": "socks", "server": "198.51.100.2", "server_port": 6297, "udp": True})
check("显式支持 UDP 的 SOCKS5 ISP 渲染 udp: true", "    udp: true" in "\n".join(S.clash_proxy_lines(fast_isp_udp)))

# 11. 自定义直连域名配置化注入、去重与严格边界校验测试
for static_key in ("+.cn", "+.qq.com", "+.weixin.qq.com", "+.tencent.com", "+.deepseek.com", "+.codebuddy.ai"):
    check(f"默认保留既有 nameserver-policy 键 {static_key}", f'"{static_key}": ["https://223.5.5.5/dns-query"]' in yaml_str)
check("Clash YAML 彻底移除 119.29.29.29", "119.29.29.29" not in yaml_str)
check(
    "normalize_direct_domains 清洗空白/大小写/重复并拒非法注入与全数字 TLD",
    S.normalize_direct_domains(
        [
            " +.Example.COM. ", "example.com", "", None, "192.168.1.1",
            "127.1", "192.168.1.999", "foo.123",
            "bad,PROXY\n- MATCH,DIRECT", "example.net\u2028", "*.bad.com", "localhost",
        ],
        panel_domain="sub.example.com:8443",
    ) == ["example.com"],
)
check(
    "panel_domain 自动豁免自有域且排除多租户后缀与非法端口",
    S.normalize_direct_domains([], panel_domain="panel.example.org:8443") == ["panel.example.org"]
    and S.normalize_direct_domains([], panel_domain="198-51-100-4.sslip.io") == []
    and S.normalize_direct_domains([], panel_domain="198-51-100-4.nip.io:443") == []
    and S.normalize_direct_domains([], panel_domain="panel.example.org:0") == []
    and S.normalize_direct_domains([], panel_domain="panel.example.org:65536") == []
    and S.normalize_direct_domains([], panel_domain="panel.example.org:\u00b2") == [],
)
check(
    "set 输入排序稳定输出",
    S.normalize_direct_domains({"z.example.org", "a.example.org", "m.example.org"}) == [
        "a.example.org", "m.example.org", "z.example.org"
    ],
)
check(
    "normalize_direct_domains 超上限截断为 64 条",
    len(S.normalize_direct_domains([f"d{i}.example.net" for i in range(80)])) == 64,
)
for prof in ("all", "pro", "direct", "office", "lite"):
    y_dom = S.render_clash_yaml(
        all_nodes, profile=prof, direct_domains=["qq.com", "example.org", "codebuddy.ai"], panel_domain="v.example.org"
    )
    r_ip = y_dom.find("IP-CIDR,198.51.100.12/32,DIRECT,no-resolve")
    r_dom = y_dom.find("DOMAIN-SUFFIX,example.org,DIRECT")
    r_stun = y_dom.find("AND,((NETWORK,UDP),(DST-PORT,3478)),REJECT")
    r_geo = y_dom.find("GEOIP,CN,DIRECT,no-resolve")
    r_mat = y_dom.find("  - MATCH,")
    check(f"profile={prof} 直连域名位于 node_ip 之后且早于 STUN/GEOIP/MATCH", 0 < r_ip < r_dom < r_stun < r_geo < r_mat)
    if prof in ("all", "pro", "direct"):
        r_ai = y_dom.find("DOMAIN-KEYWORD,openai,")
        check(f"profile={prof} 直连域名早于 AI_DOMAIN_KEYWORDS 且 STUN 早于 AI", 0 < r_dom < r_stun < r_ai)
    check(f"profile={prof} nameserver-policy 追加 +.example.org 且静态键零重复",
          y_dom.count('"+.example.org":') == 1
          and y_dom.count('"+.qq.com":') == 1
          and y_dom.count('"+.codebuddy.ai":') == 1)
    check(f"profile={prof} 已覆盖 panel_domain 不重复输出", "DOMAIN-SUFFIX,v.example.org,DIRECT" not in y_dom)
    check(f"profile={prof} 不重复输出 qq.com 规则", y_dom.count("DOMAIN-SUFFIX,qq.com,DIRECT") == 1)
    check(f"profile={prof} 包含 tun.enable: false 与 sniffer", "tun:\n  enable: false" in y_dom and "sniffer:\n  enable: true" in y_dom)
    check(f"profile={prof} 不含 GEOSITE 规则", "GEOSITE" not in y_dom)
    check(f"profile={prof} 不含 119.29.29.29", "119.29.29.29" not in y_dom)

resp_clash_dom = eng.handle_request(
    all_nodes, "/s/token", "", "FlClash/0.9.4", direct_domains=["example.org"], panel_domain="v.example.org"
)
check(
    "SubscriptionEngine 为 FlClash 透传直连域名规则",
    "DOMAIN-SUFFIX,example.org,DIRECT" in resp_clash_dom["body"].decode("utf-8"),
)

for prof_name in ("all", "pro", "office", "lite", "direct"):
    prof_text = S.render_clash_yaml(all_nodes, profile=prof_name)
    check(f"{prof_name} MATCH 规则不含字面双引号", 'MATCH,"' not in prof_text, prof_name)
check("office MATCH 规则不带引号指向安全办公", "  - MATCH,🛡️ 安全办公" in S.render_clash_yaml(all_nodes, profile="office"))
check("lite MATCH 规则不带引号指向智能优选", "  - MATCH,🚀 智能优选" in S.render_clash_yaml(all_nodes, profile="lite"))

# 12. SSOT DOMESTIC_DIRECT_SUFFIXES、IPv6/域名节点直连、Fake-IP Filter、STUN 阻断与 Shadowrocket 托管配置测试
check("DOMESTIC_DIRECT_SUFFIXES 覆盖 >= 50 项", len(S.DOMESTIC_DIRECT_SUFFIXES) >= 50)
check("已移除未使用的 _DOMESTIC_DIRECT_RULES 别名", not hasattr(S, "_DOMESTIC_DIRECT_RULES"))
clash_rules_block = yaml_str.split("rules:\n", 1)[1]
check(
    "Clash 国内直连规则仅使用 DOMAIN-SUFFIX",
    all(f"  - DOMAIN-SUFFIX,{dom},DIRECT" in clash_rules_block for dom in ("qq.com", "deepseek.com", "codebuddy.ai"))
    and not any(line.strip().startswith("- DOMAIN-KEYWORD,") and line.strip().endswith(",DIRECT") for line in clash_rules_block.splitlines()),
)
fake_ip_block = yaml_str.split("fake-ip-filter:\n", 1)[1].split("  respect-rules:", 1)[0]
check(
    "Clash DNS 包含 listen 与 fake-ip-filter 且排除 STUN 域名",
    "listen: 127.0.0.1:1053" in yaml_str
    and '"captive.apple.com"' in fake_ip_block
    and "stun." not in fake_ip_block,
)

v6_and_domain_nodes = [
    node("v6-node", host="2001:db8::8"),
    node("dom-node", host="edge.example.com"),
]
yaml_v6_dom = S.render_clash_yaml(v6_and_domain_nodes, profile="all")
check("Clash IPv6 节点生成 IP-CIDR6 /128", "  - IP-CIDR6,2001:db8::8/128,DIRECT,no-resolve" in yaml_v6_dom)
check("Clash 域名节点生成 DOMAIN 规则", "  - DOMAIN,edge.example.com,DIRECT" in yaml_v6_dom)
check("Clash 包含全部 4 个 STUN UDP 阻断规则", all(
    f"  - AND,((NETWORK,UDP),(DST-PORT,{p})),REJECT" in yaml_v6_dom for p in (3478, 5349, 19302, 19305)
))

sr_conf = S.render_shadowrocket_conf(
    [fast, node("v6-node", host="2001:db8::8"), node("dom-node", host="edge.example.com")],
    profile="pro",
    direct_domains=["custom.example.org"],
    panel_domain="43.153.56.137:8443",
    config_url="https://panel.example.com:8443/s/tok/shadowrocket?profile=pro",
    sub_url="https://panel.example.com:8443/s/tok?profile=pro",
)
check("Shadowrocket 顶部包含 MANAGED-CONFIG", sr_conf.startswith("#!MANAGED-CONFIG https://panel.example.com:8443/s/tok/shadowrocket?profile=pro interval=43200 strict=false\n"))
sr_general_block = sr_conf.split("[General]\n", 1)[1].split("\n\n[Host]", 1)[0]
sr_host_block = sr_conf.split("[Host]\n", 1)[1].split("\n\n[", 1)[0]
sr_rule_block = sr_conf.split("[Rule]\n", 1)[1]
check(
    "Shadowrocket General 使用原生语法及国内 DoH 且不豁免 10.0.0.0/8 TUN",
    "dns-server = https://223.5.5.5/dns-query" in sr_general_block
    and "fallback-dns-server = https://223.5.5.5/dns-query" in sr_general_block
    and "tun-excluded-routes = 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/4, 255.255.255.255/32, 239.255.255.250/32, ff02::fb/128" in sr_general_block
    and "skip-proxy = 192.168.0.0/16, 10.0.0.0/8, 172.16.0.0/12, 100.64.0.0/10, localhost, *.local, captive.apple.com" in sr_general_block
    and "icmp-auto-reply = true" in sr_general_block
    and "udp-policy-not-supported-behaviour = REJECT" in sr_general_block
    and "use-local-host-item-for-proxy = false" in sr_general_block
    and "dns-direct-system = false" in sr_general_block
    and "hijack-dns = :53" in sr_general_block
    and "doh-server" not in sr_general_block
    and "bypass-tun" not in sr_general_block,
)
check("Shadowrocket Host 仅保留 localhost = 127.0.0.1", sr_host_block.strip() == "localhost = 127.0.0.1" and "server:https://" not in sr_conf)
check("Shadowrocket Proxy Group 含 AI-Sticky", "AI-Sticky = select, PROXY, policy-path=https://panel.example.com:8443/s/tok?profile=pro, update-interval=43200" in sr_conf)
check("Shadowrocket Rule 含面板 IP、IPv6(IP-CIDR)、域名节点、STUN、LAN 与 FINAL", (
    "IP-CIDR,43.153.56.137/32,DIRECT,no-resolve" in sr_rule_block
    and "IP-CIDR,2001:db8::8/128,DIRECT,no-resolve" in sr_rule_block
    and "IP-CIDR6" not in sr_rule_block
    and "DOMAIN,edge.example.com,DIRECT" in sr_rule_block
    and "DOMAIN-SUFFIX,custom.example.org,DIRECT" in sr_rule_block
    and all(f"AND,((PROTOCOL,UDP),(DEST-PORT,{p})),REJECT-NO-DROP" in sr_rule_block for p in (3478, 5349, 19302, 19305))
    and "DOMAIN-KEYWORD,openai,AI-Sticky" in sr_rule_block
    and "DOMAIN-SUFFIX,qq.com,DIRECT" in sr_rule_block
    and "IP-CIDR,192.168.0.0/16,DIRECT,no-resolve" in sr_rule_block
    and "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve" in sr_rule_block
    and "IP-CIDR,172.16.0.0/12,DIRECT,no-resolve" in sr_rule_block
    and "IP-CIDR,127.0.0.0/8,DIRECT,no-resolve" in sr_rule_block
    and "GEOIP,CN,DIRECT,no-resolve" in sr_rule_block
    and "FINAL,PROXY,dns-failed" in sr_rule_block
))

sr_office = S.render_shadowrocket_conf([fast], profile="office", sub_url="https://panel.example.com/s/tok")
check("Shadowrocket office 模式不输出 AI-Sticky 组", "AI-Sticky" not in sr_office)

sr_injected = S.render_shadowrocket_conf(
    [fast],
    config_url="https://panel.example.com/s/tok\r\n#!MANAGED-CONFIG http://evil",
    sub_url="https://panel.example.com/s/tok,update-interval=1",
    direct_domains=["good.example.com", "bad.example.com\nX=1"],
)
check("Shadowrocket 拒绝 CRLF/逗号注入的 URL 与域名", (
    "#!MANAGED-CONFIG" not in sr_injected
    and "AI-Sticky" not in sr_injected
    and "evil" not in sr_injected
    and "bad.example.com" not in sr_injected
    and "DOMAIN-SUFFIX,good.example.com,DIRECT" in sr_injected
    and "server:https://" not in sr_injected
))

check("探测 /s/token/shadowrocket -> shadowrocket", eng.detect_format("/s/token/shadowrocket", {}, "Shadowrocket/2.2.0") == "shadowrocket")
check("探测 /s/token/sr -> shadowrocket", eng.detect_format("/s/token/sr", {}, "curl/8.0") == "shadowrocket")
check("探测 /s/token/sr.conf -> shadowrocket", eng.detect_format("/s/token/sr.conf", {}, "curl/8.0") == "shadowrocket")
check("探测 target=sr -> shadowrocket", eng.detect_format("/s/token", {"target": ["sr"]}, "curl/8.0") == "shadowrocket")
check("裸 /s/token + Shadowrocket UA 保持 base64", eng.detect_format("/s/token", {}, "Shadowrocket/2.2.0") == "base64")

resp_sr = eng.handle_request(
    all_nodes,
    "/s/token/shadowrocket",
    "profile=pro",
    "Shadowrocket/2.2.0",
    usage_data=real_usage,
    config_url="https://panel.example.com/s/token/shadowrocket?profile=pro",
    sub_url="https://panel.example.com/s/token?profile=pro",
)
check("SubscriptionEngine 处理 Shadowrocket 返回 200", resp_sr["status"] == 200 and resp_sr["format"] == "Shadowrocket Conf")
check("SubscriptionEngine Shadowrocket 文件名为 ownline-shadowrocket.conf", any(
    h == ("Content-Disposition", 'attachment; filename="ownline-shadowrocket.conf"') for h in resp_sr["headers"]
))
check("SubscriptionEngine Shadowrocket 内容包含 MANAGED-CONFIG", "#!MANAGED-CONFIG https://panel.example.com/s/token/shadowrocket?profile=pro" in resp_sr["body"].decode("utf-8"))

print("通过 %d 项" % ok)
