#!/usr/bin/env python3
"""Build a native, self-contained agent CLI and its matching VPS binaries offline."""
from __future__ import annotations

import argparse
import hashlib
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def build(source: Path, target: Path, command: str, **platform: str) -> None:
    env = dict(os.environ, GOTOOLCHAIN="local", GOPROXY="off", CGO_ENABLED="0", **platform)
    subprocess.run(["go", "build", "-mod=vendor", "-buildvcs=false", "-trimpath", "-ldflags=-s -w",
                    "-o", str(target), "./cmd/" + command], env=env, cwd=source, check=True)
    print(hashlib.sha256(target.read_bytes()).hexdigest(), target.name)


def main() -> None:
    args = argparse.ArgumentParser(description=__doc__)
    args.add_argument("--output", type=Path, required=True, help="new local directory for the harness bundle")
    args.add_argument("--read-only", action="store_true", help="build a DeepSeek overlay that exposes only live read tools")
    options = args.parse_args()
    out = options.output.expanduser().absolute()
    if out.exists() or out.is_symlink():
        args.error("choose a new output directory")
    for script in ("sync_contracts.py", "sync_embed.py"):
        subprocess.run([sys.executable, str(ROOT / "scripts" / script), "--check"], cwd=ROOT, check=True)
    with tempfile.TemporaryDirectory(prefix="ownline-agent-build-") as td:
        work = Path(td)
        source = work / "go"
        source.mkdir()
        for name in ("cmd", "internal", "vendor", "pkg"):
            shutil.copytree(ROOT / "go" / name, source / name)
        for name in ("go.mod", "go.sum"):
            shutil.copyfile(ROOT / "go" / name, source / name)
        package = source / "internal" / "sshkit"
        for arch in ("amd64", "arm64"):
            build(source, work / ("ownlined-linux-" + arch), "ownlined", GOOS="linux", GOARCH=arch)
        (package / "agentbin").mkdir()
        for arch in ("amd64", "arm64"):
            shutil.move(work / ("ownlined-linux-" + arch), package / "agentbin")
        (package / "agent_bundle_generated.go").write_text(
            'package sshkit\nimport "embed"\n//go:embed agentbin/ownlined-linux-*\n'
            'var servers embed.FS\nfunc init() { bundledServers = servers }\n', encoding="utf-8")
        binary = work / ("ownline.exe" if os.name == "nt" else "ownline")
        build(source, binary, "ownline")
        command = [sys.executable, str(ROOT / "scripts" / "prepare_ownline_harness.py"),
                   "--binary", str(binary), "--output", str(out)]
        if options.read_only:
            command.append("--read-only")
        subprocess.run(command, cwd=ROOT, check=True)


if __name__ == "__main__":
    main()
