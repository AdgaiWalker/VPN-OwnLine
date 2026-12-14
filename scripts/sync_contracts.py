#!/usr/bin/env python3
"""Validate contracts/ schemas and sync/check mirrors across Python, Go, and React."""
from __future__ import annotations

import ast
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
CONTRACTS = ROOT / "contracts"
EMOJI_RE = re.compile(r"[\U0001F300-\U0001FAFF\u2600-\u26FF\u2700-\u2705\u2708-\u270D\u2728\u274C\u274E\u2753-\u2755\u2757\u2795-\u2797\u27B0\u27BF]")
ERR_CODE_RE = re.compile(r"^ERR_[A-Z0-9_]+$")

MIRRORS = (
    (CONTRACTS / "onboarding.json", ROOT / "web" / "src" / "data" / "onboarding.json"),
    (CONTRACTS / "onboarding.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "onboarding.json"),
    (CONTRACTS / "errors.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "errors.json"),
    (CONTRACTS / "errors.json", ROOT / "ui" / "packages" / "core-sdk" / "src" / "generated" / "errors.json"),
    (CONTRACTS / "ai-domains.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "ai-domains.json"),
    (CONTRACTS / "password-policy.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "password-policy.json"),
    (CONTRACTS / "password-policy.json", ROOT / "ui" / "packages" / "core-sdk" / "src" / "generated" / "password-policy.json"),
    (CONTRACTS / "dependencies.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "dependencies.json"),
    (CONTRACTS / "dependencies.json", ROOT / "server" / "nodekit" / "dependencies.json"),
)
SYNC_BLOCK_RE = re.compile(
    r"# BEGIN SYNCED DEPENDENCIES[^\n]*\n[\s\S]*?# END SYNCED DEPENDENCIES"
)


def _validate_onboarding(data: dict) -> list[str]:
    errs = []
    for k in ("schema_version", "checked_at", "vps_options", "server_requirements", "webshare_isp", "clients", "custom_domain", "agent_brief"):
        if k not in data:
            errs.append(f"onboarding.json missing key {k!r}")
    for section in ("vps_options", "clients"):
        for item in data.get(section, []):
            url = str(item.get("url") or "")
            if not url.startswith("https://"):
                errs.append(f"onboarding.json {section} url must start with https://: {url!r}")
    return errs


def _validate_errors(data: dict) -> list[str]:
    errs = []
    if data.get("schema_version") != 1:
        errs.append("errors.json schema_version must be 1")
    items = data.get("errors")
    if not isinstance(items, dict) or not items:
        return errs + ["errors.json must define a non-empty 'errors' map"]
    for code, spec in items.items():
        if not ERR_CODE_RE.fullmatch(code):
            errs.append(f"errors.json invalid error code: {code!r}")
        if not isinstance(spec, dict):
            errs.append(f"errors.json {code} must be an object")
            continue
        for f in ("title", "cause"):
            if not isinstance(spec.get(f), str) or not spec[f].strip():
                errs.append(f"errors.json {code} missing non-empty {f!r}")
        if not isinstance(spec.get("uncertain"), bool):
            errs.append(f"errors.json {code} 'uncertain' must be bool")
        steps = spec.get("steps")
        if not isinstance(steps, list) or not steps or not all(isinstance(s, str) and s.strip() for s in steps):
            errs.append(f"errors.json {code} 'steps' must be non-empty list of strings")
        hints = spec.get("cloud_hints")
        if not isinstance(hints, dict) or not all(k in hints for k in ("oracle", "tencent", "aliyun", "generic")):
            errs.append(f"errors.json {code} 'cloud_hints' must include oracle/tencent/aliyun/generic")
    return errs


def _validate_ai_domains(data: dict) -> list[str]:
    errs = []
    if data.get("schema_version") != 1:
        errs.append("ai-domains.json schema_version must be 1")
    for k in ("keywords", "suffixes"):
        v = data.get(k)
        if not isinstance(v, list) or not v or not all(isinstance(x, str) and x.strip() for x in v):
            errs.append(f"ai-domains.json {k!r} must be non-empty string list")
    py_path = ROOT / "server" / "nodekit" / "ai_domains.py"
    if py_path.is_file():
        tree = ast.parse(py_path.read_text(encoding="utf-8"), filename=str(py_path))
        vals = {}
        for node in tree.body:
            if isinstance(node, ast.Assign) and len(node.targets) == 1 and isinstance(node.targets[0], ast.Name):
                vals[node.targets[0].id] = list(ast.literal_eval(node.value))
        if vals.get("AI_DOMAIN_KEYWORDS") != data.get("keywords"):
            errs.append("contracts/ai-domains.json keywords out of sync with server/nodekit/ai_domains.py")
        if vals.get("AI_DOMAIN_SUFFIXES") != data.get("suffixes"):
            errs.append("contracts/ai-domains.json suffixes out of sync with server/nodekit/ai_domains.py")
    return errs


def _validate_api_contract(text: str) -> list[str]:
    errs = []
    for needle in ("schema_version:", "invariants:", "cli:", "http:", "/ping", "/password/state", "/nodes", "/resetpw", "/removenode"):
        if needle not in text:
            errs.append(f"api-contract.yaml missing required section/entry {needle!r}")
    return errs


def _validate_password_policy(data: dict) -> list[str]:
    errs = []
    if data.get("schema_version") != 1:
        errs.append("password-policy.json schema_version must be 1")
    if not isinstance(data.get("min_length"), int) or data["min_length"] < 12:
        errs.append("password-policy.json min_length must be int >= 12")
    if not isinstance(data.get("min_variety_under_16"), int) or data["min_variety_under_16"] < 2:
        errs.append("password-policy.json min_variety_under_16 must be int >= 2")
    for k in ("weak_prefixes", "blocklist"):
        v = data.get(k)
        if not isinstance(v, list) or not v or not all(isinstance(x, str) and x.strip() for x in v):
            errs.append(f"password-policy.json {k!r} must be non-empty string list")
    return errs


def _validate_dependencies(data: dict) -> list[str]:
    errs = []
    if data.get("schema_version") != 1:
        errs.append("dependencies.json schema_version must be 1")
    comps = data.get("components")
    if not isinstance(comps, dict):
        return errs + ["dependencies.json missing 'components' object"]
    expected = (("sing-box", "sha256", 64), ("caddy", "sha512", 128))
    for name, alg, hex_len in expected:
        spec = comps.get(name)
        if not isinstance(spec, dict):
            errs.append(f"dependencies.json missing component {name!r}")
            continue
        for f in ("repo", "version", "min_compatible_version", "binary_path", "service_name", "url_template", "archive_member_template"):
            if not isinstance(spec.get(f), str) or not spec[f].strip():
                errs.append(f"dependencies.json {name} missing non-empty {f!r}")
        if not str(spec.get("url_template", "")).startswith("https://"):
            errs.append(f"dependencies.json {name} url_template must start with https://")
        if spec.get("hash_algorithm") != alg:
            errs.append(f"dependencies.json {name} hash_algorithm must be {alg!r}")
        cs = spec.get("checksums")
        if not isinstance(cs, dict):
            errs.append(f"dependencies.json {name} missing checksums")
            continue
        for arch in ("amd64", "arm64"):
            val = str(cs.get(arch) or "")
            if not re.fullmatch(rf"[0-9a-f]{{{hex_len}}}", val):
                errs.append(f"dependencies.json {name} checksums.{arch} must be {hex_len} lowercase hex chars")
    return errs


def _shell_dependency_blocks(deps: dict) -> tuple[tuple[Path, str], ...]:
    sb = deps["components"]["sing-box"]
    cd = deps["components"]["caddy"]
    install_block = "\n".join((
        "# BEGIN SYNCED DEPENDENCIES (managed by scripts/sync_contracts.py from contracts/dependencies.json)",
        f'SINGBOX_VERSION="{sb["version"]}"; CADDY_VERSION="{cd["version"]}"',
        f'SHA256_AMD64="{sb["checksums"]["amd64"]}"',
        f'SHA256_ARM64="{sb["checksums"]["arm64"]}"',
        f'CADDY_SHA512_AMD64="{cd["checksums"]["amd64"]}"',
        f'CADDY_SHA512_ARM64="{cd["checksums"]["arm64"]}"',
        "# END SYNCED DEPENDENCIES",
    ))
    addnode_block = "\n".join((
        "# BEGIN SYNCED DEPENDENCIES (managed by scripts/sync_contracts.py from contracts/dependencies.json)",
        f'VER="{sb["version"]}"; GH="github.com/SagerNet/sing-box/releases/download/v$VER/sing-box-$VER-linux"',
        "# END SYNCED DEPENDENCIES",
    ))
    return (
        (ROOT / "deploy" / "install.sh", install_block),
        (ROOT / "server" / "addnode.sh", addnode_block),
    )


def validate_contracts() -> list[str]:
    errs = []
    for name in ("onboarding.json", "errors.json", "ai-domains.json", "password-policy.json", "dependencies.json", "api-contract.yaml"):
        p = CONTRACTS / name
        if not p.is_file():
            errs.append(f"missing contract file: contracts/{name}")
            continue
        raw = p.read_text(encoding="utf-8")
        if EMOJI_RE.search(raw):
            errs.append(f"contracts/{name} contains forbidden emoji")
    if (CONTRACTS / "onboarding.json").is_file():
        errs.extend(_validate_onboarding(json.loads((CONTRACTS / "onboarding.json").read_text(encoding="utf-8"))))
    if (CONTRACTS / "errors.json").is_file():
        errs.extend(_validate_errors(json.loads((CONTRACTS / "errors.json").read_text(encoding="utf-8"))))
    if (CONTRACTS / "ai-domains.json").is_file():
        errs.extend(_validate_ai_domains(json.loads((CONTRACTS / "ai-domains.json").read_text(encoding="utf-8"))))
    if (CONTRACTS / "password-policy.json").is_file():
        errs.extend(_validate_password_policy(json.loads((CONTRACTS / "password-policy.json").read_text(encoding="utf-8"))))
    if (CONTRACTS / "dependencies.json").is_file():
        errs.extend(_validate_dependencies(json.loads((CONTRACTS / "dependencies.json").read_text(encoding="utf-8"))))
    if (CONTRACTS / "api-contract.yaml").is_file():
        errs.extend(_validate_api_contract((CONTRACTS / "api-contract.yaml").read_text(encoding="utf-8")))
    return errs


def main(argv: list[str] | None = None) -> int:
    args = sys.argv[1:] if argv is None else argv
    do_sync = "--sync" in args
    errs = validate_contracts()
    if errs:
        for e in errs:
            print(f"FAIL [contracts] {e}", file=sys.stderr)
        return 1
    deps = json.loads((CONTRACTS / "dependencies.json").read_text(encoding="utf-8"))
    shell_blocks = _shell_dependency_blocks(deps)
    if do_sync:
        for src, dst in MIRRORS:
            dst.parent.mkdir(parents=True, exist_ok=True)
            dst.write_bytes(src.read_bytes())
        for sh_path, expected_block in shell_blocks:
            txt = sh_path.read_text(encoding="utf-8")
            if not SYNC_BLOCK_RE.search(txt):
                print(f"FAIL [contracts-sync] {sh_path.relative_to(ROOT)} missing SYNCED DEPENDENCIES markers", file=sys.stderr)
                return 1
            sh_path.write_text(SYNC_BLOCK_RE.sub(lambda _m: expected_block, txt, count=1), encoding="utf-8")
        print(f"OK: synced {len(MIRRORS)} contract mirrors and {len(shell_blocks)} shell dependency blocks.")
        return 0
    drift = []
    for src, dst in MIRRORS:
        if not dst.is_file() or dst.read_bytes() != src.read_bytes():
            drift.append(f"{dst.relative_to(ROOT)} is out of sync with {src.relative_to(ROOT)}")
    for sh_path, expected_block in shell_blocks:
        txt = sh_path.read_text(encoding="utf-8")
        m = SYNC_BLOCK_RE.search(txt)
        if not m or m.group(0) != expected_block:
            drift.append(f"{sh_path.relative_to(ROOT)} dependency block is out of sync with contracts/dependencies.json")
    if drift:
        for d in drift:
            print(f"FAIL [contracts-sync] {d}", file=sys.stderr)
        return 1
    print(f"OK: contracts valid and {len(MIRRORS)} mirrors in sync.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
