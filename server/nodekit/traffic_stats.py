#!/usr/bin/env python3
"""traffic_stats.py: 多维度流量时序聚合器与智能使用额度规划引擎。"""
from collections import OrderedDict
import datetime
import json
import marshal
import math
from typing import Any, Dict, List, Optional, Tuple

try:
    from .store import AtomicJsonStore
except ImportError:
    from store import AtomicJsonStore

CN_TZ = datetime.timezone(datetime.timedelta(hours=8))
_GIB = 1024 ** 3
_AGG_CACHE_MAX = 64
_AGG_CACHE: "OrderedDict[Any, bytes]" = OrderedDict()


def _safe_nonneg_float(val: Any, default: Optional[float] = 0.0) -> Optional[float]:
    if isinstance(val, bool) or val is None:
        return default
    try:
        num = float(val)
    except (TypeError, ValueError):
        return default
    return max(0.0, num) if math.isfinite(num) else default


def _fast_key(obj: Any) -> Any:
    try:
        return marshal.dumps(obj)
    except ValueError:
        return json.dumps(obj, sort_keys=True, default=str, separators=(",", ":"))


def _rxtx(item: Any, scale: int) -> float:
    return (_safe_nonneg_float(item.get("rx"), 0.0) + _safe_nonneg_float(item.get("tx"), 0.0)) * scale if isinstance(item, dict) else 0.0


def parse_vnstat_json(data: Any) -> Dict[str, Any]:
    if isinstance(data, str):
        try:
            data = json.loads(data)
        except Exception:
            return {}
    if not isinstance(data, dict) or not isinstance(data.get("interfaces"), list) or not data["interfaces"]:
        return {}
    try:
        scale = 1 if int(str(data.get("jsonversion") or "1").strip().split(".", 1)[0]) >= 2 else 1024
    except (TypeError, ValueError):
        scale = 1024
    tr = data["interfaces"][0].get("traffic", {}) if isinstance(data["interfaces"][0], dict) else {}
    days, months, years = tr.get("day") or tr.get("days") or [], tr.get("month") or tr.get("months") or [], tr.get("year") or tr.get("years") or []
    today_b = yest_b = week_b = month_b = year_b = 0.0
    if isinstance(days, list) and days:
        sd = sorted(days, key=lambda d: ((d.get("date") or {}).get("year", 0), (d.get("date") or {}).get("month", 0), (d.get("date") or {}).get("day", 0)) if isinstance(d, dict) else (0, 0, 0), reverse=True)
        today_b = _rxtx(sd[0], scale)
        yest_b = _rxtx(sd[1], scale) if len(sd) >= 2 else 0.0
        week_b = sum(_rxtx(d, scale) for d in sd[:7])
    if isinstance(months, list) and months:
        month_b = _rxtx(max(months, key=lambda m: ((m.get("date") or {}).get("year", 0), (m.get("date") or {}).get("month", 0)) if isinstance(m, dict) else (0, 0)), scale)
    if isinstance(years, list) and years:
        year_b = _rxtx(max(years, key=lambda y: (y.get("date") or {}).get("year", 0) if isinstance(y, dict) else 0), scale)
    return {"unit": "bytes" if scale == 1 else "kib", "today_gb": round(today_b / _GIB, 2), "yesterday_gb": round(yest_b / _GIB, 2), "this_week_gb": round(week_b / _GIB, 2), "this_month_gb": round(month_b / _GIB, 2), "this_year_gb": round(year_b / _GIB, 2)}


def record_history_snapshot(history: Dict[str, Any], usage_item: Dict[str, Any], host: str, now: Optional[datetime.datetime] = None) -> Dict[str, Any]:
    now = now or datetime.datetime.now(CN_TZ)
    today_str = now.strftime("%Y-%m-%d")
    cur_used, cur_total = _safe_nonneg_float(usage_item.get("used"), 0.0), _safe_nonneg_float(usage_item.get("total"), 0.0)
    nd = history.setdefault("nodes", {}).setdefault(host, {"last_seen_used": cur_used, "daily_totals": {}, "snapshots": [], "last_date": today_str})
    last_seen, daily = _safe_nonneg_float(nd.get("last_seen_used"), default=None), nd.setdefault("daily_totals", {})
    delta = 0.0 if last_seen is None else (cur_used - last_seen if cur_used >= last_seen else cur_used)
    daily[today_str] = round(_safe_nonneg_float(daily.get(today_str), 0.0) + delta, 3)
    nd["last_seen_used"], nd["last_date"] = cur_used, today_str
    snaps = nd.setdefault("snapshots", [])
    snaps.append({"ts": int(now.timestamp()), "iso": now.isoformat(), "used": cur_used, "total": cur_total})
    if len(snaps) > 288:
        nd["snapshots"] = snaps[-288:]
    if len(daily) > 90:
        for old_d in sorted(daily.keys())[:-90]:
            daily.pop(old_d, None)
    history["updated_at"] = now.isoformat()
    return history


