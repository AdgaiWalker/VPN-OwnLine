#!/usr/bin/env python3
"""Static and AST invariant linter enforcing repository architecture, security, and hygiene rules (stdlib only)."""
from __future__ import annotations

import json
import os
import re
import struct
import sys
from pathlib import Path

TOOL_VERSION = "2.0.0"
SKIP_DIRS = frozenset({
    ".git", ".hg", ".svn", ".agents", ".ops-private", ".backups-private",
    ".venv", "venv", ".pytest_cache", ".mypy_cache", ".ruff_cache",
    ".hypothesis", ".codegraph", "node_modules", "__pycache__", "dist",
    "dist-ci", "build", "out", "vendor",
})
ALLOWED_ROOT_MDS = frozenset({"AGENTS.md", "README.md"})
ALLOWED_EXACT_MDS = frozenset({"skills/ownline-local/SKILL.md"})
ALLOWED_MD_PREFIXES = ("docs/", "research/", ".github/ISSUE_TEMPLATE/")
FORBIDDEN_TRACKED_PREFIXES = (
    ".ops-private/", ".backups-private/", "archive/",
    "prompt/", "docs/核心文档/", "docs/设计/", "docs/归档/",
)
_RE_CACHE: dict = {}

MAX_FUNCTION_LINES = 120
GRANDFATHERED_LONG_FUNCTIONS: dict[tuple[str, str], int] = {}

HOST_INVARIANTS = (
    ("deploy/Caddyfile.example", ("handle_errors {", "header -Server", "handle_path /api/*"), (":80 {", ":80\n")),
    (
        "deploy/install.sh",
        ('exec "$OWNLINED_BIN" install --repo "$REPO"', '"$OWNLINED_BIN" --self-check'),
        ("python3", ":80 {"),
    ),
    (
        "go/internal/installer/installer.go",
        (
            'chownRootGroup(tmpPath, "caddy")',
            'chownRootGroup(cfgPath, "sing-box")',
            'chownRootGroup(hy2Key, "sing-box")',
            "0o640",
            "0o600",
            "render.RenderCanonicalCaddyfile",
            "contracts.LoadDependencies()",
        ),
        ("InsecureSkipVerify",),
    ),
    (
        "deploy/systemd/admin.service",
        ("ExecStart=/opt/web/ownlined --listen 127.0.0.1:8099 --data-dir /opt/web-data", "ProtectSystem=strict"),
        ("python3", "admin.py"),
    ),
    ("deploy/systemd/sing-box.service", ("ConditionPathExists=!/var/lib/ownline/quota-paused", "User=sing-box", "Group=sing-box"), ()),
    ("go/internal/render/caddy.go", ("handle_errors {", "header -Server", "handle_path /api/*", "func RenderCanonicalCaddyfile"), ()),
    ("go/internal/sshkit/provision_node.go", ("chown root:sing-box /opt/sing-box/config.json", "chmod 640 /opt/sing-box/config.json", "chmod 640 /opt/sing-box/hy2.key"), ()),
    ("scripts/ops/cf_origin_lock.sh", ('if [ "$PORT" -eq 22 ] || [ "$PORT" -eq 443 ]; then', 'CHAIN="OWNLINE-ORIGIN-${PORT}"'), ()),
)


def _rx(pat, flags=0):
    k = (pat, flags)
    if (r := _RE_CACHE.get(k)) is None:
        r = _RE_CACHE[k] = re.compile(pat, flags)
    return r


def _iter_files_sorted(root_s: str) -> list[str]:
    out, plen = [], len(root_s) + 1

    def _scan(d: str) -> None:
        try:
            ents = sorted(os.scandir(d), key=lambda e: e.name)
        except OSError:
            return
        rel, dirs = ("" if d == root_s else d[plen:].replace(os.sep, "/") + "/"), []
        for e in ents:
            if e.is_dir(follow_symlinks=False):
                if e.name not in SKIP_DIRS:
                    dirs.append(e.path)
            else:
                out.append(rel + e.name)
        for sub in dirs:
            _scan(sub)

    _scan(root_s)
    return out


