"""云厂商适配层抽象基类。"""
from __future__ import annotations
from typing import Any, Dict, List, Tuple


class Provider:
    name: str = "base"

    def available(self) -> bool:
        return False

    def list_instances(self) -> List[Dict[str, Any]]:
        return []

    def traffic(self) -> Dict[str, Dict[str, Any]]:
        return {}

    def open_port(self, ip: str, port: int, proto: str = "TCP", dry_run: bool = False) -> Tuple[str, str]:
        return ("skip", "")

    def reset_password(self, ip: str, dry_run: bool = False) -> Tuple[str, str, Dict[str, Any]]:
        return ("skip", "", {})
