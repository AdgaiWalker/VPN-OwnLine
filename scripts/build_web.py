#!/usr/bin/env python3
"""Wrapper invoking zero-npm Node.js TypeScript web synthesizer (scripts/build_web.mjs)."""
import os
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MJS = ROOT / "scripts" / "build_web.mjs"


def main() -> int:
    env = dict(os.environ, NODE_NO_WARNINGS="1")
    proc = subprocess.run(["node", str(MJS), *sys.argv[1:]], cwd=str(ROOT), env=env)
    return proc.returncode


if __name__ == "__main__":
    raise SystemExit(main())
