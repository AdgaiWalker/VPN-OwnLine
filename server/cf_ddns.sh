#!/usr/bin/env bash
# Evergreen OwnLine · Cloudflare DDNS: sudo bash /opt/web/cf_ddns.sh [--token T --zone-id Z --domain D] [--dry-run]
set -euo pipefail
CF_CONFIG="/opt/web-data/cf_settings.json"; CF_TOKEN=""; CF_ZONE_ID=""; CF_DOMAIN=""; DRY_RUN=0
while [ $# -gt 0 ]; do
  case "$1" in
    --token) CF_TOKEN="$2"; shift 2 ;;
    --zone-id) CF_ZONE_ID="$2"; shift 2 ;;
    --domain) CF_DOMAIN="$2"; shift 2 ;;
    --dry-run) DRY_RUN=1; shift ;;
    --help|-h) echo "用法: sudo bash $0 [--token T] [--zone-id Z] [--domain D] [--dry-run]"; exit 0 ;;
    *) echo "未知参数: $1" >&2; exit 1 ;;
  esac
done
PUB_IP=""
for url in "https://api.ipify.org" "https://ifconfig.me" "https://icanhazip.com"; do
  PUB_IP=$(curl -fsSL --connect-timeout 4 "$url" 2>/dev/null | tr -d ' \n\r' || true)
  [[ "$PUB_IP" =~ ^[0-9]{1,3}(\.[0-9]{1,3}){3}$ ]] && break
done
[ -n "$PUB_IP" ] || { echo "[err] 无法获取本机公网 IP" >&2; exit 1; }
CF_TOKEN="$CF_TOKEN" CF_ZONE_ID="$CF_ZONE_ID" CF_DOMAIN="$CF_DOMAIN" python3 - "$CF_CONFIG" "$PUB_IP" "$DRY_RUN" <<'PY'
import json, os, sys, urllib.parse, urllib.request
cfg_path, pub_ip, dry = sys.argv[1], sys.argv[2], sys.argv[3] == "1"
cfg = json.load(open(cfg_path)) if os.path.isfile(cfg_path) else {}
tok, zone, dom = os.environ.get("CF_TOKEN") or cfg.get("token", ""), os.environ.get("CF_ZONE_ID") or cfg.get("zone_id", ""), os.environ.get("CF_DOMAIN") or cfg.get("domain", "")
if not (tok and zone and dom): raise SystemExit("[err] 缺少 token / zone_id / domain")
base, hdrs = f"https://api.cloudflare.com/client/v4/zones/{zone}/dns_records", {"Authorization": f"Bearer {tok}", "Content-Type": "application/json"}
def api(method, url, body=None):
    with urllib.request.urlopen(urllib.request.Request(url, data=(json.dumps(body).encode() if body is not None else None), headers=hdrs, method=method), timeout=15) as r:
        res = json.loads(r.read().decode())
    if not res.get("success"): raise SystemExit(f"[err] Cloudflare API 失败: {res.get('errors', [])}")
    return res
recs = api("GET", f"{base}?name={urllib.parse.quote(dom)}&type=A").get("result", [])
rid, cur = (recs[0]["id"], recs[0]["content"]) if recs else ("", "")
if rid and cur == pub_ip: print(f"[ok] DNS 已指向本机 IP ({dom} -> {pub_ip})"); raise SystemExit(0)
if dry: print(f"[ok] 演练模式: {dom} -> {pub_ip}"); raise SystemExit(0)
api("PUT" if rid else "POST", f"{base}/{rid}" if rid else base, {"type": "A", "name": dom, "content": pub_ip, "ttl": 120, "proxied": False})
print(f"[ok] Cloudflare DNS 同步成功: {dom} -> {pub_ip}")
PY
