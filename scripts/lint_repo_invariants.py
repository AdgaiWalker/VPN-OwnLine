#!/usr/bin/env python3
"""Static and AST invariant linter enforcing repository architecture, security, and hygiene rules (stdlib only)."""
from __future__ import annotations

import argparse, ast, importlib.util, json, os, re, struct, subprocess, sys
from pathlib import Path
from typing import Any

TOOL_VERSION = "1.0.0"
SKIP_DIRS = frozenset({
    ".git", ".hg", ".svn", ".agents", ".ops-private", ".backups-private", ".venv", "venv",
    ".pytest_cache", ".mypy_cache", ".ruff_cache", ".hypothesis", ".codegraph",
    "node_modules", "__pycache__", "dist", "dist-ci", "build", "out",
})
EMOJI_BYTES_RE = re.compile(rb"\xf0\x9f|\xe2[\x98-\x9e]")
EMOJI_RE = re.compile(r"[\U0001F300-\U0001FAFF\u2600-\u26FF\u2700-\u2705\u2708-\u270D\u2728\u274C\u274E\u2753-\u2755\u2757\u2795-\u2797\u27B0\u27BF]")
LEGACY_RUNTIME_EMOJIS: dict[str, frozenset[str]] = {
    "server/alert.py": frozenset({"\U0001f534", "\U0001f7e2"}),
    "server/nodekit/tests.py": frozenset({"\U0001f534", "\U0001f7e2"}),
    "server/nodekit/subscriptions.py": frozenset({"\U0001f6e1", "\U0001f680", "\U0001f916", "\u26a0"}),
    "server/nodekit/subscriptions_tests.py": frozenset({"\U0001f6e1", "\U0001f680", "\U0001f916", "\u26a0"}),
    "scripts/ai_analyze_feedback.py": frozenset({"\U0001f916", "\U0001f4cb"}),
}
ALLOWED_ROOT_MDS = frozenset({"AGENTS.md", "README.md", "GLOSSARY.md"})
ALLOWED_EXACT_MDS = frozenset({"skills/ownline-local/SKILL.md"})
ALLOWED_MD_PREFIXES = ("docs/", ".github/ISSUE_TEMPLATE/")
FORBIDDEN_TRACKED_PREFIXES = (".ops-private/", ".backups-private/", "archive/", "research/", "prompt/", "docs/核心文档/", "docs/设计/", "docs/归档/")

SNAKE_CASE_RE = re.compile(r"^[a-z][a-z0-9_]*$")
VALID_SEVERITIES = frozenset({"info", "warn", "error"})
API_CALL_RE = re.compile(r"/api/[a-zA-Z0-9_./-]+")
LIFECYCLE_CMD_RE = re.compile(
    r"\b(?:systemctl\s+(?:restart|stop|disable)\s+(?:sing-box|caddy)|(?:pkill|killall)\b[^\n]*(?:sing-box|caddy))"
    r"""|["']systemctl["']\s*,\s*["'](?:restart|stop|disable)["']\s*,\s*["'](?:sing-box|caddy)"""
)
SECRET_STORAGE_RE = re.compile(r"""(?:localStorage|sessionStorage)\.setItem\(\s*["'][^"']*(?:password|passwd|passphrase|secret|private_key|sub_token)[^"']*["']""", re.I)
SECRET_VARS = frozenset({"secret_id", "secret_key", "SecretId", "SecretKey", "ssh_password", "private_key", "passphrase"})
SECRET_VARS_B = tuple(v.encode() for v in SECRET_VARS)
_MOD_CACHE: dict[tuple[str, int, int], Any] = {}
LOGGER_SECRET_RE = re.compile(r"logger\.log\([^)]*\b(?:" + "|".join(SECRET_VARS) + r")\b", re.S)
JSON_SECRET_RE = re.compile(r"json\.dumps?\([^)]*(?:SecretId|SecretKey|ssh_password)", re.S)
RSA_BITS_RE = re.compile(r"\brsa:(\d+)\b", re.I)
REINSTALL_RE = re.compile(r"\b(?:ResetInstance|ReinstallInstance|reinstall_os)\b")
ETHICAL_BANS = (
    (re.compile(r"\b(?:tzutil|timedatectl)\b"), "OS timezone modification tool"),
    (re.compile(r"/etc/(?:timezone|localtime)\b"), "OS timezone file reference"),
    (re.compile(r"Object\.defineProperty\s*\(\s*(?:navigator|Intl|document\.fonts)\b"), "Browser locale/Intl/fonts spoofing"),
    (re.compile(r"Intl\.DateTimeFormat\s*="), "Intl.DateTimeFormat override"),
    (re.compile(r"navigator\.(?:language|languages)\s*="), "navigator.language mutation"),
)
DEF_LINE_RE = re.compile(r"^([ \t]*)(?:async\s+)?def\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(")
WRITE_CALL_RE = re.compile(r"(?:\.write_(?:text|bytes)\s*\(|os\.open\s*\([^)\n]*O_(?:WRONLY|RDWR|CREAT)|\bopen\s*\([^)\n]*['\"][^'\"]*[wax+])")

