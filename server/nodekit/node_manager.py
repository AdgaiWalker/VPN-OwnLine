"""节点控制面统一深模块 (Node Control Plane Deep Module)."""
from __future__ import annotations

import ipaddress
import re
import threading
import uuid
from copy import deepcopy
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Protocol, Union

from .store import AtomicJsonStore

_PROXY_HOSTNAME_RE = re.compile(r"^[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$")


def _is_valid_proxy_server(host: str) -> bool:
    s = str(host or "").strip()
    if not s or len(s) > 253 or any(ch.isspace() or ord(ch) < 32 or ord(ch) == 127 for ch in s) or any(t in s for t in ("://", "/", "@", "\\")):
        return False
    bare = s[1:-1] if s.startswith("[") and s.endswith("]") else s
    try:
        ipaddress.ip_address(bare)
        return True
    except ValueError:
        return bool(_PROXY_HOSTNAME_RE.fullmatch(s))


class NodeManagerError(Exception):
    def __init__(self, message: str, status_code: int = 400, data: Optional[Dict[str, Any]] = None):
        super().__init__(message)
        self.message, self.status_code, self.data = message, status_code, data or {}


class NodeNotFoundError(NodeManagerError):
    def __init__(self, message: str = "没找到这个节点"): super().__init__(message, 404)


class CleanupPendingError(NodeManagerError):
    def __init__(self, message: str = "请先移出订阅并完成服务器人工清理"): super().__init__(message, 400)


class NodeValidationError(NodeManagerError):
    def __init__(self, message: str, status_code: int = 400): super().__init__(message, status_code)


class NodeConflictError(NodeManagerError):
    def __init__(self, message: str): super().__init__(message, 409)


class RemoteSyncError(NodeManagerError):
    def __init__(self, message: str, rolled_back: bool = False, verify: Optional[Dict[str, Any]] = None):
        super().__init__(message, 502, {"rolled_back": rolled_back, "verify": verify})


class NodeStore(Protocol):
    def load(self) -> List[Dict[str, Any]]: ...
    def dump(self, nodes: List[Dict[str, Any]]) -> None: ...
    def update(self, mutator: Callable[[List[Dict[str, Any]]], List[Dict[str, Any]]]) -> List[Dict[str, Any]]: ...


class FileNodeStore:
    def __init__(self, path: Union[str, Path, Callable[[], Union[str, Path]]] = "/opt/web-data/nodes.json"): self._path_source = path
    @property
    def path(self) -> Path: return Path(self._path_source() if callable(self._path_source) else self._path_source)
    def load(self) -> List[Dict[str, Any]]: return list(AtomicJsonStore.load(self.path, default=[]) or [])
    def dump(self, nodes: List[Dict[str, Any]]) -> None: AtomicJsonStore.dump(self.path, nodes)
    def update(self, mutator: Callable[[List[Dict[str, Any]]], List[Dict[str, Any]]]) -> List[Dict[str, Any]]: return list(AtomicJsonStore.update(self.path, mutator, default=[]) or [])


class InMemoryNodeStore:
    def __init__(self, initial_nodes: Optional[List[Dict[str, Any]]] = None):
        self._lock, self._nodes = threading.Lock(), deepcopy(initial_nodes or [])
    def load(self) -> List[Dict[str, Any]]:
        with self._lock: return deepcopy(self._nodes)
    def dump(self, nodes: List[Dict[str, Any]]) -> None:
        with self._lock: self._nodes = deepcopy(nodes)
    def update(self, mutator: Callable[[List[Dict[str, Any]]], List[Dict[str, Any]]]) -> List[Dict[str, Any]]:
        with self._lock:
            self._nodes = deepcopy(mutator(deepcopy(self._nodes)))
            return deepcopy(self._nodes)


