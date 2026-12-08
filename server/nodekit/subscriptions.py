"""订阅过滤、渲染与自动借道选择（纯函数 + 有界内容指纹 O(1) 缓存）。"""
import base64, datetime, ipaddress, json, marshal, os, re, time, urllib.parse
from typing import Any, Dict, List, Optional, Set, Tuple

try:
    from . import lifecycle, links, quota_guard
    from .ai_domains import AI_DOMAIN_KEYWORDS, AI_DOMAIN_SUFFIXES
except ImportError:
    import lifecycle, links, quota_guard
    from ai_domains import AI_DOMAIN_KEYWORDS, AI_DOMAIN_SUFFIXES

BAD_HEALTH = frozenset({"port", "tls", "proxy", "role_mismatch", "landing", "blocked", "timeout"})
MAX_DIRECT_DOMAINS, _RENDER_CACHE_MAX = 64, 128
_DIRECT_DOMAIN_RE = re.compile(r"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$")
_DIRECT_TLD_RE = re.compile(r"^(?:[a-z]{2,63}|xn--[a-z0-9](?:[a-z0-9-]{0,57}[a-z0-9])?)$")
_SPLIT_DOMAINS_RE, _CLASH_UA_RE = re.compile(r"[,;\s]+"), re.compile(r"(?i)(clash|mihomo|stash|flclash|verge)")
_YAML_ESCAPE_RE = re.compile(r"[\x7f-\x9f\u2028\u2029\ufffe\uffff\ud800-\udfff]")
_CTRL_STRIP_RE = re.compile(r"[\x00-\x1f\x7f\u2028\u2029]")
_NON_AUTO_PANEL_SUFFIXES = ("sslip.io", "nip.io", "xip.io", "local", "localhost")
_DOMESTIC_DOH, _DOMESTIC_DOH_ALT = "https://223.5.5.5/dns-query", "https://223.6.6.6/dns-query"
_STUN_BLOCK_PORTS, _CN_CITY_NAMES = (3478, 5349, 19302, 19305), frozenset({"北京", "广州", "上海", "深圳", "南京", "成都"})
_RENDER_CACHE: Dict[Any, Tuple[Any, bool, Optional[int]]] = {}

DOMESTIC_DIRECT_SUFFIXES = tuple(
    "cn qq.com weixin.qq.com servicewechat.com wechat.com tencent.com qcloud.com myqcloud.com gtimg.com qpic.cn qqmail.com "
    "deepseek.com codebuddy.ai moonshot.cn kimi.com zhipuai.cn bigmodel.cn doubao.com volces.com feishu.cn larkoffice.com "
    "dingtalk.com alipay.com alicdn.com aliyun.com aliyuncs.com alibabacloud.com taobao.com tmall.com 1688.com ele.me "
    "amap.com autonavi.com baidu.com bdstatic.com bdimg.com baidustatic.com baidupcs.com bilibili.com hdslb.com bilivideo.com "
    "jd.com 360buyimg.com 163.com 126.net netease.com music.126.net weibo.com sinaimg.cn douyin.com bytedance.com byteimg.com "
    "toutiao.com xiaohongshu.com xhscdn.com meituan.com dianping.com pinduoduo.com yangkeduo.com zhihu.com zhimg.com csdn.net "
    "gitee.com mi.com xiaomi.com huawei.com vmall.com ctrip.com 12306.cn kuaishou.com iqiyi.com youku.com mgtv.com cctv.com "
    "ximalaya.com wps.cn wpscdn.cn quark.cn uc.cn 115.com steamcontent.com steamserver.net mihoyo.com".split()
)
_DOMESTIC_DIRECT_SUFFIX_SET = frozenset(DOMESTIC_DIRECT_SUFFIXES)
_FAKE_IP_FILTER = tuple("+.lan +.local +.msftconnecttest.com +.msftncsi.com captive.apple.com time.*.com ntp.*.com +.ntp.org.cn localhost.ptlogin2.qq.com localhost.weixin.qq.com".split())


def _yaml_string(value) -> str:
    return _YAML_ESCAPE_RE.sub(lambda m: "\\u%04x" % ord(m.group(0)), json.dumps(str(value), ensure_ascii=False))


