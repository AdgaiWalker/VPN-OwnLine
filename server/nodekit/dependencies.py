"""Declarative external dependency loader (sing-box / Caddy SSOT)."""
from __future__ import annotations

import json
import platform
from pathlib import Path
from typing import Any, Dict, Optional

_ARCH_MAP = {
    "x86_64": "amd64",
    "amd64": "amd64",
    "aarch64": "arm64",
    "arm64": "arm64",
}


def _candidate_paths(path: Optional[str | Path] = None) -> tuple[Path, ...]:
    here = Path(__file__).resolve()
    cands = []
    if path is not None:
        cands.append(Path(path))
    cands.append(here.parent / "dependencies.json")
    if len(here.parents) >= 3:
        cands.append(here.parents[2] / "contracts" / "dependencies.json")
    return tuple(cands)


def load_dependencies(path: Optional[str | Path] = None) -> Dict[str, Any]:
    for cand in _candidate_paths(path):
        if cand.is_file():
            data = json.loads(cand.read_text(encoding="utf-8"))
            if not isinstance(data, dict) or not isinstance(data.get("components"), dict):
                raise ValueError(f"invalid dependencies contract: {cand}")
            return data
    raise FileNotFoundError("dependencies.json contract not found")


def get_component(name: str, path: Optional[str | Path] = None) -> Dict[str, Any]:
    comps = load_dependencies(path=path)["components"]
    if name not in comps:
        raise KeyError(f"unknown dependency component: {name}")
    return dict(comps[name])


def normalize_arch(machine: Optional[str] = None) -> str:
    raw = (machine or platform.machine() or "").strip().lower()
    if raw not in _ARCH_MAP:
        raise ValueError(f"unsupported architecture: {raw or 'unknown'}")
    return _ARCH_MAP[raw]


def component_download_spec(name: str, arch: Optional[str] = None, path: Optional[str | Path] = None) -> Dict[str, Any]:
    comp = get_component(name, path=path)
    norm_arch = normalize_arch(arch)
    checksums = comp.get("checksums") or {}
    digest = str(checksums.get(norm_arch) or "").strip().lower()
    if not digest:
        raise ValueError(f"missing checksum for {name} ({norm_arch})")
    version = str(comp["version"]).strip()
    return {
        "name": name,
        "repo": comp["repo"],
        "version": version,
        "min_compatible_version": comp["min_compatible_version"],
        "binary_path": comp["binary_path"],
        "service_name": comp["service_name"],
        "hash_algorithm": str(comp["hash_algorithm"]).strip().lower(),
        "url": comp["url_template"].format(version=version, arch=norm_arch),
        "archive_member": comp["archive_member_template"].format(version=version, arch=norm_arch),
        "expected_digest": digest,
        "arch": norm_arch,
    }
