#!/bin/bash
# 用法：addnode.sh <job.json> | addnode.sh --stdin
set -uo pipefail
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
[ "${1:-}" = "--stdin" ] && JOB_JSON=$(cat) || JOB_JSON=$(cat "${1:?need job config}")
eval "$(printf '%s' "$JOB_JSON" | python3 -c 'import json,shlex,sys; j=json.load(sys.stdin)
def g(k):
 v=j
 for p in k.split("."): v=v.get(p) if isinstance(v,dict) else None
 return "" if v is None else str(v)
for k,p in [("IP","ip"),("UNAME","user"),("AUTH","auth_type"),("NAME","name"),("PORT","port"),("ROLE","role"),("SECRET","secret_file"),("DRY","dry_run"),("SSH_PORT","ssh_port"),("EXPECT_MACHINE","machine_id"),("JOB_ID","job_id"),("PASSWORD","password"),("PRIVATE_KEY","private_key"),("HOST_KEY_TYPE","host_key_type"),("HOST_KEY","host_key"),("SELF_BOOTSTRAP","self_bootstrap"),("CERT_B64","node.hy2_cert_b64"),("KEY_B64","node.hy2_key_b64")]: print(f"{k}={shlex.quote(g(p))}")
l=j.get("landing") or {}; print("HAS_LANDING="+("1" if (l.get("host") and l.get("uuid")) or l.get("link") else "0"))')"
DRY=$(echo "$DRY" | tr 'A-Z' 'a-z')
[ -n "$IP" ] || { echo "缺少服务器地址"; exit 2; }
[ -n "$SECRET" ] && [ -f "$SECRET" ] && { [ "$AUTH" = "key" ] && PRIVATE_KEY=$(cat "$SECRET") || PASSWORD=$(cat "$SECRET"); }
[ -n "$PASSWORD$PRIVATE_KEY" ] || { echo "缺少内存认证信息"; exit 2; }
PORT="${PORT:-443}"; ROLE="${ROLE:-auto}"; UNAME="${UNAME:-root}"; SSH_PORT="${SSH_PORT:-22}"; JOB_ID="${JOB_ID:-$$}"
[[ "$UNAME" =~ ^[a-zA-Z_][a-zA-Z0-9_-]{0,31}$ ]] || { echo "SSH 用户名格式不正确"; exit 2; }
[[ "$SSH_PORT" =~ ^[0-9]{1,5}$ ]] && [ "$SSH_PORT" -ge 1 ] && [ "$SSH_PORT" -le 65535 ] || { echo "SSH 端口无效"; exit 2; }
[ -z "$EXPECT_MACHINE" ] || [[ "$EXPECT_MACHINE" =~ ^[a-f0-9]{32}$ ]] || { echo "服务器身份无效"; exit 2; }
[[ "$JOB_ID" =~ ^[a-zA-Z0-9_-]{1,64}$ ]] || { echo "任务标识无效"; exit 2; }
[ -n "$HOST_KEY_TYPE" ] && [ -n "$HOST_KEY" ] || { echo "缺少已确认的服务器指纹"; exit 2; }
REMOTE_ARCHIVE="/tmp/ownline-node-$JOB_ID.tgz"
# BEGIN SYNCED DEPENDENCIES (managed by scripts/sync_contracts.py from contracts/dependencies.json)
VER="1.14.4"; GH="github.com/SagerNet/sing-box/releases/download/v$VER/sing-box-$VER-linux"
# END SYNCED DEPENDENCIES
CACHE_DIR="/opt/sing-box/pkg"; KH="/opt/sing-box/known_hosts"; touch "$KH" 2>/dev/null || true; chmod 600 "$KH" 2>/dev/null || true

rsh() { python3 "$SCRIPT_DIR/nodekit/ssh_memory.py" 6 "$@" 6< <(printf '%s' "$JOB_JSON"); }
rsh_root() { [ "$UNAME" = "root" ] && rsh "$1" || rsh "sudo -n bash -c $(python3 -c 'import shlex,sys; print(shlex.quote(sys.argv[1]))' "$1")"; }
[ -n "$EXPECT_MACHINE" ] && ! rsh "test \"\$(cat /etc/machine-id 2>/dev/null)\" = '$EXPECT_MACHINE'" && { echo "服务器身份不同，已停止"; exit 3; }