def _pace_message(used_gb: float, total_gb: float, rem_gb: float, db: float, today_used: float, days_rem: int) -> Tuple[str, str, str, float]:
    ratio = (today_used / db) if db > 0 else 0.0
    if total_gb > 0 and (used_gb / total_gb) >= 0.90:
        return "critical", "紧急预警", f"月度流量仅剩 {rem_gb} GB（已用 {round(used_gb/total_gb*100, 1)}%），请注意控制大流量消耗或调高保护阈值。", ratio
    if db > 0 and ratio > 1.2:
        return "heavy", "今日消耗偏快", f"今日已用 {today_used} GB，略超出建议日均配额（{db} GB/天），建议留意视频画质或后台下载。", ratio
    if db > 0 and ratio < 0.5:
        tail = "账单周期即将切换，建议保留安全余量避免超量计费。" if days_rem <= 2 else "可随心看高清/测速。"
        return "abundant", "余量极其充裕", f"离重置还有 {days_rem} 天，剩余 {rem_gb} GB。日均可用 {db} GB/天，{tail}", ratio
    return "normal", "用量健康稳定", f"离重置还有 {days_rem} 天，日均建议配额 {db} GB/天，使用节奏良好。", ratio


def generate_usage_guidance(used_gb: float, total_gb: float, start_str: str, end_str: str, today_used_gb: float, now: Optional[datetime.datetime] = None) -> Dict[str, Any]:
    now = now or datetime.datetime.now(CN_TZ)
    used_gb, total_gb, today_used_gb = _safe_nonneg_float(used_gb, 0.0), _safe_nonneg_float(total_gb, 0.0), _safe_nonneg_float(today_used_gb, 0.0)
    days_rem = 30
    if end_str:
        try:
            days_rem = max(1, (datetime.date.fromisoformat(end_str[:10]) - now.date()).days)
        except Exception:
            pass
    rem_gb = max(0.0, round(total_gb - used_gb, 2)) if total_gb > 0 else 0.0
    db = round(rem_gb / days_rem, 2) if days_rem > 0 and rem_gb > 0 else 0.0
    pace, badge, text, ratio = _pace_message(used_gb, total_gb, rem_gb, db, today_used_gb, days_rem)
    return {"days_remaining": days_rem, "remaining_gb": rem_gb, "daily_budget_gb": db, "today_used_gb": today_used_gb, "pacing_ratio": round(ratio, 2), "pace": pace, "badge": badge, "text": text}


def _date_window(today_date: datetime.date):
    ord0 = today_date.toordinal()
    strs14 = [(d.isoformat(), f"{d.month:02d}-{d.day:02d}") for d in (datetime.date.fromordinal(ord0 - off) for off in range(13, -1, -1))]
    return strs14, [s for s, _ in strs14[-7:]], strs14[-1][0], strs14[-2][0], f"{today_date.year:04d}-"


