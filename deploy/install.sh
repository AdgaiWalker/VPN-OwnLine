#!/usr/bin/env bash
# 一键部署：Ladder 主控 + 本地出口节点 | sudo ./deploy/install.sh [--domain <域名>] [--tls-internal] [--dry-run] [--uninstall] [--purge]
set -euo pipefail
# BEGIN SYNCED DEPENDENCIES (managed by scripts/sync_contracts.py from contracts/dependencies.json)
SINGBOX_VERSION="1.14.4"; CADDY_VERSION="2.10.2"
SHA256_AMD64="699a1b510aa4396b2176d32d1181920399ebf1e267835da6f3b598d0f7c24968"
SHA256_ARM64="436441f76ee2f7fe21b5b2d426d3cb261a480455a704865789ad533e4273ec26"
CADDY_SHA512_AMD64="747df7ee74de188485157a383633a1a963fd9233b71fbb4a69ddcbcc589ce4e2cc82dacf5dbbe136cb51d17e14c59daeb5d9bc92487610b0f3b93680b2646546"
CADDY_SHA512_ARM64="6ce061a690312ab38367df3c5d5f89a2e4a263e7300d300d87356211bb81e79b15933e6d6203e03fbf26f15cc0311f264805f336147dbdd24938d84b57a4421c"
# END SYNCED DEPENDENCIES
DOMAIN=""; TLS_INTERNAL=0; DRY_RUN=0; UNINSTALL=0; PURGE=0
SETUP_JOB=""; SETUP_TOKEN=""; SETUP_HASH=""; SETUP_PUBLIC_IP=""
CADDYFILE_PREEXISTING=0; [ ! -f /etc/caddy/Caddyfile ] || CADDYFILE_PREEXISTING=1
while [ $# -gt 0 ]; do
  case "$1" in
    --setup-stdin)
      read -r SETUP_JOB; read -r SETUP_TOKEN; read -r SETUP_HASH; read -r DOMAIN; read -r SETUP_PUBLIC_IP
      [[ "$SETUP_JOB" =~ ^[0-9a-f]{32}$ && "$SETUP_TOKEN" =~ ^[0-9a-f]{64}$ && "$SETUP_HASH" == '$2'* ]] || { echo "invalid setup stdin" >&2; exit 2; }; shift ;;
    --domain|-d) DOMAIN="$2"; shift 2 ;; --tls-internal) TLS_INTERNAL=1; shift ;; --dry-run) DRY_RUN=1; shift ;; --uninstall) UNINSTALL=1; shift ;; --purge) PURGE=1; shift ;;
    -*) echo "未知参数: $1" >&2; exit 1 ;; *) [ -z "$DOMAIN" ] && DOMAIN="$1" || { echo "冗余参数: $1" >&2; exit 1; }; shift ;;
  esac
done
say() { printf '\n\033[1;36m==> %s\033[0m\n' "$*"; }; ok() { printf '  \033[32m✓\033[0m %s\n' "$*"; }
warn() { printf '  \033[33m!\033[0m %s\n' "$*"; }; die() { printf '\n\033[31m✗ %s\033[0m\n' "$*" >&2; exit 1; }
run() { [ "$DRY_RUN" = 1 ] && echo "  [dry-run] $*" || "$@"; }
progress() { [ -z "$SETUP_JOB" ] || printf '\n__OWNLINE_STAGE_V1__:%s\n' "$1"; }
ensure_sys_user() { getent group "$1" >/dev/null || groupadd --system "$1"; getent passwd "$1" >/dev/null || useradd --system --gid "$1" --home-dir "$2" ${3:-} --shell /usr/sbin/nologin "$1"; }
fetch_verified() {
  local url="$1" alg="$2" expected="$3" dest="$4" prefix
  for prefix in 'https://ghproxy.net/' 'https://ghfast.top/' ''; do
    curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 8 --max-time 180 -o "$dest" "${prefix}${url}" && [ "$("${alg}sum" "$dest" | awk '{print $1}')" = "$expected" ] && return 0
    rm -f "$dest"
  done; return 1
}

