"""声明式状态收敛引擎与节点可控边界单一真理源。"""
from __future__ import annotations

from collections import OrderedDict
import hashlib
import json
import marshal
from typing import Any, Dict, List, Optional, Tuple

from . import provenance as prov_mod
from . import quota_guard, remote_config as _remote_cfg, templates, verify as verify_mod

_SENSITIVE_KEYS = frozenset({"private_key", "public_key", "password", "obfs_password", "uuid", "short_id"})
_SHA_CACHE: "OrderedDict[bytes, str]" = OrderedDict()
_DIFF_CACHE: "OrderedDict[bytes, Tuple[str, ...]]" = OrderedDict()
_CACHE_MAX = 128


def _cap(mode: str, reason: str, controllable: bool = False, quota: bool = False) -> Dict[str, Any]:
    return {"mode": mode, "controllable": controllable, "can_reconcile": controllable, "can_mutate_remote": controllable, "can_auto_repair": controllable, "can_quota_stop": quota, "reason": reason}


def node_capability(node: Any) -> Dict[str, Any]:
    if not isinstance(node, dict):
        return _cap("invalid", "节点数据无效")
    src = node.get("source")
    if src == "external":
        return _cap("external", "外部节点无 SSH 控制权限，仅支持订阅分发与连通探测")
    if src == "reverse_join":
        return _cap("reverse_join", "免密反向接入节点仅支持订阅分发与连通探测，请在目标机本机运维")
    if prov_mod.is_windows(node):
        return _cap("windows_frozen", "Windows 受控分支已冻结，仅支持观测与人工运维")
    if node.get("cleanup_pending"):
        return _cap("cleanup_pending", "节点待人工清理，已禁止远端变更")
    return _cap("managed", "", controllable=True, quota=quota_guard.supports_quota_control(node))


def canonical_sha256(cfg: Dict[str, Any]) -> str:
    try:
        mk = marshal.dumps(cfg)
        hit = _SHA_CACHE.get(mk)
        if hit is not None:
            _SHA_CACHE.move_to_end(mk)
            return hit
    except ValueError:
        mk = None
    digest = hashlib.sha256(json.dumps(cfg, sort_keys=True, ensure_ascii=False, separators=(",", ":")).encode("utf-8")).hexdigest()
    if mk is not None:
        _SHA_CACHE[mk] = digest
        if len(_SHA_CACHE) > _CACHE_MAX:
            _SHA_CACHE.popitem(last=False)
    return digest


def build_desired_config(node: Dict[str, Any], live_params: Dict[str, Any], *, hy2_node: Optional[Dict[str, Any]] = None) -> Dict[str, Any]:
    pk = live_params.get("private_key") or ""
    if not pk:
        raise ValueError("现网配置缺少入站 Reality private_key，无法推导期望配置")
    port = int(node.get("port") or live_params.get("port") or 443)
    uid = node.get("uuid") or live_params.get("uuid") or ""
    sni = node.get("sni") or live_params.get("sni") or "www.apple.com"
    sid = str(node.get("sid") or live_params.get("sid") or "")
    landing = node.get("landing")
    if node.get("role") == "relay" and isinstance(landing, dict) and landing.get("host"):
        norm = lambda r: {**r, "sni": r.get("sni") or r.get("host") or "www.apple.com", "port": r.get("port", 443)}
        fb = node.get("fallback_landing")
        return templates.relay_config(port=port, uuid=uid, sni=sni, private_key=pk, sid=sid, landing=norm(landing), fallback_landing=norm(fb) if isinstance(fb, dict) and fb.get("host") else None)
    live_hy2 = live_params.get("hy2") if isinstance(live_params.get("hy2"), dict) else None
    desired_hy2 = None
    if hy2_node is not None:
        if hy2_node.get("enabled", True) is not False and node.get("hy2_enabled", True) is not False:
            pw, obfs = hy2_node.get("password") or (live_hy2 or {}).get("password") or "", hy2_node.get("obfs_password") or (live_hy2 or {}).get("obfs_password") or ""
            if pw and obfs:
                desired_hy2 = {"port": int(hy2_node.get("port") or (live_hy2 or {}).get("port") or port), "password": pw, "obfs_password": obfs, "sni": hy2_node.get("sni") or (live_hy2 or {}).get("sni") or "www.apple.com"}
    elif node.get("hy2_enabled") is True and live_hy2:
        desired_hy2 = dict(live_hy2)
    raw_isp = node.get("isp")
    desired_isp = dict(raw_isp) if isinstance(raw_isp, dict) and raw_isp.get("server") and raw_isp.get("server_port") else None
    wc = (node.get("warp") or live_params.get("warp")) if node.get("warp_enabled") is True else None
    desired_warp = wc if isinstance(wc, dict) and (wc.get("private_key") or wc.get("type") == "socks") else None
    return templates.exit_config(port=port, uuid=uid, sni=sni, private_key=pk, sid=sid, hy2=desired_hy2, isp=desired_isp, warp=desired_warp)


