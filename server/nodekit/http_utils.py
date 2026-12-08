"""HTTP 协议与请求处理辅助模块。"""
from __future__ import annotations

import json, re, threading, time, urllib.parse
from collections import deque
from typing import Any, Optional, Tuple

MAX_BODY = 1_000_000
_MULTI_SLASH_RE = re.compile(r"/{2,}")
_JSON_HEADERS = (
    ("Content-Type", "application/json; charset=utf-8"),
    ("Cache-Control", "no-store"),
    ("X-Content-Type-Options", "nosniff"),
    ("X-Frame-Options", "DENY"),
    ("Referrer-Policy", "no-referrer"),
)


def _default_serializer(o: Any) -> str:
    return o.isoformat() if hasattr(o, "isoformat") else str(o)


def send_raw_json(handler: Any, code: int, body: bytes) -> None:
    try:
        handler.send_response(code)
        for k, v in _JSON_HEADERS:
            handler.send_header(k, v)
        handler.send_header("Content-Length", str(len(body)))
        handler.end_headers()
        handler.wfile.write(body)
    except (BrokenPipeError, ConnectionResetError):
        pass


def send_json(handler: Any, code: int, obj: Any) -> None:
    send_raw_json(handler, code, json.dumps(obj, ensure_ascii=False, default=_default_serializer).encode("utf-8"))


def parse_json_body(handler: Any, max_length: int = MAX_BODY) -> Tuple[int, Optional[dict]]:
    try:
        length = int(handler.headers.get("Content-Length") or 0)
    except ValueError:
        send_json(handler, 400, {"ok": False, "error": "无效的 Content-Length"})
        return 400, None
    if length < 0:
        send_json(handler, 400, {"ok": False, "error": "无效的 Content-Length"})
        return 400, None
    if length > max_length:
        send_json(handler, 413, {"ok": False, "error": "请求体过大"})
        return 413, None
    raw = handler.rfile.read(length) if length > 0 else b"{}"
    try:
        body = json.loads(raw.decode("utf-8") or "{}")
    except Exception:
        send_json(handler, 400, {"ok": False, "error": "请求体不是合法 JSON"})
        return 400, None
    if not isinstance(body, dict):
        send_json(handler, 400, {"ok": False, "error": "请求体必须是对象"})
        return 400, None
    return 200, body


def validate_origin(handler: Any) -> bool:
    if handler.headers.get("Sec-Fetch-Site") == "cross-site":
        return False
    host = (handler.headers.get("Host") or "").lower().strip()
    src = handler.headers.get("Origin") or handler.headers.get("Referer") or ""
    if not src:
        return True
    try:
        p = urllib.parse.urlsplit(src)
        return p.scheme in ("http", "https") and bool(host) and p.netloc.lower() == host
    except Exception:
        return False


def extract_client_ip(handler: Any) -> str:
    h = getattr(handler, "headers", None) or {}
    if cf := str(h.get("CF-Connecting-IP") or "").strip():
        return cf
    if fwd := str(h.get("X-Forwarded-For") or "").strip():
        return fwd.split(",")[0].strip()
    addr = getattr(handler, "client_address", None)
    return str(addr[0]).strip() if addr else ""


class SlidingWindowRateLimiter:
    def __init__(self, max_requests: int = 60, window_seconds: float = 60.0, max_keys: int = 4096) -> None:
        self.max_requests, self.window_seconds, self.max_keys = max(1, int(max_requests)), max(0.1, float(window_seconds)), max(1, int(max_keys))
        self._lock, self._buckets = threading.Lock(), {}

    def allow(self, key: str, now: Optional[float] = None) -> bool:
        k, ts = str(key or "unknown"), time.monotonic() if now is None else float(now)
        cutoff = ts - self.window_seconds
        with self._lock:
            b = self._buckets.get(k)
            if b is None:
                if len(self._buckets) >= self.max_keys:
                    for bk in [bk for bk, q in self._buckets.items() if not q or q[-1] <= cutoff]:
                        del self._buckets[bk]
                    while len(self._buckets) >= self.max_keys and self._buckets:
                        del self._buckets[next(iter(self._buckets))]
                b = self._buckets[k] = deque()
            while b and b[0] <= cutoff:
                b.popleft()
            if len(b) >= self.max_requests:
                return False
            b.append(ts)
            return True

    def reset(self) -> None:
        with self._lock:
            self._buckets.clear()


def normalize_api_path(path: str) -> str:
    p = _MULTI_SLASH_RE.sub("/", (path or "").strip()).rstrip("/")
    if not p.startswith("/"):
        p = "/" + p
    while p.startswith("/api/"):
        p = p[4:]
    return "" if p == "/api" else p


class AdminRouter:
    def __init__(self) -> None:
        self._get_handlers, self._post_handlers = {}, {}

    @staticmethod
    def normalize(path: str) -> str:
        return normalize_api_path(path)

    def get(self, path: str):
        def dec(fn):
            self._get_handlers[self.normalize(path)] = fn
            return fn
        return dec

    def post(self, path: str):
        def dec(fn):
            self._post_handlers[self.normalize(path)] = fn
            return fn
        return dec

    def dispatch_get(self, handler: Any, raw_path: str, qs: str) -> bool:
        fn = self._get_handlers.get(self.normalize(raw_path))
        if fn:
            fn(handler, qs)
            return True
        return False

    def dispatch_post(self, handler: Any, raw_path: str, body: dict) -> bool:
        fn = self._post_handlers.get(self.normalize(raw_path))
        if fn:
            fn(handler, body)
            return True
        return False
