"""Linux high-BDP VPN kernel network tuning (BBR + 16MB TCP/UDP buffers + TFO)."""
from __future__ import annotations
from typing import Any, Dict, Optional

try:
    from . import remote_config
except ImportError:
    import remote_config  # type: ignore

SYSCTL_CONF_PATH, MODULES_CONF_PATH = "/etc/sysctl.d/99-ownline-net.conf", "/etc/modules-load.d/bbr.conf"
SYSCTL_PARAMS = (
    ("net.core.default_qdisc", "fq"), ("net.ipv4.tcp_congestion_control", "bbr"),
    ("net.core.rmem_max", "16777216"), ("net.core.wmem_max", "16777216"),
    ("net.core.rmem_default", "1048576"), ("net.core.wmem_default", "1048576"),
    ("net.ipv4.tcp_rmem", "4096 131072 16777216"), ("net.ipv4.tcp_wmem", "4096 131072 16777216"),
    ("net.ipv4.udp_rmem_min", "16384"), ("net.ipv4.udp_wmem_min", "16384"),
    ("net.ipv4.tcp_mtu_probing", "1"), ("net.ipv4.tcp_fastopen", "3"),
    ("net.ipv4.tcp_slow_start_after_idle", "0"), ("net.ipv4.tcp_notsent_lowat", "16384"),
    ("net.core.netdev_max_backlog", "16384"), ("net.ipv4.tcp_max_syn_backlog", "8192"),
)
_READBACK_KEYS = ("net.ipv4.tcp_congestion_control", "net.core.default_qdisc", "net.core.rmem_max", "net.core.wmem_max", "net.ipv4.tcp_fastopen", "net.ipv4.tcp_slow_start_after_idle")


def render_sysctl_conf() -> str:
    return "# Evergreen OwnLine high-BDP TCP/UDP/QUIC network tuning\n" + "\n".join(f"{k} = {v}" for k, v in SYSCTL_PARAMS) + "\n"


def render_tune_shell_snippet() -> str:
    per_key = "\n".join(f'  sysctl -w "{k}={v}" >/dev/null 2>&1 || true' for k, v in SYSCTL_PARAMS)
    return (
        'if [ "$(uname -s 2>/dev/null || true)" = "Linux" ]; then\n'
        "  modprobe tcp_bbr 2>/dev/null || true\n"
        f'  [ -d /etc/modules-load.d ] && [ -w /etc/modules-load.d ] && printf "tcp_bbr\\n" > {MODULES_CONF_PATH} 2>/dev/null || true\n'
        "  if [ -d /etc/sysctl.d ] && [ -w /etc/sysctl.d ]; then\n"
        f"    cat <<'OWNLINE_SYSCTL' > {SYSCTL_CONF_PATH} 2>/dev/null || true\n{render_sysctl_conf()}OWNLINE_SYSCTL\n"
        f"    chmod 644 {SYSCTL_CONF_PATH} 2>/dev/null || true\n    sysctl -p {SYSCTL_CONF_PATH} >/dev/null 2>&1 || true\n  fi\n"
        f"{per_key}\nfi"
    )


def _parse_readback(stdout: str) -> Dict[str, str]:
    return {k.strip(): v.strip() for ln in (stdout or "").splitlines() if "=" in ln for k, v in (ln.split("=", 1),) if k.strip() in _READBACK_KEYS}


def tune_node_network(node: Dict[str, Any], runner: Optional[Any] = None) -> Dict[str, Any]:
    ok, reason = remote_config.check_controllable(node)
    if not ok: return {"ok": False, "error": reason}
    readback = "\n".join(f'printf "%s = %s\\n" "{k}" "$(sysctl -n {k} 2>/dev/null || true)"' for k in _READBACK_KEYS)
    try: res = remote_config.run_target(node, render_tune_shell_snippet() + "\n" + readback + "\n", runner=runner, timeout=20)
    except Exception as exc: return {"ok": False, "error": str(exc)}
    if res.returncode != 0: return {"ok": False, "error": (res.stderr or res.stdout or "sysctl tuning failed").strip()}
    return {"ok": True, "applied": dict(SYSCTL_PARAMS), "live": _parse_readback(res.stdout or "")}
