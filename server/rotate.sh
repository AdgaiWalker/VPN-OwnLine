#!/bin/bash
# 命令行换锁：生成 256-bit 订阅 Token，持锁原子更新 settings.json (0600) 并刷新二维码
set -euo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
SETTINGS="${LADDER_SETTINGS:-/opt/web-data/settings.json}"; QR_OUT="${LADDER_QR_OUT:-/opt/web/qr-sub.png}"
[ -f "$SETTINGS" ] || { echo "错误: $SETTINGS 不存在" >&2; exit 1; }
NEW="$(openssl rand -hex 32)"
META=$(PYTHONPATH="$SCRIPT_DIR${PYTHONPATH:+:$PYTHONPATH}" python3 -c 'import os,sys; from nodekit.store import AtomicJsonStore; p,t=sys.argv[1],sys.argv[2]; u=AtomicJsonStore.update(p,lambda c:{**(c if isinstance(c,dict) else {}),"sub_token":t},default={}); os.chmod(p,0o600); print(str(u.get("domain","localhost") or "localhost")); print(str(u.get("sub_port","") or ""))' "$SETTINGS" "$NEW")
DOMAIN="$(printf '%s\n' "$META" | sed -n '1p')"; PORT="$(printf '%s\n' "$META" | sed -n '2p')"
PORT_PART=""; [ -n "$PORT" ] && [ "$PORT" != "443" ] && [ "$PORT" != "80" ] && PORT_PART=":$PORT"
NEWSUB="https://${DOMAIN}${PORT_PART}/s/$NEW"
command -v qrencode >/dev/null 2>&1 && qrencode -o "$QR_OUT" -s 12 -m 2 "$NEWSUB" 2>/dev/null || true
echo "已换锁。新订阅地址: $NEWSUB"
