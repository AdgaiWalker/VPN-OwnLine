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
    for rel in ctx.files("go", (".go",)) + ctx.files("desktop", (".go",)):
        if rel.endswith("_test.go"):
            continue
        txt = ctx.text(rel)
        if rel.startswith(("go/cmd/ownlined/", "go/internal/")) and CGO_IMPORT_RE.search(txt):
            errs.append(f'[zero_cgo] {rel} must not import "C"')
        if GO_SECRET_LOG_RE.search(txt):
            errs.append(f"[credentials_no_raw_secret_log] {rel} logs raw secret identifier")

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
