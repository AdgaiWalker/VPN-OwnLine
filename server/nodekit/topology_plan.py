"""Declarative topology plan compiler, raw-secret gate, and multi-step orchestrator."""
import copy, re
from typing import Any, Dict, List
from .capabilities import CapabilityContext, CapabilityError, CapabilityRegistry, RemotePanelClient
from .local_vault import VaultError

FORBIDDEN_SECRET_KEYS = frozenset({"password", "passwd", "passphrase", "private_key", "secret_key", "secret_id", "proxy_url", "temp_password", "current", "new", "confirm", "secret"})
_RAW_SECRET_PATTERNS = (
    re.compile(r"-----BEGIN (?:[A-Z0-9]+ )?PRIVATE KEY-----"),
    re.compile(r"[a-zA-Z][a-zA-Z0-9+.-]*://[^\s/@'\"]+:[^\s/@'\"]+@"),
    re.compile(r"^\s*(?:(?:\d{1,3}\.){3}\d{1,3}|[A-Za-z0-9.-]+\.[A-Za-z]{2,}):(\d{1,5}):([^\s:]+):([^\s]+)\s*$"),
)


def assert_plan_has_no_raw_secrets(obj: Any, _path: str = "") -> None:
    if obj is None or isinstance(obj, (bool, int, float)):
        return
    if isinstance(obj, str):
        if any(p.search(obj) for p in _RAW_SECRET_PATTERNS):
            raise CapabilityError("RAW_SECRET_FORBIDDEN", f"检测到明文凭据格式（{_path or 'input'}），禁止在参数或编排计划中直接传入明文，请先使用 ownline.py vault request 获取句柄。", 400)
        return
    if isinstance(obj, dict):
        for k, v in obj.items():
            ks, nxt = str(k), f"{_path}.{k}" if _path else str(k)
            if ks.strip().lower() in FORBIDDEN_SECRET_KEYS and v not in (None, "", False):
                raise CapabilityError("RAW_SECRET_FORBIDDEN", f"禁止在编排计划或命令行参数中传递明文字段 `{nxt}`，请先通过 ownline.py vault request 获取句柄。", 400)
            assert_plan_has_no_raw_secrets(v, nxt)
    elif isinstance(obj, (list, tuple)):
        for i, item in enumerate(obj):
            assert_plan_has_no_raw_secrets(item, f"{_path}[{i}]")


def _inherit_panel(d: Dict[str, Any], h: str, u: str, ins: bool) -> Dict[str, Any]:
    out = dict(d)
    out.setdefault("panel_handle", h)
    out.setdefault("dashboard_url", u)
    out.setdefault("insecure_tls", ins)
    return out


def compile_topology_steps(plan: Dict[str, Any]) -> List[Dict[str, Any]]:
    if not isinstance(plan, dict):
        raise CapabilityError("TOPOLOGY_PLAN_INVALID", "拓扑编排计划必须是 JSON 对象。", 400)
    assert_plan_has_no_raw_secrets(plan)
    panel = plan.get("panel") if isinstance(plan.get("panel"), dict) else {}
    bh, bu, bi = str(panel.get("handle") or plan.get("panel_handle") or "").strip(), str(panel.get("dashboard_url") or plan.get("dashboard_url") or "").strip(), bool(panel.get("insecure_tls", plan.get("insecure_tls", False)))
    steps: List[Dict[str, Any]] = []
    rot = plan.get("rotate_initial_password")
    if rot not in (None, False):
        if not isinstance(rot, dict):
            raise CapabilityError("TOPOLOGY_PLAN_INVALID", "rotate_initial_password 必须是配置对象。", 400)
        steps.append({"capability": "panel-password", "params": {"new_panel_handle": str(rot.get("new_panel_handle") or "").strip(), "current_panel_handle": str(rot.get("current_panel_handle") or bh or "").strip(), "dashboard_url": str(rot.get("dashboard_url") or bu or "").strip(), "insecure_tls": bool(rot.get("insecure_tls", bi))}})
    isp = plan.get("residential_isp")
    if isp not in (None, False):
        if not isinstance(isp, dict):
            raise CapabilityError("TOPOLOGY_PLAN_INVALID", "residential_isp 必须是配置对象。", 400)
        steps.append({"capability": "residential-isp", "params": {"panel_handle": str(isp.get("panel_handle") or bh or "").strip(), "isp_handle": str(isp.get("isp_handle") or "").strip(), "node_name": str(isp.get("node_name") or "").strip(), "unbind": bool(isp.get("unbind", False)), "dashboard_url": str(isp.get("dashboard_url") or bu or "").strip(), "insecure_tls": bool(isp.get("insecure_tls", bi))}})
    relay = plan.get("relay")
    if relay not in (None, False):
        for item in (relay if isinstance(relay, list) else [relay]):
            if not isinstance(item, dict):
                raise CapabilityError("TOPOLOGY_PLAN_INVALID", "relay 项必须是配置对象。", 400)
            steps.append({"capability": "relay-expand", "params": _inherit_panel(item, bh, bu, bi)})
    verify = plan.get("verify")
    if verify is not False:
        if verify not in (None, True) and not isinstance(verify, dict):
            raise CapabilityError("TOPOLOGY_PLAN_INVALID", "verify 必须是布尔值或配置对象。", 400)
        steps.append({"capability": "topology-verify", "params": _inherit_panel(verify if isinstance(verify, dict) else {}, bh, bu, bi)})
    if not steps:
        raise CapabilityError("TOPOLOGY_PLAN_EMPTY", "拓扑编排计划为空，未包含任何可执行步骤。", 400)
    return steps


