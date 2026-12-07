"""nodekit 单元测试：不依赖网络、不依赖 SSH，纯断言。"""
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
from nodekit import links, preflight, templates

PASS = []


def ok(name, cond, extra=""):
    if cond:
        PASS.append(name)
    else:
        raise AssertionError("失败: %s %s" % (name, extra))


# ---------- preflight ----------
ok("ubuntu 22.04 支持", preflight.supported_os(*preflight.parse_os_release('ID=ubuntu\nVERSION_ID="22.04"'))[0])
ok("ubuntu 18.04 不支持", not preflight.supported_os(*preflight.parse_os_release('ID=ubuntu\nVERSION_ID="18.04"'))[0])
ok("debian 12 支持", preflight.supported_os(*preflight.parse_os_release('ID=debian\nVERSION_ID="12"'))[0])
ok("centos 7 不支持", not preflight.supported_os(*preflight.parse_os_release('ID=centos\nVERSION_ID="7"'))[0])
ok("rocky 9 支持", preflight.supported_os(*preflight.parse_os_release('ID=rocky\nVERSION_ID="9.3"'))[0])
ok("alpine 不支持", not preflight.supported_os(*preflight.parse_os_release('ID=alpine\nVERSION_ID="3.19"'))[0])
ok("arch x86_64", preflight.map_arch("x86_64") == "amd64")
ok("arch aarch64", preflight.map_arch("aarch64") == "arm64")
ok("arch armv7 不支持", preflight.map_arch("armv7l") is None)

probe = """ID=ubuntu
VERSION_ID="22.04"
---ARCH---
x86_64
---SYSTEMD---
/usr/bin/systemctl
---DISK---
/dev/vda1 41152736 8234567 5000 21% /
---TOOLS---
/usr/bin/curl
/usr/bin/tar
---INSTALLED---
no"""
info = preflight.parse_probe_output(probe)
ok("探测解析 arch", info["arch"] == "x86_64", info)
ok("探测解析 disk", info["disk_mb"] == 5000, info)
ok("探测解析 tools", info["curl"] == "yes" and info["tar"] == "yes", info)
ok("决策通过", preflight.decide(info)[0] is True, preflight.decide(info))

bad = dict(info, disk_mb=50)
ok("磁盘不足拒绝", preflight.decide(bad)[1] == "disk_low")
nosd = dict(info, systemd="none")
ok("无 systemd 拒绝", preflight.decide(nosd)[1] == "no_systemd")


# 国产 / 衍生发行版
ok("alinux 3 支持", preflight.supported_os(*preflight.parse_os_release('ID="alinux"\nVERSION_ID="3"'))[0])
ok("anolis 8 支持", preflight.supported_os(*preflight.parse_os_release('ID="anolis"\nVERSION_ID="8.8"'))[0])
ok("openeuler 22 支持", preflight.supported_os(*preflight.parse_os_release('ID="openEuler"\nVERSION_ID="22.03"'))[0])
d, v, fam = preflight.parse_os_release('ID="kali"\nID_LIKE="debian"\nVERSION_ID="2024.1"')
ok("ID_LIKE 兜底：kali → debian", fam == "debian" and preflight.supported_os(d, v, fam)[0], fam)
d2, v2, fam2 = preflight.parse_os_release('ID="mycustom"\nID_LIKE="rhel centos"\nVERSION_ID="9"')
ok("ID_LIKE 兜底：自定义 → rhel", fam2 == "rhel" and preflight.supported_os(d2, v2, fam2)[0], fam2)
ok("debian 10 不支持", not preflight.supported_os(*preflight.parse_os_release('ID=debian\nVERSION_ID="10"'))[0])

# ---------- links ----------
GOOD = ("vless://11111111-1111-4111-8111-111111111111@1.2.3.4:443"
        "?encryption=none&flow=xtls-rprx-vision&security=reality&sni=www.apple.com"
        "&fp=chrome&pbk=PUBKEY&sid=abcd1234&type=tcp#测试节点")
n = links.parse(GOOD)
ok("解析 host", n["host"] == "1.2.3.4")
ok("解析 port", n["port"] == 443)
ok("解析 name", n["name"] == "测试节点")
back = links.parse(links.build(n))
ok("round-trip", back["uuid"] == n["uuid"] and back["pbk"] == n["pbk"] and back["port"] == 443)

for broken, keyword in [
    (GOOD.replace("pbk=PUBKEY&", ""), "pbk"),
    (GOOD.replace("vless://", "vmess://"), "vless"),
    (GOOD.replace(":443", ":0"), "端口"),
    (GOOD.replace("security=reality", "security=tls"), "reality"),
]:
    try:
        links.parse(broken)
        raise AssertionError("应该报错但没有: " + broken[:40])
    except links.LinkError as e:
        ok("报错含关键词 " + keyword, keyword in str(e), str(e))

