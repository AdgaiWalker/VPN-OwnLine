#!/usr/bin/env bash
# Evergreen OwnLine · 自定义域名切换: sudo bash /opt/web/change_domain.sh <新域名> [--skip-dns-check]
set -euo pipefail
die() { printf '\n[err] %s\n' "$*" >&2; exit 1; }
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SETTINGS="${LADDER_SETTINGS:-/opt/web-data/settings.json}"
CADDYFILE="${LADDER_CADDYFILE:-/etc/caddy/Caddyfile}"
QR_OUT="${LADDER_QR_OUT:-/opt/web/qr-sub.png}"
NEW_DOMAIN=""; SKIP_DNS=0
while [ $# -gt 0 ]; do
  case "$1" in
    --skip-dns-check) SKIP_DNS=1; shift ;;
    --help|-h) echo "用法: sudo bash $0 <新域名> [--skip-dns-check]"; exit 0 ;;
    -*) die "未知参数: $1" ;;
    *) [ -z "$NEW_DOMAIN" ] && NEW_DOMAIN="$1" || die "冗余参数: $1"; shift ;;
  esac
done
[ "$(id -u)" = "0" ] || die "请用 root 权限执行 (sudo bash $0)"
[ -n "$NEW_DOMAIN" ] || { printf '请输入新域名: '; read -r NEW_DOMAIN; }
NEW_DOMAIN=$(echo "$NEW_DOMAIN" | tr 'A-Z' 'a-z' | xargs)
[[ "$NEW_DOMAIN" =~ ^[a-z0-9][a-z0-9.-]{0,251}[a-z0-9]$ ]] || die "域名格式不正确: $NEW_DOMAIN"
[ -f "$SETTINGS" ] && [ -f "$CADDYFILE" ] || die "缺少 $SETTINGS 或 $CADDYFILE"

if [ "$SKIP_DNS" = 0 ]; then
  PUB_IP=$(curl -fsSL --connect-timeout 4 https://api.ipify.org 2>/dev/null || curl -fsSL --connect-timeout 4 https://ifconfig.me 2>/dev/null || hostname -I | awk '{print $1}')
  [ -n "$PUB_IP" ] || die "无法获取本机公网 IP"
  RESOLVED_IP=$(getent ahostsv4 "$NEW_DOMAIN" 2>/dev/null | awk '{print $1}' | head -n 1 || true)
  [ "$RESOLVED_IP" = "$PUB_IP" ] || die "DNS 未就绪: $NEW_DOMAIN -> ${RESOLVED_IP:-未解析}（期望 $PUB_IP），可加 --skip-dns-check"
fi

CADDY_TMP="$(mktemp "$(dirname "$CADDYFILE")/.caddyfile-new-XXXXXX")"
trap 'rm -f "$CADDY_TMP"' EXIT
python3 -c 'import re,sys; open(sys.argv[2],"w",encoding="utf-8").write(re.sub(r"https://[a-zA-Z0-9.-]+:8443\s*\{",f"https://{sys.argv[3]}:8443 {{",open(sys.argv[1],encoding="utf-8").read()))' "$CADDYFILE" "$CADDY_TMP" "$NEW_DOMAIN"
caddy validate --config "$CADDY_TMP" --adapter caddyfile >/dev/null 2>&1 || die "Caddy 配置验证失败，原配置未修改"
getent group caddy >/dev/null 2>&1 && chown root:caddy "$CADDY_TMP"
chmod 640 "$CADDY_TMP"
cp -f "$CADDYFILE" "${CADDYFILE}.bak-$(date +%Y%m%d%H%M%S)" && mv -f "$CADDY_TMP" "$CADDYFILE"
systemctl reload caddy

SETTINGS_OUT=$(PYTHONPATH="$SCRIPT_DIR${PYTHONPATH:+:$PYTHONPATH}" python3 - "$SETTINGS" "$NEW_DOMAIN" <<'PY'
import os, sys
from nodekit.store import AtomicJsonStore
p, dom = sys.argv[1], sys.argv[2]
u = AtomicJsonStore.update(p, lambda cur: {**(cur if isinstance(cur, dict) else {}), "domain": dom}, default={})
os.chmod(p, 0o600)
print(str(u.get("sub_token", "") or "")); print(str(u.get("sub_port", "") or ""))
PY
)
SUB_TOKEN="$(printf '%s\n' "$SETTINGS_OUT" | sed -n '1p')"
SUB_PORT="$(printf '%s\n' "$SETTINGS_OUT" | sed -n '2p')"
PORT_PART=""; [ -n "$SUB_PORT" ] && [ "$SUB_PORT" != "443" ] && [ "$SUB_PORT" != "80" ] && PORT_PART=":$SUB_PORT"
NEW_SUB="https://${NEW_DOMAIN}${PORT_PART}/s/${SUB_TOKEN}"
[ -n "$SUB_TOKEN" ] && command -v qrencode >/dev/null 2>&1 && qrencode -o "$QR_OUT" -s 12 -m 2 "$NEW_SUB" 2>/dev/null || true
echo "[ok] 域名绑定完成: https://${NEW_DOMAIN}:8443/ | 订阅: $NEW_SUB"
