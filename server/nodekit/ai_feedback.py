"""AI 反馈智能收集与聚类分析引擎 (AI Feedback Engine)."""
from collections import OrderedDict
import html as html_mod, json, marshal, threading
from typing import Any, Dict, List, Optional
from . import local_diag

INFRA_BLOCKING_CODES = frozenset({"ssh_timeout", "network_offline", "tc_api_error", "server_5xx"})
GUIDANCE_TRIGGERS = ("zero_node_redirect", "missing_host_guide", "missing_pwd_guide", "firewall_guide", "auth_guide", "tc_subaccount_guide", "scheme_timeout_hub", "clipboard_manual_fallback")
_REC_OUTCOMES, _AB_OUTCOMES = ("recovered", "fallback_used", "direct_hit", "completed"), ("abandoned", "cancelled")
_FRICTION_KEYS = ("fast_pierce_ops", "peek_and_bail", "rage_click_ui", "rage_click_infra", "mode_thrash", "dead_click", "hesitation_3s", "repeat_manual_toggle", "cls_jank")
_FB_CACHE_LOCK, _FB_CACHE, _FB_CACHE_MAX = threading.Lock(), OrderedDict(), 64
_rx = lambda rule, target, cause, action: {"rule": rule, "target": target, "cause": cause, "action": action}
_pct = lambda num, den: int(round((num / den) * 100)) if den else 0


def _memo_key(tag, obj):
    try: return (tag, marshal.dumps(obj))
    except ValueError: return (tag, json.dumps(obj, sort_keys=True, default=str, separators=(",", ":")))


def _memo_get(key):
    with _FB_CACHE_LOCK:
        hit = _FB_CACHE.get(key)
        if hit is not None: _FB_CACHE.move_to_end(key)
    return marshal.loads(hit) if hit is not None else None


def _memo_put(key, val):
    try: blob = marshal.dumps(val)
    except ValueError: return
    with _FB_CACHE_LOCK:
        _FB_CACHE[key] = blob
        if len(_FB_CACHE) > _FB_CACHE_MAX: _FB_CACHE.popitem(last=False)


def _aggregate_defaults(episodes: List[Dict[str, Any]], rx: List[Dict[str, str]]) -> List[Dict[str, Any]]:
    groups: Dict[tuple, Dict[str, Any]] = {}
    for ep in episodes:
        att = ep["default_attempt"]
        if att == "none": continue
        g = groups.setdefault((ep["platform"], att), {"platform": ep["platform"], "default_attempt": att, "attempts": 0, "direct_hits": 0, "fallbacks": 0})
        g["attempts"] += 1
        trigs = set(ep["triggers"])
        if "scheme_timeout_hub" in trigs or "clipboard_manual_fallback" in trigs or ep["outcome"] == "fallback_used": g["fallbacks"] += 1
        elif ep["outcome"] == "direct_hit": g["direct_hits"] += 1
    out = []
    for (_, att), g in sorted(groups.items()):
        n, fb = g["attempts"], round(g["fallbacks"] / g["attempts"], 3) if g["attempts"] else 0.0
        out.append(dict(g, hit_rate=round(g["direct_hits"] / n, 3) if n else 0.0, fallback_rate=fb))
        if att.startswith("scheme_") and n >= 2 and fb >= 0.5:
            rx.append(_rx("DEFAULT_SCHEME_MISMATCH", f"{g['platform']}:{att}", "ui_default", f"平台 {g['platform']} 默认唤起 {att} 未响应降级率达 {int(round(fb * 100))}%，建议调整该平台默认唤起客户端或前置轻量下载入口。"))
    return out