MAX_FUNCTION_LINES = 120
GRANDFATHERED_LONG_FUNCTIONS: dict[tuple[str, str], int] = {
    ("server/admin.py", "do_GET"): 441, ("server/admin.py", "do_POST"): 756,
    ("server/local_setup.py", "create_server"): 302, ("server/local_setup.py", "do_POST"): 160,
    ("server/nodekit/ai_feedback.py", "analyze_ux_episodes"): 340, ("server/nodekit/ai_feedback.py", "render_ux_summary_html"): 231,
    ("server/nodekit/capabilities/relay_expand.py", "_handle"): 171, ("server/nodekit/join_token.py", "generate_install_script"): 287,
    ("server/nodekit/local_vault.py", "_validate_and_summarize"): 128, ("server/nodekit/node_manager.py", "edit_node"): 137,
    ("server/nodekit/remote_config.py", "toggle_hy2"): 169, ("server/nodekit/repair.py", "repair_node"): 215,
    ("server/nodekit/subscriptions.py", "render_clash_yaml"): 192, ("server/nodekit/traffic_stats.py", "aggregate_all_traffic_stats"): 331,
    ("server/nodekit/traffic_stats_tests.py", "main"): 160, ("server/ownline_cli.py", "main"): 205,
    ("server/reset_admin_password.py", "render_canonical_caddyfile"): 122,
}
HOST_INVARIANTS: tuple[tuple[str, tuple[str, ...], tuple[str, ...]], ...] = (
    ("deploy/Caddyfile.example", ("handle_errors {", "header -Server", "handle_path /api/*"), (":80 {", ":80\n")),
    ("deploy/install.sh", ("handle_errors {", "header -Server", "handle_path /api/*", 'chown root:caddy "$CADDY_STAGED"', 'chmod 640 "$CADDY_STAGED"', "chown root:sing-box /opt/sing-box/config.json", "chmod 640 /opt/sing-box/config.json", "chown root:sing-box /opt/sing-box/hy2.key", "chmod 640 /opt/sing-box/hy2.key", "chmod 600 /opt/web-data/settings.json"), (":80 {",)),
    ("deploy/release.py", ('("config.json", 0o640)', '("hy2.key", 0o640)', "_atomic_file_write(caddy_path, desired_caddy_bytes, 0o640, 0, cd_gid)"), ()),
    ("server/reset_admin_password.py", ("handle_errors {", "header -Server", "handle_path /api/*", "AtomicJsonStore.update", "0o600"), ()),
    ("server/change_domain.sh", ("chown root:caddy", "chmod 640", "AtomicJsonStore.update", "0o600"), ()),
    ("server/addnode.sh", ("chown root:sing-box /opt/sing-box/config.json", "chmod 640 /opt/sing-box/config.json", "chmod 640 /opt/sing-box/hy2.key", "ConditionPathExists=!/var/lib/ownline/quota-paused"), ()),
    ("server/nodekit/join_token.py", ("chown root:sing-box /opt/sing-box/config.json", "chmod 640 /opt/sing-box/config.json", "chmod 640 /opt/sing-box/hy2.key"), ()),
    ("server/nodekit/remote_config.py", ("chgrp sing-box", "chmod 640", "/var/lib/ownline/quota-paused"), ()),
    ("deploy/systemd/sing-box.service", ("ConditionPathExists=!/var/lib/ownline/quota-paused", "User=sing-box", "Group=sing-box"), ()),
    ("scripts/ops/cf_origin_lock.sh", ('if [ "$PORT" -eq 22 ] || [ "$PORT" -eq 443 ]; then', 'CHAIN="OWNLINE-ORIGIN-${PORT}"'), ()),
)


def _iter_files_sorted(root_s: str) -> list[str]:
    out, plen = [], len(root_s) + 1
    for dp, dns, fns in os.walk(root_s):
        dns[:] = sorted(d for d in dns if d not in SKIP_DIRS)
        rel_dir = "" if dp == root_s else dp[plen:].replace(os.sep, "/") + "/"
        out.extend(rel_dir + fn for fn in sorted(fns))
    return out


