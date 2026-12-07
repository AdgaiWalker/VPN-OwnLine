#!/usr/bin/env bash
# 查看 Ladder 日志: ./server/log.sh [-n N] [-f] [--err|--sub] [--sing-box|--caddy|--admin|--service NAME]
set -euo pipefail
LOG_FILE="${LADDER_DATA:-/opt/web-data}/events.log"
NUM=30; FOLLOW=0; FILTER=""; SERVICE=""
while [ $# -gt 0 ]; do
  case "$1" in
    -n) NUM="$2"; shift 2 ;; -f) FOLLOW=1; shift ;; --err) FILTER="WARN|ERROR"; shift ;; --sub) FILTER="SUB"; shift ;;
    --sing-box) SERVICE="sing-box"; shift ;; --caddy) SERVICE="caddy"; shift ;; --admin) SERVICE="admin"; shift ;; --service) SERVICE="$2"; shift 2 ;;
    *) [[ "$1" =~ ^[0-9]+$ ]] && NUM="$1" || { echo "未知选项: $1" >&2; exit 1; }; shift ;;
  esac
done
FF=(); [ "$FOLLOW" = 1 ] && FF=(-f)
if [ -n "$SERVICE" ]; then
  [ "$SERVICE" = "sing-box" ] && [ -f /var/log/sing-box.log ] && exec tail "${FF[@]+"${FF[@]}"}" -n "$NUM" /var/log/sing-box.log
  exec journalctl -u "$SERVICE.service" "${FF[@]+"${FF[@]}"}" -n "$NUM" --no-pager
fi
[ -f "$LOG_FILE" ] || { echo "暂无运行日志文件 ($LOG_FILE)"; exit 0; }
tail "${FF[@]+"${FF[@]}"}" -n "$NUM" "$LOG_FILE" | python3 -u - "$FILTER" <<'PY'
import json, re, sys
pat, colors = (re.compile(sys.argv[1]) if sys.argv[1] else None), {"ERROR":"\033[31m","WARN":"\033[33m","SUCCESS":"\033[32m","INFO":"\033[36m"}
for line in sys.stdin:
    line = line.rstrip("\r\n")
    if not line or (pat and not pat.search(line)): continue
    try: d = json.loads(line); ts, lvl, src, msg = d.get("ts",""), d.get("level",""), d.get("src",""), d.get("msg","")
    except Exception: ts, lvl, src, msg = "", "", "", line
    print(f"{ts} {colors.get(lvl,'')}[{lvl:<7}]\033[0m \033[1m[{src:<5}]\033[0m {msg}", flush=True)
PY