def compute_node_stats(host: str, usage_item: Dict[str, Any], history: Dict[str, Any], vnstat_raw: Optional[Any] = None, now: Optional[datetime.datetime] = None, _win=None) -> Dict[str, Any]:
    now = now or datetime.datetime.now(CN_TZ)
    _, week_strs, today_str, yest_str, year_pfx = _win or _date_window(now.date())
    cur_used, cur_total = _safe_nonneg_float(usage_item.get("used"), 0.0), _safe_nonneg_float(usage_item.get("total"), 0.0)
    start_str, end_str = usage_item.get("start", ""), usage_item.get("end", "")
    vn = parse_vnstat_json(vnstat_raw) if vnstat_raw else {}
    daily = (history.get("nodes") or {}).get(host, {}).get("daily_totals") or {}
    daily = daily if isinstance(daily, dict) else {}
    h_today = round(_safe_nonneg_float(daily.get(today_str), 0.0), 2)
    h_yest = round(_safe_nonneg_float(daily.get(yest_str), 0.0), 2)
    h_week = round(sum(_safe_nonneg_float(daily.get(ds), 0.0) for ds in week_strs), 2)
    h_year = round(max(sum(_safe_nonneg_float(v, 0.0) for k, v in daily.items() if isinstance(k, str) and k.startswith(year_pfx)), cur_used), 2)
    today_gb = vn["today_gb"] if (vn.get("today_gb") is not None and vn["today_gb"] > 0) else h_today
    return {
        "host": host, "region": usage_item.get("region", ""), "used_gb": cur_used, "total_gb": cur_total, "start": start_str, "end": end_str,
        "today_gb": today_gb, "yesterday_gb": vn["yesterday_gb"] if vn.get("yesterday_gb") is not None else h_yest,
        "this_week_gb": vn["this_week_gb"] if vn.get("this_week_gb") is not None else h_week, "this_month_gb": cur_used,
        "this_year_gb": vn["this_year_gb"] if vn.get("this_year_gb") is not None else h_year,
        "guidance": generate_usage_guidance(cur_used, cur_total, start_str, end_str, today_gb, now=now),
    }


def _cycle_info(usage_dict, primary_cand, primary_guidance, today_date: datetime.date):
    src = usage_dict.get(primary_cand.get("host", "")) or {} if (primary_cand and isinstance(usage_dict, dict)) else {}
    if not (src.get("start") and src.get("end")) and isinstance(usage_dict, dict):
        src = next((v for k, v in usage_dict.items() if not str(k).startswith("_") and isinstance(v, dict) and v.get("start") and v.get("end")), {})
    c_start, c_end = str(src.get("start") or "")[:10], str(src.get("end") or "")[:10]
    tot_d, rem_d, el_d, el_pct = 30, int(primary_guidance.get("days_remaining", 30)), None, 0.0
    try:
        s_dt = datetime.date.fromisoformat(c_start) if c_start else None
        e_dt = datetime.date.fromisoformat(c_end) if c_end else None
        if s_dt and e_dt and e_dt > s_dt:
            tot_d, rem_d = max(1, (e_dt - s_dt).days), max(0, (e_dt - today_date).days)
            el_d = max(0, min(tot_d, (today_date - s_dt).days))
            el_pct = round(max(0.0, min(100.0, (el_d / tot_d) * 100.0)), 1)
    except Exception:
        pass
    if el_d is None:
        el_d = max(0, tot_d - max(0, rem_d))
        el_pct = round(max(0.0, min(100.0, (el_d / max(1, tot_d)) * 100.0)), 1)
    return {"start": c_start, "end": c_end, "reset_day": src.get("reset_day"), "total_days": tot_d, "elapsed_days": el_d, "days_remaining": rem_d, "elapsed_pct": el_pct}


def _build_daily_series(strs14, nodes_hist, eg_list, rl_list):
    eg_maps = [((nodes_hist.get(h) or {}).get("daily_totals") or {}) for h in eg_list]
    rl_maps = [((nodes_hist.get(h) or {}).get("daily_totals") or {}) for h in rl_list]
    series, hist_days = [], 0
    for d_str, label in strs14:
        eg_d = rl_d = 0.0
        has_s = False
        for dm in eg_maps:
            if isinstance(dm, dict) and d_str in dm and dm[d_str] is not None:
                has_s = True
                eg_d += _safe_nonneg_float(dm[d_str], 0.0)
        for dm in rl_maps:
            if isinstance(dm, dict) and d_str in dm and dm[d_str] is not None:
                rl_d += _safe_nonneg_float(dm[d_str], 0.0)
        hist_days += int(has_s)
        series.append({"date": d_str, "label": label, "gb": round(eg_d, 2), "relay_gb": round(rl_d, 2), "missing": not has_s})
    return series, hist_days


