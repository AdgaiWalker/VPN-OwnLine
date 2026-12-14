#!/usr/bin/env python3
"""Thin Go launcher shim for Evergreen OwnLine local CLI and setup UI."""
from __future__ import annotations

import os
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent


def _prepare_stdio_and_argv(argv=None):
    if sys.stdout is None:
        sys.stdout = open(os.devnull, "w", encoding="utf-8", errors="replace")
    if sys.stderr is None:
        sys.stderr = open(os.devnull, "w", encoding="utf-8", errors="replace")
    for s in (sys.stdout, sys.stderr):
        if hasattr(s, "reconfigure"):
            try:
                s.reconfigure(encoding="utf-8", errors="replace")
            except Exception:
                pass
    argv_list = list(sys.argv[1:] if argv is None else argv)
    cleaned = [a for a in argv_list if not str(a).startswith("-psn_")]
    if getattr(sys, "frozen", False):
        return cleaned or ["ui"]
    return cleaned


def resolve_go_command(argv, *, root=ROOT, which_fn=shutil.which):
    base = Path(root)
    bin_name = "ownline.exe" if os.name == "nt" else "ownline"
    candidates = [base / "go" / "bin" / bin_name, base / bin_name]
    for cand in candidates:
        if cand.is_file():
            return [str(cand), *argv], base
    go_bin = which_fn("go")
    if go_bin:
        cmd = [go_bin, "run"]
        if (base / "go" / "vendor").is_dir():
            cmd.append("-mod=vendor")
        cmd.extend(["./cmd/ownline", *argv])
        return cmd, base / "go"
    return None, base


def main(argv=None) -> int:
    args = _prepare_stdio_and_argv(argv)
    cmd, cwd = resolve_go_command(args)
    if cmd is None:
        sys.stderr.write("未找到已编译的 ownline 二进制文件或 Go 工具链。请直接下载官方 OwnLine-Setup 安装包或安装 Go 后重试。\n")
        return 1
    env = dict(os.environ, CGO_ENABLED="0", GOPROXY="off")
    res = subprocess.run(cmd, cwd=str(cwd), env=env, check=False)
    return int(res.returncode)


if __name__ == "__main__":
    raise SystemExit(main())