echo "STEP 1 正在连接服务器"; CONN=""
for try in 1 2; do CONN=$(rsh "uname -m" 2>&1) && break; [ "$try" = "1" ] && sleep 3; done
if ! printf '%s' "$CONN" | grep -qE "^(x86_64|aarch64|arm64)"; then
  printf '%s' "$CONN" | grep -qiE "(permission denied|authentication failed)" && { echo "连接失败：认证错误"; exit 1; }
  printf '%s' "$CONN" | grep -qiE "(connection timed out|no route to host)" && { echo "连接失败：网络超时 (${SSH_PORT})"; exit 1; }
  printf '%s' "$CONN" | grep -qiE "(connection refused)" && { echo "连接失败：连接被拒绝"; exit 1; }
  echo "连接失败：$CONN"; exit 1
fi
PF="/tmp/pf.$$.txt"
rsh_root "$(python3 -c 'import sys; sys.path.insert(0,"/opt/web"); from nodekit import preflight; print(preflight.PROBE_CMD)')" > "$PF" 2>&1 || true
PF_OUT=$(python3 /opt/web/nodekit/preflight_cli.py "$PF") || { echo "$PF_OUT"; rm -f "$PF"; exit 1; }
eval "$PF_OUT"; rm -f "$PF"; echo "  预检通过：架构 $ARCH"
if [ "$SELF_BOOTSTRAP" = "True" ] || [ "$SELF_BOOTSTRAP" = "true" ]; then
  rsh_root "for p in /opt/web /opt/web-data /etc/caddy/Caddyfile /etc/systemd/system/admin.service; do [ ! -e \"\$p\" ] || exit 3; done" || { echo "目标已有管理配置，未覆盖"; exit 3; }
fi
rsh_root "command -v systemctl >/dev/null 2>&1 && systemctl list-units --all --no-legend --no-pager >/dev/null 2>&1 || { echo '无法检查系统服务'; exit 3; }; for p in /opt/sing-box /etc/systemd/system/sing-box.service /lib/systemd/system/sing-box.service /usr/lib/systemd/system/sing-box.service; do [ ! -e \"\$p\" ] || { echo '检测到已有 sing-box'; exit 3; }; done; ! systemctl is-active --quiet sing-box 2>/dev/null || { echo '检测到运行中的 sing-box'; exit 3; }" || { echo "目标服务器的既有服务检查未通过，已停止安装"; exit 3; }
[ "$DRY" = "true" ] && { echo "演练模式：预检通过，未安装"; exit 0; }
if [ -n "$HOST_KEY" ]; then
  rsh_root "mkdir /run/ownline-node-install.lock" || { echo "目标上已有安装任务，请稍后再试"; exit 3; }
  trap 'rsh_root "rmdir /run/ownline-node-install.lock 2>/dev/null || true" >/dev/null 2>&1 || true' EXIT
fi
read -r CTL_TYPE CTL_KEY _ < /root/.ssh/node_ctl.pub || { echo "无法读取管理公钥"; exit 6; }
[[ "$CTL_TYPE" =~ ^(ssh-ed25519|ssh-rsa|ecdsa-sha2-nistp256|ecdsa-sha2-nistp384|ecdsa-sha2-nistp521)$ && "$CTL_KEY" =~ ^[A-Za-z0-9+/=]+$ ]] || { echo "管理公钥格式无效"; exit 6; }
CTL_PUB="$CTL_TYPE $CTL_KEY"
rsh "h=\$(getent passwd '$UNAME' | cut -d: -f6); [ -n \"\$h\" ] && [ -d \"\$h\" ] && [ ! -L \"\$h/.ssh\" ] && [ ! -L \"\$h/.ssh/authorized_keys\" ]" || { echo "无法安全确认 SSH 授权路径"; exit 6; }

echo "  检查目标机依赖"
rsh_root "command -v curl >/dev/null 2>&1 || (command -v apt-get >/dev/null 2>&1 && apt-get update -qq && apt-get install -y -qq curl) || (command -v yum >/dev/null 2>&1 && yum install -y -q curl) || true" >/dev/null 2>&1
EGRESS=$(rsh "curl -s --max-time 8 https://api.ipify.org 2>/dev/null || curl -s --max-time 8 https://ipinfo.io/ip 2>/dev/null || curl -s --max-time 8 http://ifconfig.me/ip 2>/dev/null" | tr -d '\r' | tail -1)
DIRECT=0; printf '%s' "$EGRESS" | grep -qE '^[0-9]{1,3}(\.[0-9]{1,3}){3}$' && DIRECT=1
[ "$DIRECT" = "1" ] || [ "$HAS_LANDING" = "1" ] || { echo "无法直连国外且无落地节点"; exit 4; }

