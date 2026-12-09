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


def validate_contracts() -> list[str]:
    errs = []
    for name in ("onboarding.json", "errors.json", "ai-domains.json", "password-policy.json", "api-contract.yaml"):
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
    if do_sync:
        for src, dst in MIRRORS:
            dst.parent.mkdir(parents=True, exist_ok=True)
            dst.write_bytes(src.read_bytes())
        print(f"OK: synced {len(MIRRORS)} contract mirrors.")
        return 0
    drift = []
    for src, dst in MIRRORS:
        if not dst.is_file() or dst.read_bytes() != src.read_bytes():
            drift.append(f"{dst.relative_to(ROOT)} is out of sync with {src.relative_to(ROOT)}")
    if drift:
        for d in drift:
            print(f"FAIL [contracts-sync] {d}", file=sys.stderr)
        return 1
    print(f"OK: contracts valid and {len(MIRRORS)} mirrors in sync.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
