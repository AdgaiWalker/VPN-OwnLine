"""Request checks for the loopback-only first-installation service."""
import hmac, ipaddress, secrets


class LocalSetupGuard:
    def __init__(self, port, token=None):
        if not 1 <= int(port) <= 65535:
            raise ValueError("invalid port")
        self.host = f"127.0.0.1:{int(port)}"
        self.origin = "http://" + self.host
        self.token = token or secrets.token_urlsafe(32)

    def allowed(self, peer, host, origin=None, token=None, mutation=False, protected=False):
        try:
            if not ipaddress.ip_address(peer).is_loopback or host != self.host:
                return False
        except ValueError:
            return False
        if not ((origin == self.origin) if mutation else (origin is None or origin == self.origin)):
            return False
        return (not (mutation or protected)) or (isinstance(token, str) and hmac.compare_digest(token, self.token))