def _aggregate_triggers_and_ai(episodes: List[Dict[str, Any]], rx: List[Dict[str, str]]):
    funnels = []
    for trig in GUIDANCE_TRIGGERS:
        matched = [ep for ep in episodes if trig in ep["triggers"]]
        if not matched: continue
        tot, rec = len(matched), sum(1 for ep in matched if ep["outcome"] in _REC_OUTCOMES)
        ab = [ep for ep in matched if ep["outcome"] in _AB_OUTCOMES]
        inf_ab = sum(1 for ep in ab if ep["infra_code"] in INFRA_BLOCKING_CODES)
        ui_ab = len(ab) - inf_ab
        funnels.append({"trigger": trig, "triggered": tot, "ai_assisted": sum(1 for ep in matched if "ai_prompt_copied" in ep["triggers"]), "recovered": rec, "ui_abandoned": ui_ab, "infra_abandoned": inf_ab, "recovery_rate": round(rec / tot, 3)})
        if tot >= 2 and (ui_ab / tot) >= 0.5:
            rx.append(_rx("GUIDE_UI_ABANDON", trig, "ui_comprehension", f"按需显现项 {trig} 在无底层网络故障下的纯交互放弃率达 {_pct(ui_ab, tot)}%，需精简补齐步骤或重写 AI 代办提示词。"))
        elif tot >= 2 and (inf_ab / tot) >= 0.5:
            rx.append(_rx("INFRA_CONFOUNDER_ISOLATED", trig, "infrastructure", f"触发项 {trig} 未闭环由底层连通阻断（如防火墙丢包/API 错误）主导（占 {_pct(inf_ab, tot)}%），严禁在首屏堆砌静态说明文案，应聚焦端口预检自愈。"))
    ai_eps = [ep for ep in episodes if "ai_prompt_copied" in ep["triggers"]]
    ai_tot, ai_rec = len(ai_eps), sum(1 for ep in ai_eps if ep["outcome"] in _REC_OUTCOMES)
    ai_ui_ab = sum(1 for ep in ai_eps if ep["outcome"] in _AB_OUTCOMES and ep["infra_code"] not in INFRA_BLOCKING_CODES)
    ai_collab = {"copied": ai_tot, "recovered": ai_rec, "ui_abandoned": ai_ui_ab, "recovery_rate": round(ai_rec / ai_tot, 3) if ai_tot else 1.0}
    if ai_tot >= 2 and (ai_ui_ab / ai_tot) >= 0.5:
        rx.append(_rx("AI_BRIEF_INEFFECTIVE", "ai_delegate_prompt", "ai_handoff", f"复制一键 AI 代办提示词后无底层故障的纯交互放弃率达 {_pct(ai_ui_ab, ai_tot)}%，需优化现场参数注入或精简外部操作步骤。"))
    return funnels, ai_collab


def _aggregate_frictions(episodes: List[Dict[str, Any]], rx: List[Dict[str, str]]) -> Dict[str, int]:
    f = {k: 0 for k in _FRICTION_KEYS}
    home_n = sum(1 for ep in episodes if ep["surface"] == "dashboard" and ep["episode"] in ("connect_device", "ops_workspace"))
    for ep in episodes:
        fs = set(ep["frictions"])
        for k in ("fast_pierce_ops", "peek_and_bail", "mode_thrash", "dead_click", "repeat_manual_toggle"): f[k] += k in fs
        f["hesitation_3s"] += ("hesitation_3s" in fs or ep.get("hesitation_ms", 0) > 3000)
        f["cls_jank"] += ep.get("cls_milli", 0) >= 100
        if "rage_click" in fs: f["rage_click_infra" if (ep["infra_code"] in INFRA_BLOCKING_CODES or ep["net_ms"] >= 1500) else "rage_click_ui"] += 1
    for cond, rule, tgt, cause, act in (
        (f["fast_pierce_ops"] >= 2 and home_n > 0 and f["fast_pierce_ops"] / home_n >= 0.4, "RULE0_FAST_PIERCE", "ops_workspace", "over_minimalism", "首屏 3 秒内直穿「管理与账单」比例越界，触发第 0 条防伪极简复核：被折叠状态属高频刚需，评估按需上提单行摘要。"),
        (f["peek_and_bail"] + f["mode_thrash"] + f["hesitation_3s"] >= 2, "RULE0_SEMANTIC_AMBIGUITY", "disclosure_or_tabs", "over_minimalism", "检测到首屏犹疑、抽屉秒开秒关或模式反复横跳摩擦，触发第 0 条防伪极简复核：入口词义存在猜谜歧义，建议补齐 2–4 字精准动词。"),
        (f["rage_click_ui"] >= 1 or f["dead_click"] >= 1, "UI_RAGE_CLICK" if f["rage_click_ui"] >= 1 else "DEAD_CLICK_TRAP", "interactive_control", "ui_feedback", "检测到无网络阻塞下的连续焦虑点击或误点不可交互元素，请核查目标控件的即时微反馈与可点击视觉边界。"),
        (f["repeat_manual_toggle"] >= 2, "REPEAT_MANUAL_TAX", "non_redline_toggle", "automation_gap", "检测到用户多次重复手动切换同一非红线控件，违背「复杂留给系统」原则，建议将该偏好升级为系统自动记忆或默认策略。"),
        (f["cls_jank"] >= 1, "CLS_LAYOUT_SHIFT", "layout_stability", "motion_jank", "检测到交互期间发生明显布局偏移（CLS >= 0.1），需排查非合成层几何属性变化或动态插入未预留空间的元素。"),
    ):
        if cond: rx.append(_rx(rule, tgt, cause, act))
    return f


