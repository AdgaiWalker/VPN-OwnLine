"""免密反向自举入网凭据（Pre-Auth Token）管理器。"""
from __future__ import annotations
import json, re, secrets, threading, time
from typing import Any, Dict, Optional
from . import templates

DEFAULT_TTL = 900
TOKEN_RE = re.compile(r"^[0-9a-fA-F]{64}$")
_SAFE_URL_RE = re.compile(r"^https?://[A-Za-z0-9._:\[\]-]+(?:/[A-Za-z0-9._~/-]*)?$")
_UNSAFE_SHELL_RE = re.compile(r"[\$`\"'\\;\|\&\n\r\x00-\x1f\x7f]")
_LOCK, _TOKENS = threading.Lock(), {}


def _clean_expired_locked(now: float) -> None:
    for t in [k for k, v in _TOKENS.items() if v.get("expires_at", 0) <= now]:
        _TOKENS.pop(t, None)


def create_token(name: str = "", role: str = "exit", landing: Optional[Dict[str, Any]] = None, port: Optional[int] = None, expires_in: int = DEFAULT_TTL, now_ts: Optional[float] = None) -> Dict[str, Any]:
    now, token, role_norm = time.time() if now_ts is None else float(now_ts), secrets.token_hex(32), "relay" if str(role).lower() == "relay" else "exit"
    rec = {"token": token, "name": (name or "").strip(), "role": role_norm, "port": int(port) if port else (8443 if role_norm == "relay" else 443), "landing": landing, "created_at": now, "expires_at": now + max(60, int(expires_in))}
    with _LOCK:
        _clean_expired_locked(now)
        _TOKENS[token] = rec
    return dict(rec)


def _lookup_token(token: str, now_ts: Optional[float], *, consume: bool) -> Optional[Dict[str, Any]]:
    if not token or not isinstance(token, str) or not TOKEN_RE.fullmatch(token):
        return None
    now = time.time() if now_ts is None else float(now_ts)
    with _LOCK:
        _clean_expired_locked(now)
        rec = _TOKENS.pop(token, None) if consume else _TOKENS.get(token)
        return dict(rec) if rec and rec.get("expires_at", 0) > now else None


verify_token = lambda token, now_ts=None: _lookup_token(token, now_ts, consume=False)
consume_token = lambda token, now_ts=None: _lookup_token(token, now_ts, consume=True)


def clear_all_tokens_for_testing() -> None:
    with _LOCK:
        _TOKENS.clear()


def _validate_script_inputs(token: str, server_url: str, role: str, landing: Optional[Dict[str, Any]]) -> tuple[str, str]:
    if not isinstance(token, str) or not TOKEN_RE.fullmatch(token):
        raise ValueError("invalid join token")
    url = (server_url or "").rstrip("/")
    if not url or not _SAFE_URL_RE.fullmatch(url) or _UNSAFE_SHELL_RE.search(url):
        raise ValueError("invalid server_url")
    role_norm = str(role or "").lower()
    if role_norm not in ("exit", "relay"):
        raise ValueError("invalid role")
    if landing is not None:
        if not isinstance(landing, dict):
            raise ValueError("invalid landing")
        for field in ("host", "uuid", "pbk", "sid", "sni", "flow"):
            val = landing.get(field)
            if val is not None and (not isinstance(val, str) or _UNSAFE_SHELL_RE.search(val)):
                raise ValueError(f"unsafe landing field: {field}")
    return url, role_norm


def _render_config_json(is_relay: bool, listen_port: int, landing: Optional[Dict[str, Any]]) -> str:
    cfg: Dict[str, Any] = {"log": {"level": "warn", "output": "/var/log/sing-box.log", "timestamp": True}}
    vless_in = {"type": "vless", "tag": "vless-reality", "listen": "::", "listen_port": listen_port, "users": [{"uuid": "$UUID", "flow": "xtls-rprx-vision"}], "tls": {"enabled": True, "server_name": "www.apple.com", "reality": {"enabled": True, "handshake": {"server": "www.apple.com", "server_port": 443}, "private_key": "$PRIV_KEY", "short_id": ["$SID"]}}}
    if is_relay:
        cfg["inbounds"] = [vless_in]
        if landing and all(landing.get(k) for k in ("host", "uuid", "pbk", "sid")):
            cfg["outbounds"] = [{"type": "vless", "tag": "landing", "server": landing["host"], "server_port": int(landing.get("port") or 443), "uuid": landing["uuid"], "flow": landing.get("flow") or "xtls-rprx-vision", "tls": {"enabled": True, "server_name": landing.get("sni") or "www.apple.com", "utls": {"enabled": True, "fingerprint": "chrome"}, "reality": {"enabled": True, "public_key": landing["pbk"], "short_id": landing["sid"]}}}, {"type": "direct", "tag": "direct"}]
            cfg["route"] = {"rules": [{"outbound": "landing"}]}
        else:
            cfg["outbounds"] = [{"type": "direct", "tag": "direct"}]
    else:
        tpl = templates.exit_config(listen_port, "0", "www.apple.com", "0", "0")
        cfg["dns"] = tpl["dns"]
        cfg["inbounds"] = [vless_in, {"type": "hysteria2", "tag": "hy2", "listen": "::", "listen_port": listen_port, "users": [{"password": "$HY2_PW"}], "tls": {"enabled": True, "server_name": "www.apple.com", "alpn": ["h3"], "certificate_path": "/opt/sing-box/hy2.crt", "key_path": "/opt/sing-box/hy2.key"}, "obfs": {"type": "salamander", "password": "$OBFS_PW"}}]
        cfg["outbounds"], cfg["route"] = tpl["outbounds"], tpl["route"]
    return json.dumps(cfg)


