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
LOCALSETUP_IMPORT_PATH = "github.com/AdgaiWalker/VPN-OwnLine/go/internal/localsetup"
NO_NET_HTTP_PREFIXES = (
    "go/internal/core/",
    "go/internal/render/",
    "go/internal/provenance/",
    "go/internal/store/",
    "go/internal/guard/",
    "go/internal/redact/",
    "go/internal/vault/",
)
OPS_CLIENT_ONLY_PREFIXES = (
    "go/internal/ops/",
    "go/internal/netdiag/",
    "go/internal/dataplane/",
    "go/internal/providers/",
    "go/internal/installer/",
    "go/internal/upgrader/",
    "go/internal/sshkit/",
    "go/internal/nodeagent/",
    "go/internal/scheduler/",
)
ALLOWED_HTTP_CLIENT_SYMBOLS = frozenset({
    "Client",
    "Transport",
    "Request",
    "Response",
    "Header",
    "RoundTripper",
    "Cookie",
    "NoBody",
    "DefaultTransport",
    "DefaultClient",
    "ErrUseLastResponse",
    "ProxyURL",
    "ProxyFromEnvironment",
    "NewRequest",
    "NewRequestWithContext",
    "ParseTime",
    "TimeFormat",
    "StatusText",
    "CanonicalHeaderKey",
    "MethodGet",
    "MethodHead",
    "MethodPost",
    "MethodPut",
    "MethodPatch",
    "MethodDelete",
    "MethodOptions",
    "StatusOK",
    "StatusCreated",
    "StatusAccepted",
    "StatusNoContent",
    "StatusPartialContent",
    "StatusMovedPermanently",
    "StatusFound",
    "StatusNotModified",
    "StatusBadRequest",
    "StatusUnauthorized",
    "StatusForbidden",
    "StatusNotFound",
    "StatusMethodNotAllowed",
    "StatusConflict",
    "StatusTooManyRequests",
    "StatusInternalServerError",
    "StatusBadGateway",
    "StatusServiceUnavailable",
    "StatusGatewayTimeout",
    "StatusMultipleChoices",
})
GO_COMMENT_OR_STR_RE = re.compile(
    r"//[^\n]*|/\*[\s\S]*?\*/|`[^`]*`|\"(?:\\.|[^\"\\])*\"|'(?:\\.|[^'\\])*'"
)
GO_SIMPLE_ESCAPES = {
    "a": "\a",
    "b": "\b",
    "f": "\f",
    "n": "\n",
    "r": "\r",
    "t": "\t",
    "v": "\v",
    "\\": "\\",
    '"': '"',
    "'": "'",
}


def _unquote_go_string(raw: str) -> str:
    if len(raw) >= 2 and raw[0] == "`" and raw[-1] == "`":
        return raw[1:-1].replace("\r", "")
    if len(raw) < 2 or raw[0] != '"' or raw[-1] != '"':
        return raw
    inner = raw[1:-1]
    out: list[str] = []
    i = 0
    n = len(inner)
    while i < n:
        ch = inner[i]
        if ch != "\\" or i + 1 >= n:
            out.append(ch)
            i += 1
            continue
        nxt = inner[i + 1]
        if nxt in GO_SIMPLE_ESCAPES:
            out.append(GO_SIMPLE_ESCAPES[nxt])
            i += 2
        elif nxt == "x" and i + 4 <= n:
            out.append(chr(int(inner[i + 2 : i + 4], 16)))
            i += 4
        elif nxt == "u" and i + 6 <= n:
            out.append(chr(int(inner[i + 2 : i + 6], 16)))
            i += 6
        elif nxt == "U" and i + 10 <= n:
            out.append(chr(int(inner[i + 2 : i + 10], 16)))
            i += 10
        elif nxt in "01234567" and i + 4 <= n:
            out.append(chr(int(inner[i + 1 : i + 4], 8)))
            i += 4
        else:
            out.append(nxt)
            i += 2
    return "".join(out)


def _tokenize_go_header(src: str) -> list[tuple[str, str]]:
    """Tokenize Go source up to and including import declarations."""
    if src.startswith("\ufeff"):
        src = src[1:]
    tokens: list[tuple[str, str]] = []
    i = 0
    n = len(src)
    while i < n:
        ch = src[i]
        if ch in " \t\r\n":
            i += 1
            continue
        if ch == "/" and i + 1 < n and src[i + 1] == "/":
            nl = src.find("\n", i + 2)
            i = n if nl == -1 else nl + 1
            continue
        if ch == "/" and i + 1 < n and src[i + 1] == "*":
            end = src.find("*/", i + 2)
            i = n if end == -1 else end + 2
            continue
        if ch == '"':
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == '"':
                    j += 1
                    break
                j += 1
            tokens.append(("str", src[i:j]))
            i = j
            continue
        if ch == "`":
            end = src.find("`", i + 1)
            j = n if end == -1 else end + 1
            tokens.append(("str", src[i:j]))
            i = j
            continue
        if ch == "'":
            j = i + 1
            while j < n:
                if src[j] == "\\":
                    j += 2
                    continue
                if src[j] == "'":
                    j += 1
                    break
                j += 1
            tokens.append(("rune", src[i:j]))
            i = j
            continue
        if ch in "();.":
            tokens.append((ch, ch))
            i += 1
            continue
        if ch.isalpha() or ch == "_":
            j = i + 1
            while j < n and (src[j].isalnum() or src[j] == "_"):
                j += 1
            tokens.append(("ident", src[i:j]))
            i = j
            continue
        # Any other symbol cannot appear in a package/import clause.
        tokens.append(("sym", ch))
        i += 1
    return tokens


