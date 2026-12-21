package sshkit

// remoteNetworkTuningScript applies the same high-RTT TCP tuning as the full
// installer's configureSysctlAndFirewall. Nodes added later over SSH otherwise
// stay on whichever congestion control (many images: cubic) their cloud image
// ships, which can collapse throughput on a long China-to-US path.
//
// Keep the sysctl values and paths in sync with the full installer. Failures
// are best-effort so an unusual kernel without tcp_bbr does not undo a
// successfully installed node.
const remoteNetworkTuningScript = `
# OwnLine network tuning for remote nodes added through the panel.
if modprobe tcp_bbr 2>/dev/null; then
  modprobe sch_fq 2>/dev/null || true
  if [ -d /etc/modules-load.d ]; then
    printf 'tcp_bbr\n' > /etc/modules-load.d/bbr.conf
  fi
  if [ -d /etc/sysctl.d ]; then
    cat > /etc/sysctl.d/99-ownline-net.conf <<'OWNLINE_NET_TUNING'
net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr
net.core.rmem_max = 16777216
net.core.wmem_max = 16777216
net.core.rmem_default = 1048576
net.core.wmem_default = 1048576
net.ipv4.tcp_rmem = 4096 131072 16777216
net.ipv4.tcp_wmem = 4096 131072 16777216
net.ipv4.tcp_mtu_probing = 1
net.ipv4.tcp_fastopen = 3
net.ipv4.tcp_slow_start_after_idle = 0
net.ipv4.tcp_notsent_lowat = 16384
net.core.netdev_max_backlog = 16384
net.ipv4.tcp_max_syn_backlog = 8192
OWNLINE_NET_TUNING
    sysctl -p /etc/sysctl.d/99-ownline-net.conf >/dev/null 2>&1 || true
  fi
fi
`
