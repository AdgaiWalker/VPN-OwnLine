#!/usr/bin/env python3
"""Materialize the host adapters in a new, local, path-bound directory."""
from __future__ import annotations

import argparse
import json
import os
import shutil
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
TEMPLATES = ROOT / "config" / "agent-harness"
SKILL = Path("skills", "ownline-local", "SKILL.md")


def prepare(binary: Path, output: Path, read_only: bool = False) -> Path:
    source = binary.expanduser().resolve(strict=True)
    if not source.is_file() or not os.access(source, os.X_OK):
        raise ValueError("Expected an executable ownline file")
    dest = output.expanduser().absolute()
    if dest.is_symlink() or dest.exists():
        raise FileExistsError("Refusing to overwrite an existing output directory")
    dest = dest.resolve()
    if any(ord(c) < 32 for c in str(dest)) or "${" in str(dest):
        raise ValueError("Unsafe control or interpolation characters in the output path")
    # Never write to an existing profile. Keep the whole bundle relocatable by
    # regenerating it at its final path, with a single version of the skill.
    dest.mkdir(parents=True, mode=0o700, exist_ok=False)
    try:
        executable = dest / "bin" / ("ownline.exe" if source.suffix.lower() == ".exe" else "ownline")
        executable.parent.mkdir()
        shutil.copyfile(source, executable)
        executable.chmod(0o755)
        for host in (dest, dest / "claude", dest / "workbuddy"):
            target = host / SKILL
            target.parent.mkdir(parents=True)
            shutil.copyfile(ROOT / SKILL, target)
        (dest / "claude" / ".claude-plugin").mkdir()
        shutil.copyfile(TEMPLATES / "claude.plugin.json", dest / "claude/.claude-plugin/plugin.json")
        shutil.copyfile(TEMPLATES / "workbuddy.connector-meta.json", dest / "workbuddy/connector-meta.json")
        shutil.copyfile(ROOT / "web/icon.png", dest / "workbuddy/icon.png")
        for template, targets in (
            ("deepseek.patch.yml", ("deepseek.patch.yml",)),
            ("codex.toml", ("codex.toml",)),
            ("stdio.mcp.json", ("claude/.mcp.json", "workbuddy/mcp.json")),
        ):
            content = (TEMPLATES / template).read_text(encoding="utf-8")
            # JSON-quoted paths are valid TOML basic strings and YAML scalars.
            content = content.replace('"/absolute/path/to/ownline"', json.dumps(str(executable), ensure_ascii=False))
            content = content.replace('"/absolute/path/to/skills"', json.dumps(str(dest / "skills"), ensure_ascii=False))
            if read_only and template == "deepseek.patch.yml":
                content = content.replace('args: ["mcp"]', 'args: ["mcp", "--read-only"]')
            for target in targets:
                (dest / target).write_text(content, encoding="utf-8")
    except BaseException:
        shutil.rmtree(dest)
        raise
    return dest


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", type=Path, required=True, help="trusted executable built for this machine")
    parser.add_argument("--output", type=Path, required=True, help="new directory at the final installation path")
    parser.add_argument("--read-only", action="store_true", help="expose only the four live read tools in the DeepSeek MCP overlay")
    args = parser.parse_args()
    try:
        dest = prepare(args.binary, args.output, read_only=args.read_only)
    except (ValueError, OSError) as exc:
        parser.error(str(exc))
    print(f"Prepared local OwnLine adapters in {dest}")
    print("Use deepseek.patch.yml with dsh --patch. No user profile was changed.")


if __name__ == "__main__":
    main()