def _is_sensitive_path(path: str) -> bool:
    return bool(path) and any(seg in _SENSITIVE_KEYS for seg in path.replace("[", ".").split("."))


def _diff_walk(actual: Any, desired: Any, path: str, redact: bool, diffs: List[str]) -> None:
    if actual is desired:
        return
    ta, td = type(actual), type(desired)
    if ta is not td and not ((ta is int or ta is float) and (td is int or td is float)):
        diffs.append("%s: 类型不同 %s vs %s" % (path or "根", ta.__name__, td.__name__))
        return
    if ta is dict:
        keys = sorted(actual) if actual.keys() == desired.keys() else sorted(actual.keys() | desired.keys())
        for k in keys:
            sub = f"{path}.{k}" if path else k
            if k not in actual:
                diffs.append(f"{sub}: 现网缺失")
            elif k not in desired:
                diffs.append(f"{sub}: 期望未声明")
            else:
                _diff_walk(actual[k], desired[k], sub, redact, diffs)
        return
    if ta is list:
        la, ld = len(actual), len(desired)
        if la != ld:
            diffs.append("%s: 元素数不同 现网 %d vs 期望 %d" % (path or "根", la, ld))
        for i in range(la if la < ld else ld):
            _diff_walk(actual[i], desired[i], f"{path}[{i}]", redact, diffs)
        return
    if actual != desired:
        diffs.append("%s: [REDACTED] 不一致" % (path or "根") if (redact and _is_sensitive_path(path)) else "%s: 现网 %r vs 期望 %r" % (path or "根", actual, desired))


def diff_configs(actual: Any, desired: Any, path: str = "", *, redact: bool = True) -> List[str]:
    try:
        mk = marshal.dumps((actual, desired, path, redact))
        hit = _DIFF_CACHE.get(mk)
        if hit is not None:
            _DIFF_CACHE.move_to_end(mk)
            return list(hit)
    except ValueError:
        mk = None
    diffs: List[str] = []
    _diff_walk(actual, desired, path, redact, diffs)
    if mk is not None:
        _DIFF_CACHE[mk] = tuple(diffs)
        if len(_DIFF_CACHE) > _CACHE_MAX:
            _DIFF_CACHE.popitem(last=False)
    return diffs


def _inspect_node_drift_internal(node: Dict[str, Any], *, hy2_node: Optional[Dict[str, Any]] = None, runner=None, cfg_path: Optional[str] = None, remote_cfg_mod: Any = None) -> Tuple[Dict[str, Any], Optional[Dict[str, Any]]]:
    rc, cap = remote_cfg_mod or _remote_cfg, node_capability(node)
    base = {"name": (node or {}).get("name") or "", "host": (node or {}).get("host") or "", "capability": cap}
    if not cap["controllable"]:
        return {**base, "ok": True, "status": "unmanaged", "diffs": [], "diff_count": 0, "reason": cap["reason"]}, None
    ok_read, err_read, live_cfg = rc.read_live_config(node, runner=runner, cfg_path=cfg_path)
    if not ok_read:
        return {**base, "ok": False, "status": "error", "error": err_read, "diffs": [], "diff_count": 0}, None
    try:
        desired = build_desired_config(node, rc.extract_live_params(live_cfg, fallback_node=node), hy2_node=hy2_node)
    except ValueError as exc:
        return {**base, "ok": False, "status": "error", "error": str(exc), "diffs": [], "diff_count": 0}, None
    diffs = diff_configs(live_cfg, desired, redact=True)
    return {**base, "ok": True, "status": "in_sync" if not diffs else "drifted", "diffs": diffs, "diff_count": len(diffs), "actual_sha256": canonical_sha256(live_cfg), "desired_sha256": canonical_sha256(desired)}, desired


def inspect_node_drift(node: Dict[str, Any], *, hy2_node: Optional[Dict[str, Any]] = None, runner=None, cfg_path: Optional[str] = None, remote_cfg_mod: Any = None) -> Dict[str, Any]:
    return _inspect_node_drift_internal(node, hy2_node=hy2_node, runner=runner, cfg_path=cfg_path, remote_cfg_mod=remote_cfg_mod)[0]


