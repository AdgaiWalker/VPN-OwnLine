#!/usr/bin/env python3
"""节点全生命周期状态机与排空控制器（纯标准库，零外部依赖）。"""
import datetime
import time

DEFAULT_DRAIN_DAYS = 0
_BAD_HEALTH = frozenset({"port", "tls", "proxy", "role_mismatch", "landing", "blocked", "timeout"})


def _state(state, days_left, exp_ts, eligible, badge, reason):
    return {
        "state": state, "days_left": days_left, "expire_at_ts": exp_ts,
        "is_eligible_for_sub": eligible, "badge_text": badge, "reason": reason,
    }


def parse_timestamp(val):
    if val is None or val == "":
        return None
    if isinstance(val, (int, float)):
        return float(val)
    if isinstance(val, str):
        val = val.strip()
        if len(val) == 10 and val.count("-") == 2:
            try:
                return datetime.datetime.strptime(val, "%Y-%m-%d").replace(tzinfo=datetime.timezone.utc).timestamp()
            except Exception:
                pass
        try:
            dt = datetime.datetime.fromisoformat(val.replace("Z", "+00:00"))
            if dt.tzinfo is None:
                dt = dt.replace(tzinfo=datetime.timezone.utc)
            return dt.timestamp()
        except Exception:
            pass
    return None


def get_days_until_expiration(node, now_ts=None):
    if not isinstance(node, dict):
        return None
    exp_ts = parse_timestamp((node.get("lifecycle") or {}).get("expire_at") or node.get("expire_at"))
    if exp_ts is None:
        return None
    diff = exp_ts - (time.time() if now_ts is None else now_ts)
    return int(diff // 86400) if diff < 0 else int((diff + 86399) // 86400)


def get_lifecycle_state(node, now_ts=None, drain_days=DEFAULT_DRAIN_DAYS):
    if not isinstance(node, dict):
        return _state("disabled", None, None, False, "无效节点", "节点数据非法")
    if node.get("enabled") is False:
        return _state("disabled", None, None, False, "已停用", "管理员已停用此节点")
    lc = node.get("lifecycle") or {}
    exp_ts = parse_timestamp(lc.get("expire_at") or node.get("expire_at"))
    cur_ts = time.time() if now_ts is None else now_ts
    if lc.get("state") == "draining":
        dl = get_days_until_expiration(node, now_ts=cur_ts)
        return _state("draining", dl, exp_ts, False, f"{dl}天后下线(排空中)" if dl is not None else "优雅排空中", lc.get("drain_reason") or "人工标记优雅排空")
    if exp_ts is not None:
        diff = exp_ts - cur_ts
        dl = int(diff // 86400) if diff < 0 else int((diff + 86399) // 86400)
        if cur_ts >= exp_ts:
            return _state("expired", 0, exp_ts, False, "已过期", "服务器已过服务期")
        if diff <= drain_days * 86400:
            return _state("draining", dl, exp_ts, False, f"{dl}天后到期(已排空)", f"距离停机不足 {drain_days} 天，自动移出订阅排空")
        return _state("active", dl, exp_ts, True, f"{dl}天后到期", "正常服役中")
    return _state("active", None, None, True, "正常", "长期有效节点")


def is_in_subscription(node, now_ts=None, drain_days=DEFAULT_DRAIN_DAYS):
    if not isinstance(node, dict):
        return False
    if node.get("cleanup_pending") or node.get("health") in _BAD_HEALTH or node.get("role") == "standalone":
        return False
    return get_lifecycle_state(node, now_ts=now_ts, drain_days=drain_days)["is_eligible_for_sub"]
