"""vless/HY2/ISP 代理链接解析与生成。"""
import base64, ipaddress, re, urllib.parse
from functools import lru_cache


class LinkError(Exception):
    pass


REQUIRED = ["pbk", "sid", "sni"]
_REQ_LABELS = {"pbk": "pbk（Reality 公钥）", "sid": "sid（short id）", "sni": "sni（伪装域名）"}
UUID_RE = r"^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$"
_UUID_PAT, _SID_PAT = re.compile(UUID_RE), re.compile(r"[0-9a-fA-F]{1,32}")
_HOST_PAT = re.compile(r"^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$")
_CURL_USER_PAT = re.compile(r'(?:--proxy-user|-U)(?:=|\s+)(?:"([^"]+)"|\'([^\']+)\'|([^\s"\']+))')
_CURL_PROXY_PAT = re.compile(r'(?:--proxy|-x)(?:=|\s+)["\']?([^"\'\s]+)["\']?')
_CTRL_RE = re.compile(r"[\x00-\x1f\x7f\u2028\u2029]")
_enc = lambda v: urllib.parse.quote(str(v or ""), safe="")


def _valid_port(val, label="端口不合法"):
    try:
        p = int(val)
    except Exception:
        raise LinkError(f"{label}：{val}")
    if isinstance(val, bool) or not (1 <= p <= 65535):
        raise LinkError(f"{label}：{val}")
    return p


def _fmt_host(raw) -> str:
    s = str(raw or "").strip()
    if not s or _CTRL_RE.search(s) or any(c.isspace() for c in s):
        raise LinkError("服务器地址不合法")
    bare = s[1:-1] if (s.startswith("[") and s.endswith("]")) else s
    if ":" in bare:
        try:
            ipaddress.IPv6Address(bare)
        except ValueError:
            raise LinkError(f"IPv6 地址不合法：{raw}")
        return f"[{bare}]"
    return bare


@lru_cache(maxsize=1024)
def _parse_vless_cached(link: str) -> tuple:
    if _CTRL_RE.search(link): raise LinkError("链接包含非法控制字符")
    if not link.lower().startswith("vless://"): raise LinkError("只支持 vless:// 开头的链接")
    try: u = urllib.parse.urlsplit(link)
    except Exception: raise LinkError("链接格式不对，无法解析")
    if not u.hostname: raise LinkError("链接里没有服务器地址")
    port = _valid_port(u.port or 0)
    uuid = u.username or ""
    if not _UUID_PAT.match(uuid): raise LinkError("uuid 格式不对")
    q = dict(urllib.parse.parse_qsl(u.query))
    if q.get("security") != "reality": raise LinkError("只支持 security=reality 的节点")
    sid = q.get("sid") or ""
    if sid and not _SID_PAT.fullmatch(sid): raise LinkError("sid 必须是十六进制（0-9a-f），现在填的是 %s" % sid)
    for k in REQUIRED:
        if not q.get(k): raise LinkError("链接缺少 %s" % _REQ_LABELS[k])
    return (("name", urllib.parse.unquote(u.fragment or "") or u.hostname), ("host", u.hostname), ("port", port), ("uuid", uuid),
            ("pbk", q["pbk"]), ("sid", q["sid"]), ("sni", q["sni"]), ("flow", q.get("flow") or "xtls-rprx-vision"), ("type", q.get("type") or "tcp"))


def parse(link):
    if not link or not str(link).strip(): raise LinkError("链接是空的")
    return dict(_parse_vless_cached(str(link).strip()))


def build(node, name=None):
    disp = str(name or node.get("name") or node.get("host") or "vless")
    host, port = _fmt_host(node.get("host")), _valid_port(node.get("port"))
    q = "encryption=none&flow=%s&security=reality&sni=%s&fp=chrome&pbk=%s&sid=%s&type=%s&headerType=none" % (
        _enc(node.get("flow") or "xtls-rprx-vision"), _enc(node.get("sni") or node.get("host")), _enc(node.get("pbk")), _enc(node.get("sid")), _enc(node.get("type") or "tcp"))
    return f"vless://{_enc(node.get('uuid'))}@{host}:{port}?{q}#{urllib.parse.quote(disp)}"