# ---------- 卸载逻辑 ----------
if [ "$UNINSTALL" = 1 ]; then
  say "正在卸载 Ladder 服务..."; UNINSTALL_BIN=""
  for c in /opt/web/ownlined "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../ownlined"; do [ -x "$c" ] && { UNINSTALL_BIN="$c"; break; }; done
  [ -n "$UNINSTALL_BIN" ] || die "未找到可信卸载校验器 (/opt/web/ownlined)，未停止或清理服务"
  UNINSTALL_ARGS=(); [ "$PURGE" = 1 ] && UNINSTALL_ARGS+=(--purge); [ "$DRY_RUN" = 1 ] && UNINSTALL_ARGS+=(--dry-run)
  "$UNINSTALL_BIN" uninstall "${UNINSTALL_ARGS[@]+"${UNINSTALL_ARGS[@]}"}" || die "卸载安全检查或服务停止未通过，请人工核实"
  [ "$DRY_RUN" = 1 ] && ok "归属核验演练完成" || { [ "$PURGE" = 1 ] && ok "已清除项目服务与数据" || { ok "项目服务已清理，配置与数据保留"; warn "如需彻底清除请加 --purge"; }; }; exit 0
fi

# FIRST INSTALL CONFLICT CHECK BEGIN
installation_conflict() {
  local base="${1:-/}" path service
  for path in /etc/caddy/Caddyfile /opt/sing-box/config.json /opt/web/admin.py /opt/web-data/nodes.json /opt/web-data/settings.json \
      /etc/systemd/system/caddy.service /lib/systemd/system/caddy.service /usr/lib/systemd/system/caddy.service \
      /etc/systemd/system/sing-box.service /lib/systemd/system/sing-box.service /usr/lib/systemd/system/sing-box.service /etc/systemd/system/admin.service; do
    [ -e "${base%/}${path}" ] && { printf '已有配置或服务文件：%s\n' "$path"; return 0; }
  done
  for service in caddy sing-box admin; do systemctl is-active --quiet "$service" 2>/dev/null && { printf '已有正在运行的服务：%s\n' "$service"; return 0; }; done
  return 1
}
# FIRST INSTALL CONFLICT CHECK END

progress preflight
say "0/10 预检运行环境"
[ "$(id -u)" = "0" ] || die "必须使用 root 权限运行: sudo $0"
[ -d /run/systemd/system ] || die "系统缺少 systemd 支持"
command -v apt-get >/dev/null 2>&1 || die "目前仅支持 Debian / Ubuntu 系统 (apt-get)"
[ "$DRY_RUN" = 0 ] && [ -z "$SETUP_JOB" ] && conflict=$(installation_conflict) && die "$conflict；为保护现有业务，已停止安装"
ARCH="$(uname -m)"
case "$ARCH" in x86_64) SB_ARCH=amd64; EXPECTED_SHA="$SHA256_AMD64" ;; aarch64) SB_ARCH=arm64; EXPECTED_SHA="$SHA256_ARM64" ;; *) die "不支持的架构: $ARCH" ;; esac
FREE_MB=$(df -m / | awk 'NR==2 {print $4}'); [ "${FREE_MB:-0}" -ge 500 ] || die "磁盘空间不足 (${FREE_MB:-0}MB < 500MB)"
[ "$DRY_RUN" = 1 ] || curl -fsSL --connect-timeout 4 https://www.google.com/generate_204 >/dev/null 2>&1 || curl -fsSL --connect-timeout 4 https://cloudflare.com/cdn-cgi/trace >/dev/null 2>&1 || warn "常用连通性探测未通过，继续检查资源可达性"
REPO="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." 2>/dev/null && pwd)"
if [ -f "$REPO/deploy/install.sh" ]; then SRC_DEPLOY="$REPO/deploy"
elif [ -f "./deploy/install.sh" ]; then REPO="$(pwd)"; SRC_DEPLOY="./deploy"
elif [ -f "/opt/web/deploy/install.sh" ]; then REPO="/opt/web"; SRC_DEPLOY="/opt/web/deploy"
else die "找不到 deploy/install.sh，请在仓库目录下运行 ./deploy/install.sh"; fi

