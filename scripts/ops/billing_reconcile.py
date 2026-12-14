#!/usr/bin/env python3
"""Reconcile OwnLine panel traffic totals against official cloud billing exports."""
from __future__ import annotations

import argparse, csv, json, re, sys
from pathlib import Path
from typing import Any, Dict, Optional


def parse_reset_day(value: Any) -> Optional[int]:
    if value is None or isinstance(value, bool):
        return None
    if isinstance(value, int):
        return value if 1 <= value <= 31 else None
    s = str(value).strip()
    if not s:
        return None
    if s.isdigit():
        d = int(s)
        return d if 1 <= d <= 31 else None
    m = re.search(r"\d{4}-\d{1,2}-(\d{1,2})", s)
    if m:
        d = int(m.group(1))
        return d if 1 <= d <= 31 else None
    return None


def reconcile_billing(
    panel_gb: float,
    official_gb: float,
    *,
    panel_reset_day: Optional[int] = None,
    official_reset_day: Optional[int] = None,
) -> Dict[str, Any]:
    p_gb = round(float(panel_gb), 3)
    o_gb = round(float(official_gb), 3)
    delta_gb = round(p_gb - o_gb, 3)
    denom = max(abs(o_gb), 1.0)
    delta_pct = round(abs(delta_gb) / denom * 100.0, 2)
    reset_match = True if (panel_reset_day is None or official_reset_day is None) else (int(panel_reset_day) == int(official_reset_day))
    if delta_pct > 15.0:
        status = "discrepancy"
    elif delta_pct > 5.0 or not reset_match:
        status = "minor_drift"
    else:
        status = "aligned"
    return {
        "status": status,
        "panel_gb": p_gb,
        "official_gb": o_gb,
        "delta_gb": delta_gb,
        "delta_pct": delta_pct,
        "reset_day_match": reset_match,
    }


def extract_panel_metrics(data: Dict[str, Any], host: Optional[str] = None) -> Dict[str, Any]:
    if not isinstance(data, dict):
        raise ValueError("Invalid panel JSON payload")
    if isinstance(data.get("total"), dict) and "this_month_gb" in data["total"]:
        panel_gb = float(data["total"]["this_month_gb"])
        nmap = data.get("nodes") if isinstance(data.get("nodes"), dict) else {}
        if host and isinstance(nmap.get(host), dict):
            return {"panel_gb": round(float(nmap[host].get("used_gb", panel_gb)), 3), "panel_reset_day": parse_reset_day(nmap[host].get("end"))}
        rday = next((parse_reset_day(v.get("end")) for v in nmap.values() if isinstance(v, dict) and v.get("end")), None)
        return {"panel_gb": round(panel_gb, 3), "panel_reset_day": rday}
    cands = [(k, v) for k, v in data.items() if not k.startswith("_") and isinstance(v, dict) and (not host or k == host)]
    if not cands:
        raise ValueError(f"No matching host entry found in panel JSON (host={host})")
    return {
        "panel_gb": round(sum(float(v.get("used") or 0.0) for _, v in cands), 3),
        "panel_reset_day": parse_reset_day(cands[0][1].get("reset_day") or cands[0][1].get("end")),
    }


def parse_official_file(path: Path) -> Dict[str, Any]:
    text = path.read_text(encoding="utf-8-sig")
    if path.suffix.lower() == ".json":
        obj = json.loads(text)
        if not isinstance(obj, dict):
            raise ValueError("Official JSON must be an object")
        gb = next((obj[k] for k in ("used_gb", "used", "traffic_gb") if obj.get(k) is not None), None)
        if gb is None:
            raise ValueError("Official JSON missing used_gb/used/traffic_gb")
        return {"official_gb": float(gb), "official_reset_day": parse_reset_day(obj.get("reset_day") or obj.get("end"))}
    rows = list(csv.DictReader(text.splitlines()))
    if not rows:
        raise ValueError("Official CSV contains no data rows")
    row = rows[-1]
    gb_val = next((float(str(row[k]).strip()) for k in ("used_gb", "UsedGB", "traffic_gb", "used", "已用流量(GB)", "流量(GB)", "Consumption") if k in row and str(row[k]).strip()), None)
    if gb_val is None:
        raise ValueError("Official CSV missing recognizable GB column")
    rday = next((parse_reset_day(row[k]) for k in ("reset_day", "ResetDay", "end", "PeriodEnd", "重置日") if k in row and str(row[k]).strip()), None)
    return {"official_gb": gb_val, "official_reset_day": rday}


def main() -> int:
    p = argparse.ArgumentParser(description="Reconcile panel traffic numbers with cloud provider billing.")
    p.add_argument("--panel-file"); p.add_argument("--panel-gb", type=float); p.add_argument("--panel-reset-day", type=int)
    p.add_argument("--host"); p.add_argument("--official-file"); p.add_argument("--official-gb", type=float)
    p.add_argument("--official-reset-day", type=int); p.add_argument("--strict", action="store_true"); p.add_argument("--json", action="store_true")
    a = p.parse_args()
    if a.panel_file: pm = extract_panel_metrics(json.loads(Path(a.panel_file).read_text(encoding="utf-8")), host=a.host); p_gb, p_r = pm["panel_gb"], (a.panel_reset_day if a.panel_reset_day is not None else pm["panel_reset_day"])
    elif a.panel_gb is not None: p_gb, p_r = a.panel_gb, a.panel_reset_day
    else: p.error("Provide --panel-file or --panel-gb")
    if a.official_file: om = parse_official_file(Path(a.official_file)); o_gb, o_r = om["official_gb"], (a.official_reset_day if a.official_reset_day is not None else om["official_reset_day"])
    elif a.official_gb is not None: o_gb, o_r = a.official_gb, a.official_reset_day
    else: p.error("Provide --official-file or --official-gb")
    res = reconcile_billing(p_gb, o_gb, panel_reset_day=p_r, official_reset_day=o_r)
    print(json.dumps(res, ensure_ascii=False, indent=2) if a.json else f"status={res['status']} panel={res['panel_gb']}GB official={res['official_gb']}GB delta={res['delta_gb']:+.3f}GB ({res['delta_pct']}%) reset_match={res['reset_day_match']}")
    return 1 if (res["status"] == "discrepancy" or (a.strict and res["status"] == "minor_drift")) else 0


if __name__ == "__main__":
    raise SystemExit(main())