# ---------- links: parse_isp_proxy (3x-ui / Webshare 兼容) ----------
isp_socks = links.parse_isp_proxy("socks5://user1:pass2@residential.isp.net:10808")
ok("解析 socks5 ISP host", isp_socks["server"] == "residential.isp.net")
ok("解析 socks5 ISP port", isp_socks["server_port"] == 10808)
ok("解析 socks5 ISP user", isp_socks["username"] == "user1")
ok("解析 socks5 ISP pass", isp_socks["password"] == "pass2")
ok("解析 socks5 ISP type", isp_socks["type"] == "socks")

isp_http = links.parse_isp_proxy("http://198.51.100.99:8080")
ok("解析 http ISP host", isp_http["server"] == "198.51.100.99")
ok("解析 http ISP port", isp_http["server_port"] == 8080)
ok("解析 http ISP type", isp_http["type"] == "http")
ok("解析 http ISP 无账号", "username" not in isp_http)

# Webshare 格式适配测试
isp_ws_curl = links.parse_isp_proxy('curl --proxy "http://dora2026:pass999@168.158.185.30:6297/" https://ipv4.webshare.io/')
ok("Webshare curl 命令解析 host", isp_ws_curl["server"] == "168.158.185.30")
ok("Webshare curl 命令解析 port", isp_ws_curl["server_port"] == 6297)
ok("Webshare curl 命令解析 user", isp_ws_curl["username"] == "dora2026")
ok("Webshare curl 命令解析 pass", isp_ws_curl["password"] == "pass999")
ok("Webshare curl 命令解析 type", isp_ws_curl["type"] == "http")

isp_ws_4part = links.parse_isp_proxy("168.158.185.30:6297:dora2026:pass999")
ok("Webshare 4段式解析 host", isp_ws_4part["server"] == "168.158.185.30")
ok("Webshare 4段式解析 port", isp_ws_4part["server_port"] == 6297)
ok("Webshare 4段式解析 user", isp_ws_4part["username"] == "dora2026")
ok("Webshare 4段式解析 pass", isp_ws_4part["password"] == "pass999")
ok("Webshare 4段式解析 type", isp_ws_4part["type"] == "socks")

isp_ws_auth = links.parse_isp_proxy("dora2026:pass999@168.158.185.30:6297")
ok("Webshare 凭据式解析 host", isp_ws_auth["server"] == "168.158.185.30")
ok("Webshare 凭据式解析 port", isp_ws_auth["server_port"] == 6297)

isp_ws_bare = links.parse_isp_proxy("168.158.185.30:6297")
ok("Webshare IP白名单裸端口解析", isp_ws_bare["server"] == "168.158.185.30" and isp_ws_bare["server_port"] == 6297)

isp_ws_quoted = links.parse_isp_proxy('"socks5://dora2026:pass999@168.158.185.30:6297"')
ok("Webshare 外层双引号解析", isp_ws_quoted["server"] == "168.158.185.30" and isp_ws_quoted["username"] == "dora2026")

try:
    links.parse_isp_proxy("ftp://1.2.3.4:21")
    raise AssertionError("不支持的协议应报错")
except links.LinkError as e:
    ok("报错含协议限制", "socks5" in str(e) or "http" in str(e))

# ---------- links: build_deep_links ----------
d_links = links.build_deep_links("https://43.153.56.137:8443/s/testtoken", name="香港节点-01")
ok("生成 Shadowrocket Deep Link", d_links["shadowrocket"].startswith("shadowrocket://add/sub://") and "title=%E9%A6%99%E6%B8%AF%E8%8A%82%E7%82%B9-01" in d_links["shadowrocket"])
ok("生成 Shadowrocket Config Deep Link", d_links["shadowrocket_config"].startswith("shadowrocket://config/add/") and "%2Fshadowrocket" in d_links["shadowrocket_config"])
ok("生成 Clash Deep Link", d_links["clash"].startswith("clash://install-config?url=") and "%2Fclash" in d_links["clash"])
ok("空订阅地址保护", links.build_deep_links("") == {"shadowrocket": "", "shadowrocket_config": "", "clash": ""})

# ---------- templates ----------
cfg = templates.exit_config(443, "11111111-1111-4111-8111-111111111111", "www.apple.com", "PRIVKEY", "abcd1234")
ok("exit 无 vless outbound", all(o["type"] != "vless" for o in cfg["outbounds"]))
ok("exit 结构合法", templates.validate(cfg) == [], templates.validate(cfg))