def _build_runway(nodes_stats, usage_dict, active_nodes, breaker_pct, br_ratio, daily_series, tot_today, tot_month, tot_total, cycle):
    host_meta = {}
    for n in active_nodes or ():
        h = n.get("host") or n.get("ip")
        if h:
            role = "relay" if n.get("role") in ("relay", "standalone") else "exit"
            if h not in host_meta or role == "exit":
                host_meta[h] = {"name": str(n.get("name") or h), "role": role}
    topo = []
    for h, st in nodes_stats.items():
        tg, ug = _safe_nonneg_float(st.get("total_gb"), 0.0), _safe_nonneg_float(st.get("used_gb"), 0.0)
        if tg <= 0:
            continue
        meta = host_meta.get(h) or {"name": str(((usage_dict or {}).get(h) or {}).get("name") or h), "role": "exit"}
        bl = round(tg * br_ratio, 2)
        topo.append({"host": h, "name": meta["name"], "role": meta["role"], "used_gb": round(ug, 2), "total_gb": round(tg, 2), "used_pct": round(min(100.0, (ug / tg) * 100.0), 1), "bill_remaining_gb": max(0.0, round(tg - ug, 2)), "breaker_limit_gb": bl, "safe_before_breaker_gb": max(0.0, round(bl - ug, 2)), "tripped": bool(ug >= bl)})
    topo.sort(key=lambda x: (x["safe_before_breaker_gb"], x["bill_remaining_gb"], -x["used_pct"]))
    l7 = [x["gb"] for x in daily_series[-7:] if not x["missing"]]
    avg_7d = round(sum(l7) / len(l7), 2) if l7 else round(tot_today, 2)
    eff_rem = min((x["bill_remaining_gb"] for x in topo), default=max(0.0, round(tot_total - tot_month, 2)))
    safe_br = min((x["safe_before_breaker_gb"] for x in topo), default=max(0.0, round(tot_total * br_ratio - tot_month, 2)))
    c_rem, bn = cycle["days_remaining"], topo[0] if topo else None
    proj = round(safe_br / avg_7d, 1) if avg_7d >= 0.05 else None
    ref_pct = bn["used_pct"] if bn else (round(min(100.0, (tot_month / tot_total) * 100.0), 1) if tot_total > 0 else 0.0)
    return {"breaker_pct": breaker_pct, "effective_remaining_gb": eff_rem, "safe_before_breaker_gb": safe_br, "avg_7d_gb": avg_7d, "daily_budget_gb": round(safe_br / max(1, int(c_rem or 1)), 2) if safe_br > 0 else 0.0, "projected_days_to_breaker": proj, "will_hit_breaker": bool(topo and (safe_br <= 0 or (proj is not None and c_rem > 0 and proj < c_rem))), "pace_delta_pct": round(ref_pct - cycle["elapsed_pct"], 1), "bottleneck_node": bn, "topology": topo}


