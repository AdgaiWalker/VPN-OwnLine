#!/usr/bin/env python3
"""Linux 宿主物理网卡流量保底采集器（纯函数架构，零外部依赖）。"""
import subprocess
try:
    from . import verify as verify_mod
except ImportError:
    import verify as verify_mod

IGNORED_INTERFACES = ("lo", "docker", "veth", "br-", "cni-", "flannel", "tun", "singbox", "dummy")


def parse_net_dev(text):
    result = {}
    for line in (text or "").strip().splitlines():
        if ":" not in line:
            continue
        iface, rest = line.split(":", 1)
        stats = rest.split()
        if len(stats) >= 9:
            try:
                rx, tx = int(stats[0]), int(stats[8])
                result[iface.strip()] = {"rx_bytes": rx, "tx_bytes": tx, "total_bytes": rx + tx}
            except (ValueError, IndexError):
                continue
    return result


def is_physical_interface(iface):
    c = iface.strip().lower()
    return not any(c == ign or c.startswith(ign) for ign in IGNORED_INTERFACES)


def select_primary_interface(net_dev_stats):
    cands = [(s.get("total_bytes", 0), i) for i, s in (net_dev_stats or {}).items() if is_physical_interface(i)]
    return max(cands)[1] if cands else None


def calculate_host_usage(net_dev_text, quota_limit_gb=None):
    stats = parse_net_dev(net_dev_text)
    primary = select_primary_interface(stats)
    if not primary or primary not in stats:
        return None
    st = stats[primary]
    tx_bytes = st.get("tx_bytes", 0)
    used_gb = round(tx_bytes / (1024 ** 3), 2)
    total_gb = pct = None
    if quota_limit_gb is not None:
        try:
            lim = float(quota_limit_gb)
            if lim > 0:
                total_gb, pct = lim, round((used_gb / lim) * 100, 1)
        except (TypeError, ValueError):
            pass
    return {"interface": primary, "used": used_gb, "total": total_gb, "percent": pct,
            "quota_configured": total_gb is not None, "tx_bytes": tx_bytes, "rx_bytes": st.get("rx_bytes", 0), "source": "host_os"}


def collect_local_traffic(quota_limit_gb=None, net_dev_path="/proc/net/dev"):
    try:
        with open(net_dev_path, "r", encoding="utf-8") as f:
            return calculate_host_usage(f.read(), quota_limit_gb=quota_limit_gb)
    except Exception:
        return None


def collect_remote_traffic(node, runner=subprocess.run, timeout=8, local_net_dev="/proc/net/dev"):
    if not isinstance(node, dict) or node.get("source") == "external" or node.get("os") == "windows" or node.get("ssh_user") == "Administrator":
        return None
    host, quota = (node.get("host") or "").strip(), node.get("quota_limit_gb")
    if node.get("local") is True or host in ("127.0.0.1", "localhost"):
        return collect_local_traffic(quota_limit_gb=quota, net_dev_path=local_net_dev)
    if not host:
        return None
    cmd = verify_mod.ssh_cmd((node.get("ssh_user") or "root").strip() or "root", host, timeout=5, port=int(node.get("ssh_port") or 22)) + ["cat /proc/net/dev 2>/dev/null"]
    try:
        res = runner(cmd, capture_output=True, text=True, timeout=timeout)
        return calculate_host_usage(res.stdout, quota_limit_gb=quota) if res.returncode == 0 and res.stdout else None
    except Exception:
        return None


class HostTrafficCollector:
    collect = staticmethod(collect_remote_traffic)
    parse = staticmethod(calculate_host_usage)