progress dependencies
say "1/10 安装系统依赖"
APT_PACKAGES=(curl openssl ca-certificates gnupg debian-keyring debian-archive-keyring apt-transport-https openssh-client)
APT_NET=(-o 'Acquire::Retries=0' -o 'Acquire::http::Timeout=10' -o 'Acquire::https::Timeout=10')
if ! dpkg -s "${APT_PACKAGES[@]}" >/dev/null 2>&1 && { ! run apt-get "${APT_NET[@]}" update -qq || ! run apt-get "${APT_NET[@]}" install -y -qq "${APT_PACKAGES[@]}"; }; then
  [ "$DRY_RUN" = 0 ] || die "系统依赖检查失败"
  . /etc/os-release; [[ "${VERSION_CODENAME:-}" =~ ^[a-z0-9-]+$ ]] || { warn "无法识别系统代号"; exit 81; }
  MIRROR_DIR=/run/ownline-installer/apt; install -d -m 700 "$MIRROR_DIR"; MIRROR_LIST="$MIRROR_DIR/sources.list"
  case "$ID" in
    debian) KR=/usr/share/keyrings/debian-archive-keyring.gpg; REPO_NAME=debian; COMPS="main contrib non-free" ;;
    ubuntu) KR=/usr/share/keyrings/ubuntu-archive-keyring.gpg; [ "$SB_ARCH" = arm64 ] && REPO_NAME=ubuntu-ports || REPO_NAME=ubuntu; COMPS="main restricted universe multiverse" ;;
    *) warn "不支持此系统的镜像源"; exit 81 ;;
  esac
  [ -r "$KR" ] || { warn "缺少官方软件源密钥: $KR"; exit 81; }
  printf 'deb [signed-by=%s] https://mirrors.tuna.tsinghua.edu.cn/%s/ %s %s\ndeb [signed-by=%s] https://mirrors.tuna.tsinghua.edu.cn/%s/ %s-updates %s\ndeb [signed-by=%s] https://mirrors.tuna.tsinghua.edu.cn/%s%s/ %s-security %s\n' \
    "$KR" "$REPO_NAME" "$VERSION_CODENAME" "$COMPS" "$KR" "$REPO_NAME" "$VERSION_CODENAME" "$COMPS" "$KR" "$REPO_NAME" "$([ "$ID" = debian ] && echo -security || true)" "$VERSION_CODENAME" "$COMPS" > "$MIRROR_LIST"
  APT_MIRROR=("${APT_NET[@]}" -o "Dir::Etc::sourcelist=$MIRROR_LIST" -o 'Dir::Etc::sourceparts=-' -o 'APT::Get::List-Cleanup=0')
  apt-get "${APT_MIRROR[@]}" update -qq && apt-get "${APT_MIRROR[@]}" install -y -qq "${APT_PACKAGES[@]}" || { warn "系统依赖来源不可用"; exit 81; }
fi
if ! command -v caddy >/dev/null 2>&1 && [ "$DRY_RUN" = 0 ]; then
  CADDY_APT_DIR=/run/ownline-installer/apt-caddy; install -d -m 700 "$CADDY_APT_DIR"
  CADDY_APT=("${APT_NET[@]}" -o "Dir::Etc::sourcelist=$CADDY_APT_DIR/source.list" -o 'Dir::Etc::sourceparts=-' -o 'APT::Get::List-Cleanup=0')
  if curl -1sLf --connect-timeout 8 --max-time 30 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' -o "$CADDY_APT_DIR/key.asc" &&
     gpg --batch --yes --dearmor -o "$CADDY_APT_DIR/key.gpg" "$CADDY_APT_DIR/key.asc" &&
     curl -1sLf --connect-timeout 8 --max-time 30 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' -o "$CADDY_APT_DIR/source.original" &&
     sed "s|/usr/share/keyrings/caddy-stable-archive-keyring.gpg|$CADDY_APT_DIR/key.gpg|g" "$CADDY_APT_DIR/source.original" > "$CADDY_APT_DIR/source.list" &&
     apt-get "${CADDY_APT[@]}" update -qq && CADDY_APT_VER=$(apt-cache "${CADDY_APT[@]}" madison caddy | awk -v v="$CADDY_VERSION" '$3 == v || index($3,v "-") == 1 {print $3;exit}') &&
     [ -n "$CADDY_APT_VER" ] && apt-get "${CADDY_APT[@]}" install -y -qq "caddy=$CADDY_APT_VER"; then ok "Caddy 官方源安装完成"
  else
    CADDY_PKG="$REPO/packages/caddy_${CADDY_VERSION}_linux_${SB_ARCH}.tar.gz"
    [ "$SB_ARCH" = arm64 ] && CADDY_EXP="$CADDY_SHA512_ARM64" || CADDY_EXP="$CADDY_SHA512_AMD64"
    if [ ! -f "$CADDY_PKG" ] || [ "$(sha512sum "$CADDY_PKG" | awk '{print $1}')" != "$CADDY_EXP" ]; then
      CADDY_PKG="/run/ownline-installer/caddy-${SB_ARCH}.tar.gz"; install -d -m 700 /run/ownline-installer
      fetch_verified "https://github.com/caddyserver/caddy/releases/download/v${CADDY_VERSION}/caddy_${CADDY_VERSION}_linux_${SB_ARCH}.tar.gz" sha512 "$CADDY_EXP" "$CADDY_PKG" || { warn "无法获取已校验的 Caddy"; exit 82; }
    fi
    [ ! -e /etc/systemd/system/caddy.service ] && [ ! -e /lib/systemd/system/caddy.service ] || die "检测到已有 Caddy 服务，未覆盖"
    install -d -m 755 /usr/local/bin /etc/caddy /var/lib/caddy
    tar xOf "$CADDY_PKG" caddy > /usr/local/bin/caddy && chmod 755 /usr/local/bin/caddy
    ensure_sys_user caddy /var/lib/caddy; chown caddy:caddy /var/lib/caddy; cp "$SRC_DEPLOY/systemd/caddy.service" /etc/systemd/system/caddy.service; ok "已安装 Caddy 发行包"
  fi