def build_hy2(node, name=None):
    disp = str(name or node.get("name") or node.get("host") or "hy2")
    host, port = _fmt_host(node.get("host")), _valid_port(node.get("port"))
    q = f"insecure=1&sni={_enc(node.get('sni') or node.get('host'))}&alpn=h3&obfs=salamander&obfs-password={_enc(node.get('obfs_password'))}&fastopen=1"
    return f"hysteria2://{_enc(node.get('password'))}@{host}:{port}?{q}#{urllib.parse.quote(disp)}"


def build_link(node, name=None):
    return build_hy2(node, name=name) if node.get("type") == "hysteria2" else build(node, name=name)


def _valid_proxy_host(host: str) -> bool:
    if not host or not isinstance(host, str) or len(host) > 253 or _CTRL_RE.search(host): return False
    try: ipaddress.ip_address(host); return True
    except ValueError: return bool(_HOST_PAT.fullmatch(host))


@lru_cache(maxsize=1024)
def _parse_isp_cached(text: str) -> tuple:
    if _CTRL_RE.search(text): raise LinkError("代理链接包含非法控制字符")
    if (text.startswith('"') and text.endswith('"')) or (text.startswith("'") and text.endswith("'")): text = text[1:-1].strip()
    cu = cp = None
    if "curl " in text or text.startswith("curl"):
        if m_u := _CURL_USER_PAT.search(text):
            raw = next((g for g in m_u.groups() if g is not None), "").strip()
            cu, cp = raw.split(":", 1) if ":" in raw else ((raw, "") if raw else (None, None))
        m_c = _CURL_PROXY_PAT.search(text)
        if not m_c: raise LinkError("无法从 curl 命令中解析出代理参数（--proxy 或 -x）")
        text = m_c.group(1).strip()
    text = text.rstrip("/")
    def _fin(res: dict) -> tuple:
        if cu and not res.get("username"):
            res["username"] = cu
            if cp is not None and not res.get("password"): res["password"] = cp
        return tuple(res.items())
    parts = text.split(":")
    if (len(parts) == 2 or len(parts) >= 4) and parts[1].isascii() and parts[1].isdigit() and "//" not in text and "@" not in text:
        ip, port = parts[0].strip(), _valid_port(parts[1].strip(), "代理端口不合法（必须是 1-65535）")
        if not _valid_proxy_host(ip): raise LinkError("代理链接中缺少合法服务器地址")
        return (("type", "socks"), ("server", ip), ("server_port", port), ("username", parts[2].strip()), ("password", ":".join(parts[3:]).strip())) if len(parts) >= 4 else _fin({"type": "socks", "server": ip, "server_port": port})
    try: u = urllib.parse.urlsplit(text if "://" in text else "socks5://" + text)
    except Exception: raise LinkError("代理链接格式不正确")
    scheme = (u.scheme or "").lower()
    if scheme not in ("socks5", "socks", "http", "https"): raise LinkError("只支持 socks5:// 或 http:// 格式的代理链接")
    if not _valid_proxy_host(u.hostname or ""): raise LinkError("代理链接中缺少合法服务器地址")
    port = _valid_port(u.port or 0, "代理端口不合法（必须是 1-65535）")
    res = {"type": "socks" if "socks" in scheme else "http", "server": u.hostname, "server_port": port}
    if u.username: res["username"] = urllib.parse.unquote(u.username)
    if u.password: res["password"] = urllib.parse.unquote(u.password)
    return _fin(res)


def parse_isp_proxy(url):
    if not url or not str(url).strip(): raise LinkError("代理链接为空")
    return dict(_parse_isp_cached(str(url).strip()))


def build_deep_links(sub_url: str, name: str = "OwnLine") -> dict:
    if not sub_url or _CTRL_RE.search(sub_url): return {"shadowrocket": "", "shadowrocket_config": "", "clash": ""}
    b64, base, qn = base64.b64encode(sub_url.encode("utf-8")).decode("ascii"), sub_url.rstrip("/"), urllib.parse.quote(_CTRL_RE.sub("", str(name or "OwnLine")))
    sr_cfg = base if base.endswith("/shadowrocket") else base + "/shadowrocket"
    cl_url = base if base.endswith("/clash") else base + "/clash"
    return {"shadowrocket": f"shadowrocket://add/sub://{b64}?title={qn}", "shadowrocket_config": f"shadowrocket://config/add/{urllib.parse.quote(sr_cfg, safe='')}", "clash": f"clash://install-config?url={urllib.parse.quote(cl_url, safe='')}&name={qn}"}