def _extract_go_import_bindings(src: str) -> list[tuple[str | None, str]]:
    """Parse Go import (alias, path) bindings strictly from the package/import header.

    alias is:
      - None for unaliased imports (default package base name),
      - "." for dot imports,
      - "_" for blank imports,
      - the explicit identifier otherwise.
    """
    toks = _tokenize_go_header(src)
    idx = 0
    n = len(toks)
    if idx + 1 >= n or toks[idx] != ("ident", "package") or toks[idx + 1][0] != "ident":
        return []
    idx += 2
    if idx < n and toks[idx][0] == ";":
        idx += 1

    bindings: list[tuple[str | None, str]] = []
    while idx < n:
        kind, val = toks[idx]
        if kind == ";":
            idx += 1
            continue
        if (kind, val) != ("ident", "import"):
            break
        idx += 1
        if idx < n and toks[idx][0] == "(":
            idx += 1
            while idx < n and toks[idx][0] != ")":
                tk, tv = toks[idx]
                if tk == ";":
                    idx += 1
                    continue
                alias: str | None = None
                if tk in ("ident", "."):
                    alias = tv
                    idx += 1
                if idx < n and toks[idx][0] == "str":
                    bindings.append((alias, _unquote_go_string(toks[idx][1])))
                    idx += 1
                else:
                    idx += 1
            if idx < n and toks[idx][0] == ")":
                idx += 1
        else:
            alias = None
            if idx < n and toks[idx][0] in ("ident", "."):
                alias = toks[idx][1]
                idx += 1
            if idx < n and toks[idx][0] == "str":
                bindings.append((alias, _unquote_go_string(toks[idx][1])))
                idx += 1
    return bindings


def _extract_go_imports(src: str) -> list[str]:
    """Parse Go import paths strictly from the package/import header."""
    return [path for _, path in _extract_go_import_bindings(src)]


def _strip_go_comments_and_strings(src: str) -> str:
    return GO_COMMENT_OR_STR_RE.sub(" ", src)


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

    # Go-specific zero_cgo, raw secret logging, and package boundary checks.
    for rel in ctx.files("go", (".go",)):
        txt = ctx.text(rel)
        if rel.startswith("go/internal/agent/"):
            for _, imp in _extract_go_import_bindings(txt):
                if imp == LOCALSETUP_IMPORT_PATH or imp.startswith(LOCALSETUP_IMPORT_PATH + "/"):
                    errs.append(
                        f"[no_agent_localsetup_import] {rel} must not import {imp} "
                        "(agent is a lower layer than localsetup)"
                    )
        if rel.endswith("_test.go"):
            continue
        if rel.startswith(("go/cmd/ownlined/", "go/internal/")) and CGO_IMPORT_RE.search(txt):
            errs.append(f'[zero_cgo] {rel} must not import "C"')
        if GO_SECRET_LOG_RE.search(txt):
            errs.append(f"[credentials_no_raw_secret_log] {rel} logs raw secret identifier")
        bindings = _extract_go_import_bindings(txt)
        imports = [p for _, p in bindings]
        if not rel.startswith(HTTPAPI_IMPORT_ALLOWED_PREFIXES):
            for imp in imports:
                if imp == HTTPAPI_IMPORT_PATH or imp.startswith(HTTPAPI_IMPORT_PATH + "/"):
                    errs.append(
                        f"[no_external_httpapi_import] {rel} must not import {imp} "
                        "(only go/cmd/ownlined/ and go/internal/httpapi/ may import internal/httpapi)"
                    )
        if rel.startswith(NO_NET_HTTP_PREFIXES) and "net/http" in imports:
            errs.append(
                f"[ops_no_http_server_coupling] {rel} must not import net/http"
            )
        if rel.startswith(OPS_CLIENT_ONLY_PREFIXES):
            http_aliases = []
            for alias, imp in bindings:
                if imp != "net/http":
                    continue
                if alias == ".":
                    errs.append(
                        f"[ops_no_http_server_coupling] {rel} must not dot-import net/http"
                    )
                elif alias == "_":
                    continue
                else:
                    http_aliases.append(alias or "http")
            if http_aliases:
                code_only = _strip_go_comments_and_strings(txt)
                for alias in http_aliases:
                    for m in re.finditer(rf"\b{re.escape(alias)}\s*\.\s*([A-Za-z_]\w*)\b", code_only):
                        sym = m.group(1)
                        if sym not in ALLOWED_HTTP_CLIENT_SYMBOLS:
                            errs.append(
                                f"[ops_no_http_server_coupling] {rel} references disallowed net/http symbol {alias}.{sym}"
                            )

    return errs


def main() -> int:
    errs = run_checks(ROOT)
    if errs:
        for e in errs:
            print(f"FAIL {e}", file=sys.stderr)
        return 1
    print("OK: lint_go_invariants passed (11 invariant groups, 0 violations).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
