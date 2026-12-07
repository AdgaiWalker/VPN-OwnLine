#!/usr/bin/env python3
"""腾讯云流量包防爆熔断器（纯标准库，零外部依赖）。"""
import json
import math
import os
import subprocess
import tempfile
from datetime import datetime, timezone

from . import provenance as prov_mod

for _m in ("repair", "logger"):
    try:
        globals()[_m] = __import__(f"{__package__}.{_m}", fromlist=[_m]) if __package__ else __import__(_m)
    except ImportError:
        try:
            globals()[_m] = __import__(_m)
        except ImportError:
            globals()[_m] = None

DEFAULT_WARNING_PCT = 75.0
DEFAULT_TRIPPED_PCT = 85.0
DEFAULT_PACKAGE_SIZE = 1024 ** 4
QUOTA_STATE_FILE = os.environ.get("QUOTA_STATE_FILE", "/opt/web-data/quota_state.json")
QUOTA_SETTINGS_FILE = os.path.join(os.environ.get("LADDER_DATA", "/opt/web-data"), "quota_settings.json")
MAX_USAGE_AGE_SECONDS = 30 * 60
_FILE_CACHE = {}
_EMPTY_FROZEN = frozenset()


def _cached_json(path):
    try:
        st = os.stat(path)
        sig = (st.st_dev, st.st_ino, st.st_mtime_ns, st.st_size)
    except OSError:
        _FILE_CACHE.pop(path, None)
        return None
    hit = _FILE_CACHE.get(path)
    if hit is not None and hit[0] == sig:
        return hit[1]
    try:
        with open(path, encoding="utf-8") as f:
            data = json.load(f)
        _FILE_CACHE[path] = (sig, data)
        return data
    except (OSError, ValueError, TypeError):
        _FILE_CACHE.pop(path, None)
        return None


def quota_threshold(path=None):
    data = _cached_json(path or QUOTA_SETTINGS_FILE)
    if isinstance(data, dict):
        v = data.get("threshold")
        if not isinstance(v, bool) and isinstance(v, int) and 1 <= v <= 100:
            return v
    return int(DEFAULT_TRIPPED_PCT)


def save_quota_threshold(value, path=None):
    if isinstance(value, bool) or not isinstance(value, int) or not 1 <= value <= 100:
        raise ValueError("保护阈值必须是 1 到 100 的整数")
    path = path or QUOTA_SETTINGS_FILE
    d = os.path.dirname(os.path.abspath(path))
    os.makedirs(d, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix=".quota-settings-", dir=d)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            json.dump({"threshold": value}, f)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp, path)
        _FILE_CACHE.pop(path, None)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


def usage_is_fresh(usage, now=None):
    try:
        stamp = datetime.fromisoformat(str(usage["_ts"]).replace("Z", "+00:00"))
        if stamp.tzinfo is None:
            return False
        return -300 <= ((now or datetime.now(timezone.utc)) - stamp).total_seconds() <= MAX_USAGE_AGE_SECONDS
    except (KeyError, TypeError, ValueError, OverflowError):
        return False


def stopped_hosts_frozen(state_file=None):
    data = _cached_json(state_file or QUOTA_STATE_FILE)
    return frozenset(data.get("stopped_ips") or ()) if isinstance(data, dict) else _EMPTY_FROZEN


def stopped_hosts(state_file=None):
    return set(stopped_hosts_frozen(state_file))


def parse_reset_day(val):
    if val is None or val == "" or isinstance(val, bool):
        return None
    if isinstance(val, int):
        return val if 1 <= val <= 31 else None
    if isinstance(val, float):
        iv = int(val) if math.isfinite(val) else 0
        return iv if math.isfinite(val) and 1 <= iv <= 31 and iv == val else None
    if isinstance(val, str):
        val = val.strip()
        parts = val.split("T")[0].split(" ")[0].split("-")
        if len(parts) >= 3:
            try:
                day = datetime.strptime("-".join(parts[:3]), "%Y-%m-%d").day
                return day if 1 <= day <= 31 else None
            except ValueError:
                return None
        if val.isascii() and val.isdigit():
            return int(val) if 1 <= int(val) <= 31 else None
    return None


