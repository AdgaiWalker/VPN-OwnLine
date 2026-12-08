"""声明式状态收敛引擎与节点可控边界单一真理源。"""
from __future__ import annotations

import hashlib, json, marshal
from typing import Any, Dict, List, Optional, Tuple
from . import provenance as prov_mod, quota_guard, remote_config as _remote_cfg, templates, verify as verify_mod

_SENSITIVE_KEYS = frozenset({"private_key", "public_key", "password", "obfs_password", "uuid", "short_id"})
_SHA_CACHE: Dict[bytes, str] = {}
_DIFF_CACHE: Dict[bytes, Tuple[str, ...]] = {}
_CACHE_MAX = 128

_cap = lambda mode, reason, controllable=False, quota=False: {"mode": mode, "controllable": controllable, "can_reconcile": controllable, "can_mutate_remote": controllable, "can_auto_repair": controllable, "can_quota_stop": quota, "reason": reason}
_norm_host = lambda h: (s := str(h or "").strip().lower())[1:-1] if (s := str(h or "").strip().lower()).startswith("[") and s.endswith("]") else s


def _valid_port(val: Any, default: int = 443) -> int:
    v = default if val is None else val
    if isinstance(v, bool): raise ValueError(f"端口不合法：{val}")
    try: p = int(v)
    except Exception: raise ValueError(f"端口不合法：{val}")
    if not (1 <= p <= 65535): raise ValueError(f"端口不合法：{val}")
    return p


def node_capability(node: Any) -> Dict[str, Any]:
    if not isinstance(node, dict): return _cap("invalid", "节点数据无效")
    src = node.get("source")
    if src == "external": return _cap("external", "外部节点无 SSH 控制权限，仅支持订阅分发与连通探测")
    if src == "reverse_join": return _cap("reverse_join", "免密反向接入节点仅支持订阅分发与连通探测，请在目标机本机运维")
    if prov_mod.is_windows(node): return _cap("windows_frozen", "Windows 受控分支已冻结，仅支持观测与人工运维")
    if node.get("cleanup_pending"): return _cap("cleanup_pending", "节点待人工清理，已禁止远端变更")
    return _cap("managed", "", controllable=True, quota=quota_guard.supports_quota_control(node))


