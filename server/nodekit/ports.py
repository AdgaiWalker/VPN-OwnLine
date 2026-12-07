#!/usr/bin/env python3
"""端口动态决策与智能避让模块。"""
import socket, typing

DEFAULT_TCP_PREFERRED, DEFAULT_UDP_PREFERRED = 443, 443
DEFAULT_TCP_FALLBACKS = (8443, 20443, 4433, 2083, 2087)
DEFAULT_UDP_FALLBACKS = (8443, 20443, 4433, 2083, 53)


def is_port_free_local(port: int, proto: str = "tcp") -> bool:
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM if proto.lower() == "tcp" else socket.SOCK_DGRAM) as s:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            s.bind(("0.0.0.0", int(port)))
            return True
    except OSError:
        return False


def resolve_node_ports(node: dict, os_type: str = "linux", has_web_server: bool = False,
                       occupied_ports: typing.Optional[typing.Set[int]] = None) -> dict:
    occupied = set(occupied_ports or ())
    user_port, user_hy2 = node.get("port"), node.get("hy2_port")
    if user_port and str(user_port).isdigit() and int(user_port) > 0:
        p = int(user_port)
        hy2_p = int(user_hy2) if (user_hy2 and str(user_hy2).isdigit()) else p
        return {"tcp_port": p, "hy2_port": hy2_p, "reason": f"用户显式指定端口 ({p})", "is_custom": True, "is_fallback": False}
    is_win = os_type.lower() == "windows" or "windows" in node.get("name", "").lower()
    if is_win or has_web_server or (443 in occupied):
        target = next((c for c in DEFAULT_TCP_FALLBACKS if c not in occupied), 8443)
        return {"tcp_port": target, "hy2_port": target, "is_custom": False, "is_fallback": True,
                "reason": f"{'Windows 系统' if is_win else '已有 Web 业务占用 443'}，动态避让至非标空闲端口 {target}"}
    return {"tcp_port": DEFAULT_TCP_PREFERRED, "hy2_port": DEFAULT_UDP_PREFERRED, "is_custom": False, "is_fallback": False,
            "reason": "干净 Linux 环境，优先启用标准 443 (Reality) 与 443/UDP (Hysteria2) 完美伪装"}


def suggest_safe_ports(node_list: typing.List[dict]) -> typing.List[int]:
    used = {int(n["port"]) for n in node_list if n.get("port") and str(n["port"]).isdigit()}
    return [p for p in (443, 8443, 20443, 4433, 2083, 2087, 8888) if p not in used]


class PortCoordinator:
    allocate, is_free, safe_candidates = staticmethod(resolve_node_ports), staticmethod(is_port_free_local), staticmethod(suggest_safe_ports)