def _aggregate_redlines(episodes: List[Dict[str, Any]], rx: List[Dict[str, str]]) -> List[Dict[str, Any]]:
    rmap: Dict[str, Dict[str, Any]] = {}
    for ep in episodes:
        rl = ep["redline"]
        if rl == "none": continue
        g = rmap.setdefault(rl, {"redline": rl, "shown": 0, "confirmed": 0, "cancelled": 0, "ui_ms_sum": 0})
        g["shown"] += 1; g["ui_ms_sum"] += ep["ui_ms"]
        g["confirmed"] += ep["outcome"] in ("completed", "direct_hit", "recovered")
        g["cancelled"] += ep["outcome"] in _AB_OUTCOMES
    gates = []
    for rl, g in sorted(rmap.items()):
        s, cr = g["shown"], round(g["cancelled"] / g["shown"], 3) if g["shown"] else 0.0
        gates.append({"redline": rl, "shown": s, "confirmed": g["confirmed"], "cancelled": g["cancelled"], "cancel_rate": cr, "avg_ui_ms": int(round(g["ui_ms_sum"] / s)) if s else 0})
        if s >= 2 and cr >= 0.5:
            rx.append(_rx("REDLINE_HIGH_CANCEL", rl, "redline_copy", f"三界确认项 {rl} 放弃率达 {int(round(cr * 100))}%，保留不可逆安全边界的同时需将风险说明改写得更直白。"))
    return gates