def execute_topology_plan(plan: Dict[str, Any], *, registry: CapabilityRegistry, vault, session=None, emit_diag=None, dry_run: bool = False, panel_client_factory=RemotePanelClient) -> Dict[str, Any]:
    steps = compile_topology_steps(plan)
    panel = plan.get("panel") if isinstance(plan.get("panel"), dict) else {}
    active_h = str(panel.get("handle") or plan.get("panel_handle") or "").strip() or None
    if not active_h and isinstance(plan.get("rotate_initial_password"), dict):
        active_h = str(plan["rotate_initial_password"].get("current_panel_handle") or "").strip() or None
    if emit_diag:
        emit_diag("topology_plan_started", {"step_count": len(steps), "dry_run": bool(dry_run)})
    completed: List[Dict[str, Any]] = []
    gate_pending = False
    for idx, step in enumerate(steps):
        cap, params = step["capability"], copy.deepcopy(step["params"])
        if cap != "panel-password" and not params.get("panel_handle") and active_h:
            params["panel_handle"] = active_h
        if dry_run and gate_pending and cap != "panel-password":
            params["_initial_gate_pending"] = True
        ctx = CapabilityContext(vault=vault, session=session, emit_diag=emit_diag, dry_run=bool(dry_run), panel_client_factory=panel_client_factory)
        try:
            res = registry.execute(cap, params, ctx=ctx)
            if cap == "panel-password":
                gate_pending = gate_pending or dry_run
                if not dry_run and res.get("active_panel_handle"):
                    active_h = str(res["active_panel_handle"])
            completed.append({"step": idx + 1, "capability": cap, "result": res})
        except (CapabilityError, VaultError) as exc:
            code, msg, status = getattr(exc, "code", "TOPOLOGY_STEP_FAILED"), getattr(exc, "message", str(exc)), getattr(exc, "status", 400)
            if emit_diag:
                emit_diag("topology_plan_failed", {"failed_step": cap, "step": idx + 1, "code": code}, severity="error")
            raise CapabilityError(code, msg, status=status, detail={"failed_step": cap, "step_index": idx + 1, "completed_steps": completed, **(getattr(exc, "detail", None) or {})}) from None
    if emit_diag:
        emit_diag("topology_plan_completed", {"step_count": len(completed), "dry_run": bool(dry_run)})
    return {"ok": True, "dry_run": bool(dry_run), "active_panel_handle": active_h or "", "steps": completed}


_BASE = {"rotate_initial_password": {"new_panel_handle": "<vh_panel_auth>"}, "verify": {"quick": False, "check_subscription": True}}
_ISP = {"residential_isp": {"isp_handle": "<vh_webshare_isp>"}}
_RELAY = {"relay": {"method": "reverse_join", "role": "relay", "name": "国内中继-01"}}
_PRESET_SPECS = (
    ("budget_basic", "极简入门：单台海外节点（Reality + HY2 双通道）", "最低成本（0~99 元/年），默认双协议抗普通丢包，适合个人日常联网。", ["ssh", "panel_auth"], {**_BASE}),
    ("ai_clean_ip", "AI 防封专线：单台海外 + Webshare 静态住宅出口", "为海外节点挂载真实美国家宽 IP（约 +85 元/年），彻底解决 ChatGPT/Claude 机房风控拒访。", ["ssh", "panel_auth", "webshare_isp"], {**_BASE, **_ISP}),
    ("peak_stable", "晚高峰抗丢包：海外落地 + 国内轻量中转专线", "利用国内云机 BGP 骨干网转发至海外出口，消除晚高峰跨国骨干丢包与卡顿。", ["ssh", "panel_auth"], {**_BASE, **_RELAY}),
    ("full_stack", "全配稳定版：国内中转 + 海外落地 + Webshare 静态住宅", "兼顾晚高峰低延迟与纯净住宅出口，适合重度 AI 办公与稳定性优先场景。", ["ssh", "panel_auth", "webshare_isp"], {**_BASE, **_ISP, **_RELAY}),
)
INTENT_PRESETS: Dict[str, Dict[str, Any]] = {k: {"title": t, "rationale": r, "required_vault_slots": s, "apply_plan_template": p} for k, t, r, s, p in _PRESET_SPECS}
_AI_KW = ("chatgpt", "openai", "claude", "ai", "住宅", "家宽", "webshare", "isp", "防封", "解锁")
_RELAY_KW = ("中转", "专线", "晚高峰", "丢包", "卡顿", "稳定", "relay", "peak", "domestic", "latency")
_BUDGET_KW = ("便宜", "入门", "基础", "省钱", "免费", "0元", "budget", "basic", "cheap", "single")


def resolve_intent_preset(intent_text: str) -> Dict[str, Any]:
    raw = str(intent_text or "").strip()
    assert_plan_has_no_raw_secrets(raw, _path="intent")
    low = raw.lower()
    if low in INTENT_PRESETS:
        return {"preset": low, "matched_by": "preset_id"}
    ai, relay = any(k in low for k in _AI_KW), any(k in low for k in _RELAY_KW)
    if ai and relay:
        return {"preset": "full_stack", "matched_by": "keyword"}
    if ai:
        return {"preset": "ai_clean_ip", "matched_by": "keyword"}
    if relay:
        return {"preset": "peak_stable", "matched_by": "keyword"}
    return {"preset": "budget_basic", "matched_by": "keyword" if any(k in low for k in _BUDGET_KW) else "default"}


def build_intent_blueprint(intent_text: str) -> Dict[str, Any]:
    resolved = resolve_intent_preset(intent_text)
    return {"ok": True, **resolved, **copy.deepcopy(INTENT_PRESETS[resolved["preset"]]), "onboarding_ref": "web/src/data/onboarding.json", "security_note": "所有敏感凭据必须通过 python3 ownline.py vault request 获取句柄，禁止传入明文。"}