echo "STEP 2 正在下载 sing-box"
EXPECT=$(awk -v a="linux-$ARCH.tar.gz" '$2 ~ a {print $1}' "$CACHE_DIR/SHA256SUMS" 2>/dev/null | head -1 || true)
[ -n "$EXPECT" ] || { echo "缺少校验指纹，拒绝安装"; exit 3; }
DL_OK=0; LOCAL_PKG="$CACHE_DIR/sing-box-$VER-linux-$ARCH.tar.gz"
if [ -f "$LOCAL_PKG" ] && [ "$(sha256sum "$LOCAL_PKG" 2>/dev/null | cut -d' ' -f1)" = "$EXPECT" ]; then
  rsh "cat > '$REMOTE_ARCHIVE'" < "$LOCAL_PKG" 2>/dev/null && [ "$(rsh "sha256sum '$REMOTE_ARCHIVE' 2>/dev/null | cut -d' ' -f1" | tr -d '\r')" = "$EXPECT" ] && DL_OK=1 || rsh "rm -f '$REMOTE_ARCHIVE'" >/dev/null 2>&1 || true
fi
if [ "$DL_OK" != "1" ]; then
  for pair in "20|https://$GH-${ARCH}.tar.gz" "240|https://ghfast.top/https://$GH-${ARCH}.tar.gz" "240|https://gh-proxy.com/https://$GH-${ARCH}.tar.gz" "240|https://ghproxy.net/https://$GH-${ARCH}.tar.gz"; do
    if rsh "curl -fsSL --connect-timeout 6 --max-time ${pair%%|*} -o '$REMOTE_ARCHIVE' '${pair#*|}'" >/dev/null 2>&1; then
      [ "$(rsh "sha256sum '$REMOTE_ARCHIVE' 2>/dev/null | cut -d' ' -f1" | tr -d '\r')" = "$EXPECT" ] && { DL_OK=1; break; }
      rsh "rm -f '$REMOTE_ARCHIVE'" >/dev/null 2>&1
    fi
  done
fi
[ "$DL_OK" = "1" ] || { echo "全部下载源都失败"; exit 3; }

eval "$(TARGET_DIRECT="$DIRECT" python3 - /dev/fd/6 "$PORT" 6< <(printf '%s' "$JOB_JSON") <<'PYCFG'
import json, os, shlex, sys
sys.path.insert(0, "/opt/web")
from nodekit import templates, links, provenance as p
job, port = json.load(open(sys.argv[1], encoding="utf-8")), int(sys.argv[2])
node, landing = job.get("node") or {}, job.get("landing") or None
if landing and not landing.get("uuid"): landing = links.parse(landing.get("link", ""))
role = job.get("role") or "auto"
if role == "auto": role = "exit" if os.environ.get("TARGET_DIRECT") == "1" else "relay"
conf = templates.relay_config(port, node["uuid"], node["sni"], node["private_key"], node["sid"], landing) if (role == "relay" and landing) else templates.exit_config(port, node["uuid"], node["sni"], node["private_key"], node["sid"], hy2={"port": port, "password": node.get("hy2_password") or node["uuid"], "obfs_password": node.get("obfs_password") or "tz-obfs", "sni": node.get("hy2_sni") or "www.apple.com"}, isp=node.get("isp"))
if errs := templates.validate(conf): sys.exit("配置校验失败: " + ",".join(errs))
cfg_str, sec = json.dumps(conf, ensure_ascii=False), bytes.fromhex(job["control_secret"])
man = p.sign_provenance(job["ip"], p.compute_config_sha256(cfg_str + "\n"), sec); assert p.verify_provenance(man, sec)[0]
print("CONFIG=" + shlex.quote(cfg_str)); print("MANIFEST=" + shlex.quote(json.dumps(man)))
PYCFG
)" || { echo "生成配置或存证失败"; exit 4; }

HAS_HY2=0; { [ "$ROLE" = "exit" ] || { [ "$ROLE" = "auto" ] && [ "$DIRECT" = "1" ]; }; } && HAS_HY2=1
UNIT_FILE="$SCRIPT_DIR/deploy/systemd/sing-box.service"; [ -f "$UNIT_FILE" ] || UNIT_FILE="$SCRIPT_DIR/../deploy/systemd/sing-box.service"
grep -q 'ConditionPathExists=!/var/lib/ownline/quota-paused' "$UNIT_FILE" || { echo "缺少安全 systemd 单元模板"; exit 4; }
UNIT_CONTENT=$(cat "$UNIT_FILE")