_PREFLIGHT = r"""[ "$(id -u)" = "0" ] || { echo "[ERROR] 本脚本需要 root 权限，请使用 sudo 或切换至 root 执行。" >&2; exit 1; }
command -v systemctl >/dev/null && command -v pgrep >/dev/null || { echo "[ERROR] 缺少 systemctl 或 pgrep，无法安全检查现有服务。" >&2; exit 1; }
systemctl show --property=Version >/dev/null 2>&1 || { echo "[ERROR] 无法检查 systemd 服务，停止安装。" >&2; exit 1; }
occupied() { [ -e "$1" ] || [ -L "$1" ]; }
if occupied /opt/sing-box/config.json || occupied /opt/sing-box/hy2.key || occupied /opt/sing-box/hy2.crt || occupied /etc/systemd/system/sing-box.service || occupied /run/systemd/system/sing-box.service || occupied /lib/systemd/system/sing-box.service || occupied /usr/lib/systemd/system/sing-box.service || systemctl cat sing-box.service >/dev/null 2>&1 || pgrep -x sing-box >/dev/null 2>&1; then
  echo "[ERROR] 检测到已有 sing-box 服务或配置，停止安装以保护现有业务。" >&2; exit 1
fi
curl -fsS --proto '=https' --connect-timeout 10 --max-time 30 "__SERVER_URL__/join/__TOKEN__" >/dev/null || { echo "[ERROR] 无法验证主控 HTTPS 证书或入网凭据，请检查证书和链接。" >&2; exit 1; }
case "$(uname -m)" in x86_64) SBOX_ARCH="amd64" ;; aarch64|arm64) SBOX_ARCH="arm64" ;; *) echo "[ERROR] 暂不支持架构: $(uname -m)" >&2; exit 1 ;; esac
BIN="/usr/local/bin/sing-box"; SINGBOX_VERSION="1.14.4"
case "$SBOX_ARCH" in amd64) EXPECTED_SHA="699a1b510aa4396b2176d32d1181920399ebf1e267835da6f3b598d0f7c24968" ;; arm64) EXPECTED_SHA="436441f76ee2f7fe21b5b2d426d3cb261a480455a704865789ad533e4273ec26" ;; esac
SBOX_TMP="$(mktemp -d)"; trap 'rm -rf "$SBOX_TMP"' EXIT
DL_URL="https://github.com/SagerNet/sing-box/releases/download/v${SINGBOX_VERSION}/sing-box-${SINGBOX_VERSION}-linux-${SBOX_ARCH}.tar.gz"; FOUND=0
for PREFIX in '' 'https://ghfast.top/' 'https://ghproxy.net/'; do
  if curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 8 --max-time 120 -o "$SBOX_TMP/archive.tar.gz" "${PREFIX}${DL_URL}"; then
    [ "$(sha256sum "$SBOX_TMP/archive.tar.gz" | awk '{print $1}')" = "$EXPECTED_SHA" ] && FOUND=1 && break
  fi
  rm -f "$SBOX_TMP/archive.tar.gz"
done
[ "$FOUND" = 1 ] || { echo "[ERROR] 无法获取通过固定摘要校验的 sing-box，未安装或启动服务。" >&2; exit 1; }
tar -xOf "$SBOX_TMP/archive.tar.gz" "sing-box-${SINGBOX_VERSION}-linux-${SBOX_ARCH}/sing-box" > "$SBOX_TMP/sing-box" && chmod 755 "$SBOX_TMP/sing-box"
"$SBOX_TMP/sing-box" version | grep -Fq "sing-box version $SINGBOX_VERSION"
if [ -L "$BIN" ] || { [ -e "$BIN" ] && ! cmp -s "$BIN" "$SBOX_TMP/sing-box"; }; then echo "[ERROR] 已有不同的 sing-box 可执行文件，未覆盖；请先人工核对。" >&2; exit 1; fi
[ -e "$BIN" ] || install -m 755 "$SBOX_TMP/sing-box" "$BIN"
KP="$("$BIN" generate reality-keypair)"
PRIV_KEY="$(echo "$KP" | grep -i "PrivateKey" | awk '{print $2}')"; PUB_KEY="$(echo "$KP" | grep -i "PublicKey" | awk '{print $2}')"
UUID="$(cat /proc/sys/kernel/random/uuid 2>/dev/null || openssl rand -hex 16 | sed 's/\(..\)/\1-/g; s/-$//')"
SID="$(openssl rand -hex 4 2>/dev/null || date +%s | md5sum | head -c 8)"
HY2_PW="$(openssl rand -base64 18 | tr -dc 'a-zA-Z0-9' | head -c 16)"; OBFS_PW="$(openssl rand -base64 18 | tr -dc 'a-zA-Z0-9' | head -c 16)"
PUBLIC_IP="$(curl -s4 --max-time 5 https://api.ipify.org || curl -s4 --max-time 5 https://icanhazip.com || true)"
[ -n "$PUBLIC_IP" ] || PUBLIC_IP="$(ip route get 1.1.1.1 2>/dev/null | awk '{print $7}' | head -1)"
getent group sing-box >/dev/null || groupadd --system sing-box
getent passwd sing-box >/dev/null || useradd --system --gid sing-box --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin sing-box
mkdir -p /opt/sing-box /var/log && chown root:sing-box /opt/sing-box && chmod 750 /opt/sing-box
touch /var/log/sing-box.log && chown sing-box:sing-box /var/log/sing-box.log && chmod 640 /var/log/sing-box.log"""