def _build_scorecard(episodes, defaults, funnels, f, ai_c, rx):
    hes = [ep["hesitation_ms"] for ep in episodes if ep.get("hesitation_ms", 0) > 0]
    avg_h = round((sum(hes) / len(hes)) / 1000.0, 1) if hes else 0.0
    ci = f["hesitation_3s"] + f["fast_pierce_ops"] + f["peek_and_bail"] + f["mode_thrash"]
    c_s = f"首屏意图清晰（零空折返{f'，平均首动 {avg_h} 秒' if avg_h else ''}）" if ci == 0 else f"出现 {ci} 次寻路摩擦（直穿次级区 {f['fast_pierce_ops']} 次 · 秒开秒关 {f['peek_and_bail']} 次 · 犹疑/横跳 {f['hesitation_3s'] + f['mode_thrash']} 次）"
    da, dh = sum(r["attempts"] for r in defaults), sum(r["direct_hits"] for r in defaults)
    dp = _pct(dh, da)
    d_s = "暂未触发默认直拉动作" if da == 0 else f"一步直达率 {dp}%（{dh}/{da} 次无需额外选择直接生效）"
    tt, tr, tu = sum(x["triggered"] for x in funnels), sum(x["recovered"] for x in funnels), sum(x["ui_abandoned"] for x in funnels)
    rp = _pct(tr, tt)
    ai_sfx = f" · AI 协同救回 {ai_c['recovered']}/{ai_c['copied']} 次" if ai_c["copied"] else ""
    r_s = "全程顺畅，暂未触发缺项或异常兜底" if tt == 0 else f"按需兜底救回率 {rp}%（触发 {tt} 次 · 当场救回 {tr} 次 · 纯交互放弃 {tu} 次{ai_sfx}）"
    at = f["repeat_manual_toggle"] + f["dead_click"] + f["rage_click_ui"] + f["cls_jank"]
    a_s = "零无效误触、零重复手工切换、零布局抖动" if at == 0 else f"发现 {at} 次体力损耗（重复手动切换 {f['repeat_manual_toggle']} 次 · 误触/连点 {f['dead_click'] + f['rage_click_ui']} 次 · 布局抖动 {f['cls_jank']} 次）"
    headline = f"累计记录 {len(episodes)} 次真实操作 · " + (f"发现 {len(rx)} 项可优化的体验摩擦" if rx else "整体顺滑，暂无急需改造的体验卡点")
    prompt = (f"请按 /minimal-ux-motion-guard 规则，根据以下真实用户交互体检结论精准改造前端体验（做深不做大，严守三道选项红线）：\n- 样本规模：{len(episodes)} 次交互回合\n- 首屏直觉：{c_s}\n- 一步直达：{d_s}\n- 受阻自愈：{r_s}\n- 免重复度：{a_s}\n待执行的体验改造处方：\n" + "\n".join(f"{i + 1}. [{p['target']}] {p['action']}" for i, p in enumerate(rx))) if rx else f"当前累计 {len(episodes)} 次用户交互回合，四项核心体验指标（首屏直觉、一步直达、受阻自愈、免重复度）均健康，暂无需调整界面。"
    return {"headline": headline, "ai_mutation_prompt": prompt, "dimensions": [
        {"key": "clarity", "label": "首屏直觉", "status": "ok" if ci == 0 else "warn", "summary": c_s},
        {"key": "directness", "label": "一步直达", "status": "ok" if (da == 0 or dp >= 60) else "warn", "summary": d_s},
        {"key": "resilience", "label": "受阻自愈", "status": "ok" if (tt == 0 or tu == 0 or rp >= 60) else "warn", "summary": r_s},
        {"key": "automation", "label": "免重复度", "status": "ok" if at == 0 else "warn", "summary": a_s},
    ]}


def analyze_ux_episodes(raw_episodes: Optional[List[Dict[str, Any]]] = None) -> Dict[str, Any]:
    ck = _memo_key("ux", raw_episodes)
    if (hit := _memo_get(ck)) is not None: return hit
    episodes: List[Dict[str, Any]] = []
    for item in raw_episodes or []:
        if not isinstance(item, dict): continue
        cand = item["detail"] if item.get("event") == "ux_episode_recorded" and isinstance(item.get("detail"), dict) else item
        try: episodes.append(local_diag.validate_ux_episode(cand))
        except ValueError: pass
    if not episodes:
        out = {"ok": True, "episode_count": 0, "default_decisions": [], "trigger_funnels": [], "friction_signals": {k: 0 for k in _FRICTION_KEYS}, "redline_gates": [], "ai_collaboration": {"copied": 0, "recovered": 0, "ui_abandoned": 0, "recovery_rate": 1.0}, "prescriptions": [], "experience_scorecard": {"headline": "当前暂无交互记录，用户操作后系统将自动评估体验顺滑度。", "dimensions": [{"key": k, "label": lb, "status": "ok", "summary": "待首次交互采样"} for k, lb in (("clarity", "首屏直觉"), ("directness", "一步直达"), ("resilience", "受阻自愈"), ("automation", "免重复度"))], "ai_mutation_prompt": "当前尚未收集到交互摩擦样本，暂无需改动界面。"}}
        _memo_put(ck, out); return out
    rx: List[Dict[str, str]] = []
    defaults = _aggregate_defaults(episodes, rx)
    funnels, ai_c = _aggregate_triggers_and_ai(episodes, rx)
    frictions, redlines = _aggregate_frictions(episodes, rx), _aggregate_redlines(episodes, rx)
    out = {"ok": True, "episode_count": len(episodes), "default_decisions": defaults, "trigger_funnels": funnels, "friction_signals": frictions, "redline_gates": redlines, "ai_collaboration": ai_c, "prescriptions": rx, "experience_scorecard": _build_scorecard(episodes, defaults, funnels, frictions, ai_c, rx)}
    _memo_put(ck, out); return out


