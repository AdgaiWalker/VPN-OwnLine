"""sing-box 配置模板：出口（exit）、中转（relay）与规范化 JSON 缓存。"""
import json, marshal, re

try:
    from .ai_domains import AI_DOMAIN_KEYWORDS, AI_DOMAIN_SUFFIXES
except ImportError:
    from ai_domains import AI_DOMAIN_KEYWORDS, AI_DOMAIN_SUFFIXES

_SID_RE = re.compile(r"[0-9a-fA-F]{1,32}")
_JSON_CACHE: dict = {}
_JSON_CACHE_MAX = 256
_AI_KW, _AI_SUF = list(AI_DOMAIN_KEYWORDS), list(AI_DOMAIN_SUFFIXES)

_log = lambda: {"level": "warn", "output": "/var/log/sing-box.log", "timestamp": True}
_direct = lambda: {"type": "direct", "tag": "direct"}
_bootstrap_dns = lambda: {"tag": "bootstrap-dns", "type": "local"}
_resolve_rule = lambda server, **m: {**m, "action": "resolve", "server": server, "strategy": "ipv4_only"}
_base_route = lambda rules, final: {"default_domain_resolver": {"server": "bootstrap-dns", "strategy": "ipv4_only"}, "rules": [{"action": "sniff"}, {"protocol": "dns", "action": "hijack-dns"}, *rules], "final": final}
_doh = lambda tag, detour=None: {"tag": tag, "type": "https", "server": "1.1.1.1", "server_port": 443, "path": "/dns-query", **({"detour": detour} if detour else {})}
_valid_port = lambda v: isinstance(v, (int, str)) and not isinstance(v, bool) and str(v).lstrip().isdigit() and 1 <= int(v) <= 65535


def _inbound(port, uuid, sni, private_key, sid):
    return {"type": "vless", "tag": "vless-reality", "listen": "::", "listen_port": int(port), "tcp_fast_open": True, "users": [{"uuid": uuid, "flow": "xtls-rprx-vision"}], "tls": {"enabled": True, "server_name": sni, "reality": {"enabled": True, "handshake": {"server": sni, "server_port": 443}, "private_key": private_key, "short_id": [sid]}}}


def _hy2_inbound(port, password, obfs_password, sni, cert_path="/opt/sing-box/hy2.crt", key_path="/opt/sing-box/hy2.key", up_mbps=200, down_mbps=500):
    return {"type": "hysteria2", "tag": "hy2", "listen": "::", "listen_port": int(port), "users": [{"password": password}], "up_mbps": int(up_mbps), "down_mbps": int(down_mbps), "tls": {"enabled": True, "server_name": sni, "alpn": ["h3"], "certificate_path": cert_path, "key_path": key_path}, "obfs": {"type": "salamander", "password": obfs_password}}


def _isp_outbound(isp):
    return {"type": isp.get("type", "socks"), "tag": "isp-out", "server": str(isp["server"]), "server_port": int(isp["server_port"]), **{k: str(isp[k]) for k in ("username", "password") if isp.get(k)}}


def _warp_outbound(warp=None):
    w = warp or {}
    return {"type": "socks", "tag": "warp-out", "server": str(w.get("server") or "127.0.0.1"), "server_port": int(w.get("server_port") or 40000)}


def _warp_endpoint(warp=None):
    w = warp or {}
    addr = w.get("local_address") or ["172.16.0.2/32"]
    return {"type": "wireguard", "tag": "warp-out", "private_key": str(w.get("private_key") or ""), "address": [addr] if isinstance(addr, str) else list(addr), "mtu": int(w.get("mtu") or 1280), "peers": [{"address": str(w.get("server") or "engage.cloudflareclient.com"), "port": int(w.get("server_port") or 2408), "public_key": str(w.get("peer_public_key") or "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo="), "allowed_ips": ["0.0.0.0/0", "::/0"]}]}


def exit_config(port, uuid, sni, private_key, sid, hy2=None, isp=None, warp=None):
    ibs = [_inbound(port, uuid, sni, private_key, sid)]
    if hy2:
        ibs.append(_hy2_inbound(hy2.get("port", port), hy2["password"], hy2["obfs_password"], hy2.get("sni", sni), cert_path=hy2.get("cert_path") or "/opt/sing-box/hy2.crt", key_path=hy2.get("key_path") or "/opt/sing-box/hy2.key", up_mbps=int(hy2.get("up_mbps") or 200), down_mbps=int(hy2.get("down_mbps") or 500)))
    if isp:
        allow_udp = bool(isp.get("udp")) and str(isp.get("type") or "socks").lower() != "http"
        rules = ([] if allow_udp else [{"network": "udp", "action": "reject"}]) + [_resolve_rule("isp-dns"), {"outbound": "isp-out"}]
        return {"log": _log(), "dns": {"servers": [_doh("isp-dns", detour="isp-out"), _bootstrap_dns()], "final": "isp-dns", "strategy": "ipv4_only", "independent_cache": True}, "inbounds": ibs, "outbounds": [_isp_outbound(isp), _direct()], "route": _base_route(rules, "isp-out")}
    if warp:
        is_socks = warp.get("type") == "socks" or (warp.get("server") and warp.get("server_port") and str(warp.get("server_port")) != "2408")
        dns_cfg = {"servers": [_doh("exit-dns"), _doh("warp-dns", detour="warp-out"), _bootstrap_dns()], "rules": [{"domain_keyword": list(_AI_KW), "server": "warp-dns", "strategy": "ipv4_only"}, {"domain_suffix": list(_AI_SUF), "server": "warp-dns", "strategy": "ipv4_only"}], "final": "exit-dns", "strategy": "ipv4_only", "independent_cache": True}
        route = _base_route([_resolve_rule("warp-dns", type="logical", mode="or", rules=[{"domain_keyword": list(_AI_KW)}, {"domain_suffix": list(_AI_SUF)}]), {"domain_keyword": list(_AI_KW), "outbound": "warp-out"}, {"domain_suffix": list(_AI_SUF), "outbound": "warp-out"}, _resolve_rule("exit-dns"), {"outbound": "direct"}], "direct")
        cfg = {"log": _log(), "dns": dns_cfg, "inbounds": ibs, "outbounds": [_direct()], "route": route}
        if is_socks: cfg["outbounds"].insert(0, _warp_outbound(warp))
        else: cfg["endpoints"] = [_warp_endpoint(warp)]
        return cfg
    return {"log": _log(), "dns": {"servers": [_doh("exit-dns"), _bootstrap_dns()], "final": "exit-dns", "strategy": "ipv4_only", "independent_cache": True}, "inbounds": ibs, "outbounds": [_direct()], "route": _base_route([_resolve_rule("exit-dns"), {"outbound": "direct"}], "direct")}