fi
if [ "$DRY_RUN" = 0 ]; then
  ensure_sys_user caddy /var/lib/caddy
  install -d -m 700 -o caddy -g caddy /var/lib/caddy /var/lib/caddy/.local /var/lib/caddy/.local/share /var/lib/caddy/.local/share/caddy /var/lib/caddy/.config /var/lib/caddy/.config/caddy
  [ "$(printf '%s\n' 2.8.0 "$(caddy version | awk '{print $1}' | sed 's/^v//')" | sort -V | head -1)" = "2.8.0" ] || die "需要 Caddy 2.8+"
fi

progress core
say "2/10 安装并校验 sing-box $SINGBOX_VERSION"
run mkdir -p /opt/sing-box /opt/sing-box/pkg
if [ "$DRY_RUN" = 0 ]; then
  printf '%s  sing-box-%s-linux-amd64.tar.gz\n%s  sing-box-%s-linux-arm64.tar.gz\n' "$SHA256_AMD64" "$SINGBOX_VERSION" "$SHA256_ARM64" "$SINGBOX_VERSION" > /opt/sing-box/pkg/SHA256SUMS; chmod 644 /opt/sing-box/pkg/SHA256SUMS
  if [ ! -x /opt/sing-box/sing-box ]; then
    CACHED_PKG="/opt/sing-box/pkg/sing-box-$SINGBOX_VERSION-linux-$SB_ARCH.tar.gz"
    if [ -f "$REPO/packages/sing-box-$SINGBOX_VERSION-linux-$SB_ARCH.tar.gz" ]; then cp "$REPO/packages/sing-box-$SINGBOX_VERSION-linux-$SB_ARCH.tar.gz" "$CACHED_PKG"
    elif [ ! -f "$CACHED_PKG" ] || [ "$(sha256sum "$CACHED_PKG" | awk '{print $1}')" != "$EXPECTED_SHA" ]; then
      fetch_verified "https://github.com/SagerNet/sing-box/releases/download/v$SINGBOX_VERSION/sing-box-$SINGBOX_VERSION-linux-$SB_ARCH.tar.gz" sha256 "$EXPECTED_SHA" "$CACHED_PKG" || { warn "无法获取 sing-box"; exit 83; }
    fi
    [ "$(sha256sum "$CACHED_PKG" | awk '{print $1}')" = "$EXPECTED_SHA" ] || { rm -f "$CACHED_PKG"; warn "sing-box 校验和不匹配"; exit 83; }
    chmod 644 "$CACHED_PKG" && tar xzf "$CACHED_PKG" -C /opt/sing-box --strip-components=1
  fi
  install -d -m 700 /root/.ssh
  [ -f /root/.ssh/node_ctl ] && [ -f /root/.ssh/node_ctl.pub ] || { rm -f /root/.ssh/node_ctl /root/.ssh/node_ctl.pub; ssh-keygen -t ed25519 -N "" -C "ownline-node-ctl" -f /root/.ssh/node_ctl >/dev/null; }
  chmod 600 /root/.ssh/node_ctl && chmod 644 /root/.ssh/node_ctl.pub