def reconcile_billing(panel_gb, official_gb, *, panel_reset_day=None, official_reset_day=None):
    pr, or_ = round(float(panel_gb), 3), round(float(official_gb), 3)
    if not (math.isfinite(pr) and math.isfinite(or_) and pr >= 0 and or_ >= 0):
        raise ValueError("流量数值必须是非负数字")
    delta_gb = round(pr - or_, 3)
    delta_pct = round((abs(delta_gb) / or_) * 100.0, 2) if or_ > 0 else (0.0 if pr == 0 else 100.0)
    p_day = parse_reset_day(panel_reset_day) if panel_reset_day not in (None, "") else None
    o_day = None
    if official_reset_day not in (None, ""):
        o_day = parse_reset_day(official_reset_day)
        if o_day is None:
            raise ValueError("账单重置日须为 1 到 31 的整数")
    rm = (p_day == o_day) if (p_day is not None and o_day is not None) else None
    st = "aligned" if (delta_pct <= 5.0 and rm is not False) else ("minor_drift" if delta_pct <= 15.0 else "discrepancy")
    return {"panel_gb": pr, "official_gb": or_, "delta_gb": delta_gb, "delta_pct": delta_pct, "panel_reset_day": p_day, "official_reset_day": o_day, "reset_day_match": rm, "status": st}


def supports_quota_control(node):
    return node.get("quota_control_managed") is True and node.get("source") not in ("external", "reverse_join") and not prov_mod.is_windows(node)


def controllable_hosts(nodes):
    grouped = {}
    for n in nodes or ():
        if n.get("host"):
            grouped.setdefault(n["host"], []).append(n)
    return {h for h, items in grouped.items() if all(supports_quota_control(n) for n in items)}


def _unknown_eval():
    return {"status": "unknown", "percent": None, "used_gb": None, "total_gb": None, "used_bytes": None, "total_bytes": None, "is_tripped": False, "is_warning": False, "reason": "无用量数据", "reset_day": None}


def evaluate_instance_quota(instance_data, warning_pct=DEFAULT_WARNING_PCT, tripped_pct=DEFAULT_TRIPPED_PCT):
    if not isinstance(instance_data, dict):
        return _unknown_eval()
    try:
        if "used" in instance_data or "total" in instance_data:
            ug, tg = float(instance_data["used"]), float(instance_data["total"])
            ub, tb = int(ug * 1073741824), int(tg * 1073741824)
        else:
            pkg = instance_data["traffic_package"]
            ub, tb = int(pkg["used_bytes"]), int(pkg["total_bytes"])
            ug, tg = ub / 1073741824, tb / 1073741824
        if not (math.isfinite(ug) and math.isfinite(tg) and ug >= 0 and tg > 0):
            raise ValueError("无效用量")
        pct = round((ug / tg) * 100, 1)
    except (KeyError, TypeError, ValueError, OverflowError):
        return _unknown_eval()
    if pct >= tripped_pct:
        st, tr, wr, rsn = "tripped", True, True, f"已消耗 {pct:.1f}%，达到保护阈值 {tripped_pct:.0f}%"
    elif pct >= warning_pct:
        st, tr, wr, rsn = "warning", False, True, f"已消耗 {pct:.1f}% 超过警戒线 {warning_pct:.0f}%，请留意流量余量"
    else:
        st, tr, wr, rsn = "normal", False, False, f"用量正常 ({pct:.1f}%)"
    return {"status": st, "percent": pct, "used_gb": ug, "total_gb": tg, "used_bytes": ub, "total_bytes": tb, "is_tripped": tr, "is_warning": wr, "reason": rsn, "reset_day": parse_reset_day(instance_data.get("reset_day") or instance_data.get("end"))}


def evaluate_all(usage_json_data, warning_pct=None, tripped_pct=None):
    tripped_pct = quota_threshold() if tripped_pct is None else tripped_pct
    warning_pct = max(0, tripped_pct - 10) if warning_pct is None else warning_pct
    fresh = usage_is_fresh(usage_json_data)
    results, any_t, any_w = {}, False, False
    for ip, data in (usage_json_data or {}).items():
        if ip.startswith("_") or not isinstance(data, dict):
            continue
        ev = evaluate_instance_quota(data if fresh else None, warning_pct=warning_pct, tripped_pct=tripped_pct)
        if ev["reset_day"] is None:
            ev["reset_day"] = parse_reset_day(data.get("reset_day") or data.get("end"))
        ev["name"] = data.get("name") or ip
        results[ip] = ev
        any_t, any_w = any_t or ev["is_tripped"], any_w or ev["is_warning"]
    results["_summary"] = {"any_tripped": any_t, "any_warning": any_w, "watermarks": {"warning": int(warning_pct), "tripped": int(tripped_pct)}}
    return results