landing = {"host": "5.6.7.8", "port": 443, "uuid": "22222222-2222-4222-8222-222222222222",
           "pbk": "PBK2", "sid": "ef01ab23", "sni": "www.microsoft.com"}
relay = templates.relay_config(443, "11111111-1111-4111-8111-111111111111", "www.apple.com", "PRIVKEY", "abcd1234", landing)
ok("relay 有 landing outbound", any(o.get("tag") == "landing" for o in relay["outbounds"]))
ok("relay 有路由规则", relay["route"]["rules"][0]["outbound"] == "landing")
ok("relay 结构合法", templates.validate(relay) == [], templates.validate(relay))

broken_cfg = templates.exit_config(443, "", "", "", "")
ok("校验能发现缺字段", len(templates.validate(broken_cfg)) >= 3, templates.validate(broken_cfg))


# sid 必须是十六进制
try:
    links.parse(GOOD.replace("sid=abcd1234", "sid=zzzz1234"))
    raise AssertionError("坏 sid 应该报错")
except links.LinkError as e:
    ok("坏 sid 被拒", "十六进制" in str(e), str(e))
bad_cfg = templates.exit_config(443, "11111111-1111-4111-8111-111111111111", "www.apple.com", "PRIVKEY", "zzzz")
ok("结构校验拦住坏 sid", any("十六进制" in x for x in templates.validate(bad_cfg)), templates.validate(bad_cfg))

# ---------- providers.tencent open_port TCP/UDP ----------
from providers import tencent as tc_mod
tp = tc_mod.Provider()
tp._find = lambda ip: {"ip": ip, "id": "lhins-test", "regionId": "na-siliconvalley"} if ip == "1.2.3.4" else None
calls = []
def _fake_call(action, payload, region="ap-singapore"):
    calls.append((action, payload, region))
    if action == "DescribeFirewallRules":
        return {"Response": {"FirewallRuleSet": [{"Port": "443", "Protocol": "TCP"}]}}
    return {"Response": {}}
tp._call = _fake_call
ok("open_port TCP 443 已存在 → already", tp.open_port("1.2.3.4", 443, proto="TCP")[0] == "already")
st_udp, msg_udp = tp.open_port("1.2.3.4", 443, proto="UDP")
ok("open_port UDP 443 不存在 → opened", st_udp == "opened" and "UDP 443" in msg_udp, (st_udp, msg_udp))
ok("CreateFirewallRules 传了 Protocol=UDP 与 hysteria2 备注",
   calls[-1][0] == "CreateFirewallRules"
   and calls[-1][1]["FirewallRules"][0]["Protocol"] == "UDP"
   and calls[-1][1]["FirewallRules"][0]["FirewallRuleDescription"] == "hysteria2",
   calls[-1])
ok("open_port 非法协议被拒", tp.open_port("1.2.3.4", 443, proto="ICMP")[0] == "fail")

# ---------- alert 状态机（防抖 + 恢复） ----------
import alert as alert_mod
st1, m1 = alert_mod.evaluate({"硅谷": {"ok": False, "reason": "port"}}, {})
ok("第 1 次失败防抖不告警", m1 == [] and st1["nodes"]["硅谷"]["streak"] == 1, (st1, m1))
st2, m2 = alert_mod.evaluate({"硅谷": {"ok": False, "reason": "port"}}, st1)
ok("连续第 2 次失败触发告警", len(m2) == 1 and "🔴" in m2[0], (st2, m2))
st3, m3 = alert_mod.evaluate({"硅谷": {"ok": False, "reason": "port"}}, st2)
ok("持续失败不重复刷屏", m3 == [], (st3, m3))
st4, m4 = alert_mod.evaluate({"硅谷": {"ok": True, "ms": 28, "cn_ok": True, "cn_ms": 190}}, st3)
ok("恢复时发一条绿灯通知", len(m4) == 1 and "🟢" in m4[0] and "国内 190ms" in m4[0], (st4, m4))
st_cn1, _ = alert_mod.evaluate({"硅谷": {"ok": True, "ms": 25, "cn_ok": False, "cn_reason": "port"}}, {})
st_cn2, m_cn2 = alert_mod.evaluate({"硅谷": {"ok": True, "ms": 25, "cn_ok": False, "cn_reason": "port"}}, st_cn1)
ok("海外通但国内连续 2 次不通 → 疑似被墙告警", len(m_cn2) == 1 and "被墙" in m_cn2[0], m_cn2)

print("通过 %d 项" % len(PASS))
for name in PASS:
    print("  OK " + name)