fi

progress deploy
say "3/10 部署纯 Go 控制面与静态资源到 /opt/web"
run mkdir -p /opt/web /opt/web-data /opt/web/deploy /opt/web/deploy/systemd; run chmod 700 /opt/web-data
if [ "$DRY_RUN" = 0 ]; then
  if [ "$REPO" != "/opt/web" ]; then
    for wf in index.html change-password.html backup-crypto.js icon.png qr-sub.png; do
      [ -f "$REPO/web/$wf" ] && install -m 644 "$REPO/web/$wf" "/opt/web/$wf"
    done
    [ -d "$REPO/web/assets" ] && { rm -rf /opt/web/assets; cp -R "$REPO/web/assets" /opt/web/assets; }
    [ -f "$SRC_DEPLOY/install.sh" ] && install -m 755 "$SRC_DEPLOY/install.sh" /opt/web/deploy/install.sh
    for u in admin.service caddy.service sing-box.service; do
      [ -f "$SRC_DEPLOY/systemd/$u" ] && install -m 644 "$SRC_DEPLOY/systemd/$u" "/opt/web/deploy/systemd/$u"
    done
  fi
  OWNLINED_PKG="$REPO/packages/ownlined-linux-$SB_ARCH"
  if [ -f "$OWNLINED_PKG" ]; then
    install -m 755 "$OWNLINED_PKG" /opt/web/ownlined
  elif [ ! -x /opt/web/ownlined ]; then
    OWNLINED_VER="${OWNLINE_RELEASE_VERSION:-v1.0.1}"
    OWNLINED_SUMS="/run/ownline-installer/SHA256SUMS.txt"
    install -d -m 700 /run/ownline-installer
    if curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 8 --max-time 30 -o "$OWNLINED_SUMS" "https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/${OWNLINED_VER}/SHA256SUMS.txt"; then
      OWNLINED_SHA=$(awk -v f="ownlined-linux-$SB_ARCH" '$2==f || $2=="*"f || $2=="./"f {print $1; exit}' "$OWNLINED_SUMS")
      [ -n "$OWNLINED_SHA" ] || { warn "SHA256SUMS.txt 缺少 ownlined-linux-$SB_ARCH"; exit 84; }
      fetch_verified "https://github.com/AdgaiWalker/VPN-OwnLine/releases/download/${OWNLINED_VER}/ownlined-linux-${SB_ARCH}" sha256 "$OWNLINED_SHA" /opt/web/.ownlined.stage || { warn "无法获取已校验的 ownlined"; exit 84; }
      chmod 755 /opt/web/.ownlined.stage && mv -f /opt/web/.ownlined.stage /opt/web/ownlined
    else
      warn "无法直连获取 ownlined，请求本机代传"; exit 84
    fi
  fi
  /opt/web/ownlined --self-check >/dev/null || { warn "ownlined 自检未通过"; exit 84; }
fi