class _RepoCtx:
    """Single-pass file index with shared raw/text/AST caches."""
    def __init__(self, root: Path) -> None:
        self.root = root.resolve(); self.root_s = str(self.root)
        self._files: list[str] | None = None; self._file_set: set[str] | None = None
        self._raws: dict[str, bytes] = {}; self._texts: dict[str, str] = {}; self._asts: dict[str, ast.AST | SyntaxError] = {}

    def all_files(self) -> list[str]:
        if self._files is None: self._files = _iter_files_sorted(self.root_s); self._file_set = set(self._files)
        return self._files

    def files(self, prefix: str, suffixes: tuple[str, ...], shallow: bool = False) -> list[str]:
        pref = "" if not prefix else (prefix.rstrip("/") + "/"); plen = len(pref)
        return [r for r in self.all_files() if (not pref or r.startswith(pref)) and (not shallow or "/" not in r[plen:]) and r.endswith(suffixes)]

    def exists(self, rel: str) -> bool: return (rel in self._file_set) if self._file_set is not None else os.path.isfile(os.path.join(self.root_s, rel))

    def raw(self, rel: str) -> bytes:
        if (b := self._raws.get(rel)) is None:
            with open(os.path.join(self.root_s, rel), "rb") as f: b = f.read()
            self._raws[rel] = b
        return b

    def text(self, rel: str) -> str:
        if (t := self._texts.get(rel)) is None: t = self.raw(rel).decode("utf-8", "replace"); self._texts[rel] = t
        return t

    def tree(self, rel: str) -> ast.AST | SyntaxError:
        if (cached := self._asts.get(rel)) is None:
            try: cached = ast.parse(self.text(rel), filename=os.path.join(self.root_s, rel))
            except SyntaxError as exc: cached = exc
            self._asts[rel] = cached
        return cached


_ctx = lambda root, ctx: ctx if ctx is not None else _RepoCtx(root)
_err = lambda rule, path, message: {"rule": rule, "path": path, "message": message}
_is_test_py = lambda rel: rel.startswith("tests/") or (n := rel.rsplit("/", 1)[-1]).endswith("_tests.py") or n == "tests.py" or n.startswith("test_")


def _load_module_from_path(name: str, path: Path) -> Any:
    st = path.stat(); key = (str(path), st.st_mtime_ns, st.st_size)
    if key in _MOD_CACHE: return _MOD_CACHE[key]
    spec = importlib.util.spec_from_file_location(name, path)
    if spec is None or spec.loader is None: raise ImportError(f"Unable to load module spec from {path}")
    mod = importlib.util.module_from_spec(spec); spec.loader.exec_module(mod); _MOD_CACHE[key] = mod
    return mod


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
        try:
            proc = subprocess.run(["git", "-c", "core.quotepath=false", "ls-files"], cwd=root, capture_output=True, text=True, timeout=15, check=False)
            if proc.returncode == 0:
                return proc.stdout.splitlines()
        except (OSError, subprocess.SubprocessError):
            pass
    return []