class _RepoCtx:
    """Single-pass file index with shared raw/text/AST caches."""

    def __init__(self, root: Path) -> None:
        self.root = root.resolve()
        self.root_s = str(self.root)
        self._files: list[str] | None = None
        self._file_set: set[str] | None = None
        self._raws: dict[str, bytes] = {}
        self._texts: dict[str, str] = {}
        self._asts: dict = {}

    def all_files(self) -> list[str]:
        if self._files is None:
            self._files = _iter_files_sorted(self.root_s)
            self._file_set = set(self._files)
        return self._files

    def files(self, prefix: str, suffixes: tuple[str, ...], shallow: bool = False) -> list[str]:
        pref = "" if not prefix else (prefix.rstrip("/") + "/")
        plen = len(pref)
        return [r for r in self.all_files() if (not pref or r.startswith(pref)) and (not shallow or "/" not in r[plen:]) and r.endswith(suffixes)]

    def exists(self, rel: str) -> bool:
        return (rel in self._file_set) if self._file_set is not None else os.path.isfile(os.path.join(self.root_s, rel))

    def raw(self, rel: str) -> bytes:
        if (b := self._raws.get(rel)) is None:
            with open(os.path.join(self.root_s, rel), "rb") as f:
                b = f.read()
            self._raws[rel] = b
        return b

    def text(self, rel: str) -> str:
        if (t := self._texts.get(rel)) is None:
            t = self.raw(rel).decode("utf-8", "replace")
            self._texts[rel] = t
        return t

    def tree(self, rel: str):
        if (cached := self._asts.get(rel)) is None:
            import ast
            try:
                cached = ast.parse(self.text(rel), filename=os.path.join(self.root_s, rel))
            except SyntaxError as exc:
                cached = exc
            self._asts[rel] = cached
        return cached


_ctx = lambda root, ctx: ctx if ctx is not None else _RepoCtx(root)
_err = lambda rule, path, message: {"rule": rule, "path": path, "message": message}
_is_test_file = lambda rel: (
    rel.startswith("tests/")
    or rel.endswith("_test.go")
    or (n := rel.rsplit("/", 1)[-1]).endswith("_tests.py")
    or n == "tests.py"
    or n.startswith("test_")
)


def _normalize_api_path(path: str) -> str:
    p = _rx(r"/{2,}").sub("/", path.strip()).rstrip("/")
    if not p.startswith("/"):
        p = "/" + p
    while p.startswith("/api/"):
        p = p[4:]
    if p == "/api":
        return ""
    return p


def _git_tracked_files(root: Path) -> list[str]:
    idx = root / ".git" / "index"
    if idx.is_file():
        try:
            data = idx.read_bytes()
            if data[:4] == b"DIRC":
                ver, count = struct.unpack("!II", data[4:12])
                if ver in (2, 3):
                    pos, names = 12, []
                    for _ in range(count):
                        flags = struct.unpack("!H", data[pos + 60 : pos + 62])[0]
                        off = 64 if (ver == 3 and (flags & 0x4000)) else 62
                        end = data.index(b"\x00", pos + off)
                        names.append(data[pos + off : end].decode("utf-8", "surrogateescape"))
                        pos += ((end - pos + 1) + 7) & ~7
                    return names
        except (OSError, ValueError, struct.error):
            pass
    if (root / ".git").exists():
        import subprocess
        try:
            proc = subprocess.run(["git", "-c", "core.quotepath=false", "ls-files"], cwd=root, capture_output=True, text=True, timeout=15, check=False)
            if proc.returncode == 0:
                return proc.stdout.splitlines()
        except (OSError, subprocess.SubprocessError):
            pass
    return []