progress address
say "4/10 确定公网 IP 与域名"
[ "$DRY_RUN" = 0 ] && PUB_IP="${SETUP_PUBLIC_IP:-$(curl -fsSL --connect-timeout 4 https://api.ipify.org 2>/dev/null || curl -fsSL --connect-timeout 4 https://ifconfig.me 2>/dev/null || hostname -I | awk '{print $1}')}" || PUB_IP="198.51.100.12"
[ -n "$PUB_IP" ] || die "无法获取本机公网 IP"
[ -n "$DOMAIN" ] || DOMAIN="$(echo "$PUB_IP" | tr '.' '-').sslip.io"
[ ${#DOMAIN} -le 253 ] && [[ "$DOMAIN" =~ ^[A-Za-z0-9]+([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]+([A-Za-z0-9-]*[A-Za-z0-9])?)*$ ]] || die "管理网页域名无效，请只填写主机名"
IFS='.' read -r -a _labels <<< "$DOMAIN"; for _l in "${_labels[@]}"; do [ ${#_l} -le 63 ] || die "管理网页域名无效"; done
ok "公网 IP: $PUB_IP | 域名: $DOMAIN"

progress config
say "5/10 生成并校验本机出口节点配置"
if [ "$DRY_RUN" = 0 ]; then
  /opt/web/ownlined seed --full --pub-ip "$PUB_IP" --domain "$DOMAIN" --sub-token "${SETUP_TOKEN:-}" --data-dir /opt/web-data --singbox-bin /opt/sing-box/sing-box --singbox-dir /opt/sing-box --provenance-path /etc/sing-box/.evergreen-provenance.json >/dev/null || die "节点配置或归属签名初始化失败"
  getent group sing-box >/dev/null || groupadd --system sing-box
  getent passwd sing-box >/dev/null || useradd --system --gid sing-box --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin sing-box
  touch /var/log/sing-box.log && chown sing-box:sing-box /var/log/sing-box.log && chmod 640 /var/log/sing-box.log
  chown root:sing-box /opt/sing-box/config.json; chmod 640 /opt/sing-box/config.json
  [ -f /opt/sing-box/hy2.key ] && { chown root:sing-box /opt/sing-box/hy2.key; chmod 640 /opt/sing-box/hy2.key; }
  [ -f /opt/sing-box/hy2.crt ] && { chown root:sing-box /opt/sing-box/hy2.crt; chmod 644 /opt/sing-box/hy2.crt; }
fi

progress tuning
say "6/10 BBR & 7/10 防火墙"
if [ "$DRY_RUN" = 0 ]; then
  modprobe tcp_bbr 2>/dev/null || true
  [ -d /etc/modules-load.d ] && echo "tcp_bbr" > /etc/modules-load.d/bbr.conf 2>/dev/null || true
  if [ -d /etc/sysctl.d ]; then
    cat <<'OWNLINE_SYSCTL' > /etc/sysctl.d/99-ownline-net.conf 2>/dev/null || true
net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr
net.core.rmem_max = 16777216
net.core.wmem_max = 16777216
net.core.rmem_default = 1048576
net.core.wmem_default = 1048576
net.ipv4.tcp_rmem = 4096 131072 16777216
net.ipv4.tcp_wmem = 4096 131072 16777216
net.ipv4.udp_rmem_min = 16384
net.ipv4.udp_wmem_min = 16384
net.ipv4.tcp_mtu_probing = 1
net.ipv4.tcp_fastopen = 3
net.ipv4.tcp_slow_start_after_idle = 0
net.ipv4.tcp_notsent_lowat = 16384
net.core.netdev_max_backlog = 16384
net.ipv4.tcp_max_syn_backlog = 8192
OWNLINE_SYSCTL
    chmod 644 /etc/sysctl.d/99-ownline-net.conf 2>/dev/null || true; sysctl -p /etc/sysctl.d/99-ownline-net.conf >/dev/null 2>&1 || true
  fi
fi
progress firewall
if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q "Status: active"; then
  [ "$TLS_INTERNAL" = 0 ] && run ufw allow 80/tcp >/dev/null 2>&1 || true
  for p in 443/tcp 443/udp 8443/tcp; do run ufw allow "$p" >/dev/null 2>&1 || true; done
fi
if command -v firewall-cmd >/dev/null 2>&1 && systemctl is-active --quiet firewalld 2>/dev/null; then
  [ "$TLS_INTERNAL" = 0 ] && run firewall-cmd --permanent --add-port=80/tcp >/dev/null 2>&1 || true
  run firewall-cmd --permanent --add-port=443/tcp --add-port=443/udp --add-port=8443/tcp >/dev/null 2>&1 || true; run firewall-cmd --reload >/dev/null 2>&1 || true
fi

progress gateway
say "8/10 渲染 settings.json 与 Caddyfile"
TOKEN=""; PANEL_PASS=""
[ -f /opt/web-data/settings.json ] && TOKEN=$(/opt/web/ownlined seed --read-token --data-dir /opt/web-data 2>/dev/null || true)
if [ -z "$TOKEN" ]; then
  TOKEN="${SETUP_TOKEN:-$(openssl rand -hex 32)}"
  [ "$DRY_RUN" = 0 ] && { printf '{\n  "sub_token": "%s",\n  "domain": "%s",\n  "sub_port": 8443\n}\n' "$TOKEN" "$DOMAIN" > /opt/web-data/settings.json; chmod 600 /opt/web-data/settings.json; }
fi
if [ -f /etc/caddy/Caddyfile ] && { { [ -z "$SETUP_JOB" ] && [ "$CADDYFILE_PREEXISTING" = 1 ]; } || { [ -n "$SETUP_JOB" ] && grep -qF "# ownline-setup-job:$SETUP_JOB" /etc/caddy/Caddyfile; }; }; then
  warn "Caddyfile 已存在，保留不动"; PANEL_PASS="(沿用原密码)"
else
  [ -n "$SETUP_JOB" ] || PANEL_PASS=$(openssl rand -base64 18 | tr -d '/+=' | cut -c1-20)
  if [ "$DRY_RUN" = 0 ]; then
    [ -n "$SETUP_JOB" ] && PASS_HASH="$SETUP_HASH" || PASS_HASH=$(printf '%s\n' "$PANEL_PASS" | caddy hash-password)
    TLS_DIRECTIVE=""; [ "$TLS_INTERNAL" = 1 ] && TLS_DIRECTIVE="tls internal"
    /opt/web/ownlined init --touch-initial-pw --data-dir /opt/web-data >/dev/null
    CADDY_STAGED="$(mktemp /etc/caddy/.ownline-Caddyfile-XXXXXX)"
    cat > "$CADDY_STAGED" << CADDYEOF
# ownline-setup-job:$SETUP_JOB
# ownline-managed-password-v1
{
	auto_https disable_redirects
	servers {
		protocols h1 h2
	}
}

(app) {
	header -Server
	header X-Content-Type-Options "nosniff"
	header X-Frame-Options "DENY"
	header Referrer-Policy "no-referrer"
	handle_errors {
		header -Server
	}

	redir /p / 308
	redir /p/* / 308

	handle /s/* {
		reverse_proxy 127.0.0.1:8099
	}

	handle /join/* {
		reverse_proxy 127.0.0.1:8099
	}

	@blocked path /sub*
	handle @blocked {
		respond 404
	}

	handle /change-password {
		basic_auth {
			admin $PASS_HASH
		}
		root * /opt/web
		rewrite * /change-password.html
		file_server
	}

	handle /api/password/* {
		basic_auth {
			admin $PASS_HASH
		}
		reverse_proxy 127.0.0.1:8099
	}

	handle_path /api/* {
		basic_auth {
			admin $PASS_HASH
		}
		forward_auth 127.0.0.1:8099 {
			uri /password-gate
		}
		reverse_proxy 127.0.0.1:8099
	}

	@sensitive path /tc.json /nodes.json /retired-nodes-*.json
	handle @sensitive {
		respond 404
	}

	@pubjson path /status.json /servers.json /usage.json /quota.json
	handle @pubjson {
		basic_auth {
			admin $PASS_HASH
		}
		forward_auth 127.0.0.1:8099 {
			uri /password-gate
		}
		header Cache-Control "no-store"
		reverse_proxy 127.0.0.1:8099
	}

	handle {
		basic_auth {
			admin $PASS_HASH
		}
		forward_auth 127.0.0.1:8099 {
			uri /password-gate
		}
		header Cache-Control "no-store"
		root * /opt/web
		file_server
	}
}

https://${DOMAIN}:8443 {
	$TLS_DIRECTIVE
	import app
}
CADDYEOF
    caddy validate --config "$CADDY_STAGED" --adapter caddyfile >/dev/null 2>&1 || { rm -f "$CADDY_STAGED"; die "管理网页配置未通过检查，未发布"; }
    if getent group caddy >/dev/null 2>&1; then chown root:caddy "$CADDY_STAGED"; chmod 640 "$CADDY_STAGED"; else chmod 644 "$CADDY_STAGED"; fi
    /opt/web/ownlined init --fsync-file "$CADDY_STAGED" >/dev/null
    mv -f "$CADDY_STAGED" /etc/caddy/Caddyfile
    /opt/web/ownlined init --fsync-dir /etc/caddy >/dev/null
  fi
fi

progress services
say "9/10 启动系统服务"
if [ -d "$SRC_DEPLOY/systemd" ]; then
  for u in admin.service caddy.service sing-box.service; do
    [ -f "$SRC_DEPLOY/systemd/$u" ] && run cp "$SRC_DEPLOY/systemd/$u" "/etc/systemd/system/$u"
  done
fi
if [ "$DRY_RUN" = 0 ] && [ -f /etc/systemd/system/admin.service ]; then
  sed -i 's|^ExecStart=.*|ExecStart=/opt/web/ownlined --listen 127.0.0.1:8099 --data-dir /opt/web-data|' /etc/systemd/system/admin.service
fi
if [ "$DRY_RUN" = 0 ] && [ -f /etc/systemd/system/caddy.service ]; then
  CADDY_BIN=$(command -v caddy || echo /usr/local/bin/caddy)
  [ "$CADDY_BIN" = "/usr/local/bin/caddy" ] || sed -i "s|/usr/local/bin/caddy|${CADDY_BIN}|g" /etc/systemd/system/caddy.service
fi
run systemctl daemon-reload; run systemctl enable sing-box
if [ "$DRY_RUN" = 0 ]; then
  /opt/web/ownlined verify-start-singbox --data-dir /opt/web-data >/dev/null || die "服务归属未通过核验或启动失败，请复查"
fi
run systemctl enable --now admin
run systemctl enable caddy; run systemctl restart caddy; ok "全部服务已启动"

# DELIVERY VERIFICATION FUNCTIONS BEGIN
delivery_http_status() {
  local url="$1" resolve="${2:-}" code extra=()
  [ -z "$resolve" ] || extra=(--resolve "$resolve")
  code=$(printf 'url = "%s"\n' "$url" | curl --disable --config - --silent --show-error --noproxy '*' --connect-timeout 4 --max-time 10 "${extra[@]+"${extra[@]}"}" --output /dev/null --write-out '%{http_code}' 2>/dev/null) || return 1
  [[ "$code" =~ ^[0-9]{3}$ ]] || return 1; printf '%s' "$code"
}
delivery_dns_matches() { getent ahostsv4 "$1" 2>/dev/null | awk '{print $1}' | grep -Fxq -- "$2"; }
# DELIVERY VERIFICATION FUNCTIONS END

progress selfcheck
say "10/10 部署自检"; DELIVERY_READY=0
if [ "$DRY_RUN" = 0 ]; then
  sleep 2; services_ok=1; local_ok=0; panel_ok=0
  for s in sing-box admin caddy; do systemctl is-active --quiet "$s" && ok "服务 $s 正在运行" || { services_ok=0; warn "服务 $s 未运行"; }; done
  [[ "$TOKEN" =~ ^[0-9a-fA-F]{8,64}$ ]] && [ "$(delivery_http_status "http://127.0.0.1:8099/s/${TOKEN}" || true)" = 200 ] && { local_ok=1; ok "本地订阅正常 (200)"; } || warn "本地订阅未验证"
  if delivery_dns_matches "$DOMAIN" "$PUB_IP" && [ "$(delivery_http_status "https://${DOMAIN}:8443/" "${DOMAIN}:8443:${PUB_IP}" || true)" = 401 ]; then
    panel_ok=1; ok "管理地址 TLS/登录正常 (401)"; warn "请从其他设备确认公网可访问"
  else warn "管理地址尚未验证：请检查解析、端口与证书"; fi
  [ "$services_ok" = 1 ] && [ "$local_ok" = 1 ] && [ "$panel_ok" = 1 ] && DELIVERY_READY=1
fi
if [ -z "$SETUP_JOB" ] && [ "$DRY_RUN" = 1 ]; then warn "演练模式未安装服务"
elif [ -z "$SETUP_JOB" ]; then
  [ "$DELIVERY_READY" = 1 ] && { T="安装完毕；请从其他设备确认管理页面可访问。"; L="管理地址"; } || { T="安装完毕，但管理入口尚未验证，请先处理上方提示。"; L="候选地址"; }
  printf '\n%s\n  %s: https://%s:8443/  |  账号: admin  |  密码: %s\n[提示] 安全组放行: 80/tcp, 8443/tcp, 443/tcp, 443/udp\n' "$T" "$L" "$DOMAIN" "$PANEL_PASS"
fi
