#!/usr/bin/env python3
"""Static invariant linter for Go, React UI, and contracts/ (v2 section 7.2)."""
from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(Path(__file__).resolve().parent))
import lint_repo_invariants as repo_lint  # noqa: E402

CGO_IMPORT_RE = re.compile(r'^\s*import\s+"C"\s*$', re.M)
GO_SECRET_LOG_RE = re.compile(
    r"\b(?:fmt\.(?:Print|Printf|Println|Fprint|Fprintf|Fprintln|Errorf)|errors\.New|log\.(?:Print|Printf|Println|Fatal|Fatalf|Panic|Panicf)|slog\.(?:Info|Warn|Error|Debug))\s*\([^)\n]*\b(?:"
    + "secret" + "_id|" + "secret" + "_key|" + "Secret" + "Id|" + "Secret" + "Key|"
    + "secret" + "ID|" + "secret" + "Key|" + "ssh" + "_password|" + "ssh" + "Password|"
    + "private" + "_key|" + "private" + "Key|" + "pass" + "phrase"
    + r")\b"
)
ALLOWED_GO_MODS = frozenset({"golang.org/x/crypto", "golang.org/x/sys"})
HTTPAPI_IMPORT_PATH = "github.com/AdgaiWalker/VPN-OwnLine/go/internal/httpapi"
HTTPAPI_IMPORT_ALLOWED_PREFIXES = ("go/cmd/ownlined/", "go/internal/httpapi/")
GO_COMMENT_OR_STRING_RE = re.compile(r'//[^\n]*|/\*[\s\S]*?\*/|"(?:\\.|[^"\\])*"|`[^`]*`')
GO_DECL_START_RE = re.compile(r"^\s*(?:const|var|type|func)\b")
GO_IMPORT_BLOCK_RE = re.compile(r"(?m)^\s*import\s*\(([\s\S]*?)\)")
GO_IMPORT_SINGLE_RE = re.compile(r'(?m)^\s*import\s+(?:[A-Za-z_][A-Za-z0-9_]*\s+|\.\s+)?("([^"]+)"|`([^`]+)`)')
GO_QUOTED_PATH_RE = re.compile(r'"([^"]+)"|`([^`]+)`')


def _extract_go_imports(src: str) -> list[str]:
    # Strip line and block comments while keeping string/raw literals intact.
    cleaned = GO_COMMENT_OR_STRING_RE.sub(
        lambda m: "" if m.group(0).startswith(("//", "/*")) else m.group(0),
        src,
    )
    # Per Go grammar, import declarations precede all const/var/type/func declarations.
    header_lines: list[str] = []
    for ln in cleaned.splitlines():
        if GO_DECL_START_RE.match(ln):
            break
        header_lines.append(ln)
    header = "\n".join(header_lines)
    imports: list[str] = []
    for block in GO_IMPORT_BLOCK_RE.findall(header):
        for qm in GO_QUOTED_PATH_RE.finditer(block):
            imports.append(qm.group(1) or qm.group(2))
    for sm in GO_IMPORT_SINGLE_RE.finditer(header):
        imports.append(sm.group(2) or sm.group(3))
    return imports


def run_checks(root: Path = ROOT) -> list[str]:
    ctx = repo_lint._RepoCtx(root)
    errs: list[str] = []

    # Shared checks delegated to lint_repo_invariants (single source of truth).
    for fn in (
        repo_lint.check_zero_emojis,
        repo_lint.check_control_plane_single_writer,
        repo_lint.check_provenance_guard,
        repo_lint.check_credentials_and_crypto,
        repo_lint.check_ethical_redlines,
        repo_lint.check_dual_http_prefix_parity,
    ):
        errs.extend(f"[{e['rule']}] {e['message']}" for e in fn(ctx.root, ctx=ctx))

    # Go module external dependency allowlist.
    if ctx.exists("go/go.mod"):
        in_block = False
        for raw_ln in ctx.text("go/go.mod").splitlines():
            ln = raw_ln.split("//", 1)[0].strip()
            if ln.startswith("require ("):
                in_block = True
            elif in_block and ln == ")":
                in_block = False
            else:
                toks = ln.split()
                mod = toks[0] if (in_block and toks) else (toks[1] if ln.startswith("require ") and len(toks) >= 2 else "")
                if mod and mod not in ALLOWED_GO_MODS:
                    errs.append(f"[go_mod_allowlist] go/go.mod requires disallowed external module: {mod}")

    # Go-specific zero_cgo and raw secret logging checks.
    for rel in ctx.files("go", (".go",)):
        if rel.endswith("_test.go"):
            continue
        txt = ctx.text(rel)
        if rel.startswith(("go/cmd/ownlined/", "go/internal/")) and CGO_IMPORT_RE.search(txt):
            errs.append(f'[zero_cgo] {rel} must not import "C"')
        if GO_SECRET_LOG_RE.search(txt):
            errs.append(f"[credentials_no_raw_secret_log] {rel} logs raw secret identifier")
        if not rel.startswith(HTTPAPI_IMPORT_ALLOWED_PREFIXES):
            for imp in _extract_go_imports(txt):
                if imp == HTTPAPI_IMPORT_PATH or imp.startswith(HTTPAPI_IMPORT_PATH + "/"):
                    errs.append(
                        f"[no_external_httpapi_import] {rel} must not import {imp} "
                        "(only go/cmd/ownlined/ and go/internal/httpapi/ may import internal/httpapi)"
                    )

    return errs


def main() -> int:
    errs = run_checks(ROOT)
    if errs:
        for e in errs:
            print(f"FAIL {e}", file=sys.stderr)
        return 1
    print("OK: lint_go_invariants passed (9 invariant groups, 0 violations).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