def check_zero_emojis(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    cands = (
        c.files("server", (".py",))
        + c.files("web/src", (".ts", ".js", ".css", ".html"))
        + [r for r in c.files("ui/apps", (".ts", ".tsx", ".css")) if "__tests__" not in r]
        + c.files("scripts", (".py",), shallow=True)
        + c.files("deploy", (".sh", ".py"))
        + [s for s in ("AGENTS.md", "GLOSSARY.md") if c.exists(s)]
        + c.files("skills", (".md",))
    )
    eb_re, e_re = _rx(rb"\xf0\x9f|\xe2[\x98-\x9e]"), None
    for rel in dict.fromkeys(cands):
        raw = c.raw(rel)
        if raw.isascii() or (b"\xf0\x9f" not in raw and b"\xe2" not in raw) or not eb_re.search(raw):
            continue
        if e_re is None:
            e_re = _rx(r"[\U0001F300-\U0001FAFF\u2600-\u26FF\u2700-\u2705\u2708-\u270D\u2728\u274C\u274E\u2753-\u2755\u2757\u2795-\u2797\u27B0\u27BF]")
        txt = c.text(rel)
        if not e_re.search(txt):
            continue
        for ln_no, line in enumerate(txt.splitlines(), 1):
            if hits := e_re.findall(line):
                errors.append(_err("zero_emojis", rel, f"{rel}:{ln_no} contains forbidden emoji(s): {''.join(dict.fromkeys(hits))}"))
                break
    return errors


def check_single_docs_root(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c = _ctx(root, ctx)
    errors = [
        _err("single_docs_root", r, f"Markdown file outside allowed Single Docs Root: {r}")
        for r in c.files("", (".md", ".MD"))
        if r not in ALLOWED_ROOT_MDS and r not in ALLOWED_EXACT_MDS and not r.startswith(ALLOWED_MD_PREFIXES)
    ]
    if c.exists(".gitignore"):
        gi = c.text(".gitignore")
        errors.extend(
            _err("single_docs_root", ".gitignore", f".gitignore must exclude private runtime directory {p}/")
            for p in (".ops-private", ".backups-private")
            if p not in gi
        )
    errors.extend(
        _err("single_docs_root", t, f"Forbidden or private path tracked in git: {t}")
        for t in _git_tracked_files(c.root)
        if t.startswith(FORBIDDEN_TRACKED_PREFIXES)
    )
    return errors


def _extract_go_routes(txt: str) -> set[str]:
    routes: set[str] = set()
    for m in _rx(r"^\s*case\s+(.+):", re.M).finditer(txt):
        for lit in _rx(r'"([^"]*)"').findall(m.group(1)):
            if lit == "" or lit.startswith("/"):
                routes.add(lit)
    return routes


def check_dual_http_prefix_parity(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c = _ctx(root, ctx)
    has_ui = (c.root / "ui" / "apps" / "web" / "src").is_dir()
    src_sub = "web/src/ts" if (c.root / "web/src/ts").is_dir() else "web/src/js"
    src_ext = (".ts",) if src_sub == "web/src/ts" else (".js",)
    has_legacy = (c.root / src_sub).is_dir()
    if not (c.exists("go/internal/httpapi/server.go") and c.exists("go/internal/localsetup/server.go") and (has_ui or has_legacy)):
        return []
    errors = []
    server_txt = c.text("go/internal/httpapi/server.go")
    if "NormalizeAPIPath(" not in server_txt:
        errors.append(_err("dual_http_prefix_parity", "go/internal/httpapi/server.go", "server.go must normalize routes with NormalizeAPIPath"))
    admin_routes = _extract_go_routes(server_txt)
    local_routes = _extract_go_routes(c.text("go/internal/localsetup/server.go"))
    api_re = _rx(r"/api/[a-zA-Z0-9_./-]+")
    scan_files = (
        [r for r in c.files("ui/apps/web/src", (".ts", ".tsx")) if "__tests__" not in r]
        if has_ui
        else []
    ) + (c.files(src_sub, src_ext, shallow=True) if has_legacy else [])
    for rel in scan_files:
        if rel.endswith(".d.ts") or b"/api/" not in c.raw(rel):
            continue
        is_local = rel.endswith(("local-setup.ts", "local-vault.ts", "local-setup.js", "local-vault.js", "LocalSetupApp.tsx", "LocalVaultApp.tsx"))
        for ep in sorted(set(api_re.findall(c.text(rel)))):
            if is_local and ep not in local_routes:
                errors.append(_err("dual_http_prefix_parity", rel, f"{rel} calls {ep}, which is not handled in go/internal/localsetup/server.go"))
            elif not is_local and (norm := _normalize_api_path(ep)) not in admin_routes:
                errors.append(_err("dual_http_prefix_parity", rel, f"{rel} calls {ep} (normalized {norm}), which is not handled in go/internal/httpapi/server.go"))
    if c.exists("deploy/Caddyfile.example") and "handle_path /api/*" not in c.text("deploy/Caddyfile.example"):
        errors.append(_err("dual_http_prefix_parity", "deploy/Caddyfile.example", "deploy/Caddyfile.example must strip /api prefix via handle_path /api/*"))
    return errors


def check_control_plane_single_writer(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    go_write_re = _rx(r"\b(?:os\.WriteFile|os\.OpenFile|os\.Create|store\.DumpJSON|store\.UpdateJSON)\s*\(")
    go_ref_re = _rx(r'["\'](?:[^"\']*/)?(?:nodes\.json|settings\.json)["\']')
    for rel in c.files("go/internal", (".go",)) + c.files("go/cmd", (".go",)):
        if _is_test_file(rel) or rel.startswith(("go/internal/core/", "go/internal/store/")):
            continue
        raw = c.raw(rel)
        if b"nodes.json" not in raw and b"settings.json" not in raw:
            continue
        txt = c.text(rel)
        if go_ref_re.search(txt) and go_write_re.search(txt):
            errors.append(_err("control_plane_single_writer", rel, f"{rel} writes nodes.json/settings.json outside go/internal/core or go/internal/store"))
    if c.exists("go/internal/store/store.go"):
        stxt = c.text("go/internal/store/store.go")
        if "0o600" not in stxt or "AtomicWriteFile" not in stxt:
            errors.append(_err("control_plane_single_writer", "go/internal/store/store.go", "store.go must enforce 0o600 and AtomicWriteFile"))
    if c.exists("go/internal/store/flock_unix.go") and "Flock" not in c.text("go/internal/store/flock_unix.go"):
        errors.append(_err("control_plane_single_writer", "go/internal/store/flock_unix.go", "flock_unix.go must use Flock"))
    return errors


def check_provenance_guard(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    lc_re = _rx(r"""systemctl["'\s,]+(?:restart|stop|disable)["'\s,]+(?:sing-box|caddy)""")
    for rel in c.files("go", (".go",)):
        if _is_test_file(rel) or rel.startswith("go/internal/provenance/"):
            continue
        raw = c.raw(rel)
        if b"systemctl" not in raw:
            continue
        txt = c.text(rel)
        if lc_re.search(txt) and "provenance" not in txt:
            errors.append(_err("provenance_guard", rel, f"{rel} restarts/stops/disables sing-box or caddy without provenance verification"))
    if c.exists("go/internal/upgrader/release.go") and "provenance.LoadMasterSecret" not in c.text("go/internal/upgrader/release.go"):
        errors.append(_err("provenance_guard", "go/internal/upgrader/release.go", "upgrader/release.go must verify provenance before restarting services"))
    if c.exists("go/internal/installer/installer.go") and "provenance.VerifyLocalAndRunSystemctl" not in c.text("go/internal/installer/installer.go"):
        errors.append(_err("provenance_guard", "go/internal/installer/installer.go", "installer.go must verify provenance via provenance.VerifyLocalAndRunSystemctl before starting sing-box/caddy"))
    return errors


def check_credentials_and_crypto(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    fe_files = (
        c.files("web/src/ts", (".ts",), shallow=True)
        + c.files("web/src/js", (".js",), shallow=True)
        + [r for r in c.files("ui/apps", (".ts", ".tsx")) if "__tests__" not in r]
    )
    for rel in fe_files:
        if b"Storage.setItem" in c.raw(rel) and _rx(r"""(?:localStorage|sessionStorage)\.setItem\(\s*["'][^"']*(?:password|passwd|passphrase|secret|private_key|sub_token)[^"']*["']""", re.I).search(c.text(rel)):
            errors.append(_err("credentials_and_crypto", rel, f"{rel} stores secret material in localStorage/sessionStorage"))
    for rel in c.files("go", (".go",)) + c.files("scripts", (".py",), shallow=True) + c.files("deploy", (".sh",)):
        if _is_test_file(rel) or rel == "scripts/lint_repo_invariants.py":
            continue
        raw = c.raw(rel)
        if b"rsa:" in raw or b"RSA:" in raw:
            txt = c.text(rel)
            errors.extend(
                _err("credentials_and_crypto", rel, f"{rel} uses weak RSA key size rsa:{m.group(1)} (< 2048)")
                for m in _rx(r"\brsa:(\d+)\b", re.I).finditer(txt)
                if int(m.group(1)) < 2048
            )
    if c.exists("go/internal/core/settings.go"):
        stxt = c.text("go/internal/core/settings.go")
        if "func GenerateSelfSignedCertPEM" not in stxt or "rsa.GenerateKey(rand.Reader, 2048)" not in stxt:
            errors.append(_err("credentials_and_crypto", "go/internal/core/settings.go", "GenerateSelfSignedCertPEM must use 2048-bit RSA"))
    return errors


def check_host_shell_systemd_invariants(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    for rel, needles, forbids in HOST_INVARIANTS:
        if not c.exists(rel):
            errors.append(_err("host_shell_systemd_invariants", rel, f"Missing required host/deploy file {rel}"))
            continue
        txt = c.text(rel)
        errors.extend(_err("host_shell_systemd_invariants", rel, f"{rel} missing required invariant {n!r}") for n in needles if n not in txt)
        errors.extend(_err("host_shell_systemd_invariants", rel, f"{rel} contains forbidden pattern {b!r}") for b in forbids if b in txt)
    if c.exists("contracts/dependencies.json"):
        try:
            comps = json.loads(c.text("contracts/dependencies.json")).get("components") or {}
            sb, cd = comps["sing-box"], comps["caddy"]
        except Exception as exc:
            errors.append(_err("host_shell_systemd_invariants", "contracts/dependencies.json", f"Invalid dependencies.json: {exc}"))
        else:
            if c.exists("deploy/install.sh"):
                inst = c.text("deploy/install.sh")
                if "python3" in inst:
                    errors.append(_err("host_shell_systemd_invariants", "deploy/install.sh", "deploy/install.sh must remain zero-Python (no python3 invocations)"))
    return errors


def check_ethical_redlines(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    bkeys = (b"tzutil", b"timedatectl", b"/etc/timezone", b"/etc/localtime", b"defineProperty", b"DateTimeFormat", b"navigator.language")
    bans = (
        (r"\b(?:tzutil|timedatectl)\b", "OS timezone modification tool"),
        (r"/etc/(?:timezone|localtime)\b", "OS timezone file reference"),
        (r"Object\.defineProperty\s*\(\s*(?:navigator|Intl|document\.fonts)\b", "Browser locale/Intl/fonts spoofing"),
        (r"Intl\.DateTimeFormat\s*=", "Intl.DateTimeFormat override"),
        (r"navigator\.(?:language|languages)\s*=", "navigator.language mutation"),
    )
    exts = (".py", ".go", ".js", ".ts", ".tsx", ".sh", ".ps1", ".html", ".css")
    for rel in c.all_files():
        if not rel.startswith(("go/", "deploy/", "scripts/", "web/src/", "ui/", "server/")) or not rel.endswith(exts) or _is_test_file(rel) or "__tests__" in rel or rel in ("scripts/lint_repo_invariants.py", "scripts/lint_go_invariants.py"):
            continue
        if not any(k in c.raw(rel) for k in bkeys):
            continue
        txt = c.text(rel)
        errors.extend(_err("ethical_redlines", rel, f"{rel} violates ethical redline ({desc})") for pat, desc in bans if _rx(pat).search(txt))
    return errors


def check_event_registry_schema(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    schema_rel = "contracts/ux-schema.json"
    if not c.exists(schema_rel):
        return [_err("event_registry_schema", schema_rel, f"Missing {schema_rel}")]
    import json

    def _reject_dups(pairs: list[tuple[str, object]]) -> dict[str, object]:
        obj: dict[str, object] = {}
        for k, v in pairs:
            if k in obj:
                raise ValueError(f"duplicate JSON key: {k!r}")
            obj[k] = v
        return obj

    try:
        data = json.loads(c.text(schema_rel), object_pairs_hook=_reject_dups)
    except Exception as exc:
        return [_err("event_registry_schema", schema_rel, f"Invalid JSON in {schema_rel}: {exc}")]
    if not isinstance(data, dict) or not (type(data.get("schema_version")) is int and data.get("schema_version") == 1):
        errors.append(_err("event_registry_schema", schema_rel, "schema_version must be integer 1"))
    if isinstance(data, dict) and "updated_at" in data and (not isinstance(data.get("updated_at"), str) or not data["updated_at"].strip()):
        errors.append(_err("event_registry_schema", schema_rel, "updated_at must be a non-empty string"))
    sc_re = _rx(r"^[a-z][a-z0-9_]*$")
    for field in ("episodes", "outcomes", "triggers", "surfaces", "platforms", "friction_keys"):
        items = data.get(field) if isinstance(data, dict) else None
        if not isinstance(items, list) or not items:
            errors.append(_err("event_registry_schema", schema_rel, f"{field} must be a non-empty list"))
            continue
        seen: set[str] = set()
        for k in items:
            if not isinstance(k, str) or not sc_re.fullmatch(k):
                errors.append(_err("event_registry_schema", schema_rel, f"{field} has invalid snake_case key {k!r}"))
            elif k in seen:
                errors.append(_err("event_registry_schema", schema_rel, f"{field} has duplicate key {k!r}"))
            else:
                seen.add(k)
    return errors


def check_destructive_action_confirmation(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    srv = "go/internal/httpapi/server.go"
    if c.exists(srv):
        txt = c.text(srv)
        if 'case "/removenode", "/delnode":' not in txt or 'body["cleanup_confirmed"]' not in txt:
            errors.append(_err("destructive_action_confirmation", srv, "/removenode and /delnode must both require cleanup_confirmed"))
        if 'case "/resetpw":' not in txt or 'body["confirm"]' not in txt:
            errors.append(_err("destructive_action_confirmation", srv, "/resetpw must require explicit confirm=true"))
    for rel in c.files("go", (".go",)) + c.files("scripts", (".py",), shallow=True):
        if not _is_test_file(rel) and rel != "scripts/lint_repo_invariants.py" and (b"Instance" in c.raw(rel) or b"reinstall_os" in c.raw(rel)) and _rx(r"\b(?:ResetInstance|ReinstallInstance|reinstall_os)\b").search(c.text(rel)):
            errors.append(_err("destructive_action_confirmation", rel, f"{rel} references unconfirmed cloud OS reinstall API"))
    return errors


def _needs_size_ast(rel: str, txt: str) -> bool:
    lines, d_re = txt.splitlines(), _rx(r"^([ \t]*)(?:async\s+)?def\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(")
    if (n := len(lines)) <= MAX_FUNCTION_LINES:
        return False
    for i, ln in enumerate(lines):
        if "def " not in ln or not (m := d_re.match(ln)):
            continue
        ind, cap = len(m.group(1)), GRANDFATHERED_LONG_FUNCTIONS.get((rel, m.group(2)), MAX_FUNCTION_LINES)
        if n - i <= cap:
            continue
        end = next((j for j in range(i + 1, n) if (s := lines[j].lstrip()) and not s.startswith("#") and (len(lines[j]) - len(s)) <= ind), n)
        while end > i + 1 and not lines[end - 1].strip():
            end -= 1
        if end - i > cap:
            return True
    return False


def check_function_size_guard(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    for rel in c.files("scripts", (".py",), shallow=True) + c.files("server", (".py",)):
        if c.raw(rel).count(b"\n") < MAX_FUNCTION_LINES or not _needs_size_ast(rel, c.text(rel)):
            continue
        tree = c.tree(rel)
        if isinstance(tree, SyntaxError):
            errors.append(_err("function_size_guard", rel, f"Syntax error: {tree}"))
            continue
        import ast
        for node in ast.walk(tree):
            if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)) and (ln := (node.end_lineno or node.lineno) - node.lineno + 1) > MAX_FUNCTION_LINES:
                cap = GRANDFATHERED_LONG_FUNCTIONS.get((rel, node.name))
                if cap is None:
                    errors.append(_err("function_size_guard", rel, f"{rel}:{node.lineno} ({node.name}) is {ln} lines (> {MAX_FUNCTION_LINES})"))
                elif ln > cap:
                    errors.append(_err("function_size_guard", rel, f"{rel}:{node.lineno} ({node.name}) grew to {ln} lines (cap {cap})"))
    return errors


def check_i18n_key_parity(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c = _ctx(root, ctx)
    ui_i18n = "ui/apps/web/src/sdk/i18n/index.ts"
    if c.exists(ui_i18n):
        txt = c.text(ui_i18n)
        m_en = re.search(r"const\s+EN_DICT\b[^=]*=\s*\{([\s\S]*?)\}\s*(?:as\s+const)?;", txt)
        m_zh = re.search(r"const\s+ZH_DICT\b[^=]*=\s*\{([\s\S]*?)\}\s*(?:as\s+const)?;", txt)
        if not m_en or not m_zh:
            return [_err("i18n_key_parity", ui_i18n, f"Unable to parse EN_DICT/ZH_DICT in {ui_i18n}")]
        en_k = set(re.findall(r"^\s+([a-zA-Z0-9_]+)\s*:", m_en.group(1), re.M))
        zh_k = set(re.findall(r"^\s+([a-zA-Z0-9_]+)\s*:", m_zh.group(1), re.M))
        if not en_k or not zh_k:
            return [_err("i18n_key_parity", ui_i18n, "Parsed empty i18n dictionary")]
        errs = []
        if only_en := sorted(en_k - zh_k):
            errs.append(_err("i18n_key_parity", ui_i18n, f"Keys in en missing from zh: {', '.join(only_en[:10])}"))
        if only_zh := sorted(zh_k - en_k):
            errs.append(_err("i18n_key_parity", ui_i18n, f"Keys in zh missing from en: {', '.join(only_zh[:10])}"))
        return errs
    rel = "web/src/ts/01-i18n.ts" if c.exists("web/src/ts/01-i18n.ts") else "web/src/js/01-i18n.js"
    if not c.exists(rel):
        return []
    m = re.search(r"\n\s{4}en:\s*\{([\s\S]*?)\n\s{4}\},\s*\n\s{4}zh:\s*\{([\s\S]*?)\n\s{4}\}\s*\n\s{2}\};", c.text(rel))
    if not m:
        return [_err("i18n_key_parity", rel, f"Unable to parse en/zh dictionaries in {rel}")]
    en_k, zh_k = set(re.findall(r"^\s{6}([a-zA-Z0-9_]+)\s*:", m.group(1), re.M)), set(re.findall(r"^\s{6}([a-zA-Z0-9_]+)\s*:", m.group(2), re.M))
    if not en_k or not zh_k:
        return [_err("i18n_key_parity", rel, "Parsed empty i18n dictionary")]
    errors = []
    if only_en := sorted(en_k - zh_k):
        errors.append(_err("i18n_key_parity", rel, f"Keys in en missing from zh: {', '.join(only_en[:10])}"))
    if only_zh := sorted(zh_k - en_k):
        errors.append(_err("i18n_key_parity", rel, f"Keys in zh missing from en: {', '.join(only_zh[:10])}"))
    view_files = c.files("web/src/views", (".ts",), shallow=True) or c.files("web/src/html", (".html",), shallow=True)
    for hrel in view_files:
        errors.extend(
            _err("i18n_key_parity", hrel, f"{hrel} references data-i18n={k!r} missing from en/zh i18n dictionary")
            for k in sorted(set(re.findall(r'data-i18n="([^"]+)"', c.text(hrel))))
            if k not in en_k or k not in zh_k
        )
    return errors


def check_relay_logic_ssot(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    allowed = {"go/internal/core/node_manager.go", "go/internal/httpapi/server.go", "go/internal/sub/clash.go"}
    for rel in c.files("go/internal", (".go",)):
        if not _is_test_file(rel) and rel not in allowed and b"landing_policy" in c.raw(rel):
            errors.append(_err("relay_logic_ssot", rel, f"{rel} references landing_policy outside relay SSOT files"))
    return errors


def run_lint(root: Path) -> dict:
    ctx = _RepoCtx(root)
    checks = (
        ("zero_emojis", check_zero_emojis),
        ("single_docs_root", check_single_docs_root),
        ("dual_http_prefix_parity", check_dual_http_prefix_parity),
        ("control_plane_single_writer", check_control_plane_single_writer),
        ("provenance_guard", check_provenance_guard),
        ("credentials_and_crypto", check_credentials_and_crypto),
        ("host_shell_systemd_invariants", check_host_shell_systemd_invariants),
        ("ethical_redlines", check_ethical_redlines),
        ("event_registry_schema", check_event_registry_schema),
        ("destructive_action_confirmation", check_destructive_action_confirmation),
        ("function_size_guard", check_function_size_guard),
        ("i18n_key_parity", check_i18n_key_parity),
        ("relay_logic_ssot", check_relay_logic_ssot),
    )
    all_errors, summary = [], {}
    for name, fn in checks:
        errs = fn(ctx.root, ctx=ctx)
        summary[name] = len(errs)
        all_errors.extend(errs)
    passed = not all_errors
    return {
        "schema_version": 1,
        "tool_version": TOOL_VERSION,
        "repo_root": str(ctx.root),
        "passed": passed,
        "exit_code": 0 if passed else 1,
        "checks_run": len(checks),
        "error_count": len(all_errors),
        "summary": summary,
        "errors": all_errors,
    }


def main(argv: list[str] | None = None) -> int:
    raw = sys.argv[1:] if argv is None else argv
    if not raw:
        res, as_json = run_lint(Path(__file__).resolve().parents[1]), False
    else:
        import argparse
        p = argparse.ArgumentParser(description="Lint mechanically enforceable repository invariants.")
        p.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1])
        p.add_argument("--json", action="store_true")
        args = p.parse_args(raw)
        res, as_json = run_lint(args.root), args.json
    if as_json:
        print(json.dumps(res, indent=2, ensure_ascii=False))
    elif res["passed"]:
        print(f"OK: lint_repo_invariants passed ({res['checks_run']} invariant groups, 0 violations).")
    else:
        for e in res["errors"]:
            print(f"FAIL [{e['rule']}] {e['path']}: {e['message']}", file=sys.stderr)
    return res["exit_code"]


if __name__ == "__main__":
    raise SystemExit(main())
