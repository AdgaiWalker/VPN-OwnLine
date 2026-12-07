#!/usr/bin/env python3
"""External SLA and stealth verification prober + 7-day rolling aggregator."""
from __future__ import annotations

import argparse, datetime, ipaddress, json, math, ssl, subprocess, time, urllib.error, urllib.request
from pathlib import Path
from typing import Any, Dict, List, Optional

ROOT = Path(__file__).resolve().parents[2]
CN_TZ = datetime.timezone(datetime.timedelta(hours=8))
DEFAULT_HISTORY_PATH = ROOT / ".ops-private" / "external_probe_history.jsonl"


def _is_ip(value: str) -> bool:
    try:
        ipaddress.ip_address(value.strip()); return True
    except Exception:
        return False


def _percentile(sorted_vals: List[float], pct: float) -> Optional[float]:
    if not sorted_vals:
        return None
    idx = max(0, min(len(sorted_vals) - 1, math.ceil((pct / 100.0) * len(sorted_vals)) - 1))
    return round(sorted_vals[idx], 1)


def probe_once(
    url: str, *, socks5: Optional[str] = None, isp_expected_ip: Optional[str] = None,
    timeout: float = 10.0, insecure: bool = False, now: Optional[datetime.datetime] = None,
) -> Dict[str, Any]:
    now = now or datetime.datetime.now(CN_TZ)
    ctx = ssl._create_unverified_context() if insecure else ssl.create_default_context()
    req = urllib.request.Request(url, method="GET", headers={"User-Agent": "OwnLine-SLA-Probe/1.0"})
    status, headers, error, t0 = 0, {}, "", time.monotonic()
    try:
        with urllib.request.urlopen(req, timeout=timeout, context=ctx) as resp:
            status, headers = int(resp.status), {k.lower(): v for k, v in resp.headers.items()}
            resp.read(256)
    except urllib.error.HTTPError as exc:
        status, headers = int(exc.code), {k.lower(): v for k, v in (exc.headers.items() if exc.headers else [])}
    except Exception as exc:
        error = str(exc)
    rtt_ms = round((time.monotonic() - t0) * 1000.0, 1)
    server_hdr = headers.get("server", "")
    https_ok = 200 <= status < 500
    stealth_ok = bool(https_ok and "caddy" not in server_hdr.lower())
    proxy_ok, proxy_ms, exit_ip, isp_leak = None, None, "", False

    if socks5:
        proxy_ok = False
        for check_url in ("https://api.ipify.org", "https://ipv4.icanhazip.com"):
            res = subprocess.run(
                ["curl", "-fsS", "--max-time", str(timeout), "--socks5-hostname", socks5, "-w", "\n%{time_starttransfer}", check_url],
                capture_output=True, text=True, check=False,
            )
            lines = [ln.strip() for ln in (res.stdout or "").splitlines() if ln.strip()]
            if res.returncode == 0 and lines and _is_ip(lines[0]):
                exit_ip, proxy_ok = lines[0], True
                if len(lines) >= 2:
                    try:
                        proxy_ms = round(float(lines[-1]) * 1000.0, 1)
                    except ValueError:
                        pass
                break
        if isp_expected_ip and exit_ip and exit_ip != isp_expected_ip.strip():
            isp_leak = True

    return {
        "ts": now.isoformat(), "url": url, "ok": https_ok and (proxy_ok if socks5 else True) and not isp_leak,
        "https_ok": https_ok, "status": status, "rtt_ms": rtt_ms, "server_header": server_hdr,
        "stealth_ok": stealth_ok, "socks5": socks5 or "", "proxy_ok": proxy_ok,
        "proxy_ms": proxy_ms, "exit_ip": exit_ip, "isp_leak": isp_leak, "error": error,
    }


def append_record(record: Dict[str, Any], path: Path = DEFAULT_HISTORY_PATH) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("a", encoding="utf-8") as fh:
        fh.write(json.dumps(record, ensure_ascii=False) + "\n")