class NodeManager:
    def __init__(self, store: Optional[NodeStore] = None, remote_cfg_mod: Any = None, links_mod: Any = None,
                 logger: Any = None, open_firewall_fn: Optional[Callable[[str, int, str], Any]] = None, on_change: Optional[Callable[[], Any]] = None):
        self.store: NodeStore = store if store is not None else FileNodeStore()
        self.remote_cfg, self.links, self.logger, self.open_firewall, self.on_change = remote_cfg_mod, links_mod, logger, open_firewall_fn, on_change
        self._mutation_lock = threading.RLock()

    def _log(self, level: str, tag: str, msg: str) -> None:
        if self.logger and hasattr(self.logger, "log"):
            try: self.logger.log(level, tag, msg)
            except Exception: pass

    def _trigger_on_change(self) -> None:
        if self.on_change and callable(self.on_change):
            try: self.on_change()
            except Exception as e: self._log("ERROR", "SUB", f"变更后自动触发渲染异常: {e}")

    def list_nodes(self, filter_fn: Optional[Callable[[Dict[str, Any]], bool]] = None) -> List[Dict[str, Any]]:
        nodes = self.store.load()
        return [n for n in nodes if filter_fn(n)] if filter_fn else nodes

    def get_node(self, name: str) -> Optional[Dict[str, Any]]:
        return next((n for n in self.store.load() if n.get("name") == name), None) if name else None

    @staticmethod
    def _group(nodes, target):
        gid = target.get("group_id")
        if gid:
            return [n for n in nodes if n.get("group_id") == gid]
        name, is_hy2 = target.get("name") or "", target.get("type") == "hysteria2"
        comp = name[:-4] if is_hy2 and name.endswith("-HY2") else name + "-HY2"
        return [n for n in nodes if n is target or (n.get("name") == comp and n.get("host") == target.get("host") and bool(n.get("type") == "hysteria2") != is_hy2)]

    @classmethod
    def _ensure_group(cls, nodes, target):
        group = cls._group(nodes, target)
        gid = target.get("group_id") or next((n["group_id"] for n in group if n.get("group_id")), None) or uuid.uuid4().hex
        for n in group:
            n["group_id"] = gid
        return group

    @classmethod
    def _rename_plan(cls, nodes, target, newname):
        if not newname or newname == target.get("name"):
            return {}
        names = {target["name"]: newname}
        if target.get("type") != "hysteria2" and any(n.get("name") == target["name"] + "-HY2" for n in cls._group(nodes, target)):
            names[target["name"] + "-HY2"] = newname + "-HY2"
        if any(n.get("name") not in names and n.get("name") in names.values() for n in nodes):
            raise NodeConflictError("节点名称已存在")
        return names

    @staticmethod
    def _rename_references(nodes, names):
        for n in nodes:
            pol = n.get("landing_policy")
            refs = [n.get("landing"), n.get("fallback_landing")] + ([pol.get("primary"), pol.get("fallback")] if isinstance(pol, dict) else [])
            for ref in refs:
                if isinstance(ref, dict) and ref.get("name") in names:
                    ref["name"] = names[ref["name"]]

    def add_node(self, node: Dict[str, Any]) -> Dict[str, Any]:
        if not isinstance(node, dict):
            raise NodeValidationError("节点数据格式不正确")
        host = (node.get("host") or "").strip()
        if not host:
            raise NodeValidationError("缺少节点主机地址")
        name = (node.get("name") or "").strip() or f"节点-{host}"
        node["name"] = name
        try:
            port = int(node.get("port") or 443)
            if not (1 <= port <= 65535): raise ValueError()
            node["port"] = port
        except Exception:
            raise NodeValidationError("端口必须是 1-65535")
        node.setdefault("health", "ok")
        if node.get("role") != "relay" and node.get("type") != "hysteria2" and (node.get("exit_country") or node.get("country") or "").upper() != "CN":
            node.setdefault("warp_enabled", True); node.setdefault("hy2_enabled", True)
        elif node.get("type") == "hysteria2":
            node.setdefault("enabled", True)

        def _mut(ns):
            ex = next((n for n in ns if n.get("name") == name), None)
            if ex and ex.get("group_id"): node["group_id"] = ex["group_id"]
            upd = [x for x in ns if x.get("name") != name] + [node]
            self._ensure_group(upd, node)
            return upd

        self.store.update(_mut); self._trigger_on_change(); self._log("INFO", "NODE", f"成功纳管节点: {name} ({host})")
        return {"ok": True, "node": node}

    def remove_node(self, name: str, cleanup_confirmed: bool = False) -> Dict[str, Any]:
        name = (name or "").strip()
        if not name: raise NodeNotFoundError("缺少节点名称")

        def _remove(ns):
            target = next((n for n in ns if n.get("name") == name), None)
            if target is None: raise NodeNotFoundError("没找到这个节点")
            group = self._ensure_group(ns, target)
            if cleanup_confirmed is True:
                if not all(n.get("cleanup_pending") for n in group): raise CleanupPendingError("请先移出订阅并完成服务器人工清理")
                return [n for n in ns if n not in group]
            for n in group:
                n["enabled"], n["cleanup_pending"] = False, True; n.pop("quota_control_managed", None)
            return ns

        self.store.update(_remove); self._trigger_on_change()
        if cleanup_confirmed is True:
            self._log("WARN", "NODE", f"用户确认已人工清理，移除节点记录: {name}")
            return {"ok": True, "cleanup_pending": False, "confirmed_by_user": True, "message": "已按你的确认移除记录；服务器清理结果未由系统验证"}
        self._log("WARN", "NODE", f"节点已移出订阅，待用户人工清理: {name}")
        return {"ok": True, "cleanup_pending": True, "stopped": None, "message": "已移出订阅；服务器未作改动，请人工清理后确认"}

    def _parse_isp_body(self, raw_isp: Any) -> Optional[Dict[str, Any]]:
        if raw_isp in (None, ""): return None
        if isinstance(raw_isp, str):
            if not self.links: raise NodeValidationError("缺少 links 模块支持")
            try: return self.links.parse_isp_proxy(raw_isp)
            except Exception as e: raise NodeValidationError(str(e))
        if isinstance(raw_isp, dict):
            srv = str(raw_isp.get("server") or "").strip()
            if not srv or not raw_isp.get("server_port"): raise NodeValidationError("ISP 代理缺少服务器地址或端口")
            if not _is_valid_proxy_server(srv): raise NodeValidationError("ISP 代理服务器地址格式无效，请输入合法的 IP 地址或域名")
            try:
                pnum = int(raw_isp["server_port"])
                if not (1 <= pnum <= 65535): raise ValueError()
            except Exception: raise NodeValidationError("端口号无效")
            return {"type": raw_isp.get("type", "socks"), "server": srv, "server_port": pnum, **{k: str(raw_isp[k]) for k in ("username", "password") if raw_isp.get(k)}}
        raise NodeValidationError("ISP 代理参数格式不正确")

    def edit_node(self, name: str, body: Dict[str, Any]) -> Dict[str, Any]:
        name, nodes = (name or "").strip(), self.store.load()
        target = next((n for n in nodes if n.get("name") == name), None)
        if not target: raise NodeNotFoundError("没找到这个节点")
        if target.get("cleanup_pending") and body.get("enabled") is True: raise NodeConflictError("节点待人工清理，不能重新启用")
        newname = (body.get("newname") or "").strip()
        self._rename_plan(nodes, target, newname)
        newkey, port_raw, new_port = bool(body.get("newkey")), body.get("port"), None
        if port_raw not in (None, ""):
            try:
                new_port = int(port_raw)
                if not (1 <= new_port <= 65535): raise ValueError()
            except Exception: raise NodeValidationError("端口必须是 1-65535")
        if newkey or (new_port is not None and new_port != target.get("port")):
            raise NodeConflictError("无法确认服务独占，暂不能修改服务器端口或密钥；请人工检查")
        isp_changed = "isp" in body
        parsed_isp = self._parse_isp_body(body["isp"]) if isp_changed else None
        isp_res = None
        if isp_changed:
            if not self.remote_cfg: raise NodeValidationError("缺少 remote_config 模块支持")
            isp_res = self.remote_cfg.sync_isp(target, parsed_isp)
            if not isp_res.get("ok"):
                self._log("WARN", "NODE", f"节点 [{name}] 静态住宅代理同步失败: {isp_res.get('error')}")
                raise RemoteSyncError(isp_res.get("error") or "远端静态住宅出口同步失败", isp_res.get("rolled_back", False), isp_res.get("verify"))

        def _apply(ns):
            cur = next((n for n in ns if n.get("name") == name), None)
            if cur is None: raise NodeNotFoundError("没找到这个节点")
            if body.get("enabled") is True and any(n.get("cleanup_pending") for n in self._group(ns, cur)): raise NodeConflictError("节点待人工清理，不能重新启用")
            rename, group = self._rename_plan(ns, cur, newname), self._ensure_group(ns, cur)
            for n in ns:
                if n is cur:
                    if isinstance(body.get("landing_policy"), dict): n["landing_policy"] = dict(body["landing_policy"])
                    if isp_changed:
                        n.pop("isp", None) if parsed_isp is None else n.__setitem__("isp", dict(parsed_isp))
                        if isp_res:
                            n.update({"health": "ok", **{k: isp_res[k] for k in ("exit_ip", "exit_country", "health_detail") if isp_res.get(k)}})
                if n in group:
                    if "enabled" in body:
                        n["enabled"] = bool(body["enabled"])
                        if n.get("type") == "hysteria2" and body["enabled"]:
                            n["enabled"] = next((x for x in group if x.get("type") != "hysteria2"), {}).get("hy2_enabled", True) is not False
                    if "expire_at" in body: n["expire_at"] = body["expire_at"]
                    if isinstance(body.get("lifecycle"), dict): n["lifecycle"] = dict(body["lifecycle"])
                    if "state" in body: n["lifecycle"] = {**(n.get("lifecycle") or {}), "state": body["state"]}
                if n.get("name") in rename: n["name"] = rename[n["name"]]
            self._rename_references(ns, rename)
            return ns

        self.store.update(_apply); self._trigger_on_change()
        self._log("INFO", "NODE", f"编辑节点 {name}: 新名称={newname or '未改'}, 端口={new_port or '未改'}, 更换密钥={'是' if newkey else '否'}")
        return {"ok": True, "target_name": newname or name}

    def _find_fallback_exit(self, nodes, target_exit, relay_node, fallback_host=None):
        if fallback_host:
            hit = next((n for n in nodes if (n.get("host") == fallback_host or n.get("name") == fallback_host) and n.get("type") != "hysteria2"), None)
            if hit: return hit
        return next((n for n in nodes if n.get("type") != "hysteria2" and n.get("role") not in ("relay", "standalone")
                     and (n.get("exit_country") or "").upper() != "CN" and n.get("host") not in (target_exit.get("host"), relay_node.get("host"))), None)

    def _relay_sync(self, relay_node, target_exit, fallback_exit, mode: str, target_host: str):
        if not self.remote_cfg: raise NodeValidationError("缺少 remote_config 模块支持")
        res = (self.remote_cfg.switch_relay if mode == "switch" else self.remote_cfg.bind_relay)(relay_node, target_exit, fallback_exit_node=fallback_exit)
        if not res.get("ok"):
            lbl = "中转切流" if mode == "switch" else "中转手动绑定"
            self._log("WARN", "RELAY", f"{lbl}失败 [{relay_node.get('name')} ➔ {target_host}]: {res.get('error')}")
            raise RemoteSyncError(res.get("error") or f"远端{lbl}失败", res.get("rolled_back", False), res.get("verify"))
        rname = relay_node.get("name")
        self.store.update(lambda ns: [n.update(role="relay", landing=res["landing"], landing_policy=res["landing_policy"], health="ok", exit_ip=res["exit_ip"], exit_country=res["exit_country"], health_detail=res["health_detail"]) or n if n.get("name") == rname else n for n in ns])
        self._trigger_on_change()
        return res

    def switch_relay(self, name: str, target_host: str) -> Dict[str, Any]:
        target_host = (target_host or "").strip()
        if not target_host: raise NodeValidationError("缺少 target 目标主机地址")
        nodes = self.store.load()
        relay = next((n for n in nodes if (n.get("name") == name if name else n.get("role") == "relay") and n.get("type") != "hysteria2"), None)
        if not relay: raise NodeNotFoundError("未找到可切换的中转入口节点")
        texit = next((n for n in nodes if (n.get("host") == target_host or n.get("ip") == target_host) and n.get("type") != "hysteria2"), None)
        if not texit: raise NodeNotFoundError("未找到匹配的目标海外出口服务器")
        res = self._relay_sync(relay, texit, self._find_fallback_exit(nodes, texit, relay), "switch", target_host)
        self._log("INFO", "RELAY", f"管理员完成真实中转切流: 节点 [{relay.get('name')}] ➔ 目标 [{texit.get('name') or target_host}]")
        return {"ok": True, "node": relay.get("name"), "active_target": res["landing"]["host"], "verify": res.get("verify")}

    def bind_relay(self, name: str, target_host: str, fallback_host: Optional[str] = None) -> Dict[str, Any]:
        name, target_host, fallback_host = (name or "").strip(), (target_host or "").strip(), (fallback_host or "").strip() or None
        if not name or not target_host: raise NodeValidationError("缺少节点名称 (name) 或落地目标 (target)")
        nodes = self.store.load()
        relay = next((n for n in nodes if n.get("name") == name and n.get("type") != "hysteria2"), None)
        if not relay: raise NodeNotFoundError("未找到指定的中转入口服务器")
        texit = next((n for n in nodes if (n.get("host") == target_host or n.get("ip") == target_host) and n.get("type") != "hysteria2"), None)
        if not texit: raise NodeNotFoundError("未找到匹配的目标海外出口服务器")
        res = self._relay_sync(relay, texit, self._find_fallback_exit(nodes, texit, relay, fallback_host), "bind", target_host)
        self._log("INFO", "RELAY", f"建立中转加速专线并完成真实出网验真: 节点 [{name}] ➔ 落地 [{texit.get('name')}]")
        return {"ok": True, "message": "已成功建立中转加速专线并通过真实出网验证", "verify": res.get("verify")}

    def unbind_relay(self, name: str) -> Dict[str, Any]:
        name = (name or "").strip()
        if not name: raise NodeValidationError("缺少节点名称 (name)")
        relay = next((n for n in self.store.load() if n.get("name") == name and n.get("type") != "hysteria2"), None)
        if not relay: raise NodeNotFoundError("未找到指定的中转入口服务器")
        if not self.remote_cfg: raise NodeValidationError("缺少 remote_config 模块支持")
        res = self.remote_cfg.unbind_relay(relay)
        if not res.get("ok"):
            self._log("WARN", "RELAY", f"中转解除绑定失败 [{name}]: {res.get('error')}")
            raise RemoteSyncError(res.get("error") or "远端中转解绑失败", res.get("rolled_back", False), res.get("verify"))

        def _apply(ns):
            for n in ns:
                if n.get("name") == name:
                    n["role"] = "standalone"
                    for k in ("landing", "landing_policy", "exit_ip", "exit_country"): n.pop(k, None)
                    n.update(health=res.get("health", "unknown"), health_detail=res.get("health_detail", "国内独立服务器（未绑定中转，不进订阅）"))
            return ns

        self.store.update(_apply); self._trigger_on_change(); self._log("INFO", "RELAY", f"解除中转加速并已同步远端配置: 节点 [{name}] 恢复为独立服务器")
        return {"ok": True, "message": "已解除中转关系，远端配置已还原为独立服务器"}

    def auto_pair_relay(self) -> Dict[str, Any]:
        with self._mutation_lock:
            nodes = self.store.load()
            dom = [n for n in nodes if n.get("type") != "hysteria2" and (n.get("role") in ("relay", "standalone") or (n.get("country") or "").upper() == "CN") and not (n.get("landing") or {}).get("host") and not n.get("cleanup_pending")]
            exits = [n for n in nodes if n.get("type") != "hysteria2" and n.get("role") not in ("relay", "standalone") and (n.get("exit_country") or n.get("country") or "").upper() != "CN" and not n.get("cleanup_pending")]
            if len(dom) != 1 or not exits: return {"ok": False, "reason": "不满足单国内+海外出口自动配对条件"}
            if not self.remote_cfg: raise NodeValidationError("缺少 remote_config 模块支持")
            return self.bind_relay(dom[0].get("name"), exits[0].get("host"), fallback_host=exits[1].get("host") if len(exits) > 1 else None)

    def toggle_hy2(self, name: str = "", host: str = "", enabled: bool = True) -> Dict[str, Any]:
        with self._mutation_lock:
            name, host = (name or "").strip(), (host or "").strip()
            if not host and not name: raise NodeValidationError("缺少 host 或 name")
            nodes, base = self.store.load(), (name[:-4] if name.endswith("-HY2") else name)
            named = next((n for n in nodes if n.get("name") == name), None)
            ng = self._group(nodes, named) if named else []
            vless = next((n for n in nodes if n.get("type") != "hysteria2" and ((host and (n.get("host") == host or n.get("ip") == host)) or (ng and n in ng) or (not named and base and n.get("name") == base))), None)
            if not vless: raise NodeNotFoundError("未找到对应的海外出口主节点")
            group = self._group(nodes, vless)
            if enabled and any(n.get("cleanup_pending") for n in group): raise NodeConflictError("节点待人工清理，不能重新启用")
            ex_hy2 = next((n for n in group if n.get("type") == "hysteria2"), None)
            hy2_name = (ex_hy2 or {}).get("name") or vless["name"] + "-HY2"
            if enabled and any(n.get("name") == hy2_name and n not in group for n in nodes): raise NodeConflictError("HY2 伴生节点名称已存在")
            if not self.remote_cfg: raise NodeValidationError("缺少 remote_config 模块支持")
            res = self.remote_cfg.toggle_hy2(vless, existing_hy2_node=ex_hy2, enabled=enabled, open_firewall_fn=self.open_firewall)
            if not res.get("ok"):
                self._log("WARN", "NODE", f"切换 HY2 失败 [{vless.get('name')} -> {'开启' if enabled else '关闭'}]: {res.get('error')}")
                raise RemoteSyncError(res.get("error") or "远端切换 HY2 失败", res.get("rolled_back", False), res.get("verify"))
            hy2_rec = res.get("hy2_node")

            def _apply(ns):
                cur = next((n for n in ns if n.get("name") == vless.get("name")), None)
                if cur is None: raise NodeNotFoundError("未找到对应的海外出口主节点")
                cg = self._ensure_group(ns, cur)
                if hy2_rec:
                    hy2_rec["group_id"] = cur["group_id"]
                    if any(n.get("name") == hy2_rec.get("name") and n not in cg for n in ns): raise NodeConflictError("HY2 伴生节点名称已存在")
                out, placed = [], False
                for n in ns:
                    if n.get("type") == "hysteria2" and n in cg:
                        out.append({**hy2_rec, "enabled": cur.get("enabled", True) is not False} if (enabled and hy2_rec) else {**n, "enabled": False}); placed = True
                    elif n.get("name") == vless.get("name"): out.append({**n, "hy2_enabled": enabled})
                    else: out.append(n)
                if enabled and hy2_rec and not placed: out.append({**hy2_rec, "enabled": cur.get("enabled", True) is not False})
                return out

            self.store.update(_apply); self._trigger_on_change()
            st_s = "开启" if enabled else "关闭"
            self._log("INFO", "NODE", f"切换 HY2 极速通道并完成远端同步: {vless.get('name') or vless.get('host')} ➔ {st_s}")
            return {"ok": True, "enabled": enabled, "message": f"HY2 极速通道已{st_s}并通过远端校验", "verify": res.get("verify")}

    def toggle_warp(self, name: str = "", enabled: bool = True) -> Dict[str, Any]:
        with self._mutation_lock:
            name = (name or "").strip()
            if not name: raise NodeValidationError("缺少节点名称 (name)")
            target = next((n for n in self.store.load() if n.get("name") == name), None)
            if not target: raise NodeNotFoundError("未找到指定的节点")
            tw = None
            if self.remote_cfg and hasattr(self.remote_cfg, "toggle_warp"):
                res = self.remote_cfg.toggle_warp(target, enabled=enabled)
                if not res.get("ok"):
                    self._log("WARN", "WARP", f"切换 WARP 失败 [{name} -> {'开启' if enabled else '关闭'}]: {res.get('error')}")
                    raise RemoteSyncError(res.get("error") or "远端切换 WARP 失败", res.get("rolled_back", False), res.get("verify"))
                tw = res.get("warp")

            def _apply(ns):
                for n in ns:
                    if n.get("name") == name:
                        n["warp_enabled"] = bool(enabled)
                        if tw: n["warp"] = tw
                        elif not enabled: n.pop("warp", None)
                return ns

            self.store.update(_apply); self._trigger_on_change()
            st_s = "开启" if enabled else "关闭"
            self._log("INFO", "WARP", f"切换节点 [{name}] WARP 清洁出网: {st_s}")
            return {"ok": True, "name": name, "warp_enabled": bool(enabled), "message": f"节点 [{name}] WARP 清洁出网已{st_s}"}

    def reconcile_node(self, name: str, apply: bool = False) -> Dict[str, Any]:
        with self._mutation_lock:
            name = (name or "").strip()
            if not name: raise NodeValidationError("缺少节点名称 (name)")
            nodes = self.store.load()
            target = next((n for n in nodes if n.get("name") == name), None)
            if not target: raise NodeNotFoundError("没找到这个节点")
            group = self._group(nodes, target)
            primary = next((x for x in group if x.get("type") != "hysteria2"), target) if target.get("type") == "hysteria2" else target
            hy2_node = next((x for x in group if x.get("type") == "hysteria2"), None)
            from . import reconcile as reconcile_mod
            res = reconcile_mod.reconcile_node(primary, hy2_node=hy2_node, apply=apply, remote_cfg_mod=self.remote_cfg)
            if apply and res.get("ok") and res.get("changed"):
                vr = res.get("verify") or {}
                self.store.update(lambda ns: [n.update({"health": "ok", **{d: vr[s] for s, d in (("exit_ip", "exit_ip"), ("exit_country", "exit_country"), ("detail", "health_detail")) if vr.get(s)}}) or n if n.get("name") == primary.get("name") else n for n in ns])
                self._trigger_on_change(); self._log("INFO", "RECONCILE", f"节点 [{primary.get('name')}] 已完成声明式状态收敛")
            return res

    def save_nodes(self, nodes: List[Dict[str, Any]]) -> None:
        self.store.dump(nodes); self._trigger_on_change()

    def update_nodes(self, mutator: Callable[[List[Dict[str, Any]]], List[Dict[str, Any]]]) -> List[Dict[str, Any]]:
        updated = self.store.update(mutator); self._trigger_on_change(); return updated