_SYSTEMD_UNIT = "\n".join((
    "[Unit]", "Description=sing-box service", "After=network-online.target", "Wants=network-online.target",
    "[Service]", "Type=simple", "User=sing-box", "Group=sing-box", "WorkingDirectory=/opt/sing-box",
    "AmbientCapabilities=CAP_NET_BIND_SERVICE", "CapabilityBoundingSet=CAP_NET_BIND_SERVICE", "NoNewPrivileges=yes",
    "ProtectSystem=strict", "ProtectHome=yes", "PrivateTmp=yes", "PrivateDevices=yes",
    "ReadOnlyPaths=/opt/sing-box", "ReadWritePaths=/var/log/sing-box.log", "RestrictNamespaces=yes", "RestrictRealtime=yes",
    "RestrictSUIDSGID=yes", "LockPersonality=yes", "RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK",
    "SystemCallArchitectures=native", "SystemCallFilter=@system-service",
    "SystemCallFilter=~@privileged @mount @reboot @swap @clock @module @raw-io @debug @cpu-emulation @obsolete",
    "UMask=0077", "ExecStart=$BIN run -c /opt/sing-box/config.json", "Restart=on-failure", "RestartSec=3s", "LimitNOFILE=1048576",
    "[Install]", "WantedBy=multi-user.target",
))


def generate_install_script(token: str, server_url: str, role: str = "exit", landing: Optional[Dict[str, Any]] = None, port: Optional[int] = None) -> str:
    url, role_norm = _validate_script_inputs(token, server_url, role, landing)
    is_relay = role_norm == "relay"
    listen_port = int(port) if port else (8443 if is_relay else 443)
    cert_step = "" if is_relay else 'openssl req -x509 -nodes -newkey rsa:2048 -keyout /opt/sing-box/hy2.key -out /opt/sing-box/hy2.crt -days 365 -subj "/CN=www.apple.com" 2>/dev/null'
    hy2_payload = "" if is_relay else ', "hy2_password": "$HY2_PW", "obfs_password": "$OBFS_PW"'
    return f"""#!/usr/bin/env bash
# Evergreen · OwnLine 一键免密反向自举脚本 | Token: {token}
set -euo pipefail
umask 077
{_PREFLIGHT.replace("__SERVER_URL__", url).replace("__TOKEN__", token)}
{cert_step}
if [ -f /opt/sing-box/hy2.key ]; then
  chown root:sing-box /opt/sing-box/hy2.key /opt/sing-box/hy2.crt
  chmod 640 /opt/sing-box/hy2.key
  chmod 644 /opt/sing-box/hy2.crt
fi
cat <<EOF > /opt/sing-box/config.json
{_render_config_json(is_relay, listen_port, landing)}
EOF
chown root:sing-box /opt/sing-box/config.json
chmod 640 /opt/sing-box/config.json
"$BIN" check -c /opt/sing-box/config.json
cat <<EOF > /etc/systemd/system/sing-box.service
{_SYSTEMD_UNIT}
EOF
chmod 644 /etc/systemd/system/sing-box.service
systemctl daemon-reload && systemctl enable sing-box >/dev/null 2>&1 && systemctl start sing-box && systemctl is-active --quiet sing-box
PAYLOAD="$(cat <<EOF
{{"token": "{token}", "host": "$PUBLIC_IP", "port": {listen_port}, "uuid": "$UUID", "pbk": "$PUB_KEY", "sid": "$SID", "sni": "www.apple.com", "role": "{role_norm}", "type": "vless"{hy2_payload}}}
EOF
)"
RESP="$(curl -fsS --proto '=https' --connect-timeout 10 --max-time 30 -X POST -H "Content-Type: application/json" -d "$PAYLOAD" "{url}/join/register" 2>/dev/null || true)"
if echo "$RESP" | grep -q '"ok":\\s*true\\|"ok":true'; then echo "[SUCCESS] 节点接入成功！公网 IP: $PUBLIC_IP 监听端口: {listen_port}"
else echo "[ERROR] 注册回传失败；本机服务已启动但尚未纳管，请检查主控连接和证书后人工处理。: $RESP" >&2; exit 1; fi
"""