def reconcile_node(node: Dict[str, Any], *, hy2_node: Optional[Dict[str, Any]] = None, apply: bool = False, runner=None, verifier=None, cfg_path: Optional[str] = None, bin_path: Optional[str] = None, master_secret: Optional[bytes | str] = None, remote_cfg_mod: Any = None) -> Dict[str, Any]:
    rc, verifier = remote_cfg_mod or _remote_cfg, verifier or verify_mod.run
    report, desired = _inspect_node_drift_internal(node, hy2_node=hy2_node, runner=runner, cfg_path=cfg_path, remote_cfg_mod=rc)
    if not report.get("ok") or report.get("status") != "drifted":
        return {**report, "changed": False, "applied": False}
    if not apply:
        return {**report, "changed": False, "applied": False, "dry_run": True}
    hy2_ib = next((ib for ib in (desired or {}).get("inbounds", []) if ib.get("type") == "hysteria2"), None)
    hy2_in = {"sni": (hy2_ib.get("tls") or {}).get("server_name") or "www.apple.com", "port": int(hy2_ib.get("listen_port") or 443)} if hy2_ib else None
    applied, apply_err = rc.apply_config(node, desired, runner=runner, cfg_path=cfg_path, bin_path=bin_path, ensure_hy2_cert=hy2_in, master_secret=master_secret)
    if not applied:
        return {**report, "ok": False, "status": "error", "error": apply_err, "changed": False, "applied": False}
    vr = verifier(node) or {"health": "proxy", "detail": "探测无响应"}
    if vr.get("health") != "ok":
        rb = rc.rollback_config(node, runner=runner, cfg_path=cfg_path, bin_path=bin_path, master_secret=master_secret)
        return {**report, "ok": False, "status": "rolled_back", "changed": False, "applied": False, "rolled_back": rb, "verify": vr, "error": "状态收敛后代理出网探测未通过（%s），%s" % (vr.get("detail") or vr.get("health"), "已自动回滚原配置" if rb else "自动回滚未确认成功，请人工检查")}
    return {**report, "ok": True, "status": "converged", "changed": True, "applied": True, "verify": vr}


def _find_companion_hy2(nodes: List[Dict[str, Any]], primary: Dict[str, Any]) -> Optional[Dict[str, Any]]:
    gid = primary.get("group_id")
    if gid:
        return next((n for n in nodes if n is not primary and n.get("group_id") == gid and n.get("type") == "hysteria2"), None)
    host, comp = primary.get("host"), (primary.get("name") or "") + "-HY2"
    return next((n for n in nodes if n is not primary and n.get("type") == "hysteria2" and (n.get("name") == comp or (host and n.get("host") == host))), None)


def _find_primary_for_hy2(nodes: List[Dict[str, Any]], hy2_node: Dict[str, Any]) -> Optional[Dict[str, Any]]:
    gid = hy2_node.get("group_id")
    if gid:
        hit = next((n for n in nodes if n is not hy2_node and n.get("group_id") == gid and n.get("type") != "hysteria2"), None)
        if hit:
            return hit
    host, name = hy2_node.get("host"), hy2_node.get("name") or ""
    base = name[:-4] if name.endswith("-HY2") else ""
    return next((n for n in nodes if n is not hy2_node and n.get("type") != "hysteria2" and ((base and n.get("name") == base) or (host and n.get("host") == host))), None)


def inspect_cluster_drift(nodes: List[Dict[str, Any]], *, target_name: Optional[str] = None, runner=None, remote_cfg_mod: Any = None) -> Dict[str, Any]:
    node_list, results, seen = list(nodes or []), [], set()
    for n in node_list:
        if target_name and n.get("name") != target_name:
            continue
        if n.get("type") == "hysteria2":
            primary = _find_primary_for_hy2(node_list, n)
            if primary is not None:
                if not target_name:
                    continue
                tp, ch = primary, n
            else:
                tp, ch = n, None
        else:
            tp, ch = n, _find_companion_hy2(node_list, n)
        if id(tp) in seen:
            continue
        seen.add(id(tp))
        results.append(inspect_node_drift(tp, hy2_node=ch, runner=runner, remote_cfg_mod=remote_cfg_mod))
    return {"ok": True, **{f"{k}_count": sum(1 for r in results if r.get("status") == k) for k in ("in_sync", "drifted", "unmanaged", "error")}, "results": results}
