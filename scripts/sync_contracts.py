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


_GO_COMMENT_STR_RE = re.compile(
    r'//[^\n]*|/\*[\s\S]*?\*/|`[^`]*`|"(?:\\.|[^"\\])*"'
)


def _strip_go_comments(src: str) -> str:
    def _repl(m: re.Match[str]) -> str:
        tok = m.group(0)
        if tok.startswith(("//", "/*")):
            return "\n" * tok.count("\n")
        return tok
    return _GO_COMMENT_STR_RE.sub(_repl, src)


def _extract_brace_block(src: str, marker: str) -> str:
    idx = src.find(marker)
    if idx < 0:
        return ""
    open_idx = src.find("{", idx)
    if open_idx < 0:
        return ""
    depth = 0
    for i in range(open_idx, len(src)):
        ch = src[i]
        if ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                return src[open_idx : i + 1]
    return ""


def _extract_server_http_routes(server_go: Path) -> set[tuple[str, str]]:
    """Extract (METHOD, PATH) routes from ServeHTTP and handleDeviceBrowser."""
    clean = _strip_go_comments(server_go.read_text(encoding="utf-8"))
    body = _extract_brace_block(clean, "func (s *Server) ServeHTTP(")
    if not body:
        return set()
    routes: set[tuple[str, str]] = set()
    mode: str | None = None
    in_route_switch = False
    switch_depth = 0
    depth = 0
    for line in body.splitlines():
        s = line.strip()
        # Update mode only at top-level ServeHTTP depth (depth == 1).
        if depth == 1:
            if "r.Method == http.MethodGet" in s:
                mode = "GET"
            elif "r.Method == http.MethodPost" in s:
                mode = "POST"
        if depth == 2 and mode in ("GET", "POST") and s.startswith("switch norm {"):
            in_route_switch = True
            switch_depth = depth + 1
        if depth == 2 and mode == "GET" and s.startswith("if strings.HasPrefix(rawPath,"):
            m = re.search(r'HasPrefix\(rawPath,\s*"([^"]+)"\)', s)
            if m:
                routes.add(("GET", m.group(1) + "*"))
        if depth == 2 and mode in ("GET", "POST") and "rawPath ==" in s:
            for m in re.finditer(r'rawPath\s*==\s*"([^"]+)"', s):
                routes.add((mode, m.group(1)))
        if in_route_switch and depth == switch_depth and mode in ("GET", "POST") and s.startswith("case ") and s.endswith(":"):
            for val in re.findall(r'"([^"]*)"', s):
                routes.add((mode, "/" if val == "" else val))
        opens = s.count("{")
        closes = s.count("}")
        depth += opens - closes
        if in_route_switch and depth < switch_depth:
            in_route_switch = False
        if depth == 1 and mode in ("GET", "POST") and closes > opens:
            # Leaving method block.
            mode = None

    # Expand delegated /s/device/* handler accurately from device_browser.go.
    dev_go = server_go.parent / "device_browser.go"
    if dev_go.exists():
        dev_clean = _strip_go_comments(dev_go.read_text(encoding="utf-8"))
        dev_body = _extract_brace_block(dev_clean, "func (s *Server) handleDeviceBrowser(")
        for m in re.finditer(r'case\s+path\s*==\s*"(/s/device/[^"]+)"', dev_body):
            p = m.group(1)
            routes.add(("GET", p))
        for m in re.finditer(r'case\s+strings\.HasPrefix\(path,\s*"(/s/device/[^"]+)"\)', dev_body):
            routes.add(("GET", m.group(1) + "*"))
        # POST device routes live in `switch path { ... }` inside handleDeviceBrowser.
        sw_body = _extract_brace_block(dev_body, "switch path {")
        sw_depth = 0
        for line in sw_body.splitlines():
            s = line.strip()
            if sw_depth == 1 and s.startswith("case ") and s.endswith(":"):
                for val in re.findall(r'"(/s/device/[^"]+)"', s):
                    routes.add(("POST", val))
            sw_depth += s.count("{") - s.count("}")
    return routes


def _extract_yaml_http_entries(text: str) -> tuple[set[str], list[dict[str, str]]]:
    """Parse entries strictly under http.public_routes and http.authenticated_routes."""
    sections_seen: set[str] = set()
    entries: list[dict[str, str]] = []
    in_http = False
    cur_section: str | None = None
    cur_entry: dict[str, str] | None = None
    for raw in text.splitlines():
        stripped = raw.strip()
        if not stripped or stripped.startswith("#"):
            continue
        indent = len(raw) - len(raw.lstrip(" "))
        if indent == 0:
            in_http = stripped == "http:"
            cur_section = None
            cur_entry = None
            continue
        if not in_http:
            continue
        if indent == 2 and stripped.endswith(":"):
            sec = stripped[:-1]
            cur_section = sec if sec in ("public_routes", "authenticated_routes") else None
            if cur_section:
                sections_seen.add(cur_section)
            cur_entry = None
            continue
        if cur_section is None:
            continue
        m_meth = re.match(r"-\s+method:\s*([A-Z]+)\s*$", stripped)
        if indent == 4 and m_meth:
            cur_entry = {"section": cur_section, "method": m_meth.group(1)}
            entries.append(cur_entry)
            continue
        if indent == 6 and cur_entry is not None and ":" in stripped:
            k, v = stripped.split(":", 1)
            cur_entry[k.strip()] = v.strip().strip('"')
    return sections_seen, entries


def _validate_api_contract(text: str) -> list[str]:
    errs = []
    for needle in ("schema_version:", "invariants:", "cli:", "http:", "/ping", "/password/state", "/nodes", "/resetpw", "/removenode"):
        if needle not in text:
            errs.append(f"api-contract.yaml missing required section/entry {needle!r}")
    sections, entries = _extract_yaml_http_entries(text)
    for req_sec in ("public_routes", "authenticated_routes"):
        if req_sec not in sections:
            errs.append(f"api-contract.yaml missing required section http.{req_sec}")
    doc_routes: set[tuple[str, str]] = set()
    by_route: dict[tuple[str, str], dict[str, str]] = {}
    for e in entries:
        meth = e.get("method", "")
        path = e.get("path", "")
        if meth and path:
            doc_routes.add((meth, path))
            by_route[(meth, path)] = e
    # Validate confirmation redline metadata is not drifted.
    reset_entry = by_route.get(("POST", "/resetpw"))
    if not reset_entry or reset_entry.get("unconfirmed_status") != "409" or reset_entry.get("unconfirmed_code") != "CONFIRMATION_REQUIRED":
        errs.append("api-contract.yaml POST /resetpw must declare unconfirmed_status=409 and unconfirmed_code=CONFIRMATION_REQUIRED")
    for rm_path in ("/removenode", "/delnode"):
        rm_entry = by_route.get(("POST", rm_path))
        if not rm_entry or rm_entry.get("requires_field") != "cleanup_confirmed":
            errs.append(f"api-contract.yaml POST {rm_path} must declare requires_field=cleanup_confirmed")
    server_go = ROOT / "go" / "internal" / "httpapi" / "server.go"
    if server_go.exists():
        code_routes = _extract_server_http_routes(server_go)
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