_UX_CSS = (
    ':root{color-scheme:light dark;interpolate-size:allow-keywords;--paper:#fbfbfa;--ink:#111315;--muted:#525866;--line:#e4e4df;--btn-bg:#111827;--btn-fg:#fff;--ok:#166534;--warn:#92400e;--ease:cubic-bezier(.22,1,.36,1)}'
    '@media(prefers-color-scheme:dark){:root{--paper:#0b0d10;--ink:#f1f3f5;--muted:#98a2b3;--line:#1f2633;--btn-bg:#2563eb;--btn-fg:#fff;--ok:#4ade80;--warn:#fbbf24}}@media(forced-colors:active){:root{--line:CanvasText}}'
    '*{box-sizing:border-box}body{margin:0;background:var(--paper);color:var(--ink);font:15px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Hiragino Sans GB",sans-serif}'
    'main{max-width:640px;margin:0 auto;padding:clamp(24px,6vw,56px) 20px}.top-nav{display:flex;justify-content:space-between;align-items:center;margin-bottom:28px}.back-link{color:var(--muted);text-decoration:none;font-size:14px;min-height:44px;display:inline-flex;align-items:center;transition:color 140ms var(--ease)}.back-link:hover{color:var(--ink)}'
    'h1{font-size:clamp(24px,4vw,30px);letter-spacing:-.03em;margin:0 0 8px}.headline{color:var(--muted);margin:0 0 24px;font-size:15px}.cta-row{display:flex;align-items:center;gap:12px;flex-wrap:wrap;margin-bottom:32px}'
    'button.primary{appearance:none;border:0;border-radius:999px;background:var(--btn-bg);color:var(--btn-fg);font:600 14px inherit;min-height:44px;padding:10px 22px;cursor:pointer;transition:opacity 140ms var(--ease),transform 140ms var(--ease)}button.primary:hover{opacity:.9}button.primary:active{transform:scale(.985)}.copy-status{font-size:13px;color:var(--ok)}'
    '.scorecard{border-top:1px solid var(--line);margin-bottom:28px}.dim-row{display:flex;justify-content:space-between;align-items:baseline;gap:16px;padding:14px 0;border-bottom:1px solid var(--line)}.dim-label{font-weight:600;flex-shrink:0}.dim-val{text-align:right;color:var(--muted);font-size:14px}.dim-val[data-status="warn"]{color:var(--warn);font-weight:500}'
    '.rx-section h2{font-size:16px;margin:0 0 12px}.rx-list{margin:0 0 28px;padding-left:20px}.rx-list li{margin-bottom:8px}details{border-top:1px solid var(--line);padding-top:14px;color:var(--muted);font-size:13px}summary{cursor:pointer;min-height:44px;display:flex;align-items:center}pre{overflow-x:auto;padding:12px;border:1px solid var(--line);border-radius:8px;font-size:12px;line-height:1.5}'
    '@media(max-width:520px){.dim-row{flex-direction:column;gap:4px}.dim-val{text-align:left}}@media(prefers-reduced-motion:reduce){*,*::before,*::after{transition-duration:.01ms!important;animation-duration:.01ms!important}}'
)
_UX_JS = "(()=>{const b=document.getElementById('copy-ux-prompt'),p=document.getElementById('ux-ai-prompt'),n=document.getElementById('copy-ux-status');if(!b||!p)return;b.onclick=async()=>{const t=p.textContent||'';let ok=false;try{await navigator.clipboard.writeText(t);ok=true}catch(_){const ta=Object.assign(document.createElement('textarea'),{value:t});ta.style.cssText='position:fixed;opacity:0';document.body.appendChild(ta);try{ta.select();ok=document.execCommand('copy')}catch(__){}ta.remove()}if(n)n.textContent=ok?'已复制，直接粘贴给你的 AI 即可改造体验':'复制受限，请展开底部数据手动复制'}})();"


