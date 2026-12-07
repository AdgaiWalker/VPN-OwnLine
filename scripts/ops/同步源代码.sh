#!/bin/bash
# 把本地工作区和 GitHub 对齐（直连不通时自动借道 walker-sv）。
set -uo pipefail
[ -z "${HOME:-}" ] && { HOME="/Users/$(id -un)"; export HOME; }
TARGET="$(cd "$(dirname "$0")/../.." && pwd)"; JUMPS="walker-sv"; TUNNEL_PID=""
trap '[ -n "${TUNNEL_PID:-}" ] && { kill "$TUNNEL_PID" 2>/dev/null || true; wait "$TUNNEL_PID" 2>/dev/null || true; }' EXIT INT TERM
cd "$TARGET" || { echo "找不到 $TARGET"; exit 1; }
echo "当前版本：$(git rev-parse --short HEAD)  $(git log -1 --format=%s | cut -c1-40)"
if curl -s -o /dev/null -m 8 https://github.com; then
  echo "GitHub 直连可用，直接拉取"; git pull --ff-only
else
  echo "GitHub 直连不通，借道 $JUMPS"
  ssh -N -o BatchMode=yes -o ExitOnForwardFailure=yes -D 127.0.0.1:1080 "$JUMPS" >/dev/null 2>&1 &
  TUNNEL_PID=$!; sleep 1
  kill -0 "$TUNNEL_PID" 2>/dev/null || { echo "借道失败：SSH 隧道未能建立"; exit 1; }
  git -c http.proxy=socks5h://127.0.0.1:1080 -c https.proxy=socks5h://127.0.0.1:1080 pull --ff-only
fi
echo "现在版本：$(git rev-parse --short HEAD)  $(git log -1 --format=%s | cut -c1-40)"
git status --porcelain | head -5
