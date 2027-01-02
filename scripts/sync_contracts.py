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
VERSION_FILE = ROOT / "VERSION"
VERSION_RE = re.compile(r"^v\d+\.\d+\.\d+$")
EMOJI_RE = re.compile(r"[\U0001F300-\U0001FAFF\u2600-\u26FF\u2700-\u2705\u2708-\u270D\u2728\u274C\u274E\u2753-\u2755\u2757\u2795-\u2797\u27B0\u27BF]")
ERR_CODE_RE = re.compile(r"^ERR_[A-Z0-9_]+$")
SNAKE_CASE_RE = re.compile(r"^[a-z][a-z0-9_]*$")

MIRRORS = (
    (CONTRACTS / "onboarding.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "onboarding.json"),
    (CONTRACTS / "onboarding.json", ROOT / "ui" / "apps" / "web" / "src" / "sdk" / "generated" / "onboarding.json"),
    (CONTRACTS / "errors.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "errors.json"),
    (CONTRACTS / "errors.json", ROOT / "ui" / "apps" / "web" / "src" / "sdk" / "generated" / "errors.json"),
    (CONTRACTS / "ai-domains.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "ai-domains.json"),
    (CONTRACTS / "password-policy.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "password-policy.json"),
    (CONTRACTS / "password-policy.json", ROOT / "ui" / "apps" / "web" / "src" / "sdk" / "generated" / "password-policy.json"),
    (CONTRACTS / "dependencies.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "dependencies.json"),
    (CONTRACTS / "ux-schema.json", ROOT / "go" / "internal" / "contracts" / "embedded" / "ux-schema.json"),
)
VERSION_JSON_MIRRORS = (
    ROOT / "go" / "internal" / "contracts" / "embedded" / "version.json",
    ROOT / "ui" / "apps" / "web" / "src" / "sdk" / "generated" / "version.json",
)
SYNC_BLOCK_RE = re.compile(
    r"# BEGIN SYNCED DEPENDENCIES[^\n]*\n[\s\S]*?# END SYNCED DEPENDENCIES"
)
SYNC_VERSION_RE = re.compile(
    r"# BEGIN SYNCED VERSION[^\n]*\n[\s\S]*?# END SYNCED VERSION"
)


def load_json_strict(text: str) -> object:
    """Parse JSON while rejecting duplicate object keys."""
    def _reject_dups(pairs: list[tuple[str, object]]) -> dict[str, object]:
        obj: dict[str, object] = {}
        for k, v in pairs:
            if k in obj:
                raise ValueError(f"duplicate JSON key: {k!r}")
            obj[k] = v
        return obj

    return json.loads(text, object_pairs_hook=_reject_dups)


def _is_schema_version_one(val: object) -> bool:
    return type(val) is int and val == 1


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
    if not _is_schema_version_one(data.get("schema_version")):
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
    if not _is_schema_version_one(data.get("schema_version")):
        errs.append("ai-domains.json schema_version must be 1")
    for k in ("keywords", "suffixes"):
        v = data.get(k)
        if not isinstance(v, list) or not v or not all(isinstance(x, str) and x.strip() for x in v):
            errs.append(f"ai-domains.json {k!r} must be non-empty string list")
    return errs


def _extract_server_http_routes(server_go: Path) -> set[tuple[str, str]]:
    """Extract (METHOD, PATH) routes handled by httpapi.Server.ServeHTTP."""
    src = server_go.read_text(encoding="utf-8")
    marker = "func (s *Server) ServeHTTP("
    idx = src.find(marker)
    if idx < 0:
        return set()
    body = src[idx:]
    routes: set[tuple[str, str]] = set()
    mode = "PRE"
    for line in body.splitlines():
        s = line.strip()
        if "r.Method == http.MethodGet" in s:
            mode = "GET"
            continue
        if "r.Method == http.MethodPost" in s:
            mode = "POST"
            continue
        if s.startswith("if strings.HasPrefix(rawPath,"):
            m = re.search(r'HasPrefix\(rawPath,\s*"([^"]+)"\)', s)
            if m and mode in ("PRE", "GET"):
                routes.add(("GET", m.group(1) + "*"))
        if "rawPath ==" in s and mode in ("GET", "POST"):
            for m in re.finditer(r'rawPath\s*==\s*"([^"]+)"', s):
                routes.add((mode, m.group(1)))
        if s.startswith("case ") and s.endswith(":") and mode in ("GET", "POST"):
            for val in re.findall(r'"([^"]*)"', s):
                routes.add((mode, "/" if val == "" else val))
    return routes


def _extract_yaml_http_routes(text: str) -> set[tuple[str, str]]:
    """Extract (METHOD, PATH) entries under http.public_routes/authenticated_routes."""
    routes: set[tuple[str, str]] = set()
    in_http = False
    cur_method: str | None = None
    for raw in text.splitlines():
        stripped = raw.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        if indent == 0:
            in_http = stripped == "http:"
            cur_method = None
            continue
        if not in_http:
            continue
        m_meth = re.match(r"-\s+method:\s*(GET|POST)\s*$", stripped)
        if m_meth:
            cur_method = m_meth.group(1)
            continue
        m_path = re.match(r"path:\s*(\S+)\s*$", stripped)
        if m_path and cur_method:
            routes.add((cur_method, m_path.group(1).strip('"')))
            cur_method = None
    return routes


def _validate_api_contract(text: str) -> list[str]:
    errs = []
    for needle in ("schema_version:", "invariants:", "cli:", "http:", "/ping", "/password/state", "/nodes", "/resetpw", "/removenode"):
        if needle not in text:
            errs.append(f"api-contract.yaml missing required section/entry {needle!r}")
    server_go = ROOT / "go" / "internal" / "httpapi" / "server.go"
    if server_go.exists():
        code_routes = _extract_server_http_routes(server_go)
        doc_routes = _extract_yaml_http_routes(text)
        missing = sorted(code_routes - doc_routes)
        stale = sorted(doc_routes - code_routes)
        for meth, path in missing:
            errs.append(f"api-contract.yaml missing route implemented in server.go: {meth} {path}")
        for meth, path in stale:
            errs.append(f"api-contract.yaml lists stale route not found in server.go: {meth} {path}")
    return errs


def _validate_password_policy(data: dict) -> list[str]:
    errs = []
    if not _is_schema_version_one(data.get("schema_version")):
        errs.append("password-policy.json schema_version must be 1")
    if not isinstance(data.get("min_length"), int) or data["min_length"] < 6:
        errs.append("password-policy.json min_length must be int >= 6")
    if not isinstance(data.get("min_variety_under_16"), int) or data["min_variety_under_16"] < 2:
        errs.append("password-policy.json min_variety_under_16 must be int >= 2")
    for k in ("weak_prefixes", "blocklist"):
        v = data.get(k)
        if not isinstance(v, list) or not v or not all(isinstance(x, str) and x.strip() for x in v):
            errs.append(f"password-policy.json {k!r} must be non-empty string list")
    return errs


def _validate_dependencies(data: dict) -> list[str]:
    errs = []
    if not _is_schema_version_one(data.get("schema_version")):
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


def _validate_ux_schema(data: dict) -> list[str]:
    errs = []
    if not _is_schema_version_one(data.get("schema_version")):
        errs.append("ux-schema.json schema_version must be 1")
    if not isinstance(data.get("updated_at"), str) or not data["updated_at"].strip():
        errs.append("ux-schema.json 'updated_at' must be a non-empty string")
    for k in ("episodes", "outcomes", "triggers", "surfaces", "platforms", "friction_keys"):
        v = data.get(k)
        if not isinstance(v, list) or not v:
            errs.append(f"ux-schema.json {k!r} must be a non-empty list")
            continue
        seen: set[str] = set()
        for item in v:
            if not isinstance(item, str) or not SNAKE_CASE_RE.fullmatch(item):
                errs.append(f"ux-schema.json {k!r} has invalid snake_case key {item!r}")
            elif item in seen:
                errs.append(f"ux-schema.json {k!r} has duplicate key {item!r}")
            else:
                seen.add(item)
    return errs


def _load_version() -> tuple[str, list[str]]:
    if not VERSION_FILE.is_file():
        return "", ["missing root VERSION file"]
    raw = VERSION_FILE.read_text(encoding="utf-8")
    if EMOJI_RE.search(raw):
        return "", ["VERSION contains forbidden emoji"]
    ver = raw.strip()
    if not VERSION_RE.fullmatch(ver):
        return "", [f"VERSION must match vX.Y.Z, got {ver!r}"]
    return ver, []


def _shell_version_block(ver: str) -> str:
    return (
        "# BEGIN SYNCED VERSION (synced from VERSION by scripts/sync_contracts.py)\n"
        f'OWNLINED_VER="${{OWNLINE_RELEASE_VERSION:-{ver}}}"\n'
        "# END SYNCED VERSION"
    )


def _shell_dependency_blocks(deps: dict) -> tuple[tuple[Path, str], ...]:
    # deploy/install.sh is now a pure-Go ownlined launcher; ownlined install reads
    # contracts/dependencies.json directly via embedded Go contracts (no shell copy).
    _ = deps
    return ()


def validate_contracts() -> list[str]:
    errs = []
    for name in ("onboarding.json", "errors.json", "ai-domains.json", "password-policy.json", "dependencies.json", "ux-schema.json", "api-contract.yaml"):
        p = CONTRACTS / name
        if not p.is_file():
            errs.append(f"missing contract file: contracts/{name}")
            continue
        raw = p.read_text(encoding="utf-8")
        if EMOJI_RE.search(raw):
            errs.append(f"contracts/{name} contains forbidden emoji")
    json_validators = (
        ("onboarding.json", _validate_onboarding),
        ("errors.json", _validate_errors),
        ("ai-domains.json", _validate_ai_domains),
        ("password-policy.json", _validate_password_policy),
        ("dependencies.json", _validate_dependencies),
        ("ux-schema.json", _validate_ux_schema),
    )
    for name, validator in json_validators:
        p = CONTRACTS / name
        if p.is_file():
            try:
                parsed = load_json_strict(p.read_text(encoding="utf-8"))
            except ValueError as exc:
                errs.append(f"{name} invalid JSON: {exc}")
                continue
            if not isinstance(parsed, dict):
                errs.append(f"{name} must be a JSON object")
                continue
            errs.extend(validator(parsed))
    if (CONTRACTS / "api-contract.yaml").is_file():
        errs.extend(_validate_api_contract((CONTRACTS / "api-contract.yaml").read_text(encoding="utf-8")))
    _, ver_errs = _load_version()
    errs.extend(ver_errs)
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
    ver, _ = _load_version()
    ver_json_text = json.dumps({"version": ver}, indent=2) + "\n"
    ver_json_bytes = ver_json_text.encode("utf-8")
    ver_shell_path = ROOT / "deploy" / "install.sh"
    ver_shell_block = _shell_version_block(ver)
    if do_sync:
        for src, dst in MIRRORS:
            dst.parent.mkdir(parents=True, exist_ok=True)
            dst.write_bytes(src.read_bytes())
        for dst in VERSION_JSON_MIRRORS:
            dst.parent.mkdir(parents=True, exist_ok=True)
            dst.write_bytes(ver_json_bytes)
        inst_txt = ver_shell_path.read_text(encoding="utf-8")
        if not SYNC_VERSION_RE.search(inst_txt):
            print(f"FAIL [contracts-sync] {ver_shell_path.relative_to(ROOT)} missing SYNCED VERSION markers", file=sys.stderr)
            return 1
        ver_shell_path.write_text(SYNC_VERSION_RE.sub(lambda _m: ver_shell_block, inst_txt, count=1), encoding="utf-8")
        for sh_path, expected_block in shell_blocks:
            txt = sh_path.read_text(encoding="utf-8")
            if not SYNC_BLOCK_RE.search(txt):
                print(f"FAIL [contracts-sync] {sh_path.relative_to(ROOT)} missing SYNCED DEPENDENCIES markers", file=sys.stderr)
                return 1
            sh_path.write_text(SYNC_BLOCK_RE.sub(lambda _m: expected_block, txt, count=1), encoding="utf-8")
        print(f"OK: synced {len(MIRRORS)} contract mirrors, {len(VERSION_JSON_MIRRORS)} version mirrors, and {len(shell_blocks)} shell dependency blocks.")
        return 0
    drift = []
    for src, dst in MIRRORS:
        if not dst.is_file() or dst.read_bytes() != src.read_bytes():
            drift.append(f"{dst.relative_to(ROOT)} is out of sync with {src.relative_to(ROOT)}")
    for dst in VERSION_JSON_MIRRORS:
        if not dst.is_file() or dst.read_text(encoding="utf-8") != ver_json_text:
            drift.append(f"{dst.relative_to(ROOT)} is out of sync with VERSION")
    inst_txt = ver_shell_path.read_text(encoding="utf-8")
    mv = SYNC_VERSION_RE.search(inst_txt)
    if not mv or mv.group(0) != ver_shell_block:
        drift.append(f"{ver_shell_path.relative_to(ROOT)} version block is out of sync with VERSION")
    for sh_path, expected_block in shell_blocks:
        txt = sh_path.read_text(encoding="utf-8")
        m = SYNC_BLOCK_RE.search(txt)
        if not m or m.group(0) != expected_block:
            drift.append(f"{sh_path.relative_to(ROOT)} dependency block is out of sync with contracts/dependencies.json")
    if drift:
        for d in drift:
            print(f"FAIL [contracts-sync] {d}", file=sys.stderr)
        return 1
    print(f"OK: contracts valid, VERSION {ver} synced, and {len(MIRRORS)} mirrors in sync.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