def render_ux_summary_html(report: Dict[str, Any], *, back_href: str = "/") -> str:
    e = lambda s: html_mod.escape(str(s or ""), quote=True)
    card, rx = report.get("experience_scorecard") or {}, report.get("prescriptions") or []
    dims = "".join(f'<div class="dim-row"><span class="dim-label">{e(d.get("label"))}</span><span class="dim-val" data-status="{e(d.get("status", "ok"))}">{e(d.get("summary"))}</span></div>' for d in (card.get("dimensions") or []))
    rx_items = "".join(f"<li>{e(p.get('action'))}</li>" for p in rx)
    rx_html = f'<section class="rx-section" aria-label="自动推导的改版建议"><h2>下一步怎么改产品</h2><ol class="rx-list">{rx_items}</ol></section>' if rx else ""
    return f'<!doctype html><html lang="zh-CN"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light dark"><title>用户体验体检单 · OwnLine</title><style>{_UX_CSS}</style></head><body><main><div class="top-nav"><a class="back-link" href="{e(back_href)}">← 返回产品界面</a></div><h1>用户体验体检单</h1><p class="headline">{e(card.get("headline") or "当前暂无交互记录")}</p><div class="cta-row"><button id="copy-ux-prompt" class="primary" type="button">复制体验改造单发给我的 AI</button><span id="copy-ux-status" class="copy-status" role="status"></span></div><pre id="ux-ai-prompt" hidden>{e(card.get("ai_mutation_prompt") or "")}</pre><section class="scorecard" aria-label="四项核心体验指标">{dims}</section>{rx_html}<details id="raw-json-disclosure"><summary>查看给程序读的原始数据（无需人工阅读）</summary><pre>{e(json.dumps(report, ensure_ascii=False, indent=2))}</pre></details></main><script>{_UX_JS}</script></body></html>'


_CAT_SPECS = (
    ("port_or_firewall", "端口与防火墙阻断", ["连不上", "端口", "阻断", "防火墙", "超时", "timeout", "refused", "port blocked", "死活连不上"], "检查对应服务器安全组与云控制台防火墙是否放行目标端口（如 443/8443）；若为新节点，触发一键自愈修复残留进程占用。"),
    ("latency_or_congestion", "晚高峰延迟与卡顿", ["卡", "慢", "卡顿", "视频", "油管", "youtube", "转圈", "丢包", "buffer", "lag", "latency"], "建议开启该节点的 HY2 极速通道（QUIC 单包重传抵抗丢包），或将国内中转专线与落地解耦重新绑定低延迟机房。"),
    ("client_config", "客户端配置与导入障碍", ["小火箭", "shadowrocket", "clash", "导入", "订阅", "更新", "扫码", "二维码", "无法使用", "规则", "手机", "手机无法连接", "手机连不上"], "检查客户端是否开启 UDP 转发与系统代理权限；引导用户重新复制最新 Clash 订阅链接或使用小火箭专用二维码。"),
    ("feature_idea", "新功能与体验建议", ["建议", "想要", "希望", "新功能", "支持", "增加", "能不能", "feature", "idea"], "评估用户场景通用性，若符合自建专属高可用定位，纳入版本演进待办。"),
    ("general", "常规故障求助", [], "结合用户现场环境指纹与节点探活切片排查当前出海出口状态。"),
)
CATEGORIES = {k: {"name": n, "keywords": kw, "default_fix": df} for k, n, kw, df in _CAT_SPECS}
_CLUSTER_ACTIONS = {
    "port_or_firewall": "【高优先级】检测到节点阻断反馈，请确认云控制台防火墙端口（或执行一键自愈）。",
    "latency_or_congestion": "【性能优化】用户反馈高峰卡顿，建议检查并启用对应节点的 HY2 极速通道。",
    "client_config": "【体验支持】存在客户端配置问题，建议核对订阅链接连通性并在指引中提示 UDP 放行。",
}


