"""通用 provider：任何能用 SSH 登上的机器。"""
from .base import Provider as Base


class Provider(Base):
    name = "generic"

    def available(self):
        return True

    def open_port(self, ip, port, proto="TCP", dry_run=False):
        return ("skip", "通用机器：请到服务商控制台 → 防火墙 / 安全组 → 放行 %s %s" % ((proto or "TCP").upper(), port))

    def reset_password(self, ip, dry_run=False):
        return ("skip", "通用机器：请到服务商控制台 → 重置 root 密码", {})