def _vless_landing_outbound(landing, tag="landing"):
    return {"type": "vless", "tag": tag, "server": landing["host"], "server_port": int(landing["port"]), "uuid": landing["uuid"], "flow": landing.get("flow") or "xtls-rprx-vision", "tcp_fast_open": True, "tls": {"enabled": True, "server_name": landing["sni"], "utls": {"enabled": True, "fingerprint": "chrome"}, "reality": {"enabled": True, "public_key": landing["pbk"], "short_id": landing["sid"]}}}


def relay_config(port, uuid, sni, private_key, sid, landing, fallback_landing=None):
    if fallback_landing:
        obs = [_vless_landing_outbound(landing, "landing-primary"), _vless_landing_outbound(fallback_landing, "landing-fallback"), {"type": "urltest", "tag": "auto-landing", "outbounds": ["landing-primary", "landing-fallback"], "url": "https://www.gstatic.com/generate_204", "interval": "1m", "tolerance": 30, "idle_timeout": "15m", "interrupt_exist_connections": False}, _direct()]
        route = {"rules": [{"outbound": "auto-landing"}]}
    else:
        obs, route = [_vless_landing_outbound(landing, "landing"), _direct()], {"rules": [{"outbound": "landing"}]}
    return {"log": _log(), "inbounds": [_inbound(port, uuid, sni, private_key, sid)], "outbounds": obs, "route": route}


def render_config_json(cfg, *, compact=False) -> str:
    try:
        key = (compact, marshal.dumps(cfg))
    except ValueError:
        key = None
    if key is not None and (hit := _JSON_CACHE.get(key)) is not None:
        return hit
    txt = json.dumps(cfg, ensure_ascii=False) if compact else (json.dumps(cfg, ensure_ascii=False, indent=2) + "\n")
    if key is not None:
        if len(_JSON_CACHE) >= _JSON_CACHE_MAX:
            _JSON_CACHE.pop(next(iter(_JSON_CACHE)))
        _JSON_CACHE[key] = txt
    return txt


def validate(cfg):
    errs, ibs = [], cfg.get("inbounds") or []
    if not ibs: return ["缺少 inbounds"]
    ib = ibs[0]
    if not _valid_port(ib.get("listen_port")): errs.append("inbound 端口不合法")
    for extra_ib in ibs[1:]:
        if not _valid_port(extra_ib.get("listen_port")): errs.append("附加 inbound 端口不合法")
    users, tls = ib.get("users") or [], ib.get("tls") or {}
    reality = tls.get("reality") or {}
    if not users or not users[0].get("uuid"): errs.append("缺少 uuid")
    if not reality.get("private_key"): errs.append("缺少 reality private_key")
    sids = reality.get("short_id") or []
    if not sids: errs.append("缺少 short_id")
    for sid in sids:
        if not _SID_RE.fullmatch(str(sid)): errs.append("short_id 必须是十六进制：%s" % sid)
    if not tls.get("server_name"): errs.append("缺少 sni")
    for ep in cfg.get("endpoints") or []:
        if ep.get("type") == "wireguard":
            if not ep.get("private_key"): errs.append("WARP 端点缺少 private_key")
            peers = ep.get("peers") or []
            if not peers or not peers[0].get("public_key"): errs.append("WARP 端点缺少 peer public_key")
            elif not _valid_port(peers[0].get("port")): errs.append("WARP 端点端口不合法")
    for ob in cfg.get("outbounds") or []:
        ot = ob.get("type")
        if ot == "vless":
            r = (ob.get("tls") or {}).get("reality") or {}
            if not (ob.get("server") and ob.get("uuid")): errs.append("落地节点缺少 server 或 uuid")
            if not _valid_port(ob.get("server_port")): errs.append("落地节点端口不合法")
            if not r.get("public_key"): errs.append("落地节点缺少 public_key")
            if not _SID_RE.fullmatch(str(r.get("short_id") or "")): errs.append("落地节点 short_id 必须是十六进制")
        elif ot in ("socks", "http"):
            if not (ob.get("server") and ob.get("server_port")): errs.append("ISP 出口代理缺少 server 或 server_port")
            elif not _valid_port(ob.get("server_port")): errs.append("ISP 出口代理端口不合法")
        elif ot == "wireguard" and (not ob.get("server") or not ob.get("private_key")): errs.append("WARP 出口代理缺少 server 或 private_key")
    return errs