def check_zero_emojis(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    cands = c.files("server", (".py",)) + c.files("web/src", (".js", ".css", ".html")) + c.files("scripts", (".py",), shallow=True) + c.files("deploy", (".py",)) + [s for s in ("ownline.py", "AGENTS.md", "GLOSSARY.md") if c.exists(s)] + c.files("skills", (".md",))
    for rel in dict.fromkeys(cands):
        raw = c.raw(rel)
        if raw.isascii() or not EMOJI_BYTES_RE.search(raw):
            continue
        txt = c.text(rel)
        if not EMOJI_RE.search(txt):
            continue
        allowed = LEGACY_RUNTIME_EMOJIS.get(rel, frozenset())
        for ln_no, line in enumerate(txt.splitlines(), 1):
            if hits := [ch for ch in EMOJI_RE.findall(line) if ch not in allowed]:
                errors.append(_err("zero_emojis", rel, f"{rel}:{ln_no} contains forbidden emoji(s): {''.join(dict.fromkeys(hits))}"))
                break
    return errors


def check_single_docs_root(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c = _ctx(root, ctx)
    errors = [_err("single_docs_root", r, f"Markdown file outside allowed Single Docs Root: {r}") for r in c.files("", (".md", ".MD")) if r not in ALLOWED_ROOT_MDS and r not in ALLOWED_EXACT_MDS and not r.startswith(ALLOWED_MD_PREFIXES)]
    if c.exists(".gitignore"):
        gi = c.text(".gitignore")
        errors.extend(_err("single_docs_root", ".gitignore", f".gitignore must exclude private runtime directory {p}/") for p in (".ops-private", ".backups-private") if p not in gi)
    errors.extend(_err("single_docs_root", t, f"Forbidden or private path tracked in git: {t}") for t in _git_tracked_files(c.root) if t.startswith(FORBIDDEN_TRACKED_PREFIXES))
    return errors


def _extract_routes_fast(txt: str, var: str) -> set[str]:
    v = re.escape(var)
    routes = {m.group(2) for m in re.finditer(rf"\b{v}\s*==\s*(['\"])([^'\"]+)\1", txt)}
    for m in re.finditer(rf"\b{v}\s+in\s*[\(\[\{{]([^\)\]\}}]+)[\)\]\}}]", txt):
        routes.update(re.findall(r"['\"]([^'\"]+)['\"]", m.group(1)))
    return routes


def check_dual_http_prefix_parity(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c = _ctx(root, ctx)
    if not (c.exists("server/nodekit/http_utils.py") and c.exists("server/admin.py") and c.exists("server/local_setup.py") and (c.root / "web/src/js").is_dir()):
        return []
    errors: list[dict[str, str]] = []
    try:
        normalize = _load_module_from_path("_lint_http_utils", c.root / "server/nodekit/http_utils.py").normalize_api_path
        if normalize("/api/nodes") != "/nodes" or normalize("/nodes/") != "/nodes" or normalize("/api") != "":
            errors.append(_err("dual_http_prefix_parity", "server/nodekit/http_utils.py", "normalize_api_path failed dual /api/* and bare path equivalence check"))
    except Exception as exc:
        return [_err("dual_http_prefix_parity", "server/nodekit/http_utils.py", f"Failed loading http_utils.py: {exc}")]
    admin_txt = c.text("server/admin.py")
    if "http_utils.normalize_api_path" not in admin_txt:
        errors.append(_err("dual_http_prefix_parity", "server/admin.py", "server/admin.py must normalize routes with http_utils.normalize_api_path"))
    admin_routes, local_routes = _extract_routes_fast(admin_txt, "norm_path"), _extract_routes_fast(c.text("server/local_setup.py"), "path")
    for rel in c.files("web/src/js", (".js",), shallow=True):
        is_local = rel.endswith(("local-setup.js", "local-vault.js"))
        for ep in sorted(set(API_CALL_RE.findall(c.text(rel)))):
            if is_local and ep not in local_routes:
                errors.append(_err("dual_http_prefix_parity", rel, f"{rel} calls {ep}, which is not handled in server/local_setup.py"))
            elif not is_local and (norm := normalize(ep)) not in admin_routes:
                errors.append(_err("dual_http_prefix_parity", rel, f"{rel} calls {ep} (normalized {norm}), which is not handled in server/admin.py"))
    if c.exists("deploy/Caddyfile.example") and "handle_path /api/*" not in c.text("deploy/Caddyfile.example"):
        errors.append(_err("dual_http_prefix_parity", "deploy/Caddyfile.example", "deploy/Caddyfile.example must strip /api prefix via handle_path /api/*"))
    return errors


def _write_targets(fn_node: ast.FunctionDef) -> list[str]:
    raw_t: list[ast.AST] = []
    for n in ast.walk(fn_node):
        if not isinstance(n, ast.Call):
            continue
        if isinstance(n.func, ast.Name) and n.func.id == "open" and n.args:
            mode = n.args[1].value if len(n.args) >= 2 and isinstance(n.args[1], ast.Constant) and isinstance(n.args[1].value, str) else ""
            for kw in n.keywords:
                if kw.arg == "mode" and isinstance(kw.value, ast.Constant) and isinstance(kw.value.value, str):
                    mode = kw.value.value
            if any(m in mode for m in "wa+x"):
                raw_t.append(n.args[0])
        elif isinstance(n.func, ast.Attribute):
            if n.func.attr in ("write_text", "write_bytes"):
                raw_t.append(n.func.value)
            elif n.func.attr == "open" and isinstance(n.func.value, ast.Name) and n.func.value.id == "os" and n.args and any(f in ast.unparse(n) for f in ("O_WRONLY", "O_RDWR", "O_CREAT")):
                raw_t.append(n.args[0])
            elif n.func.attr == "open" and any(isinstance(a, ast.Constant) and isinstance(a.value, str) and any(m in a.value for m in "wa+x") for a in n.args):
                raw_t.append(n.func.value)
    if not raw_t:
        return []
    needed = {t.id for t in raw_t if isinstance(t, ast.Name)}
    env = {n.targets[0].id: ast.unparse(n.value) for n in ast.walk(fn_node) if needed and isinstance(n, ast.Assign) and len(n.targets) == 1 and isinstance(n.targets[0], ast.Name) and n.targets[0].id in needed}
    return [f"{t.id} -> {env[t.id]}" if isinstance(t, ast.Name) and t.id in env else ast.unparse(t) for t in raw_t]


def check_control_plane_single_writer(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    allowed_nodes = {"server/nodekit/node_manager.py", "server/nodekit/store.py"}
    for rel in c.files("server", (".py",)) + c.files("deploy", (".py",)):
        if _is_test_py(rel):
            continue
        raw = c.raw(rel)
        chk_n = rel not in allowed_nodes and (b"nodes.json" in raw or (rel == "server/admin.py" and b"NODES" in raw))
        chk_s = rel != "server/nodekit/store.py" and (b"settings.json" in raw or b"SETTINGS" in raw)
        if not (chk_n or chk_s or rel == "server/admin.py"):
            continue
        if rel == "server/admin.py":
            m = re.search(r"^def _save_json\b[\s\S]*?(?=^def |\Z)", c.text(rel), re.M)
            if not m or "AtomicJsonStore" not in m.group(0):
                errors.append(_err("control_plane_single_writer", rel, "server/admin.py:_save_json must delegate to AtomicJsonStore"))
        if b"open(" not in raw and b".write_text(" not in raw and b".write_bytes(" not in raw:
            continue
        txt = c.text(rel)
        if not WRITE_CALL_RE.search(txt):
            continue
        lines = txt.splitlines()
        keys = (("nodes.json", "NODES") if (chk_n and rel == "server/admin.py") else (("nodes.json",) if chk_n else ())) + (("settings.json", "SETTINGS") if chk_s else ())
        if keys and not any(any(k in "\n".join(lines[max(0, i - 5) : i + 2]) for k in keys) for i, ln in enumerate(lines) if WRITE_CALL_RE.search(ln)):
            continue
        tree = c.tree(rel)
        if isinstance(tree, SyntaxError):
            errors.append(_err("control_plane_single_writer", rel, f"Syntax error: {tree}")); continue
        for node in [n for n in tree.body if isinstance(n, ast.FunctionDef)] + [fn for cls in tree.body if isinstance(cls, ast.ClassDef) for fn in cls.body if isinstance(fn, ast.FunctionDef)]:
            seg = "\n".join(lines[node.lineno - 1 : node.end_lineno])
            if not WRITE_CALL_RE.search(seg) or (keys and not any(k in seg for k in keys)):
                continue
            targets = _write_targets(node)
            if chk_n:
                errors.extend(_err("control_plane_single_writer", rel, f"{rel}:{node.lineno} ({node.name}) writes nodes.json directly ({e}) outside NodeManager/AtomicJsonStore") for e in targets if "nodes.json" in e or (rel == "server/admin.py" and re.search(r"\bNODES\b", e)))
            if chk_s and not any(isinstance(n, ast.Attribute) and isinstance(n.value, ast.Name) and n.value.id == "AtomicJsonStore" for n in ast.walk(node)):
                errors.extend(_err("control_plane_single_writer", rel, f"{rel}:{node.lineno} ({node.name}) writes settings.json directly ({e}) without AtomicJsonStore") for e in targets if "settings.json" in e or re.search(r"\bSETTINGS\b", e))
    if c.exists("server/nodekit/store.py") and (b"fcntl.flock" not in c.raw("server/nodekit/store.py") or b"tempfile.mkstemp" not in c.raw("server/nodekit/store.py")):
        errors.append(_err("control_plane_single_writer", "server/nodekit/store.py", "AtomicJsonStore must use fcntl.flock and tempfile.mkstemp (0600)"))
    return errors


def check_provenance_guard(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    for rel in c.files("server/nodekit", (".py",)):
        if _is_test_py(rel) or rel == "server/nodekit/provenance.py":
            continue
        raw = c.raw(rel)
        if b"systemctl" not in raw and b"pkill" not in raw and b"killall" not in raw:
            continue
        txt = c.text(rel)
        if LIFECYCLE_CMD_RE.search(txt) and "verify_provenance" not in txt and "verify_target" not in txt:
            errors.append(_err("provenance_guard", rel, f"{rel} restarts/stops/kills sing-box or caddy without provenance verification"))
    if c.exists("deploy/release.py") and ("verify_provenance" not in c.text("deploy/release.py") or "authorize_restart()" not in c.text("deploy/release.py")):
        errors.append(_err("provenance_guard", "deploy/release.py", "deploy/release.py must call authorize_restart() / verify_provenance before restarting services"))
    if c.exists("deploy/install.sh") and ("provenance.verify_target" not in c.text("deploy/install.sh") or "provenance.guarded_script" not in c.text("deploy/install.sh")):
        errors.append(_err("provenance_guard", "deploy/install.sh", "deploy/install.sh must verify provenance before starting sing-box"))
    return errors


def check_credentials_and_crypto(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    for rel in c.files("web/src/js", (".js",), shallow=True):
        if b"Storage.setItem" in c.raw(rel) and SECRET_STORAGE_RE.search(c.text(rel)):
            errors.append(_err("credentials_and_crypto", rel, f"{rel} stores secret material in localStorage/sessionStorage"))
    skip_py = {"server/nodekit/local_diag.py", "server/nodekit/local_vault.py", "scripts/lint_repo_invariants.py"}
    for rel in c.files("server", (".py",)) + c.files("deploy", (".py",)) + c.files("scripts", (".py",), shallow=True):
        if _is_test_py(rel) or rel.startswith("scripts/verify_") or rel in skip_py:
            continue
        raw = c.raw(rel)
        has_rsa = b"rsa:" in raw or b"RSA:" in raw
        has_log = b"logger.log" in raw and any(v in raw for v in SECRET_VARS_B)
        has_js = b"json.dump" in raw and (b"SecretId" in raw or b"SecretKey" in raw or b"ssh_password" in raw)
        if not (has_rsa or has_log or has_js):
            continue
        txt = c.text(rel)
        if has_rsa:
            errors.extend(_err("credentials_and_crypto", rel, f"{rel} uses weak RSA key size rsa:{m.group(1)} (< 2048)") for m in RSA_BITS_RE.finditer(txt) if int(m.group(1)) < 2048)
        if not ((has_log and LOGGER_SECRET_RE.search(txt)) or (has_js and JSON_SECRET_RE.search(txt))):
            continue
        tree = c.tree(rel)
        if not isinstance(tree, ast.AST):
            continue
        for node in ast.walk(tree):
            if not (isinstance(node, ast.Call) and isinstance(node.func, ast.Attribute) and isinstance(node.func.value, ast.Name)):
                continue
            if node.func.value.id == "logger" and node.func.attr == "log":
                for arg in node.args:
                    errors.extend(_err("credentials_and_crypto", rel, f"{rel}:{node.lineno} passes raw secret variable '{s.id}' to logger.log") for s in ast.walk(arg) if isinstance(s, ast.Name) and s.id in SECRET_VARS)
            elif node.func.value.id == "json" and node.func.attr in ("dump", "dumps") and node.args and isinstance(node.args[0], ast.Dict):
                errors.extend(_err("credentials_and_crypto", rel, f"{rel}:{node.lineno} serializes forbidden secret key {k.value!r}") for k in node.args[0].keys if isinstance(k, ast.Constant) and k.value in ("SecretId", "SecretKey", "ssh_password"))
    if c.exists("server/nodekit/remote_config.py") and ("def generate_self_signed_cert_pem" not in c.text("server/nodekit/remote_config.py") or '"rsa:2048"' not in c.text("server/nodekit/remote_config.py")):
        errors.append(_err("credentials_and_crypto", "server/nodekit/remote_config.py", "generate_self_signed_cert_pem must use rsa:2048"))
    if c.exists("server/admin.py") and "generate_self_signed_cert_pem(" not in c.text("server/admin.py"):
        errors.append(_err("credentials_and_crypto", "server/admin.py", "server/admin.py must generate HY2 certs via remote_config.generate_self_signed_cert_pem"))
    return errors


def check_host_shell_systemd_invariants(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    for rel, needles, forbids in HOST_INVARIANTS:
        if not c.exists(rel):
            errors.append(_err("host_shell_systemd_invariants", rel, f"Missing required host/deploy file {rel}")); continue
        txt = c.text(rel)
        errors.extend(_err("host_shell_systemd_invariants", rel, f"{rel} missing required invariant {n!r}") for n in needles if n not in txt)
        errors.extend(_err("host_shell_systemd_invariants", rel, f"{rel} contains forbidden pattern {b!r}") for b in forbids if b in txt)
    if c.exists("server/reset_admin_password.py") and "def render_canonical_caddyfile" in (rap := c.text("server/reset_admin_password.py")):
        if re.search(r"(?<!\d):80\b", rap.split("def render_canonical_caddyfile", 1)[1].split("\ndef ", 1)[0]):
            errors.append(_err("host_shell_systemd_invariants", "server/reset_admin_password.py", "render_canonical_caddyfile must not emit :80 listener"))
    return errors


def check_ethical_redlines(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    bkeys = (b"tzutil", b"timedatectl", b"/etc/timezone", b"/etc/localtime", b"defineProperty", b"DateTimeFormat", b"navigator.language")
    for sub in ("server", "deploy", "scripts", "web/src"):
        for rel in c.files(sub, (".py", ".js", ".sh", ".ps1", ".html", ".css")):
            if _is_test_py(rel) or rel == "scripts/lint_repo_invariants.py" or not any(k in c.raw(rel) for k in bkeys):
                continue
            txt = c.text(rel)
            errors.extend(_err("ethical_redlines", rel, f"{rel} violates ethical redline ({desc})") for pat, desc in ETHICAL_BANS if pat.search(txt))
    return errors


def check_event_registry_schema(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, rel = _ctx(root, ctx), "server/nodekit/local_diag.py"
    if not c.exists(rel):
        return [_err("event_registry_schema", rel, "Missing local_diag.py")]
    sdir = str(c.root / "server"); added = sdir not in sys.path
    if added: sys.path.insert(0, sdir)
    try: import nodekit.local_diag as local_diag  # type: ignore[import-not-found]
    except Exception as exc: return [_err("event_registry_schema", rel, f"Import failed: {exc}")]
    finally:
        if added and sdir in sys.path: sys.path.remove(sdir)
    errors: list[dict[str, str]] = []
    reg = getattr(local_diag, "EVENT_REGISTRY", None)
    if not isinstance(reg, dict) or not reg:
        errors.append(_err("event_registry_schema", rel, "EVENT_REGISTRY must be a non-empty dict"))
    else:
        for code, meta in reg.items():
            if not isinstance(code, str) or not SNAKE_CASE_RE.fullmatch(code):
                errors.append(_err("event_registry_schema", rel, f"Invalid event code {code!r}"))
            if not isinstance(meta, dict):
                errors.append(_err("event_registry_schema", rel, f"Event {code!r} metadata must be a dict")); continue
            if not isinstance(meta.get("stage"), str) or not SNAKE_CASE_RE.fullmatch(meta["stage"]):
                errors.append(_err("event_registry_schema", rel, f"Event {code!r} has invalid stage {meta.get('stage')!r}"))
            if meta.get("severity") not in VALID_SEVERITIES:
                errors.append(_err("event_registry_schema", rel, f"Event {code!r} has invalid severity {meta.get('severity')!r}"))
            if not isinstance(meta.get("summary"), str) or not meta["summary"].strip():
                errors.append(_err("event_registry_schema", rel, f"Event {code!r} missing summary"))
    for ename in ("UX_EPISODE_TYPES", "UX_SURFACES", "UX_PLATFORMS", "UX_DEFAULTS", "UX_TRIGGERS", "UX_FRICTIONS", "UX_INFRA_CODES", "UX_REDLINES", "UX_OUTCOMES"):
        val = getattr(local_diag, ename, None)
        if not isinstance(val, (set, frozenset)) or not val:
            errors.append(_err("event_registry_schema", rel, f"{ename} must be non-empty set/frozenset")); continue
        errors.extend(_err("event_registry_schema", rel, f"{ename} has invalid item {it!r}") for it in val if not isinstance(it, str) or not SNAKE_CASE_RE.fullmatch(it))
    return errors


def check_destructive_action_confirmation(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    if c.exists("server/admin.py"):
        txt = c.text("server/admin.py")
        if 'norm_path in ("/removenode", "/delnode")' not in txt or 'cleanup_confirmed = body.get("cleanup_confirmed") is True' not in txt:
            errors.append(_err("destructive_action_confirmation", "server/admin.py", "/removenode and /delnode must both require cleanup_confirmed=True"))
        if 'norm_path == "/resetpw"' not in txt or 'body.get("confirm") is not True' not in txt:
            errors.append(_err("destructive_action_confirmation", "server/admin.py", "/resetpw must require explicit confirm=True"))
    for rel in c.files("server", (".py",)):
        if not _is_test_py(rel) and (b"Instance" in c.raw(rel) or b"reinstall_os" in c.raw(rel)) and REINSTALL_RE.search(c.text(rel)):
            errors.append(_err("destructive_action_confirmation", rel, f"{rel} references unconfirmed cloud OS reinstall API"))
    return errors


def _needs_size_ast(rel: str, txt: str) -> bool:
    lines = txt.splitlines(); n = len(lines)
    if n <= MAX_FUNCTION_LINES:
        return False
    for i, ln in enumerate(lines):
        if "def " not in ln or not (m := DEF_LINE_RE.match(ln)):
            continue
        ind, cap = len(m.group(1)), GRANDFATHERED_LONG_FUNCTIONS.get((rel, m.group(2)), MAX_FUNCTION_LINES)
        if n - i <= cap:
            continue
        end = next((j for j in range(i + 1, n) if (s := lines[j].lstrip()) and not s.startswith("#") and (len(lines[j]) - len(s)) <= ind), n)
        if end - i > cap:
            return True
    return False


def check_function_size_guard(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    for rel in c.files("server", (".py",)):
        if c.raw(rel).count(b"\n") < MAX_FUNCTION_LINES or not _needs_size_ast(rel, c.text(rel)):
            continue
        tree = c.tree(rel)
        if isinstance(tree, SyntaxError):
            errors.append(_err("function_size_guard", rel, f"Syntax error: {tree}")); continue
        for node in ast.walk(tree):
            if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef)) and (ln := (node.end_lineno or node.lineno) - node.lineno + 1) > MAX_FUNCTION_LINES:
                cap = GRANDFATHERED_LONG_FUNCTIONS.get((rel, node.name))
                if cap is None:
                    errors.append(_err("function_size_guard", rel, f"{rel}:{node.lineno} ({node.name}) is {ln} lines (> {MAX_FUNCTION_LINES})"))
                elif ln > cap:
                    errors.append(_err("function_size_guard", rel, f"{rel}:{node.lineno} ({node.name}) grew to {ln} lines (cap {cap})"))
    return errors


def check_i18n_key_parity(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, rel = _ctx(root, ctx), "web/src/js/01-i18n.js"
    if not c.exists(rel):
        return []
    m = re.search(r"\n\s{4}en:\s*\{([\s\S]*?)\n\s{4}\},\s*\n\s{4}zh:\s*\{([\s\S]*?)\n\s{4}\}\s*\n\s{2}\};", c.text(rel))
    if not m:
        return [_err("i18n_key_parity", rel, f"Unable to parse en/zh dictionaries in {rel}")]
    en_k, zh_k = set(re.findall(r"^\s{6}([a-zA-Z0-9_]+)\s*:", m.group(1), re.M)), set(re.findall(r"^\s{6}([a-zA-Z0-9_]+)\s*:", m.group(2), re.M))
    if not en_k or not zh_k:
        return [_err("i18n_key_parity", rel, "Parsed empty i18n dictionary")]
    errors: list[dict[str, str]] = []
    if only_en := sorted(en_k - zh_k):
        errors.append(_err("i18n_key_parity", rel, f"Keys in en missing from zh: {', '.join(only_en[:10])}"))
    if only_zh := sorted(zh_k - en_k):
        errors.append(_err("i18n_key_parity", rel, f"Keys in zh missing from en: {', '.join(only_zh[:10])}"))
    for hrel in c.files("web/src/html", (".html",), shallow=True):
        errors.extend(_err("i18n_key_parity", hrel, f"{hrel} references data-i18n={k!r} missing from en/zh i18n dictionary") for k in sorted(set(re.findall(r'data-i18n="([^"]+)"', c.text(hrel)))) if k not in en_k or k not in zh_k)
    return errors


def check_relay_logic_ssot(root: Path, ctx: _RepoCtx | None = None) -> list[dict[str, str]]:
    c, errors = _ctx(root, ctx), []
    allowed = {"server/nodekit/relay_guard.py", "server/nodekit/subscriptions.py", "server/nodekit/node_manager.py", "server/nodekit/remote_config.py"}
    if c.exists("server/admin.py") and len(hits := [ln for ln in c.text("server/admin.py").splitlines() if "landing_policy" in ln]) > 2:
        errors.append(_err("relay_logic_ssot", "server/admin.py", f"server/admin.py duplicates landing_policy logic ({len(hits)} occurrences; max 2 in /relay/status)"))
    for rel in c.files("server", (".py",)):
        if not _is_test_py(rel) and rel != "server/admin.py" and rel not in allowed and b"landing_policy" in c.raw(rel):
            errors.append(_err("relay_logic_ssot", rel, f"{rel} references landing_policy outside relay SSOT modules"))
    return errors


def run_lint(root: Path) -> dict[str, Any]:
    ctx = _RepoCtx(root)
    checks = (
        ("zero_emojis", check_zero_emojis), ("single_docs_root", check_single_docs_root),
        ("dual_http_prefix_parity", check_dual_http_prefix_parity), ("control_plane_single_writer", check_control_plane_single_writer),
        ("provenance_guard", check_provenance_guard), ("credentials_and_crypto", check_credentials_and_crypto),
        ("host_shell_systemd_invariants", check_host_shell_systemd_invariants), ("ethical_redlines", check_ethical_redlines),
        ("event_registry_schema", check_event_registry_schema), ("destructive_action_confirmation", check_destructive_action_confirmation),
        ("function_size_guard", check_function_size_guard), ("i18n_key_parity", check_i18n_key_parity), ("relay_logic_ssot", check_relay_logic_ssot),
    )
    all_errors, summary = [], {}
    for name, fn in checks:
        errs = fn(ctx.root, ctx=ctx); summary[name] = len(errs); all_errors.extend(errs)
    passed = not all_errors
    return {"schema_version": 1, "tool_version": TOOL_VERSION, "repo_root": str(ctx.root), "passed": passed, "exit_code": 0 if passed else 1, "checks_run": len(checks), "error_count": len(all_errors), "summary": summary, "errors": all_errors}


def main(argv: list[str] | None = None) -> int:
    p = argparse.ArgumentParser(description="Lint mechanically enforceable repository invariants.")
    p.add_argument("--root", type=Path, default=Path(__file__).resolve().parents[1]); p.add_argument("--json", action="store_true")
    args = p.parse_args(argv); res = run_lint(args.root)
    if args.json: print(json.dumps(res, indent=2, ensure_ascii=False))
    elif res["passed"]: print(f"OK: lint_repo_invariants passed ({res['checks_run']} invariant groups, 0 violations).")
    else:
        for e in res["errors"]: print(f"FAIL [{e['rule']}] {e['path']}: {e['message']}", file=sys.stderr)
    return res["exit_code"]


if __name__ == "__main__":
    raise SystemExit(main())