_CLASH_PRE_DNS = (
    "mixed-port: 7890", "allow-lan: false", "mode: rule", "log-level: info", "ipv6: false",
    "unified-delay: true", "tcp-concurrent: true", "keep-alive-idle: 15", "keep-alive-interval: 15", "",
    "dns:", "  enable: true", "  listen: 127.0.0.1:1053", "  ipv6: false", "  enhanced-mode: fake-ip",
    "  fake-ip-range: 198.18.0.1/16", "  fake-ip-filter:", *(f"    - {_yaml_string(p)}" for p in _FAKE_IP_FILTER),
    "  respect-rules: true", "  default-nameserver:", "    - 223.5.5.5", "    - 223.6.6.6",
    "  proxy-server-nameserver:", f"    - {_DOMESTIC_DOH}", f"    - {_DOMESTIC_DOH_ALT}",
    "  direct-nameserver:", f"    - {_DOMESTIC_DOH}", f"    - {_DOMESTIC_DOH_ALT}",
    "  nameserver:", "    - https://1.1.1.1/dns-query", "    - https://8.8.8.8/dns-query", "  nameserver-policy:",
)
_CLASH_MID_BLOCK = (
    "", "sniffer:", "  enable: true", "  force-dns-mapping: true", "  parse-pure-ip: true", "  sniff:",
    "    HTTP:", "      ports: [80, 8080-8880]", "      override-destination: true", "    TLS:", "      ports: [443, 8443]",
    "    QUIC:", "      ports: [443, 8443]", "", "tun:", "  enable: false", "  stack: mixed", "  auto-route: true",
    "  strict-route: true", "  auto-detect-interface: true", "  dns-hijack:", '    - "any:53"', '    - "tcp://any:53"', "", "proxies:",
)
_CLASH_STUN_RULES = tuple(f"  - AND,((NETWORK,UDP),(DST-PORT,{p})),REJECT" for p in _STUN_BLOCK_PORTS)
_CLASH_AI_RULES = tuple([f"  - DOMAIN-KEYWORD,{k},🤖 AI 业务" for k in AI_DOMAIN_KEYWORDS] + [f"  - DOMAIN-SUFFIX,{d},🤖 AI 业务" for d in AI_DOMAIN_SUFFIXES])
_CLASH_DOMESTIC_POLICY = tuple(f"    {_yaml_string('+.' + d)}: [{_yaml_string(_DOMESTIC_DOH)}]" for d in DOMESTIC_DIRECT_SUFFIXES)
_CLASH_DOMESTIC_RULES = tuple(f"  - DOMAIN-SUFFIX,{d},DIRECT" for d in DOMESTIC_DIRECT_SUFFIXES)
_SR_GENERAL = (
    "[General]", "bypass-system = true",
    "skip-proxy = 192.168.0.0/16, 10.0.0.0/8, 172.16.0.0/12, 100.64.0.0/10, localhost, *.local, captive.apple.com",
    "tun-excluded-routes = 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/4, 255.255.255.255/32, 239.255.255.250/32, ff02::fb/128",
    f"dns-server = {_DOMESTIC_DOH}", f"fallback-dns-server = {_DOMESTIC_DOH}", "ipv6 = false", "prefer-ipv6 = false",
    "dns-direct-system = false", "dns-fallback-system = false", "dns-direct-fallback-proxy = true", "icmp-auto-reply = true",
    "private-ip-answer = true", "udp-policy-not-supported-behaviour = REJECT", "use-local-host-item-for-proxy = false", "hijack-dns = :53",
    "always-real-ip = *.msftconnecttest.com, *.msftncsi.com, captive.apple.com, time.apple.com, *.local, localhost.ptlogin2.qq.com, localhost.weixin.qq.com",
    "", "[Host]", "localhost = 127.0.0.1",
)
_SR_STUN_RULES = tuple(f"AND,((PROTOCOL,UDP),(DEST-PORT,{p})),REJECT-NO-DROP" for p in _STUN_BLOCK_PORTS)
_SR_TAIL = ("IP-CIDR,192.168.0.0/16,DIRECT,no-resolve", "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve", "IP-CIDR,172.16.0.0/12,DIRECT,no-resolve", "IP-CIDR,127.0.0.0/8,DIRECT,no-resolve", "GEOIP,CN,DIRECT,no-resolve", "FINAL,PROXY,dns-failed", "")


def _fast_key(obj: Any) -> Any:
    try: return marshal.dumps(obj)
    except ValueError: return json.dumps(obj, sort_keys=True, default=str, separators=(",", ":"))


