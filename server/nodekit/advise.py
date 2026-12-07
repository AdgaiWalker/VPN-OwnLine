"""决策提示：纯函数评估节点适用场景与建议操作。"""
GOOD_AI = {"US", "SG", "JP", "KR", "TW", "HK"}
BAD_TEXT = {
    "port": "端口没放行", "tls": "服务没起来", "proxy": "机器活着但代理不通",
    "role_mismatch": "出去还是国内 IP，帮不上忙", "landing": "连不上落地", "blocked": "可能被墙了", "timeout": "安装超时",
}


def _evaluate_action(node, status, iphealth, nodes):
    country = (node.get("exit_country") or node.get("country") or "").upper()
    if (node.get("source") or "builtin") == "external" or (node.get("role") or "exit") in ("relay", "standalone") or country == "CN" or not status or status.get("ok") is False:
        return None, ""
    ms, cn_ms, cn_blocked = status.get("ms"), status.get("cn_ms"), status.get("cn_ok") is False
    eff_ms = cn_ms if cn_ms is not None else ms
    if node.get("hy2_enabled") is False and (cn_blocked or (eff_ms is not None and eff_ms >= 220)):
        return "awaken_hy2", "检测到延迟偏高或直连受阻，建议开启 HY2 极速通道抗丢包"
    if not (node.get("isp") or node.get("isp_proxy")) and isinstance(iphealth, dict) and (iphealth.get("hosting") or iphealth.get("proxy")):
        return "mount_isp", "当前出口为机房 IP，访问 ChatGPT/Claude 易风控，建议挂载静态住宅 IP"
    has_relay = any(isinstance(o, dict) and (o.get("role") == "relay" or (o.get("country") or "").upper() == "CN") for o in (nodes or ()))
    if not has_relay and (cn_blocked or (cn_ms is not None and cn_ms >= 220) or (ms is not None and ms >= 300)):
        return "add_relay", "直连延迟偏高，可接入国内中转专线降低晚高峰丢包"
    return None, ""


def advise(node, status=None, usage=None, iphealth=None, nodes=None):
    def _pack(text, reason, level, allow_action=False):
        action, hint = _evaluate_action(node, status, iphealth, nodes) if allow_action else (None, "")
        return {"text": text, "reason": reason, "level": level, "action": action, "action_hint": hint}

    health = node.get("health")
    if health in BAD_TEXT:
        return _pack(BAD_TEXT[health], f"自测：{node.get('health_detail') or health}", "bad")
    if (node.get("source") or "builtin") == "external":
        return _pack("外部节点，未验证", "别人的机器，我们测不了它真通不通", "warn")
    if not status:
        return _pack("等待探测", "探活还没跑", "warn")
    if status.get("ok") is False:
        label = BAD_TEXT.get(status.get("reason") or "port", "服务不通")
        return _pack(label, f"海外探活失败：{label}", "bad")
    if status.get("cn_ok") is False:
        label = BAD_TEXT.get(status.get("cn_reason") or "port", "连接异常")
        return _pack("国内连不上（可能被墙）", f"海外在线，但国内探活失败：{label}", "bad", True)

    ms, country = status.get("ms"), node.get("exit_country") or ""
    parts = ([f"延迟 {ms}ms"] if ms is not None else []) + ([f"国内 {status['cn_ms']}ms"] if status.get("cn_ms") is not None else [])
    if country:
        parts.append(f"出口 {country}")
    if usage and usage.get("total"):
        parts.append(f"本月 {(usage.get('used') or 0):.1f}/{usage['total']:.0f} GB")
    reason = " · ".join(parts)
    if usage and usage.get("total") and ((usage.get("used") or 0) / usage["total"]) >= 0.9:
        return _pack("流量快用完", reason, "warn")
    if ms is None:
        return _pack("日常可用", reason, "good", True)
    if ms <= 300:
        return _pack("AI 首选" if (country in GOOD_AI or not country) else "日常可用", reason, "good", True)
    return _pack("日常可用，AI 偏慢" if ms < 600 else "能连，但慢", reason, "warn", True)
