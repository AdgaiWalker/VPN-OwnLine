#!/bin/bash
# 安全推送 main 分支到 GitHub（可选推送 tag）。Token 通过临时 0700 GIT_ASKPASS 传递，不落盘。
set -euo pipefail
[ -z "${HOME:-}" ] && { HOME="/Users/$(id -un)"; export HOME; }
REPO="$(cd "$(dirname "$0")/../.." && pwd)"
OWNER="AdgaiWalker"; NAME="VPN-OwnLine"; REMOTE_URL="https://github.com/${OWNER}/${NAME}.git"; PUSH_TAG="${1:-}"
cd "$REPO"; echo "仓库：$OWNER/$NAME"; echo "待推提交："
git log --oneline origin/main..main 2>/dev/null | sed 's/^/  /' || true
TOKEN="${GITHUB_TOKEN:-}"
[ -n "$TOKEN" ] || { read -rsp "粘贴 GitHub Personal Access Token（输入时不显示）: " TOKEN; echo; }
[ -n "$TOKEN" ] || { echo "没输入 token，退出"; exit 1; }
umask 077; ASKPASS="$(mktemp -t ownline-askpass.XXXXXX)"
trap 'rm -f "$ASKPASS"' EXIT INT TERM
cat > "$ASKPASS" <<'EOF'
#!/bin/sh
case "$1" in *Username*) printf '%s\n' "${OWNLINE_GH_USER}" ;; *) printf '%s\n' "${OWNLINE_GH_TOKEN}" ;; esac
EOF
chmod 700 "$ASKPASS"
echo "==> 推送 main"
OWNLINE_GH_USER="$OWNER" OWNLINE_GH_TOKEN="$TOKEN" GIT_ASKPASS="$ASKPASS" GIT_TERMINAL_PROMPT=0 git push "$REMOTE_URL" main
[ -z "$PUSH_TAG" ] || { echo "==> 推送 tag $PUSH_TAG"; OWNLINE_GH_USER="$OWNER" OWNLINE_GH_TOKEN="$TOKEN" GIT_ASKPASS="$ASKPASS" GIT_TERMINAL_PROMPT=0 git push "$REMOTE_URL" "$PUSH_TAG"; }
echo "[PASS] 推送完成。"