def aggregate_all_traffic_stats(usage_dict: Dict[str, Any], history: Dict[str, Any], now: Optional[datetime.datetime] = None, active_nodes: Optional[List[Dict[str, Any]]] = None, breaker_threshold_pct: Optional[float] = None) -> Dict[str, Any]:
    now = now or datetime.datetime.now(CN_TZ)
    try:
        bp = 85.0 if breaker_threshold_pct is None else float(breaker_threshold_pct)
    except (TypeError, ValueError):
        bp = 85.0
    breaker_pct = round(max(1.0, min(100.0, bp if math.isfinite(bp) else 85.0)), 1)
    ck = _fast_key((usage_dict, history, now.date().toordinal(), active_nodes, breaker_pct))
    hit = _AGG_CACHE.get(ck)
    if hit is not None:
        _AGG_CACHE.move_to_end(ck)
        out = marshal.loads(hit)
        out["updated_at"] = now.isoformat()
        return out

    win = _date_window(now.date())
    active_h, egress_h = set(), set()
    for n in active_nodes or ():
        h = n.get("host") or n.get("ip")
        if h:
            active_h.add(h)
            if n.get("role") not in ("relay", "standalone"):
                egress_h.add(h)
    use_f, egress_h = bool(active_h), egress_h or set(active_h)
    nodes_stats, pg, pc = {}, None, None
    t_td = t_yd = t_wk = t_mo = t_yr = t_tot = 0.0
    has_os = has_cl = False
    for k, v in (usage_dict or {}).items():
        if str(k).startswith("_") or not isinstance(v, dict):
            continue
        has_os, has_cl = has_os or v.get("source") == "host_os", has_cl or v.get("source") != "host_os"
        if use_f and k not in active_h:
            continue
        st = compute_node_stats(k, v, history, now=now, _win=win)
        nodes_stats[k] = st
        if (k in egress_h) if use_f else True:
            t_td, t_yd, t_wk, t_mo, t_yr, t_tot = t_td + st["today_gb"], t_yd + st["yesterday_gb"], t_wk + st["this_week_gb"], t_mo + st["this_month_gb"], t_yr + st["this_year_gb"], t_tot + st["total_gb"]
            if pc is None or st["total_gb"] > pc.get("total_gb", 0):
                pc, pg = st, {**st["guidance"], "total_gb": st["total_gb"]}
    if pg is None:
        first = next(iter(nodes_stats.values()), None)
        pg = {**first["guidance"], "total_gb": first["total_gb"]} if first else generate_usage_guidance(t_mo, t_tot, "", "", t_td, now=now)
    if pg and t_tot > 0:
        tt_r, tm_r, dr = round(t_tot, 2), round(t_mo, 2), pg.get("days_remaining", 30)
        rem = max(0.0, round(tt_r - tm_r, 2))
        db = round(rem / dr, 2) if dr > 0 else 0.0
        pace, badge, text, ratio = _pace_message(t_mo, t_tot, rem, db, round(t_td, 2), dr)
        pg.update(remaining_gb=rem, daily_budget_gb=db, total_gb=tt_r, pacing_ratio=round(ratio, 2), today_used_gb=round(t_td, 2), pace=pace, badge=badge, text=text)

    min_rl, bn_rl = None, None
    for n in active_nodes or ():
        h = (n.get("host") or n.get("ip")) if n.get("role") == "relay" else None
        if h and h in nodes_stats:
            rr = nodes_stats[h]["guidance"].get("remaining_gb", 0.0)
            if min_rl is None or rr < min_rl:
                min_rl, bn_rl = rr, n.get("name") or h
    if pg and min_rl is not None and min_rl < pg.get("remaining_gb", float("inf")):
        cr, dr = pg["remaining_gb"], pg.get("days_remaining")
        sfx = f"（离重置还有 {dr} 天{'，账单周期即将切换，建议保留安全余量避免超量计费' if dr <= 2 else ''}）" if isinstance(dr, int) and dr >= 0 else ""
        pg.update(bottleneck={"is_relay_bottleneck": True, "relay_name": bn_rl, "relay_remaining_gb": min_rl, "egress_remaining_gb": cr}, pace="warn", badge="跳板短板预警", text=f"链路受中转跳板「{bn_rl}」配额限制，实际有效可用仅剩 {min_rl} GB （落地机尚余 {cr} GB）{sfx}，请优先留意跳板流量。")

    cycle = _cycle_info(usage_dict, pc, pg, now.date())
    eg_l = [k for k in nodes_stats if (k in egress_h if use_f else True)] or list(nodes_stats.keys())
    series, hdays = _build_daily_series(win[0], history.get("nodes", {}) if isinstance(history, dict) else {}, eg_l, [k for k in nodes_stats if use_f and k not in egress_h])
    result = {
        "total": {
            "today_gb": round(t_td, 2), "yesterday_gb": round(t_yd, 2), "this_week_gb": round(t_wk, 2), "this_month_gb": round(t_mo, 2), "this_year_gb": round(t_yr, 2), "total_quota_gb": round(t_tot, 2),
            "guidance": pg, "cycle": cycle, "daily_series": series, "runway": _build_runway(nodes_stats, usage_dict, active_nodes, breaker_pct, breaker_pct / 100.0, series, t_td, t_mo, t_tot, cycle),
            "data_meta": {"source": "host_os" if (has_os and not has_cl) else ("cloud_api" if has_cl else "unknown"), "usage_ts": usage_dict.get("_ts") if isinstance(usage_dict, dict) else None, "history_days": hdays, "has_quota": bool(t_tot > 0)},
        },
        "nodes": nodes_stats, "updated_at": now.isoformat(),
    }
    try:
        _AGG_CACHE[ck] = marshal.dumps(result)
        if len(_AGG_CACHE) > _AGG_CACHE_MAX:
            _AGG_CACHE.popitem(last=False)
    except ValueError:
        pass
    return result
