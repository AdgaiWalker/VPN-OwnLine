#!/usr/bin/env bash
# Pure-Go OwnLine installer launcher: locates or verifies ownlined, then hands off all install/uninstall stages to Go.
set -euo pipefail
# BEGIN SYNCED VERSION (synced from VERSION by scripts/sync_contracts.py)
OWNLINED_VER="${OWNLINE_RELEASE_VERSION:-v1.5.11}"
# END SYNCED VERSION
ARCH="$(uname -m)"
case "$ARCH" in x86_64) SB_ARCH=amd64 ;; aarch64|arm64) SB_ARCH=arm64 ;; *) echo "[err] unsupported arch: $ARCH" >&2; exit 1 ;; esac
REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." 2>/dev/null && pwd)"
[ -f "$REPO/deploy/install.sh" ] || { [ -f "./deploy/install.sh" ] && REPO="$(pwd)" || REPO="/opt/web"; }
IS_UNINSTALL=0
for arg in "$@"; do [ "$arg" = "--uninstall" ] && IS_UNINSTALL=1; done
OWNLINED_BIN=""
[ -f "$REPO/packages/ownlined-linux-$SB_ARCH" ] && chmod 755 "$REPO/packages/ownlined-linux-$SB_ARCH" 2>/dev/null || true
for c in "$REPO/packages/ownlined-linux-$SB_ARCH" "/opt/web/ownlined" "$REPO/ownlined"; do
  [ -x "$c" ] && { OWNLINED_BIN="$c"; break; }
done
if [ -z "$OWNLINED_BIN" ]; then
  [ "$IS_UNINSTALL" = 0 ] || { echo "[err] trusted /opt/web/ownlined missing; refusing uninstall" >&2; exit 1; }
  mkdir -p /run/ownline-installer; chmod 700 /run/ownline-installer
  SUMS="/run/ownline-installer/SHA256SUMS.txt"; STAGE="/run/ownline-installer/ownlined-linux-$SB_ARCH"
  BASE="https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/${OWNLINED_VER}"
  got_sums=0
  for pfx in 'https://ghproxy.net/' 'https://ghfast.top/' ''; do
    curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 6 --max-time 15 -o "$SUMS" "${pfx}${BASE}/SHA256SUMS.txt" && { got_sums=1; break; }
  done
  [ "$got_sums" = 1 ] || { echo "[warn] cannot fetch SHA256SUMS.txt; requesting local relay" >&2; exit 84; }
  EXP_SHA="$(awk -v f="ownlined-linux-$SB_ARCH" '$2==f || $2=="*"f || $2=="./"f {print $1; exit}' "$SUMS")"
  [ -n "$EXP_SHA" ] || { echo "[warn] SHA256SUMS.txt missing ownlined-linux-$SB_ARCH" >&2; exit 84; }
  got_bin=0
  for pfx in 'https://ghproxy.net/' 'https://ghfast.top/' ''; do
    if curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 6 --max-time 120 -o "$STAGE" "${pfx}${BASE}/ownlined-linux-${SB_ARCH}" &&
       [ "$(sha256sum "$STAGE" | awk '{print $1}')" = "$EXP_SHA" ]; then got_bin=1; break; fi
    rm -f "$STAGE"
  done
  [ "$got_bin" = 1 ] || { echo "[warn] cannot fetch verified ownlined; requesting local relay" >&2; exit 84; }
  chmod 755 "$STAGE"; OWNLINED_BIN="$STAGE"
fi
"$OWNLINED_BIN" --self-check >/dev/null || { echo "[warn] ownlined self-check failed" >&2; exit 84; }
exec "$OWNLINED_BIN" install --repo "$REPO" "$@"