REMOTE=$(cat <<'EOS'
set -e; echo "STEP 3 正在安装并启动"
command -v systemctl >/dev/null 2>&1 && systemctl list-units --all --no-legend --no-pager >/dev/null 2>&1 || { echo "无法检查系统服务"; exit 3; }
for p in /opt/sing-box/config.json /opt/sing-box/sing-box /etc/systemd/system/sing-box.service /lib/systemd/system/sing-box.service /usr/lib/systemd/system/sing-box.service /opt/sing-box; do
  [ ! -e "$p" ] || { echo "检测到已有 sing-box，未覆盖"; exit 3; }
done
! systemctl is-active --quiet sing-box 2>/dev/null || { echo "检测到运行中的 sing-box，未覆盖"; exit 3; }
mkdir /opt/sing-box && tar xzf "__ARCHIVE__" -C /opt/sing-box --strip-components=1 && rm -f "__ARCHIVE__"
getent group sing-box >/dev/null || groupadd --system sing-box
getent passwd sing-box >/dev/null || useradd --system --gid sing-box --home-dir /nonexistent --no-create-home --shell /usr/sbin/nologin sing-box
chmod 755 /opt/sing-box /opt/sing-box/sing-box; touch /var/log/sing-box.log && chown sing-box:sing-box /var/log/sing-box.log && chmod 640 /var/log/sing-box.log; umask 077
if [ "__HAS_HY2__" = "1" ]; then
  printf '%s' '__CERT_B64__' | base64 -d > /opt/sing-box/hy2.crt; printf '%s' '__KEY_B64__' | base64 -d > /opt/sing-box/hy2.key
  test -s /opt/sing-box/hy2.key && test -s /opt/sing-box/hy2.crt
  chown root:sing-box /opt/sing-box/hy2.key /opt/sing-box/hy2.crt; chmod 640 /opt/sing-box/hy2.key; chmod 644 /opt/sing-box/hy2.crt
fi
mkdir -p /etc/sing-box; cat > /etc/sing-box/.evergreen-provenance.json <<'PROVENANCE'
__MANIFEST__
PROVENANCE
cat > /opt/sing-box/config.json <<'JSONCFG'
__CONFIG__
JSONCFG
chown root:sing-box /opt/sing-box/config.json; chmod 640 /opt/sing-box/config.json
cat > /etc/systemd/system/sing-box.service <<'UNIT'
__UNIT__
UNIT
chmod 644 /etc/systemd/system/sing-box.service
modprobe tcp_bbr 2>/dev/null || true; [ -d /etc/modules-load.d ] && printf 'tcp_bbr\n' > /etc/modules-load.d/bbr.conf 2>/dev/null || true
if [ -d /etc/sysctl.d ]; then
  cat > /etc/sysctl.d/99-ownline-net.conf <<'OWNLINE_SYSCTL' 2>/dev/null || true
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
systemctl daemon-reload && systemctl enable sing-box >/dev/null 2>&1 || true
/opt/sing-box/sing-box check -c /opt/sing-box/config.json && systemctl start sing-box && sleep 2 && systemctl is-active sing-box
if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q "Status: active"; then
  ufw allow __PORT__/tcp >/dev/null 2>&1 || true; [ "__HAS_HY2__" = "1" ] && ufw allow __PORT__/udp >/dev/null 2>&1 || true
fi
if command -v firewall-cmd >/dev/null 2>&1; then
  firewall-cmd --permanent --add-port=__PORT__/tcp >/dev/null 2>&1 || true
  [ "__HAS_HY2__" = "1" ] && firewall-cmd --permanent --add-port=__PORT__/udp >/dev/null 2>&1 || true; firewall-cmd --reload >/dev/null 2>&1 || true
fi
AUTH_HOME=$(getent passwd "__UNAME__" | cut -d: -f6); [ -n "$AUTH_HOME" ] && [ -d "$AUTH_HOME" ] || { echo "无法确认 SSH 主目录"; exit 6; }
SSH_DIR="$AUTH_HOME/.ssh"; AUTH_KEYS="$SSH_DIR/authorized_keys"
[ ! -L "$SSH_DIR" ] && [ ! -L "$AUTH_KEYS" ] || { echo "SSH 授权路径是符号链接"; exit 6; }
[ -d "$SSH_DIR" ] || { mkdir -m 700 "$SSH_DIR"; chown "__UNAME__" "$SSH_DIR"; }
[ -e "$AUTH_KEYS" ] || install -m 600 -o "__UNAME__" /dev/null "$AUTH_KEYS"; [ -f "$AUTH_KEYS" ] || { echo "SSH 授权文件不是普通文件"; exit 6; }
if ! grep -qF "__CTL_PUB__" "$AUTH_KEYS" 2>/dev/null; then
  [ -s "$AUTH_KEYS" ] && [ -n "$(tail -c 1 "$AUTH_KEYS")" ] && printf '\n' >> "$AUTH_KEYS"
  printf '%s\n' "__CTL_PUB__" >> "$AUTH_KEYS"
fi
echo PROVISION_OK
EOS
)
for kv in "CONFIG:$CONFIG" "PORT:$PORT" "UNAME:$UNAME" "HAS_HY2:$HAS_HY2" "ARCHIVE:$REMOTE_ARCHIVE" "CTL_PUB:$CTL_PUB" "CERT_B64:$CERT_B64" "KEY_B64:$KEY_B64" "MANIFEST:$MANIFEST" "UNIT:$UNIT_CONTENT"; do REMOTE="${REMOTE//__${kv%%:*}__/${kv#*:}}"; done
[ "$UNAME" = "root" ] && OUT=$(printf '%s' "$REMOTE" | rsh "bash -s" 2>&1) || OUT=$(printf '%s' "$REMOTE" | rsh "sudo -n bash -s" 2>&1)
echo "$OUT"; printf '%s' "$OUT" | grep -q PROVISION_OK || { echo "安装失败：服务没有启动成功"; exit 5; }

