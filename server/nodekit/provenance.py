"""服务独占性加密存证模块 (Provenance Manifest & Verification)."""
from __future__ import annotations

import base64, hashlib, hmac, json, os, re, secrets, shlex, stat, time
from typing import Any, Dict, Optional, Tuple

PROVENANCE_PATH_LINUX = "/etc/sing-box/.evergreen-provenance.json"
PROVENANCE_PATH_WIN = r"C:\ProgramData\sing-box\.evergreen-provenance.json"
SYSTEM_IDENTIFIER = "Evergreen-OwnLine"
_HEX64_RE = re.compile(r"[0-9a-fA-F]{64}")


def load_master_secret(data_dir=None, create=False) -> bytes:
    directory = os.fspath(data_dir or os.environ.get("LADDER_DATA", "/opt/web-data"))
    path, nofollow = os.path.join(directory, "master_secret"), getattr(os, "O_NOFOLLOW", 0)
    if create:
        os.makedirs(directory, mode=0o700, exist_ok=True)
        try: fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL | nofollow, 0o600)
        except FileExistsError: pass
        else:
            with os.fdopen(fd, "w", encoding="ascii") as f:
                f.write(secrets.token_hex(32) + "\n"); f.flush(); os.fsync(f.fileno())
    with os.fdopen(os.open(path, os.O_RDONLY | nofollow), "r", encoding="ascii") as f:
        info = os.fstat(f.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_mode & 0o077: raise ValueError("主控签名密钥文件权限必须为 0600")
        value = f.read(128).strip()
    if not _HEX64_RE.fullmatch(value): raise ValueError("主控签名密钥格式无效")
    return bytes.fromhex(value)


def secret_for_node(node, data_dir=None) -> bytes:
    val = node.get("control_secret")
    if val is None: return load_master_secret(data_dir=data_dir)
    if not isinstance(val, str) or not _HEX64_RE.fullmatch(val): raise ValueError("节点签名密钥格式无效")
    return bytes.fromhex(val)


def node_identity(node) -> str:
    val = node.get("provenance_id") or str(node.get("host") or "").strip().lower().rstrip(".")
    if not isinstance(val, str) or not val or len(val) > 253 or any(ord(c) < 33 for c in val): raise ValueError("节点缺少稳定归属标识")
    return val


def is_windows(node): return node.get("os") == "windows" or node.get("ssh_user") == "Administrator"
def config_path(node): return r"C:\proxy\config.json" if is_windows(node) else "/opt/sing-box/config.json"
def get_provenance_path(node: Dict[str, Any]) -> str: return PROVENANCE_PATH_WIN if is_windows(node) else PROVENANCE_PATH_LINUX
def compute_config_sha256(c: str | bytes) -> str: return hashlib.sha256(c.encode("utf-8") if isinstance(c, str) else c).hexdigest()


def compute_signature(node_id: str, installed_at: int, config_sha256: str, master_secret: str | bytes) -> str:
    sb = master_secret.encode("utf-8") if isinstance(master_secret, str) else master_secret
    return hmac.new(sb, f"{SYSTEM_IDENTIFIER}:{node_id}:{installed_at}:{config_sha256}".encode("utf-8"), hashlib.sha256).hexdigest()


def sign_provenance(node_id: str, config_sha256: str, master_secret: str | bytes, installed_at: Optional[int] = None, master_id: str = "walker-master-01") -> Dict[str, Any]:
    ts = int(time.time()) if installed_at is None else int(installed_at)
    return {"system": SYSTEM_IDENTIFIER, "master_id": master_id, "node_id": node_id, "installed_at": ts, "config_sha256": config_sha256, "signature": compute_signature(node_id, ts, config_sha256, master_secret)}


def verify_provenance(manifest: Any, master_secret: str | bytes) -> Tuple[bool, str]:
    if not master_secret: return False, "未提供主控签名密钥"
    if not isinstance(manifest, dict): return False, "存证内容不是有效的 JSON 字典"
    if manifest.get("system") != SYSTEM_IDENTIFIER: return False, f"系统标识符不匹配: {manifest.get('system')}"
    nid, iat, csha, sig = manifest.get("node_id"), manifest.get("installed_at"), manifest.get("config_sha256"), manifest.get("signature")
    if not all([nid, iat, csha, sig]): return False, "存证元数据缺失关键字段 (node_id/installed_at/config_sha256/signature)"
    try: ts = int(iat)
    except (TypeError, ValueError): return False, "installed_at 时间戳非法"
    if not hmac.compare_digest(compute_signature(str(nid), ts, str(csha), master_secret), str(sig)):
        return False, "HMAC-SHA256 存证签名不匹配，疑似配置被非主控进程篡改"
    return True, "独占签名合法有效"


def verify_target(node, execute_remote_fn, master_secret=None, cfg_path=None, provenance_path=None):
    try:
        secret = secret_for_node(node) if master_secret is None else master_secret
        if not secret: raise ValueError("empty secret")
        expected_id = node_identity(node)
    except (OSError, ValueError, UnicodeError):
        return False, "未提供有效的独立主控签名密钥或节点标识", None
    cfg, prov = cfg_path or config_path(node), provenance_path or get_provenance_path(node)
    if is_windows(node):
        qc, qp = cfg.replace("'", "''"), prov.replace("'", "''")
        command = f"$ErrorActionPreference='Stop'; @{{config=[Convert]::ToBase64String([IO.File]::ReadAllBytes('{qc}')); provenance=[Convert]::ToBase64String([IO.File]::ReadAllBytes('{qp}'))}} | ConvertTo-Json -Compress"
    else:
        src = "import base64,json,sys; from pathlib import Path; print(json.dumps({k:base64.b64encode(Path(p).read_bytes()).decode('ascii') for k,p in zip(('config','provenance'),sys.argv[1:])}))"
        command = f"python3 -c {shlex.quote(src)} {shlex.quote(cfg)} {shlex.quote(prov)}"
    try:
        res = execute_remote_fn(node, command, timeout=12)
        if res is None or res.returncode != 0: raise ValueError("read failed")
        pl = json.loads(res.stdout)
        rcfg, rprov = base64.b64decode(pl["config"], validate=True), base64.b64decode(pl["provenance"], validate=True)
        if len(rcfg) > 2_000_000 or len(rprov) > 16384: raise ValueError("too large")
        manifest = json.loads(rprov)
        ok, reason = verify_provenance(manifest, secret)
        if not ok: return False, reason, None
        if manifest.get("node_id") != expected_id: return False, "存证目标标识与当前节点不匹配", None
        digest = compute_config_sha256(rcfg)
        if not hmac.compare_digest(str(manifest.get("config_sha256", "")), digest): return False, "存证与目标现网配置摘要不匹配", None
        return True, "", {"manifest": manifest, "config_sha256": digest, "manifest_sha256": compute_config_sha256(rprov), "config_path": cfg, "provenance_path": prov}
    except Exception:
        return False, "无法读取有效存证及现网配置，未执行服务变更", None


def guarded_script(node, snapshot, body, wait=10):
    cfg, prov = snapshot["config_path"], snapshot["provenance_path"]
    if is_windows(node):
        cfg, prov = cfg.replace("'", "''"), prov.replace("'", "''")
        return (f"$ErrorActionPreference='Stop'\n$ownlineMutex = New-Object System.Threading.Mutex($false, 'Global\\OwnLineServiceMutation')\n"
                f"if (-not $ownlineMutex.WaitOne({int(wait) * 1000})) {{ throw 'SERVICE_LOCK_BUSY' }}\ntry {{\n"
                f"  if ((Get-FileHash -Algorithm SHA256 -LiteralPath '{cfg}').Hash.ToLowerInvariant() -ne '{snapshot['config_sha256']}' -or\n"
                f"      (Get-FileHash -Algorithm SHA256 -LiteralPath '{prov}').Hash.ToLowerInvariant() -ne '{snapshot['manifest_sha256']}') {{ throw 'OWNERSHIP_CHANGED' }}\n"
                f"{body}\n}} finally {{ $ownlineMutex.ReleaseMutex(); $ownlineMutex.Dispose() }}\n")
    inner = (f"set -euo pipefail\numask 077\ntest \"$(sha256sum {shlex.quote(cfg)} | cut -d' ' -f1)\" = {shlex.quote(snapshot['config_sha256'])}\n"
             f"test \"$(sha256sum {shlex.quote(prov)} | cut -d' ' -f1)\" = {shlex.quote(snapshot['manifest_sha256'])}\n{body}")
    return f"command -v flock >/dev/null 2>&1 || exit 76\nflock -x -w {int(wait)} /run/ownline-service.lock bash -c {shlex.quote(inner)}"


def read_remote_provenance(node: Dict[str, Any], execute_remote_fn: Any, timeout: int = 10) -> Optional[Dict[str, Any]]:
    path = get_provenance_path(node)
    cmd = f'powershell -Command "if (Test-Path \'{path}\') {{ Get-Content -Raw \'{path}\' }}"' if is_windows(node) else f"test -f {shlex.quote(path)} && cat {shlex.quote(path)} || true"
    try:
        text = (getattr(execute_remote_fn(node, cmd, timeout=timeout), "stdout", "") or "").strip()
        return json.loads(text) if text else None
    except Exception:
        return None


def inject_remote_provenance(node: Dict[str, Any], config_content: str | bytes, master_secret: str | bytes, execute_remote_fn: Any, timeout: int = 15) -> bool:
    ok, _, snap = verify_target(node, execute_remote_fn, master_secret)
    csha = compute_config_sha256(config_content)
    if not ok or snap["config_sha256"] != csha: return False
    cjson = json.dumps(sign_provenance(node_identity(node), csha, master_secret), indent=2, ensure_ascii=False)
    path = get_provenance_path(node)
    if is_windows(node):
        cmd = f"[IO.File]::WriteAllBytes('{path.replace(chr(39), chr(39) * 2)}', [Convert]::FromBase64String('{base64.b64encode(cjson.encode()).decode('ascii')}'))"
    else:
        cmd = f"mkdir -p {shlex.quote(os.path.dirname(path))} && printf %s {shlex.quote(cjson)} > {shlex.quote(path)} && chmod 600 {shlex.quote(path)}"
    try: return getattr(execute_remote_fn(node, guarded_script(node, snap, cmd), timeout=timeout), "returncode", -1) == 0
    except Exception: return False