def load_records(path: Path = DEFAULT_HISTORY_PATH) -> List[Dict[str, Any]]:
    if not path.exists():
        return []
    out: List[Dict[str, Any]] = []
    for raw in path.read_text(encoding="utf-8").splitlines():
        if s := raw.strip():
            try:
                if isinstance(item := json.loads(s), dict):
                    out.append(item)
            except json.JSONDecodeError:
                pass
    return out


def summarize_history(records: List[Dict[str, Any]], *, days: int = 7, now: Optional[datetime.datetime] = None) -> Dict[str, Any]:
    now = now or datetime.datetime.now(CN_TZ)
    if days and days > 0:
        cutoff, filtered = now - datetime.timedelta(days=days), []
        for rec in records:
            if not (ts_raw := rec.get("ts")): continue
            try:
                ts = datetime.datetime.fromisoformat(str(ts_raw))
                if (ts.replace(tzinfo=CN_TZ) if ts.tzinfo is None else ts) >= cutoff: filtered.append(rec)
            except ValueError: pass
    else: filtered = list(records)
    total = len(filtered)
    if total == 0:
        return {"window_days": days, "sample_count": 0, "ok_count": 0, "fail_count": 0, "availability_pct": 0.0, "disconnect_rate_pct": 0.0, "p50_ms": None, "p95_ms": None, "stealth_pass_rate_pct": 0.0, "isp_leak_count": 0}
    ok_c = sum(1 for r in filtered if r.get("ok") is True)
    lats = sorted(float(r["rtt_ms"]) for r in filtered if r.get("https_ok") is True and isinstance(r.get("rtt_ms"), (int, float)))
    return {"window_days": days, "sample_count": total, "ok_count": ok_c, "fail_count": total - ok_c, "availability_pct": round((ok_c / total) * 100.0, 2), "disconnect_rate_pct": round(((total - ok_c) / total) * 100.0, 2), "p50_ms": _percentile(lats, 50.0), "p95_ms": _percentile(lats, 95.0), "stealth_pass_rate_pct": round((sum(1 for r in filtered if r.get("stealth_ok") is True) / total) * 100.0, 2), "isp_leak_count": sum(1 for r in filtered if r.get("isp_leak") is True)}


def main() -> int:
    p = argparse.ArgumentParser(description="Run external SLA probe and summarize rolling availability.")
    for flg in ("--url", "--socks5", "--isp-expected-ip"): p.add_argument(flg)
    p.add_argument("--out", default=str(DEFAULT_HISTORY_PATH)); p.add_argument("--days", type=int, default=7)
    p.add_argument("--timeout", type=float, default=10.0)
    for flg in ("--report", "--insecure", "--json"): p.add_argument(flg, action="store_true")
    a = p.parse_args(); out_p = Path(a.out); rec = None
    if a.url:
        rec = probe_once(a.url, socks5=a.socks5, isp_expected_ip=a.isp_expected_ip, timeout=a.timeout, insecure=a.insecure)
        append_record(rec, out_p)
    summary = summarize_history(load_records(out_p), days=a.days) if (a.report or not a.url) else None
    if a.json: print(json.dumps({k: v for k, v in (("probe", rec), ("summary", summary)) if v is not None}, ensure_ascii=False, indent=2))
    else:
        if rec is not None: print(f"PROBE ok={rec['ok']} status={rec['status']} rtt_ms={rec['rtt_ms']} stealth_ok={rec['stealth_ok']} server={rec['server_header'] or '-'}")
        if summary is not None: print(f"REPORT window={summary['window_days']}d samples={summary['sample_count']} avail={summary['availability_pct']}% disconnect={summary['disconnect_rate_pct']}% p50={summary['p50_ms']}ms p95={summary['p95_ms']}ms stealth={summary['stealth_pass_rate_pct']}% leaks={summary['isp_leak_count']}")
    return 1 if (rec is not None and not rec["ok"]) else 0


if __name__ == "__main__":
    raise SystemExit(main())
