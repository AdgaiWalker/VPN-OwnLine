#!/usr/bin/env python3
"""Static invariant linter for Go, React UI, and contracts/ (v2 section 7.2)."""
from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SKIP_DIRS = frozenset({"node_modules", "dist", "build", "bin", ".wails", "__pycache__", "vendor"})
EMOJI_RE = re.compile(r"[\U0001F300-\U0001FAFF\u2600-\u26FF\u2700-\u2705\u2708-\u270D\u2728\u274C\u274E\u2753-\u2755\u2757\u2795-\u2797\u27B0\u27BF]")
PROVENANCE_MUTATION_RE = re.compile(r'systemctl["\'\s,]+(?:restart|stop|disable)["\'\s,]+(?:sing-box|caddy)')
SECRET_STORAGE_RE = re.compile(r"""(?:localStorage|sessionStorage)\.setItem\(\s*["'][^"']*(?:password|passwd|passphrase|secret|private_key|sub_token)""", re.I)
ETHICAL_RE = re.compile(
    r"\b(?:" + "tzu" + "til|" + "time" + r"datectl)\b|"
    + "/etc/(?:" + "time" + "zone|" + "local" + r"time)\b|"
    + "Object\\.define" + r"Property\s*\(\s*(?:navigator|Intl|document\.fonts)\b|"
    + "Intl\\.DateTime" + r"Format\s*=|"
    + "navigator\\.(?:" + "lang" + "uage|" + "lang" + r"uages)\s*="
)
NODE_WRITE_RE = re.compile(r"(?:os\.WriteFile|os\.OpenFile|os\.Create|store\.DumpJSON|store\.UpdateJSON)\s*\([^)\n]*(?:nodes\.json|settings\.json)")
NODE_FILE_REF_RE = re.compile(r'["\'](?:[^"\']*/)?(?:nodes\.json|settings\.json)["\']')
GO_ANY_WRITE_RE = re.compile(r"\b(?:os\.WriteFile|os\.OpenFile|os\.Create|store\.DumpJSON|store\.UpdateJSON)\s*\(")
CGO_IMPORT_RE = re.compile(r'^\s*import\s+"C"\s*$', re.M)
GO_SECRET_LOG_RE = re.compile(
    r"\b(?:fmt\.(?:Print|Printf|Println|Fprint|Fprintf|Fprintln|Errorf)|errors\.New|log\.(?:Print|Printf|Println|Fatal|Fatalf|Panic|Panicf)|slog\.(?:Info|Warn|Error|Debug))\s*\([^)\n]*\b(?:"
    + "secret" + "_id|" + "secret" + "_key|" + "Secret" + "Id|" + "Secret" + "Key|"
    + "secret" + "ID|" + "secret" + "Key|" + "ssh" + "_password|" + "ssh" + "Password|"
    + "private" + "_key|" + "private" + "Key|" + "pass" + "phrase"
    + r")\b"
)
UI_API_CALL_RE = re.compile(r"/api/[a-zA-Z0-9_./-]+")
GO_CASE_LINE_RE = re.compile(r"^\s*case\s+(.+):", re.M)
GO_STRING_LIT_RE = re.compile(r'"([^"]*)"')
MULTI_SLASH_RE = re.compile(r"/{2,}")


def _iter_files(base: Path, exts: tuple[str, ...]) -> list[Path]:
    if not base.is_dir():
        return []
    out: list[Path] = []
    for p in sorted(base.rglob("*")):
        if any(part in SKIP_DIRS for part in p.parts):
            continue
        if p.is_file() and p.suffix in exts:
            out.append(p)
    return out


def _normalize_api_path(path: str) -> str:
    p = MULTI_SLASH_RE.sub("/", path.strip()).rstrip("/")
    if not p.startswith("/"):
        p = "/" + p
    while p.startswith("/api/"):
        p = p[4:]
    if p == "/api":
        return ""
    return p


def _extract_go_http_routes(server_go: Path) -> set[str]:
    txt = server_go.read_text(encoding="utf-8", errors="replace")
    routes: set[str] = set()
    for m in GO_CASE_LINE_RE.finditer(txt):
        for lit in GO_STRING_LIT_RE.findall(m.group(1)):
            if lit == "" or lit.startswith("/"):
                routes.add(lit)
    return routes