def _cache_get(key: Any, now_ts: Optional[int]) -> Any:
    entry = _RENDER_CACHE.get(key)
    if entry is None: return None
    val, has_exp, bucket = entry
    return None if (has_exp and now_ts is None and bucket != int(time.time()) // 60) else val


def _cache_set(key: Any, val: Any, nodes, now_ts: Optional[int]) -> Any:
    has_exp = any(isinstance(n, dict) and n.get("expire_at") for n in (nodes or ()))
    if len(_RENDER_CACHE) >= _RENDER_CACHE_MAX and key not in _RENDER_CACHE:
        _RENDER_CACHE.pop(next(iter(_RENDER_CACHE)))
    _RENDER_CACHE[key] = (val, has_exp, int(time.time()) // 60 if (has_exp and now_ts is None) else None)
    return val


def _bare_host(raw: Any) -> str:
    s = _CTRL_STRIP_RE.sub("", str(raw or "")).strip()
    return s[1:-1] if (s.startswith("[") and s.endswith("]")) else s


def _valid_port(val: Any) -> Optional[int]:
    if isinstance(val, bool) or val is None: return None
    try: p = int(val)
    except Exception: return None
    return p if 1 <= p <= 65535 else None


def _parse_ip(raw: Any):
    try: return ipaddress.ip_address(_bare_host(raw))
    except Exception: return None


def _clean_domain_candidate(raw: Any) -> Optional[str]:
    if not isinstance(raw, str) or any(ch in raw for ch in ("\r", "\n", "\u2028", "\u2029", "\x00")): return None
    s = raw.strip().lower()
    if not s or not s.isascii() or any(ord(ch) <= 32 or ch in (",", "/", ":", "*") for ch in s): return None
    s = (s[2:] if s.startswith("+.") else s).strip(".")
    if not s or len(s) > 253 or _parse_ip(s) is not None or not _DIRECT_DOMAIN_RE.fullmatch(s): return None
    return s if _DIRECT_TLD_RE.fullmatch(s.rsplit(".", 1)[-1]) else None


def _strip_host_port(raw: Any) -> Optional[str]:
    if not isinstance(raw, str) or any(ch in raw for ch in ("\r", "\n", "\u2028", "\u2029", "\x00")): return None
    s = raw.strip()
    if not s or s.startswith("["): return None
    if ":" in s:
        host, port = s.rsplit(":", 1)
        if not (port.isascii() and port.isdigit() and 1 <= int(port) <= 65535): return None
        s = host
    return _clean_domain_candidate(s)


def normalize_direct_domains(direct_domains: Any = None, panel_domain: Optional[str] = None) -> List[str]:
    if direct_domains is None:
        env = os.environ.get("OWNLINE_DIRECT_DOMAINS", "").strip()
        raw_items: List[Any] = _SPLIT_DOMAINS_RE.split(env) if env else []
    elif isinstance(direct_domains, str): raw_items = _SPLIT_DOMAINS_RE.split(direct_domains.strip()) if direct_domains.strip() else []
    elif isinstance(direct_domains, (set, frozenset)): raw_items = sorted(direct_domains, key=lambda x: (type(x).__name__, str(x)))
    elif isinstance(direct_domains, (list, tuple)): raw_items = list(direct_domains)
    else: raw_items = []
    result, seen = [], set()
    for item in raw_items:
        if (dom := _clean_domain_candidate(item)) and dom not in seen:
            seen.add(dom); result.append(dom)
            if len(result) >= MAX_DIRECT_DOMAINS: break
    pdom = _strip_host_port(panel_domain)
    if pdom and len(result) < MAX_DIRECT_DOMAINS and not any(pdom == x or pdom.endswith("." + x) for x in _NON_AUTO_PANEL_SUFFIXES) and not any(pdom == d or pdom.endswith("." + d) for d in result):
        result.append(pdom)
    return result


class SubscriptionUserInfo:
    def __init__(self, upload: int = 0, download: int = 0, total: int = 0, expire: Optional[int] = None) -> None:
        self.upload, self.download, self.total = max(0, int(upload)), max(0, int(download)), max(0, int(total))
        self.expire = int(expire) if expire is not None else None

    def format(self) -> str:
        parts = [f"upload={self.upload}", f"download={self.download}", f"total={self.total}"]
        if self.expire: parts.append(f"expire={self.expire}")
        return "; ".join(parts)

    @classmethod
    def parse(cls, header_value: str) -> Optional["SubscriptionUserInfo"]:
        if not header_value or not isinstance(header_value, str): return None
        parts = {k.strip().lower(): v.strip() for item in header_value.split(";") if "=" in item for k, v in (item.split("=", 1),)}
        if not any(k in parts for k in ("upload", "download", "total")): return None
        try:
            exp = parts.get("expire")
            return cls(int(parts.get("upload", 0)), int(parts.get("download", 0)), int(parts.get("total", 0)), int(exp) if exp and exp.isdigit() else None)
        except Exception: return None


def in_subscription(node, now_ts=None, usage_data=None, controllable_hosts=None, _stopped=None):
    if not isinstance(node, dict) or not lifecycle.is_in_subscription(node, now_ts=now_ts): return False
    host = node.get("host")
    stopped = quota_guard.stopped_hosts_frozen() if _stopped is None else _stopped
    ctrl = (host in controllable_hosts) if controllable_hosts is not None else quota_guard.supports_quota_control(node)
    return not (host in stopped or (ctrl and usage_data and quota_guard.is_node_circuit_broken(host, usage_data)))


def _parse_date_epoch(val):
    if not val: return None
    if isinstance(val, (int, float)): return int(val)
    if isinstance(val, str):
        val = val.strip()
        try: return int(float(val))
        except ValueError: pass
        for fmt in ("%Y-%m-%dT%H:%M:%SZ", "%Y-%m-%d %H:%M:%S", "%Y-%m-%d"):
            try: return int(datetime.datetime.strptime(val, fmt).replace(tzinfo=datetime.timezone.utc).timestamp())
            except ValueError: continue
    return None


def subscription_userinfo(usage_data, nodes=None):
    if not isinstance(usage_data, dict): return None
    exit_keys = set()
    for n in nodes or ():
        if not isinstance(n, dict): continue
        raw_name = n.get("name") or ""
        if n.get("role") in ("relay", "standalone") or n.get("region_type") == "cn" or (n.get("exit_country") or "").upper() == "CN" or raw_name in _CN_CITY_NAMES: continue
        if n.get("role") == "exit" or (n.get("exit_country") and n.get("exit_country") != "CN"):
            exit_keys.update(v for v in (n.get("host") or n.get("ip") or "", n.get("ip"), raw_name) if v)
    used_gb = total_gb = 0.0
    earliest_ts = None
    for k, v in usage_data.items():
        if k.startswith("_") or not isinstance(v, dict) or (exit_keys and k not in exit_keys): continue
        try:
            used_gb += float(v.get("used", 0) or 0); total_gb += float(v.get("total", 0) or 0)
            exp_ts = _parse_date_epoch(v.get("expire") or v.get("end"))
            if exp_ts and (earliest_ts is None or exp_ts < earliest_ts): earliest_ts = exp_ts
        except Exception: continue
    return SubscriptionUserInfo(0, int(used_gb * 1073741824), int(total_gb * 1073741824), earliest_ts).format() if total_gb > 0 else None


def _friendly_dest_label(node):
    landing = node.get("landing") or {}
    ln, cc = str(landing.get("name") or "").strip(), str(node.get("exit_country") or landing.get("country") or "").upper()
    if "新加坡" in ln or cc == "SG": return "🇸🇬 新加坡"
    if "东京" in ln or "日本" in ln or cc == "JP": return "🇯🇵 日本"
    if "香港" in ln or cc == "HK": return "🇭🇰 香港"
    if "硅谷" in ln or "美" in ln or cc == "US": return "🇺🇸 硅谷"
    return ln or "🇺🇸 硅谷"


def friendly_base_name(node):
    if not isinstance(node, dict): return str(node or "")
    if node.get("display_name"): return str(node["display_name"])
    raw = str(node.get("name") or node.get("host") or "node")
    if "➔" in raw or "专线" in raw or "直连" in raw: return raw
    role, is_hy2 = node.get("role") or "", node.get("type") == "hysteria2" or "hy2" in raw.lower()
    if role == "standalone" or (role != "relay" and not node.get("landing") and raw in ("北京", "广州", "上海", "深圳")): return f"🇨🇳 {raw} (国内独立服务器)"
    if raw == "北京": return f"🇨🇳 北京专线 ➔ {_friendly_dest_label(node)} (极速防卡顿)"
    if raw == "广州": return f"🇨🇳 广州专线 ➔ {_friendly_dest_label(node)} (备用专线)"
    if raw in ("硅谷-HY2", "硅谷_HY2"): return "🇺🇸 硅谷-HY2 (HY2 极速)"
    if raw == "硅谷": return "🇺🇸 硅谷直连 (HY2 极速)" if is_hy2 else "🇺🇸 硅谷直连 (Reality 稳定)"
    if raw == "新加坡": return "🇸🇬 新加坡直连 (备用出海)"
    return f"🇨🇳 {raw}专线 ➔ {_friendly_dest_label(node) if (node.get('landing') or node.get('exit_country')) else '落地出口'}" if role == "relay" else raw


def format_display_name(node, now_ts=None):
    base, days = friendly_base_name(node), lifecycle.get_days_until_expiration(node, now_ts=now_ts)
    if days is None or days > 7: return base
    return f"【已过期】{base}" if days < 0 else (f"【⚠️明天到期!】{base}" if days <= 1 else f"【剩{days}天到期】{base}")


vless_uri = lambda n, now_ts=None: links.build(n, name=format_display_name(n, now_ts=now_ts))
hy2_uri = lambda n, now_ts=None: links.build_hy2(n, name=format_display_name(n, now_ts=now_ts))
node_uri = lambda n, now_ts=None: links.build_link(n, name=format_display_name(n, now_ts=now_ts))


def _relay_landing_ok(n: Dict[str, Any], all_hosts: Set[str], valid_hosts: Set[str]) -> bool:
    if (n.get("role") or "") != "relay" or not isinstance(n.get("landing"), dict): return True
    rhost, lhost = _bare_host(n.get("host")).lower(), _bare_host(n["landing"].get("host")).lower()
    if rhost and lhost and rhost == lhost: return False
    if not lhost or lhost not in all_hosts or lhost in valid_hosts: return True
    pol = n.get("landing_policy")
    return any(isinstance(c, dict) and (ch := _bare_host(c.get("host")).lower()) and ch != rhost and ch in valid_hosts for c in (n.get("fallback_landing"), pol.get("fallback") if isinstance(pol, dict) else None))


def _renderable(n: Dict[str, Any]) -> bool:
    return bool(_bare_host(n.get("host"))) and _valid_port(n.get("port")) is not None


def _select_subscription_nodes(nodes: Optional[List[Dict[str, Any]]], profile: str = "all", now_ts: Optional[int] = None, usage_data: Optional[Dict[str, Any]] = None) -> Tuple[List[Dict[str, Any]], str]:
    all_nodes = nodes or []
    ts = int(time.time()) if now_ts is None else now_ts
    eligible, stopped = quota_guard.controllable_hosts(all_nodes), quota_guard.stopped_hosts_frozen()
    valid = [n for n in all_nodes if in_subscription(n, now_ts=ts, usage_data=usage_data, controllable_hosts=eligible, _stopped=stopped) and _renderable(n)]
    all_hosts = {_bare_host(n.get("host")).lower() for n in all_nodes if isinstance(n, dict) and n.get("host")}
    valid_hosts = {_bare_host(n.get("host")).lower() for n in valid if n.get("host")}
    valid = [n for n in valid if _relay_landing_ok(n, all_hosts, valid_hosts)]
    prof = (profile or "all").lower()
    prof = prof if prof in ("all", "pro", "office", "lite", "direct") else "all"
    if prof == "direct":
        valid = [n for n in valid if (n.get("role") or "exit") != "relay" and (n.get("exit_country") or "").upper() != "CN"]
    return valid, prof


def render_v2ray_base64(nodes, profile="all", now_ts=None, usage_data=None):
    key = (_fast_key(("v2ray", nodes, profile, now_ts, usage_data)), quota_guard.stopped_hosts_frozen())
    if (hit := _cache_get(key, now_ts)) is not None: return hit
    ts = int(time.time()) if now_ts is None else now_ts
    valid, prof = _select_subscription_nodes(nodes, profile=profile, now_ts=ts, usage_data=usage_data)
    if prof == "office":
        if ov := [n for n in valid if (n.get("role") or "") == "relay" or n.get("landing_policy") == "dual"]: valid = ov
    return _cache_set(key, base64.b64encode("\n".join(node_uri(n, now_ts=ts) for n in valid).encode("utf-8")).decode("utf-8"), nodes, now_ts)


def _extract_ip_from_host_port(raw: Any):
    if not isinstance(raw, str) or any(ch in raw for ch in ("\r", "\n", "\u2028", "\u2029", "\x00")): return None
    s = raw.strip()
    if not s: return None
    if s.startswith("["):
        end = s.find("]")
        if end == -1: return None
        rest = s[end + 1:]
        if rest and (not rest.startswith(":") or not (rest[1:].isascii() and rest[1:].isdigit() and 1 <= int(rest[1:]) <= 65535)): return None
        return _parse_ip(s[1:end])
    if (ip_obj := _parse_ip(s)) is not None: return ip_obj
    if ":" in s:
        hp, port = s.rsplit(":", 1)
        if port.isascii() and port.isdigit() and 1 <= int(port) <= 65535: return _parse_ip(hp)
    return None


def _collect_node_direct_targets(valid: List[Dict[str, Any]], panel_domain: Optional[str] = None, v6_rule_type: str = "IP-CIDR6") -> Tuple[List[str], List[str]]:
    cidr_rules, domain_hosts, seen_ips, seen_doms = [], [], set(), set()
    def _add_ip(ip_obj):
        if ip_obj is not None and not ip_obj.is_loopback and str(ip_obj) not in seen_ips:
            seen_ips.add(str(ip_obj))
            cidr_rules.append(f"IP-CIDR,{ip_obj}/32,DIRECT,no-resolve" if ip_obj.version == 4 else f"{v6_rule_type},{ip_obj}/128,DIRECT,no-resolve")
    for n in valid:
        for k in ("host", "ip", "exit_ip"):
            val = str(n.get(k) or "").strip()
            if not val or val == "-": continue
            if (ip_obj := _parse_ip(val)) is not None: _add_ip(ip_obj)
            elif (dom := _clean_domain_candidate(val)) and dom not in seen_doms: seen_doms.add(dom); domain_hosts.append(dom)
    _add_ip(_extract_ip_from_host_port(panel_domain))
    return cidr_rules, domain_hosts


def _sanitize_http_url(raw_url: Any) -> Optional[str]:
    if not isinstance(raw_url, str) or any(ch in raw_url for ch in ("\r", "\n", "\u2028", "\u2029", "\x00")): return None
    s = raw_url.strip()
    if not s or any(ch.isspace() or ord(ch) < 32 or ord(ch) == 127 or ch == "," for ch in s): return None
    try: p = urllib.parse.urlsplit(s); return s if p.scheme.lower() in ("http", "https") and p.netloc and p.hostname else None
    except Exception: return None


def _isp_allows_udp(isp) -> bool:
    return True if not isinstance(isp, dict) or not isp else (False if str(isp.get("type") or "socks").lower() == "http" else bool(isp.get("udp")))


def clash_proxy_lines(n, now_ts=None, _disp_name=None):
    name, server, port = (format_display_name(n, now_ts=now_ts) if _disp_name is None else _disp_name), _bare_host(n["host"]), _valid_port(n["port"])
    if port is None: raise ValueError(f"invalid port: {n.get('port')}")
    sni = str(n.get("sni") or server)
    if n.get("type") == "hysteria2":
        up_mbps, down_mbps = int(n.get("up_mbps") or 100), int(n.get("down_mbps") or 300)
        return [
            f"  - name: {_yaml_string(name)}", "    type: hysteria2", f"    server: {_yaml_string(server)}", f"    port: {port}",
            f"    password: {_yaml_string(n.get('password') or '')}", f'    up: "{up_mbps} Mbps"', f'    down: "{down_mbps} Mbps"',
            f"    sni: {_yaml_string(sni)}", "    skip-cert-verify: true", "    alpn: [h3]",
            "    fast-open: true", "    obfs: salamander", f"    obfs-password: {_yaml_string(n.get('obfs_password') or '')}",
        ]
    return [
        f"  - name: {_yaml_string(name)}", "    type: vless", f"    server: {_yaml_string(server)}", f"    port: {port}",
        f"    uuid: {_yaml_string(n.get('uuid') or '')}", "    network: tcp", f"    udp: {'true' if _isp_allows_udp(n.get('isp')) else 'false'}",
        "    tfo: true", "    tls: true", "    flow: xtls-rprx-vision", f"    servername: {_yaml_string(sni)}",
        "    client-fingerprint: chrome", "    reality-opts:", f"      public-key: {_yaml_string(n.get('pbk') or '')}", f"      short-id: {_yaml_string(n.get('sid') or '')}",
    ]


def _clash_groups_and_rules(profile: str, valid, names: List[str], top_rules: List[str], dom_rules: List[str]) -> List[str]:
    esc = ", ".join(_yaml_string(x) for x in names)
    if profile == "office":
        return ["", "proxy-groups:", '  - name: "🛡️ 安全办公"', "    type: fallback", f"    proxies: [{esc}]", "    url: http://www.gstatic.com/generate_204", "    interval: 120", "    lazy: true", "", "rules:", *top_rules, *dom_rules, "  - GEOIP,CN,DIRECT,no-resolve", "  - MATCH,🛡️ 安全办公", ""]
    if profile == "lite":
        return ["", "proxy-groups:", '  - name: "🚀 智能优选"', "    type: url-test", f"    proxies: [{esc}]", "    url: http://www.gstatic.com/generate_204", "    interval: 120", "    tolerance: 50", "    lazy: true", "", "rules:", *top_rules, *dom_rules, "  - GEOIP,CN,DIRECT,no-resolve", "  - MATCH,🚀 智能优选", ""]
    ai_cand = [nm for n, nm in zip(valid, names) if n.get("isp")] or [nm for n, nm in zip(valid, names) if (n.get("exit_country") or "").upper() == "US" or "硅谷" in (n.get("name") or "") or "美" in (n.get("name") or "")]
    esc_ai = ", ".join(_yaml_string(x) for x in dict.fromkeys((ai_cand or names) + names))
    reserved = ("自动选择", "🛡️ 故障转移", "🤖 AI 业务")
    esc_sel = ", ".join([_yaml_string(x) for x in reserved] + [_yaml_string(x) for x in names if x not in reserved])
    return [
        "", "proxy-groups:", '  - name: "自动选择"', "    type: url-test", f"    proxies: [{esc}]", "    url: http://www.gstatic.com/generate_204", "    interval: 120", "    tolerance: 50", "    lazy: true", "",
        '  - name: "🛡️ 故障转移"', "    type: fallback", f"    proxies: [{esc}]", "    url: http://www.gstatic.com/generate_204", "    interval: 120", "    lazy: true", "",
        '  - name: "🤖 AI 业务"', "    type: select", f"    proxies: [{esc_ai}]", "", '  - name: "节点选择"', "    type: select", f"    proxies: [{esc_sel}]", "",
        "rules:", *top_rules, *_CLASH_AI_RULES, *dom_rules, "  - GEOIP,CN,DIRECT,no-resolve", "  - MATCH,节点选择", "",
    ]


def render_clash_yaml(nodes, profile="all", now_ts=None, usage_data=None, direct_domains=None, panel_domain=None):
    env_dd = os.environ.get("OWNLINE_DIRECT_DOMAINS", "") if direct_domains is None else None
    key = (_fast_key(("clash", nodes, profile, now_ts, usage_data, direct_domains, env_dd, panel_domain)), quota_guard.stopped_hosts_frozen())
    if (hit := _cache_get(key, now_ts)) is not None: return hit
    ts = int(time.time()) if now_ts is None else now_ts
    valid, prof = _select_subscription_nodes(nodes, profile=profile, now_ts=ts, usage_data=usage_data)
    custom_dd = normalize_direct_domains(direct_domains=direct_domains, panel_domain=panel_domain)
    custom_set = set(custom_dd)
    dom_rules = [f"  - DOMAIN-SUFFIX,{d},DIRECT" for d in DOMESTIC_DIRECT_SUFFIXES if d not in custom_set] if custom_set else list(_CLASH_DOMESTIC_RULES)
    extra_pol = [f"    {_yaml_string('+.' + d)}: [{_yaml_string(_DOMESTIC_DOH)}]" for d in custom_dd if d not in _DOMESTIC_DIRECT_SUFFIX_SET]
    names = [format_display_name(n, now_ts=ts) for n in valid]
    lines = ["# 由 admin.py 原生内置订阅动态生成与分发", f"# 客群适配模式: {prof.upper()}", *_CLASH_PRE_DNS, *_CLASH_DOMESTIC_POLICY, *extra_pol, *_CLASH_MID_BLOCK]
    for n, nm in zip(valid, names): lines.extend(clash_proxy_lines(n, now_ts=ts, _disp_name=nm))
    cidrs, dom_hosts = _collect_node_direct_targets(valid, panel_domain=panel_domain)
    top_rules = [f"  - {r}" for r in cidrs] + [f"  - DOMAIN,{d},DIRECT" for d in dom_hosts] + [f"  - DOMAIN-SUFFIX,{d},DIRECT" for d in custom_dd] + list(_CLASH_STUN_RULES)
    lines.extend(_clash_groups_and_rules(prof, valid, names, top_rules, dom_rules))
    return _cache_set(key, "\n".join(lines), nodes, now_ts)


def render_shadowrocket_conf(nodes, profile="all", now_ts=None, usage_data=None, direct_domains=None, panel_domain=None, config_url=None, sub_url=None):
    env_dd = os.environ.get("OWNLINE_DIRECT_DOMAINS", "") if direct_domains is None else None
    key = (_fast_key(("sr", nodes, profile, now_ts, usage_data, direct_domains, env_dd, panel_domain, config_url, sub_url)), quota_guard.stopped_hosts_frozen())
    if (hit := _cache_get(key, now_ts)) is not None: return hit
    ts = int(time.time()) if now_ts is None else now_ts
    valid, prof = _select_subscription_nodes(nodes, profile=profile, now_ts=ts, usage_data=usage_data)
    custom_dd = normalize_direct_domains(direct_domains=direct_domains, panel_domain=panel_domain)
    custom_set = set(custom_dd)
    safe_cfg, safe_sub = _sanitize_http_url(config_url), _sanitize_http_url(sub_url)
    cidrs, dom_hosts = _collect_node_direct_targets(valid, panel_domain=panel_domain, v6_rule_type="IP-CIDR")
    lines = ([f"#!MANAGED-CONFIG {safe_cfg} interval=43200 strict=false"] if safe_cfg else []) + list(_SR_GENERAL)
    has_ai_sticky = bool(safe_sub and prof in ("all", "pro", "direct"))
    if has_ai_sticky: lines.extend(["", "[Proxy Group]", f"AI-Sticky = select, PROXY, policy-path={safe_sub}, update-interval=43200"])
    lines.extend(["", "[Rule]", *cidrs, *(f"DOMAIN,{h},DIRECT" for h in dom_hosts), *(f"DOMAIN-SUFFIX,{d},DIRECT" for d in custom_dd), *_SR_STUN_RULES])
    if prof in ("all", "pro", "direct"):
        ai_t = "AI-Sticky" if has_ai_sticky else "PROXY"
        lines.extend(f"DOMAIN-KEYWORD,{k},{ai_t}" for k in AI_DOMAIN_KEYWORDS)
        lines.extend(f"DOMAIN-SUFFIX,{d},{ai_t}" for d in AI_DOMAIN_SUFFIXES)
    lines.extend(f"DOMAIN-SUFFIX,{d},DIRECT" for d in DOMESTIC_DIRECT_SUFFIXES if d not in custom_set)
    lines.extend(_SR_TAIL)
    return _cache_set(key, "\n".join(lines), nodes, now_ts)


def pick_landing(nodes, status=None):
    status, cands = status or {}, []
    for n in nodes or ():
        if not isinstance(n, dict) or n.get("enabled") is False or n.get("cleanup_pending"): continue
        cc = (n.get("exit_country") or "").upper()
        if n.get("health") == "ok" and n.get("source") != "external" and (n.get("role") or "exit") != "relay" and cc and cc != "CN" and all(n.get(k) for k in ("host", "port", "uuid", "pbk", "sid", "sni")) and _valid_port(n.get("port")):
            st = status.get(n.get("name")) or {}
            reach_tier = 2 if st.get("ok") is False else (1 if st.get("cn_ok") is False else 0)
            cn_ms, ms = (st.get("cn_ms") if st.get("cn_ok") is True else None), st.get("ms")
            eff_ms = cn_ms if (isinstance(cn_ms, (int, float)) and not isinstance(cn_ms, bool) and cn_ms > 0) else (ms if (isinstance(ms, (int, float)) and not isinstance(ms, bool) and ms > 0) else 9999)
            cands.append((reach_tier, eff_ms, n.get("name") or "", n))
    if not cands: return None
    best = min(cands, key=lambda x: (x[0], x[1], x[2]))[3]
    return {k: best[k] for k in ("host", "port", "uuid", "pbk", "sid", "sni")}


class SubscriptionEngine:
    @staticmethod
    def detect_format(path: str, qs_params: Dict[str, List[str]], user_agent: str) -> str:
        target = (qs_params.get("target") or [""])[0].lower()
        if path.endswith("/clash") or target == "clash": return "clash"
        if path.endswith(("/shadowrocket", "/sr", "/sr.conf")) or target in ("shadowrocket", "sr"): return "shadowrocket"
        return "clash" if _CLASH_UA_RE.search(user_agent or "") else "base64"

    @staticmethod
    def render_payload(nodes: List[Dict[str, Any]], fmt: str, profile: str = "all", usage_data: Optional[Dict[str, Any]] = None, now_ts: Optional[int] = None, direct_domains: Optional[Any] = None, panel_domain: Optional[str] = None, config_url: Optional[str] = None, sub_url: Optional[str] = None) -> Tuple[bytes, str, str]:
        env_dd = os.environ.get("OWNLINE_DIRECT_DOMAINS", "") if direct_domains is None else None
        key = (_fast_key(("payload", fmt, nodes, profile, now_ts, usage_data, direct_domains, env_dd, panel_domain, config_url, sub_url)), quota_guard.stopped_hosts_frozen())
        if (hit := _cache_get(key, now_ts)) is not None: return hit
        if fmt == "clash": res = (render_clash_yaml(nodes, profile=profile, now_ts=now_ts, usage_data=usage_data, direct_domains=direct_domains, panel_domain=panel_domain).encode("utf-8"), "text/yaml; charset=utf-8", "clash.yaml")
        elif fmt == "shadowrocket": res = (render_shadowrocket_conf(nodes, profile=profile, now_ts=now_ts, usage_data=usage_data, direct_domains=direct_domains, panel_domain=panel_domain, config_url=config_url, sub_url=sub_url).encode("utf-8"), "text/plain; charset=utf-8", "ownline-shadowrocket.conf")
        else: res = (render_v2ray_base64(nodes, profile=profile, now_ts=now_ts, usage_data=usage_data).encode("utf-8"), "text/plain; charset=utf-8", "subscription.txt")
        return _cache_set(key, res, nodes, now_ts)

    @classmethod
    def handle_request(cls, nodes: List[Dict[str, Any]], path: str, qs: str, user_agent: str, usage_data: Optional[Dict[str, Any]] = None, now_ts: Optional[int] = None, direct_domains: Optional[Any] = None, panel_domain: Optional[str] = None, config_url: Optional[str] = None, sub_url: Optional[str] = None) -> Dict[str, Any]:
        qs_params = urllib.parse.parse_qs(qs) if qs else {}
        if path.endswith("/singbox") or (qs_params.get("target") or [""])[0] == "singbox":
            return {"status": 404, "headers": [("Content-Type", "application/json; charset=utf-8")], "body": json.dumps({"ok": False, "error": "singbox subscription format is not supported"}).encode("utf-8"), "format": "error", "profile": "", "node_count": 0}
        fmt = cls.detect_format(path, qs_params, user_agent)
        profile = (qs_params.get("profile") or qs_params.get("mode") or ["all"])[0].lower()
        env_dd = os.environ.get("OWNLINE_DIRECT_DOMAINS", "") if direct_domains is None else None
        rkey = (_fast_key(("req", fmt, profile, nodes, now_ts, usage_data, direct_domains, env_dd, panel_domain, config_url, sub_url)), quota_guard.stopped_hosts_frozen())
        if (hit := _cache_get(rkey, now_ts)) is None:
            ts = int(time.time()) if now_ts is None else now_ts
            valid_all, _ = _select_subscription_nodes(nodes, profile="all", now_ts=ts, usage_data=usage_data)
            content, ctype, fname = cls.render_payload(nodes, fmt=fmt, profile=profile, usage_data=usage_data, now_ts=ts, direct_domains=direct_domains, panel_domain=panel_domain, config_url=config_url, sub_url=sub_url)
            hdrs = [("Content-Type", ctype), ("Content-Disposition", f'attachment; filename="{fname}"'), ("Cache-Control", "no-store"), ("Content-Length", str(len(content)))]
            if userinfo := subscription_userinfo(usage_data, nodes=nodes): hdrs.append(("Subscription-Userinfo", userinfo))
            hit = _cache_set(rkey, (hdrs, content, len(valid_all)), nodes, now_ts)
        hdrs, content, ncount = hit
        return {"status": 200, "headers": list(hdrs), "body": content, "format": {"clash": "Clash YAML", "shadowrocket": "Shadowrocket Conf"}.get(fmt, "Base64"), "profile": profile, "node_count": ncount}