def canonical_sha256(cfg: Dict[str, Any]) -> str:
    try:
        mk = marshal.dumps(cfg)
        if (hit := _SHA_CACHE.get(mk)) is not None: return hit
    except ValueError: mk = None
    digest = hashlib.sha256(json.dumps(cfg, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode("utf-8")).hexdigest()
    if mk is not None:
        if len(_SHA_CACHE) >= _CACHE_MAX: _SHA_CACHE.pop(next(iter(_SHA_CACHE)))
        _SHA_CACHE[mk] = digest
    return digest


def build_desired_config(node: Dict[str, Any], live_params: Dict[str, Any], *, hy2_node: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
    pk = live_params.get("private_key") or ""
    if not pk: raise ValueError("现网配置缺少入站 Reality private_key，无法推导期望配置")
    port = _valid_port(node.get("port") or live_params.get("port") or 443)
    uid, sni, sid = node.get("uuid") or live_params.get("uuid") or "", node.get("sni") or live_params.get("sni") or "www.apple.com", str(node.get("sid") or live_params.get("sid") or "")
    landing = node.get("landing")
    if node.get("role") == "relay" and isinstance(landing, dict) and landing.get("host"):
        rhost = _norm_host(node.get("host"))
        if rhost and rhost == _norm_host(landing.get("host")):
            raise ValueError("中转节点不能绑定自身作为落地目标")
        norm = lambda r: {**r, "sni": r.get("sni") or r.get("host") or "www.apple.com", "port": _valid_port(r.get("port", 443))}
        fb = node.get("fallback_landing")
        fb_norm = norm(fb) if (isinstance(fb, dict) and fb.get("host") and _norm_host(fb.get("host")) not in (rhost, _norm_host(landing.get("host")))) else None
        return templates.relay_config(port=port, uuid=uid, sni=sni, private_key=pk, sid=sid, landing=norm(landing), fallback_landing=fb_norm)
    live_hy2 = live_params.get("hy2") if isinstance(live_params.get("hy2"), dict) else None
    desired_hy2 = None
    if hy2_node is not None:
        if hy2_node.get("enabled", True) is not False and node.get("hy2_enabled", True) is not False:
            pw, obfs = hy2_node.get("password") or (live_hy2 or {}).get("password") or "", hy2_node.get("obfs_password") or (live_hy2 or {}).get("obfs_password") or ""
            if pw and obfs:
                up = int(hy2_node.get("up_mbps") or hy2_node.get("hy2_up_mbps") or node.get("hy2_up_mbps") or (live_hy2 or {}).get("up_mbps") or 200)
                dn = int(hy2_node.get("down_mbps") or hy2_node.get("hy2_down_mbps") or node.get("hy2_down_mbps") or (live_hy2 or {}).get("down_mbps") or 500)
                desired_hy2 = {"port": _valid_port(hy2_node.get("port") or (live_hy2 or {}).get("port") or port), "password": pw, "obfs_password": obfs, "sni": hy2_node.get("sni") or (live_hy2 or {}).get("sni") or "www.apple.com", "up_mbps": up, "down_mbps": dn}
    elif node.get("hy2_enabled") is True and live_hy2:
        desired_hy2 = {**live_hy2, "up_mbps": int(node.get("hy2_up_mbps") or live_hy2.get("up_mbps") or 200), "down_mbps": int(node.get("hy2_down_mbps") or live_hy2.get("down_mbps") or 500)}
    raw_isp = node.get("isp")
    desired_isp = dict(raw_isp) if isinstance(raw_isp, dict) and raw_isp.get("server") and raw_isp.get("server_port") else None
    wc = (node.get("warp") or live_params.get("warp")) if node.get("warp_enabled") is True else None
    desired_warp = wc if isinstance(wc, dict) and (wc.get("private_key") or wc.get("type") == "socks") else None
    return templates.exit_config(port=port, uuid=uid, sni=sni, private_key=pk, sid=sid, hy2=desired_hy2, isp=desired_isp, warp=desired_warp)


_is_sensitive_path = lambda path: bool(path) and any(seg in _SENSITIVE_KEYS for seg in path.replace("[", ".").split("."))


def _diff_walk(actual: Any, desired: Any, path: str, redact: bool, diffs: List[str]) -> None:
    if actual is desired: return
    ta, td = type(actual), type(desired)
    if ta is not td and not ((ta is int or ta is float) and (td is int or td is float)):
        diffs.append("%s: 类型不同 %s vs %s" % (path or "根", ta.__name__, td.__name__)); return
    if ta is dict:
        for k in (sorted(actual) if actual.keys() == desired.keys() else sorted(actual.keys() | desired.keys())):
            sub = f"{path}.{k}" if path else k
            if k not in actual: diffs.append(f"{sub}: 现网缺失")
            elif k not in desired: diffs.append(f"{sub}: 期望未声明")
            else: _diff_walk(actual[k], desired[k], sub, redact, diffs)
        return
    if ta is list:
        la, ld = len(actual), len(desired)
        if la != ld: diffs.append("%s: 元素数不同 现网 %d vs 期望 %d" % (path or "根", la, ld))
        for i in range(min(la, ld)): _diff_walk(actual[i], desired[i], f"{path}[{i}]", redact, diffs)
        return
    if actual != desired:
        diffs.append("%s: [REDACTED] 不一致" % (path or "根") if (redact and _is_sensitive_path(path)) else "%s: 现网 %r vs 期望 %r" % (path or "根", actual, desired))


def diff_configs(actual: Any, desired: Any, path: str = "", *, redact: bool = True) -> List[str]:
    try:
        mk = marshal.dumps((actual, desired, path, redact))
        if (hit := _DIFF_CACHE.get(mk)) is not None: return list(hit)
    except ValueError: mk = None
    diffs: List[str] = []
    _diff_walk(actual, desired, path, redact, diffs)
    if mk is not None:
        if len(_DIFF_CACHE) >= _CACHE_MAX: _DIFF_CACHE.pop(next(iter(_DIFF_CACHE)))
        _DIFF_CACHE[mk] = tuple(diffs)
    return diffs


def _inspect_node_drift_internal(node: Dict[str, Any], *, hy2_node: Optional[Dict[str, Any]] = None, runner=None, cfg_path: Optional[str] = None, remote_cfg_mod: Any = None) -> Tuple[Dict[str, Any], Optional[Dict[str, Any]]]:
    rc, cap = remote_cfg_mod or _remote_cfg, node_capability(node)
    base = {"name": (node or {}).get("name") or "", "host": (node or {}).get("host") or "", "capability": cap}
    if not cap["controllable"]: return {**base, "ok": True, "status": "unmanaged", "diffs": [], "diff_count": 0, "reason": cap["reason"]}, None
    ok_read, err_read, live_cfg = rc.read_live_config(node, runner=runner, cfg_path=cfg_path)
    if not ok_read: return {**base, "ok": False, "status": "error", "error": err_read, "diffs": [], "diff_count": 0}, None
    try: desired = build_desired_config(node, rc.extract_live_params(live_cfg, fallback_node=node), hy2_node=hy2_node)
    except ValueError as exc: return {**base, "ok": False, "status": "error", "error": str(exc), "diffs": [], "diff_count": 0}, None
    diffs = diff_configs(live_cfg, desired, redact=True)
    return {**base, "ok": True, "status": "in_sync" if not diffs else "drifted", "diffs": diffs, "diff_count": len(diffs), "actual_sha256": canonical_sha256(live_cfg), "desired_sha256": canonical_sha256(desired)}, desired


def inspect_node_drift(node: Dict[str, Any], *, hy2_node: Optional[Dict[str, Any]] = None, runner=None, cfg_path: Optional[str] = None, remote_cfg_mod: Any = None) -> Dict[str, Any]:
    return _inspect_node_drift_internal(node, hy2_node=hy2_node, runner=runner, cfg_path=cfg_path, remote_cfg_mod=remote_cfg_mod)[0]


def reconcile_node(node: Dict[str, Any], *, hy2_node: Optional[Dict[str, Any]] = None, apply: bool = False, runner=None, verifier=None, cfg_path: Optional[str] = None, bin_path: Optional[str] = None, master_secret: Optional[bytes | str] = None, remote_cfg_mod: Any = None) -> Dict[str, Any]:
    rc, verifier = remote_cfg_mod or _remote_cfg, verifier or verify_mod.run
    report, desired = _inspect_node_drift_internal(node, hy2_node=hy2_node, runner=runner, cfg_path=cfg_path, remote_cfg_mod=rc)
    if not report.get("ok") or report.get("status") != "drifted": return {**report, "changed": False, "applied": False}
    if not apply: return {**report, "changed": False, "applied": False, "dry_run": True}
    hy2_ib = next((ib for ib in (desired or {}).get("inbounds", []) if ib.get("type") == "hysteria2"), None)
    hy2_in = {"sni": (hy2_ib.get("tls") or {}).get("server_name") or "www.apple.com", "port": int(hy2_ib.get("listen_port") or 443)} if hy2_ib else None
    applied, apply_err = rc.apply_config(node, desired, runner=runner, cfg_path=cfg_path, bin_path=bin_path, ensure_hy2_cert=hy2_in, master_secret=master_secret)
    if not applied: return {**report, "ok": False, "status": "error", "error": apply_err, "changed": False, "applied": False}
    vr = verifier(node) or {"health": "proxy", "detail": "探测无响应"}
    if vr.get("health") != "ok":
        rb = rc.rollback_config(node, runner=runner, cfg_path=cfg_path, bin_path=bin_path, master_secret=master_secret)
        return {**report, "ok": False, "status": "rolled_back", "changed": False, "applied": False, "rolled_back": rb, "verify": vr, "error": "状态收敛后代理出网探测未通过（%s），%s" % (vr.get("detail") or vr.get("health"), "已自动回滚原配置" if rb else "自动回滚未确认成功，请人工检查")}
    return {**report, "ok": True, "status": "converged", "changed": True, "applied": True, "verify": vr}


def _find_partner(nodes: List[Dict[str, Any]], ref: Dict[str, Any], *, want_hy2: bool) -> Optional[Dict[str, Any]]:
    match_t = lambda n: (n.get("type") == "hysteria2") is want_hy2
    if gid := ref.get("group_id"):
        if hit := next((n for n in nodes if n is not ref and n.get("group_id") == gid and match_t(n)), None): return hit
    host, name = ref.get("host"), ref.get("name") or ""
    target_name = (name + "-HY2") if want_hy2 else (name[:-4] if name.endswith("-HY2") else "")
    return next((n for n in nodes if n is not ref and match_t(n) and ((target_name and n.get("name") == target_name) or (host and n.get("host") == host))), None)


def inspect_cluster_drift(nodes: List[Dict[str, Any]], *, target_name: Optional[str] = None, runner=None, remote_cfg_mod: Any = None) -> Dict[str, Any]:
    node_list, results, seen = list(nodes or []), [], set()
    for n in node_list:
        if target_name and n.get("name") != target_name: continue
        if n.get("type") == "hysteria2":
            if (primary := _find_partner(node_list, n, want_hy2=False)) is not None:
                if not target_name: continue
                tp, ch = primary, n
            else: tp, ch = n, None
        else: tp, ch = n, _find_partner(node_list, n, want_hy2=True)
        if id(tp) in seen: continue
        seen.add(id(tp))
        results.append(inspect_node_drift(tp, hy2_node=ch, runner=runner, remote_cfg_mod=remote_cfg_mod))
    return {"ok": True, **{f"{k}_count": sum(1 for r in results if r.get("status") == k) for k in ("in_sync", "drifted", "unmanaged", "error")}, "results": results}