def run_checks(root: Path = ROOT) -> list[str]:
    errs: list[str] = []

    # 1. Zero emojis across go/, desktop/, ui/, contracts/
    for sub, exts in (("go", (".go", ".mod")), ("desktop", (".go", ".mod", ".json", ".desktop")), ("ui", (".ts", ".tsx", ".js", ".css", ".html", ".json")), ("contracts", (".json", ".yaml"))):
        for p in _iter_files(root / sub, exts):
            txt = p.read_text(encoding="utf-8", errors="replace")
            if EMOJI_RE.search(txt):
                errs.append(f"[zero_emojis] {p.relative_to(root)} contains forbidden emoji")

    # 1b. Go module external dependency allowlist (only golang.org/x/crypto and golang.org/x/sys permitted)
    gomod = root / "go/go.mod"
    if gomod.is_file():
        allowed_mods = frozenset({"golang.org/x/crypto", "golang.org/x/sys"})
        in_block = False
        for raw_ln in gomod.read_text(encoding="utf-8", errors="replace").splitlines():
            ln = raw_ln.split("//", 1)[0].strip()
            if ln.startswith("require ("):
                in_block = True
                continue
            if in_block and ln == ")":
                in_block = False
                continue
            mod_path = ""
            if in_block and ln:
                mod_path = ln.split()[0]
            elif ln.startswith("require ") and len(ln.split()) >= 2:
                mod_path = ln.split()[1]
            if mod_path and mod_path not in allowed_mods:
                errs.append(f"[go_mod_allowlist] go/go.mod requires disallowed external module: {mod_path}")

    # 2. Go-specific invariants (go/ and desktop/; desktop/ exempt from zero_cgo due to Wails native WebView)
    for p in _iter_files(root / "go", (".go",)) + _iter_files(root / "desktop", (".go",)):
        rel = p.relative_to(root).as_posix()
        txt = p.read_text(encoding="utf-8", errors="replace")
        is_test = rel.endswith("_test.go")

        if not is_test and (rel.startswith("go/cmd/ownlined/") or rel.startswith("go/internal/")):
            if CGO_IMPORT_RE.search(txt):
                errs.append(f"[zero_cgo] {rel} must not import \"C\"")

        if not is_test and not rel.startswith(("go/internal/core/", "go/internal/store/")):
            if NODE_WRITE_RE.search(txt) or (NODE_FILE_REF_RE.search(txt) and GO_ANY_WRITE_RE.search(txt)):
                errs.append(f"[single_writer] {rel} writes nodes.json/settings.json outside core/store")

        if not is_test and not rel.startswith("go/internal/provenance/"):
            if PROVENANCE_MUTATION_RE.search(txt) and "provenance" not in txt:
                errs.append(f"[provenance_guard] {rel} mutates sing-box/caddy without provenance check")

        if not is_test and ETHICAL_RE.search(txt):
            errs.append(f"[ethical_redlines] {rel} violates ethical redline")

        if not is_test and GO_SECRET_LOG_RE.search(txt):
            errs.append(f"[credentials_no_raw_secret_log] {rel} logs raw secret identifier")

    # 3. UI-specific invariants + dual_http_prefix_parity against go/internal/httpapi/server.go
    server_go = root / "go/internal/httpapi/server.go"
    go_routes: set[str] | None = None
    if server_go.is_file():
        server_txt = server_go.read_text(encoding="utf-8", errors="replace")
        if "NormalizeAPIPath(" not in server_txt:
            errs.append("[dual_http_prefix_parity] go/internal/httpapi/server.go must normalize routes with NormalizeAPIPath")
        go_routes = _extract_go_http_routes(server_go)
        local_go = root / "go/internal/localsetup/server.go"
        if local_go.is_file():
            for lit in GO_STRING_LIT_RE.findall(local_go.read_text(encoding="utf-8", errors="replace")):
                if lit.startswith("/api/"):
                    go_routes.add(_normalize_api_path(lit))

    for p in _iter_files(root / "ui", (".ts", ".tsx", ".js", ".jsx", ".html")):
        rel = p.relative_to(root).as_posix()
        txt = p.read_text(encoding="utf-8", errors="replace")
        if SECRET_STORAGE_RE.search(txt):
            errs.append(f"[credentials_no_secret_persist] {rel} stores secret in web storage")
        if ETHICAL_RE.search(txt):
            errs.append(f"[ethical_redlines] {rel} violates ethical redline")
        if go_routes is not None and "/api/" in txt:
            for ep in sorted(set(UI_API_CALL_RE.findall(txt))):
                norm = _normalize_api_path(ep)
                if norm not in go_routes:
                    errs.append(f"[dual_http_prefix_parity] {rel} calls {ep} (normalized {norm}), which is not registered in go/internal/httpapi/server.go")

    return errs


def main() -> int:
    errs = run_checks(ROOT)
    if errs:
        for e in errs:
            print(f"FAIL {e}", file=sys.stderr)
        return 1
    print("OK: lint_go_invariants passed (8 invariant groups, 0 violations).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