echo "STEP 4 正在检查端口"
timeout 8 bash -c "</dev/tcp/$IP/$PORT" 2>/dev/null && echo REACHABLE || echo PORT_BLOCKED
if [ "$SELF_BOOTSTRAP" = "True" ] || [ "$SELF_BOOTSTRAP" = "true" ]; then
  echo "STEP 4 正在部署独立管理后台"; SOURCE_DIR="/tmp/ownline-source-$JOB_ID"
  rsh "install -d -m 700 '$SOURCE_DIR'" || exit 7
  python3 "$SCRIPT_DIR/nodekit/installations.py" bundle "$SCRIPT_DIR" | rsh "tar xzf - -C '$SOURCE_DIR'" || exit 7
  BOOTSTRAP_JSON=$(printf '%s' "$JOB_JSON" | python3 -c 'import json,sys; j=json.load(sys.stdin); out={k:j.get(k) for k in ("job_id","ip","name","user","ssh_port","port","role","landing","control_secret","sub_token","panel_hash","self_bootstrap")}; out["actual_role"]="exit" if j["role"]=="exit" or (j["role"]=="auto" and sys.argv[1]=="1") else "relay"; out["node"]={"pbk":j["node"]["pbk"]}; print(json.dumps(out))' "$DIRECT")
  printf '%s' "$BOOTSTRAP_JSON" | rsh_root "python3 '$SOURCE_DIR/server/bootstrap_target.py'" || { echo "独立后台部署未完成"; exit 7; }
  rsh_root "rm -rf '$SOURCE_DIR'" >/dev/null 2>&1 || true
fi
TARGET_DIRECT_2="$DIRECT" python3 -c 'import json,os,sys; job=json.load(open(sys.argv[1],encoding="utf-8")); node,role=job.get("node") or {},job.get("role") or "auto"
ar="exit" if (role=="exit" or (role=="auto" and os.environ.get("TARGET_DIRECT_2")=="1")) else "relay"
base={"host":job.get("ip"),"port":int(job.get("port") or 443),"ssh_port":int(job.get("ssh_port") or 22),"ssh_user":job.get("user") or "root","source":"builtin","quota_control_managed":True,"health":"unknown"}
print(json.dumps({**base,"name":job.get("name"),"uuid":node.get("uuid"),"sni":node.get("sni"),"pbk":node.get("pbk"),"sid":node.get("sid"),"role":ar,"landing":job.get("landing") or None,"warp_enabled":False,"hy2_enabled":ar=="exit"},ensure_ascii=False))
if ar=="exit": print(json.dumps({**base,"name":job.get("name")+"-HY2","type":"hysteria2","role":"exit","landing":None,"password":node.get("hy2_password") or node.get("uuid"),"sni":node.get("hy2_sni") or "www.apple.com","obfs_password":node.get("obfs_password") or "tz-obfs"},ensure_ascii=False))' /dev/fd/6 6< <(printf '%s' "$JOB_JSON")
