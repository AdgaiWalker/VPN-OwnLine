#!/usr/bin/env python3
"""Offline P0 baseline collector: web sizes, CLI cold-start latency, Go binary sizes, and redacted local event counts."""
from __future__ import annotations

import json
import os
import shutil
import statistics
import subprocess
import sys
import tempfile
import time
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent


def _median_ms(cmd: list[str], env: dict[str, str], runs: int = 3) -> float:
    samples = []
    for _ in range(runs):
        t0 = time.perf_counter()
        res = subprocess.run(cmd, cwd=str(ROOT), env=env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=20, check=False)
        if res.returncode != 0:
            return -1.0
        samples.append((time.perf_counter() - t0) * 1000.0)
    return round(statistics.median(samples), 2)


def _summarize_diag_counts(path: Path) -> dict:
    if not path.is_file():
        return {"present": False, "total_events": 0, "by_event": {}, "by_severity": {}}
    by_event: Counter[str] = Counter()
    by_sev: Counter[str] = Counter()
    total = 0
    for line in path.read_text(encoding="utf-8", errors="replace").splitlines():
        if not line.strip():
            continue
        try:
            rec = json.loads(line)
        except ValueError:
            continue
        if isinstance(rec, dict):
            total += 1
            by_event[str(rec.get("event") or "unknown")] += 1
            by_sev[str(rec.get("severity") or "unknown")] += 1
    return {
        "present": True,
        "total_events": total,
        "by_severity": dict(by_sev),
        "top_events": dict(by_event.most_common(10)),
    }


def collect() -> dict:
    web_sizes = {}
    for name in ("index.html", "local-setup.html", "local-vault.html", "change-password.html"):
        p = ROOT / "web" / name
        if p.is_file():
            web_sizes[name] = p.stat().st_size

    venv_py = ROOT / ".venv" / "bin" / "python"
    py_bin = str(venv_py) if venv_py.is_file() else sys.executable

    with tempfile.TemporaryDirectory() as td:
        env = dict(os.environ, OWNLINE_NO_BOOTSTRAP="1", OWNLINE_DIAG_LOG=str(Path(td) / "diag.jsonl"), OWNLINE_LOCAL_STATE=str(Path(td) / "state.json"))
        py_doctor_ms = _median_ms([py_bin, "-B", str(ROOT / "ownline.py"), "doctor", "--json"], env)

        go_metrics: dict = {"available": shutil.which("go") is not None}
        if go_metrics["available"]:
            go_env = dict(os.environ, CGO_ENABLED="0")
            bins = {}
            for name in ("ownline", "ownlined", "ownline-desktop"):
                out = Path(td) / name
                res = subprocess.run(["go", "build", "-ldflags=-s -w", "-o", str(out), f"./cmd/{name}"], cwd=str(ROOT / "go"), env=go_env, capture_output=True, text=True, timeout=60, check=False)
                if res.returncode == 0 and out.is_file():
                    bins[name] = out.stat().st_size
            go_metrics["binary_bytes_stripped"] = bins
            if "ownline" in bins:
                go_metrics["doctor_median_ms"] = _median_ms([str(Path(td) / "ownline"), "doctor", "--json"], env)

    local_diag = _summarize_diag_counts(ROOT / ".ops-private" / "local_diag.jsonl")
    ux_present = any((ROOT / p).is_file() for p in (".ops-private/ux_episodes.jsonl", ".ops-private/feedback.jsonl"))

    return {
        "schema_version": 1,
        "web_bundle_bytes": web_sizes,
        "python_cli_doctor_median_ms": py_doctor_ms,
        "go_scaffold": go_metrics,
        "local_diag_summary": local_diag,
        "local_ux_episodes_or_feedback_present": ux_present,
    }


def main() -> int:
    print(json.dumps(collect(), ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