def categorize_entry(entry: Dict[str, Any]) -> str:
    if (entry.get("type") or "bug") == "idea": return "feature_idea"
    msg, has_latency = (entry.get("message") or "").lower(), False
    for n in (entry.get("diagnostics") or {}).get("nodes") or []:
        if str(n.get("health") or "") == "port" or n.get("ok") is False or n.get("cn_ok") is False: return "port_or_firewall"
        if (n.get("ms") or 0) > 250 or (n.get("cn_ms") or 0) > 250: has_latency = True
    for k, m in CATEGORIES.items():
        if k not in ("general", "feature_idea") and any(kw in msg for kw in m["keywords"]): return k
    return "latency_or_congestion" if has_latency else ("feature_idea" if any(kw in msg for kw in CATEGORIES["feature_idea"]["keywords"]) else "general")


def analyze_feedback_entries(entries: List[Dict[str, Any]], active_nodes: Optional[List[Dict[str, Any]]] = None, ux_episodes: Optional[List[Dict[str, Any]]] = None) -> Dict[str, Any]:
    ck = _memo_key("fb", (entries, active_nodes, ux_episodes))
    if (hit := _memo_get(ck)) is not None: return hit
    combined = list(ux_episodes or [])
    for entry in entries or []:
        if isinstance(eps := ((entry or {}).get("diagnostics") or {}).get("ux_episodes"), list): combined.extend(eps)
    ux_rep = analyze_ux_episodes(combined)
    if not entries:
        rx_a = [p["action"] for p in ux_rep.get("prescriptions", [])]
        summary = f"当前暂无人工文字反馈，已归并 {ux_rep['episode_count']} 条本地交互回合。" if ux_rep["episode_count"] else "当前暂无用户反馈上报，所有服务与节点状态稳定。"
        out = {"ok": True, "total_count": 0, "urgency": "medium" if rx_a else "clean", "summary": summary, "clusters": [], "action_items": rx_a, "ux_telemetry": ux_rep}
        _memo_put(ck, out); return out
    grouped, affected = {k: [] for k in CATEGORIES}, {k: set() for k in CATEGORIES}
    for e in entries:
        cat = categorize_entry(e); grouped[cat].append(e)
        for n in ((e.get("diagnostics") or {}).get("nodes") or []):
            if n.get("name") and (str(n.get("health") or "") != "ok" or n.get("ok") is False): affected[cat].add(n["name"])
    clusters, actions = [], []
    for k, items in grouped.items():
        if not items: continue
        m = CATEGORIES[k]
        quotes = list(dict.fromkeys((it.get("message") or "").strip()[:60] for it in items[:3] if (it.get("message") or "").strip()))
        clusters.append({"key": k, "name": m["name"], "count": len(items), "affected_nodes": sorted(affected[k]), "sample_quotes": quotes, "proposed_fix": m["default_fix"]})
        if k in _CLUSTER_ACTIONS: actions.append(_CLUSTER_ACTIONS[k])
    top = max(clusters, key=lambda x: x["count"]) if clusters else None
    for rx in ux_rep.get("prescriptions", []):
        if rx["action"] not in actions: actions.append(rx["action"])
    out = {"ok": True, "total_count": len(entries), "urgency": "high" if grouped["port_or_firewall"] else ("medium" if clusters else "low"), "summary": f"共收集 {len(entries)} 条用户现场反馈。主要集中于「{top['name'] if top else '无明显异常'}」（共 {top['count'] if top else 0} 次上报）。", "clusters": clusters, "action_items": actions, "ux_telemetry": ux_rep}
    _memo_put(ck, out); return out
