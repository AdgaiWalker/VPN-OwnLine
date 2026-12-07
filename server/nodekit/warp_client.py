"""Cloudflare WARP 客户端注册与密钥对管理模块。"""
from __future__ import annotations
import base64, json, secrets, ssl, time, urllib.request
from typing import Any, Dict, Optional, Tuple

WARP_REG_URL = "https://api.cloudflareclient.com/v0a2158/reg"
WARP_PEER_PUBKEY = "bmXOC+F1FxEMF9dyiK2H5/1SUtzH0JuVo51h2wPfgyo="
WARP_ENDPOINT_HOST = "engage.cloudflareclient.com"
WARP_ENDPOINT_PORT = 2408


def _x25519_clamp(k: bytearray) -> bytearray:
    k[0], k[31] = k[0] & 248, (k[31] & 127) | 64
    return k


def _rfc7748_scalarmult(scalar_bytes: bytes, u_bytes: bytes) -> bytes:
    p, a24 = (1 << 255) - 19, 121665
    cswap = lambda sw, a, b: ((a ^ (sw * ((a ^ b) % p))) % p, (b ^ (sw * ((a ^ b) % p))) % p)
    k, u = _x25519_clamp(bytearray(scalar_bytes)), int.from_bytes(u_bytes, "little") % p
    x1, x2, z2, x3, z3, swap = u, 1, 0, u, 1, 0
    for t in reversed(range(255)):
        kt = (k[t // 8] >> (t % 8)) & 1
        swap ^= kt
        x2, x3 = cswap(swap, x2, x3)
        z2, z3 = cswap(swap, z2, z3)
        swap = kt
        a, b = (x2 + z2) % p, (x2 - z2) % p
        aa, bb = (a * a) % p, (b * b) % p
        e, da, cb = (aa - bb) % p, ((x3 - z3) * a) % p, ((x3 + z3) * b) % p
        x3, z3 = ((da + cb) ** 2) % p, (x1 * ((da - cb) ** 2)) % p
        x2, z2 = (aa * bb) % p, (e * (aa + (a24 * e) % p)) % p
    x2, x3 = cswap(swap, x2, x3)
    z2, z3 = cswap(swap, z2, z3)
    return (x2 * pow(z2, p - 2, p) % p).to_bytes(32, "little")


def generate_keypair() -> Tuple[str, str]:
    try:
        from cryptography.hazmat.primitives import serialization
        from cryptography.hazmat.primitives.asymmetric import x25519
        priv = x25519.X25519PrivateKey.generate()
        priv_b = priv.private_bytes(serialization.Encoding.Raw, serialization.PrivateFormat.Raw, serialization.NoEncryption())
        pub_b = priv.public_key().public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)
    except Exception:
        priv_b = bytes(_x25519_clamp(bytearray(secrets.token_bytes(32))))
        pub_b = _rfc7748_scalarmult(priv_b, (9).to_bytes(32, "little"))
    return base64.b64encode(priv_b).decode("ascii"), base64.b64encode(pub_b).decode("ascii")


def register_warp(timeout: float = 10.0, keypair: Optional[Tuple[str, str]] = None, reg_url: str = WARP_REG_URL) -> Dict[str, Any]:
    priv_b64, pub_b64 = keypair if keypair else generate_keypair()
    payload = {"key": pub_b64, "install_id": "", "fcm_token": "", "tos": time.strftime("%Y-%m-%dT%H:%M:%S.000Z", time.gmtime()),
               "model": "PC", "type": "Android", "locale": "en_US"}
    req = urllib.request.Request(reg_url, data=json.dumps(payload).encode("utf-8"), method="POST",
                                 headers={"Content-Type": "application/json", "User-Agent": "okhttp/3.12.1"})
    try:
        with urllib.request.urlopen(req, timeout=timeout, context=ssl.create_default_context()) as resp:
            data = json.loads(resp.read().decode("utf-8"))
    except Exception as exc:
        return {"ok": False, "error": f"WARP 注册网络请求失败: {exc}"}
    cfg = data.get("config") or {}
    peer = (cfg.get("peers") or [{}])[0]
    addrs = (cfg.get("interface") or {}).get("addresses") or {}
    v4, v6 = addrs.get("v4") or "172.16.0.2", addrs.get("v6")
    return {
        "ok": True, "type": "wireguard", "private_key": priv_b64, "public_key": pub_b64,
        "peer_public_key": peer.get("public_key") or WARP_PEER_PUBKEY,
        "server": ((peer.get("endpoint") or {}).get("host") or WARP_ENDPOINT_HOST).split(":", 1)[0] or WARP_ENDPOINT_HOST,
        "server_port": WARP_ENDPOINT_PORT,
        "local_address": [v4 if "/" in v4 else f"{v4}/32"] + ([v6 if "/" in v6 else f"{v6}/128"] if v6 else []),
        "mtu": 1280, "client_id": data.get("id"), "account_id": (data.get("account") or {}).get("id"),
    }