def is_node_circuit_broken(node_host, usage_json_data, tripped_pct=None):
    if not node_host:
        return False
    if node_host in stopped_hosts_frozen():
        return True
    if not usage_is_fresh(usage_json_data):
        return False
    data = usage_json_data.get(node_host)
    return bool(data and evaluate_instance_quota(data, tripped_pct=quota_threshold() if tripped_pct is None else tripped_pct)["is_tripped"])


def _control_node_proxy(node, start, runner, master_secret=None, cfg_path=None):
    if not repair or prov_mod.is_windows(node):
        return subprocess.CompletedProcess([], 77, "", "服务控制不可用")
    execute = lambda n, cmd, **kw: repair.execute_remote(n, cmd, runner=runner, **kw)
    ok, reason, snapshot = prov_mod.verify_target(node, execute, master_secret, cfg_path=cfg_path)
    if not ok:
        return subprocess.CompletedProcess([], 77, "", "服务归属核验失败：" + reason)
    body = (
        "rm -f /var/lib/ownline/quota-paused\nif systemctl start sing-box && systemctl is-active --quiet sing-box; then exit 0; "
        "else touch /var/lib/ownline/quota-paused; systemctl stop sing-box >/dev/null 2>&1 || true; exit 1; fi"
        if start else
        "install -d -m 700 /var/lib/ownline && touch /var/lib/ownline/quota-paused && "
        "systemctl stop sing-box && state=$(systemctl show sing-box -p ActiveState --value) && "
        "case \"$state\" in inactive|failed) exit 0 ;; *) exit 1 ;; esac"
    )
    return execute(node, prov_mod.guarded_script(node, snapshot, body, wait=5), timeout=15)


def stop_node_proxy(node, runner=subprocess.run, master_secret=None, cfg_path=None):
    return _control_node_proxy(node, False, runner, master_secret, cfg_path)


def start_node_proxy(node, runner=subprocess.run, master_secret=None, cfg_path=None):
    return _control_node_proxy(node, True, runner, master_secret, cfg_path)


def enforce_quota(nodes, usage_data, runner=subprocess.run, state_file=QUOTA_STATE_FILE, master_secret=None):
    stopped_ips = stopped_hosts(state_file)
    if not usage_is_fresh(usage_data):
        return []
    threshold, actions, by_host = quota_threshold(), [], {}
    for n in nodes or ():
        if n.get("host"):
            by_host.setdefault(n["host"], []).append(n)
    eligible = controllable_hosts(nodes)
    for host, host_nodes in by_host.items():
        if host not in eligible:
            continue
        node = host_nodes[0]
        ev = evaluate_instance_quota((usage_data or {}).get(host), tripped_pct=threshold)
        if ev["status"] == "unknown":
            continue
        if ev["is_tripped"] and host not in stopped_ips:
            action, fn = "stop", stop_node_proxy
        elif not ev["is_tripped"] and host in stopped_ips:
            action, fn = "start", start_node_proxy
        else:
            continue
        error = None
        try:
            res = fn(node, runner=runner, master_secret=master_secret)
            if res is None or res.returncode != 0:
                error = "远程命令未成功" if res is None else f"远程命令返回码 {res.returncode}"
        except Exception as exc:
            error = f"远程命令异常 ({type(exc).__name__})"
        if error:
            if logger:
                logger.log("ERROR", "QUOTA", f"节点 [{node.get('name', host)}] {action} 失败：{error}，保留原状态，下次重试")
            actions.append({"ip": host, "name": node.get("name"), "action": action, "percent": ev["percent"], "ok": False, "error": error})
            continue
        (stopped_ips.add if action == "stop" else stopped_ips.discard)(host)
        if logger:
            msg = f"节点 [{node.get('name', host)}] 已消耗 {ev['percent']}% 达到保护线 {threshold}%，已暂停代理" if action == "stop" else f"节点 [{node.get('name', host)}] 流量用量已恢复正常 ({ev['percent']}%)，已重新拉起服务"
            logger.log("WARN" if action == "stop" else "INFO", "QUOTA", msg)
        actions.append({"ip": host, "name": node.get("name"), "action": action, "percent": ev["percent"]})
    try:
        os.makedirs(os.path.dirname(os.path.abspath(state_file)), exist_ok=True)
        tmp = state_file + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump({"stopped_ips": sorted(stopped_ips)}, f, ensure_ascii=False, indent=2)
        os.replace(tmp, state_file)
        _FILE_CACHE.pop(state_file, None)
    except Exception:
        pass
    return actions
