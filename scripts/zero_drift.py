#!/usr/bin/env python3
"""zero-drift: config-driven documentation and AI context hygiene harness (stdlib only)."""
from __future__ import annotations

import argparse, datetime as _dt, json, os, re, sqlite3, subprocess, sys
from pathlib import Path
from typing import Any
from urllib.parse import unquote

try:
    import tomllib  # Python 3.11+
except ModuleNotFoundError:
    tomllib = None  # type: ignore[assignment]

TOOL_VERSION, SCHEMA_VERSION = "0.1.0", 1
DEFAULT_SKIP_DIRS = frozenset({".git", ".hg", ".svn", "node_modules", ".venv", "venv", "__pycache__", ".pytest_cache", ".mypy_cache", ".next", ".nuxt", "dist", "build", "out", ".ops-private", ".backups-private"})
ARCHIVE_SEGMENTS = frozenset({"archive", "archives", "historical", "deprecated", "归档"})
VENDOR_SEGMENTS = frozenset({".agents", ".claude", ".cursor", ".codex", "vendor", "third_party", "skills"})
CONTENT_SEGMENTS = frozenset({"content", "contents", "public", "static", "output", "outputs", "posts", "blog", "articles"})
FENCED_BLOCK_RE = re.compile(r"(```.*?```|~~~.*?~~~)", re.DOTALL)
MD_LINK_RE = re.compile(r"\[([^\]]*)\]\(([^)]+)\)")
BARE_KEY_RE = re.compile(r"[A-Za-z0-9_-]+")
INT_RE = re.compile(r"^[+-]?(?:0|[1-9](?:_?[0-9])*)$")
EXTERNAL_SCHEMES = ("http://", "https://", "mailto:", "file://", "data:", "tel:", "javascript:")
_ESC = {'"': '"', "\\": "\\", "b": "\b", "f": "\f", "n": "\n", "r": "\r", "t": "\t"}


def _skip_ws(t: str, pos: int, *, nl: bool) -> int:
    n = len(t)
    while pos < n:
        ch = t[pos]
        if ch in (" ", "\t", "\r") or (nl and ch == "\n"): pos += 1
        elif ch == "#":
            while pos < n and t[pos] != "\n": pos += 1
            if not nl: break
        else: break
    return pos


def _parse_basic(t: str, pos: int) -> tuple[str, int]:
    pos += 1; n, out = len(t), []
    while pos < n:
        ch = t[pos]
        if ch == '"': return "".join(out), pos + 1
        if ch in ("\n", "\r"): raise ValueError("Unterminated basic string")
        if ch == "\\":
            pos += 1
            if pos >= n: raise ValueError("Unterminated escape")
            e = t[pos]
            if e in _ESC: out.append(_ESC[e]); pos += 1
            elif e in ("u", "U"):
                w = 4 if e == "u" else 8; hx = t[pos + 1 : pos + 1 + w]
                if len(hx) != w: raise ValueError(f"Invalid \\{e} escape")
                out.append(chr(int(hx, 16))); pos += 1 + w
            else: raise ValueError(f"Unsupported escape \\{e}")
        else: out.append(ch); pos += 1
    raise ValueError("Unterminated basic string at EOF")


def _parse_lit(t: str, pos: int) -> tuple[str, int]:
    pos += 1; s = pos
    while pos < len(t):
        if t[pos] == "'": return t[s:pos], pos + 1
        if t[pos] in ("\n", "\r"): raise ValueError("Unterminated literal string")
        pos += 1
    raise ValueError("Unterminated literal string at EOF")


def _parse_dkey(t: str, pos: int) -> tuple[list[str], int]:
    parts: list[str] = []
    while True:
        pos = _skip_ws(t, pos, nl=False)
        if pos >= len(t): raise ValueError("Expected TOML key")
        if t[pos] == '"': seg, pos = _parse_basic(t, pos)
        elif t[pos] == "'": seg, pos = _parse_lit(t, pos)
        elif m := BARE_KEY_RE.match(t, pos): seg, pos = m.group(0), m.end()
        else: raise ValueError(f"Invalid TOML key at {pos}")
        parts.append(seg); pos = _skip_ws(t, pos, nl=False)
        if pos < len(t) and t[pos] == ".": pos += 1; continue
        return parts, pos


def _parse_val(t: str, pos: int) -> tuple[Any, int]:
    n = len(t)
    if pos >= n: raise ValueError("Expected TOML value")
    ch = t[pos]
    if ch == '"': return _parse_basic(t, pos)
    if ch == "'": return _parse_lit(t, pos)
    if ch == "[":
        pos += 1; items: list[Any] = []
        while True:
            pos = _skip_ws(t, pos, nl=True)
            if pos >= n: raise ValueError("Unterminated array")
            if t[pos] == "]": return items, pos + 1
            v, pos = _parse_val(t, pos); items.append(v); pos = _skip_ws(t, pos, nl=True)
            if pos < n and t[pos] == ",": pos += 1; continue
            if pos < n and t[pos] == "]": return items, pos + 1
            raise ValueError(f"Expected ',' or ']' at {pos}")
    s = pos
    while pos < n and t[pos] not in (" ", "\t", "\r", "\n", "#", ",", "]"): pos += 1
    tok = t[s:pos]
    if tok == "true": return True, pos
    if tok == "false": return False, pos
    if INT_RE.match(tok): return int(tok.replace("_", "")), pos
    raise ValueError(f"Unsupported TOML value {tok!r}")


def parse_toml_fallback(text: str) -> dict[str, Any]:
    root: dict[str, Any] = {}; cur = root; n, pos = len(text), 0
    while (pos := _skip_ws(text, pos, nl=True)) < n:
        if text[pos] == "[":
            parts, pos = _parse_dkey(text, pos + 1); pos = _skip_ws(text, pos, nl=False)
            if pos >= n or text[pos] != "]": raise ValueError(f"Expected ']' at {pos}")
            pos = _skip_ws(text, pos + 1, nl=False)
            if pos < n and text[pos] != "\n": raise ValueError(f"Trailing chars at {pos}")
            tgt = root
            for p in parts:
                nxt = tgt.setdefault(p, {})
                if not isinstance(nxt, dict): raise ValueError(f"Table conflict at {p!r}")
                tgt = nxt
            cur = tgt; continue
        kp, pos = _parse_dkey(text, pos); pos = _skip_ws(text, pos, nl=False)
        if pos >= n or text[pos] != "=": raise ValueError(f"Expected '=' at {pos}")
        val, pos = _parse_val(text, _skip_ws(text, pos + 1, nl=False)); pos = _skip_ws(text, pos, nl=False)
        if pos < n and text[pos] != "\n": raise ValueError(f"Trailing chars at {pos}")
        tgt = cur
        for p in kp[:-1]:
            nxt = tgt.setdefault(p, {})
            if not isinstance(nxt, dict): raise ValueError(f"Key conflict at {p!r}")
            tgt = nxt
        if kp[-1] in tgt: raise ValueError(f"Duplicate key {kp[-1]!r}")
        tgt[kp[-1]] = val
    return root


def load_toml(path: Path) -> dict[str, Any]:
    raw = path.read_text(encoding="utf-8")
    return tomllib.loads(raw) if tomllib is not None else parse_toml_fallback(raw)


_ver = lambda raw: tuple(int(m.group(1)) if (m := re.match(r"^(\d+)", p)) else 0 for p in raw.strip().split("."))


def _git(root: Path, args: list[str]) -> str | None:
    try:
        p = subprocess.run(["git", "-c", "core.quotepath=false", *args], cwd=root, capture_output=True, text=True, timeout=15, check=False)
        return p.stdout if p.returncode == 0 else None
    except (OSError, subprocess.SubprocessError): return None


def _repo_sha(root: Path) -> str | None:
    return out.strip() if (out := _git(root, ["rev-parse", "--short", "HEAD"])) and out.strip() else None


def _glob_re(pattern: str) -> re.Pattern[str]:
    pat, i, out = pattern.strip().lstrip("./"), 0, ["^"]; n = len(pat)
    while i < n:
        if pat.startswith("**/", i): out.append("(?:.*/)?"); i += 3
        elif pat.startswith("/**", i) and i + 3 == n: out.append("(?:/.*)?"); i += 3
        elif pat.startswith("**", i): out.append(".*"); i += 2
        elif pat[i] == "*": out.append("[^/]*"); i += 1
        elif pat[i] == "?": out.append("[^/]"); i += 1
        else: out.append(re.escape(pat[i])); i += 1
    return re.compile("".join(out) + "$")


def _walk_md(root: Path) -> list[Path]:
    found: list[Path] = []
    for dp, dns, fns in os.walk(root):
        dns[:] = sorted(d for d in dns if d not in DEFAULT_SKIP_DIRS)
        found.extend(Path(dp) / fn for fn in sorted(fns) if fn.lower().endswith(".md"))
    return found


def _extract_links(text: str) -> list[str]:
    hrefs: list[str] = []
    for line in FENCED_BLOCK_RE.sub("", text).splitlines():
        for m in MD_LINK_RE.finditer(line):
            if line[: m.start()].count("`") % 2 == 1: continue
            h = m.group(2).strip()
            hrefs.append(h[1 : h.index(">")].strip() if h.startswith("<") and ">" in h else re.sub(r"""\s+["'][^"']*["']\s*$""", "", h).strip())
    return hrefs


def _resolve_target(md: Path, tp: str) -> Path | None:
    for cp in (tp, unquote(tp)):
        try:
            if (cand := (md.parent / cp).resolve()).exists(): return cand
        except (OSError, ValueError): pass
    return None


def _issue(code: str, path: str, msg: str, key: str, seen: dict[str, int]) -> dict[str, str]:
    base = f"{code}|{key}"; occ = seen.get(base, 0) + 1; seen[base] = occ
    return {"code": code, "path": path, "message": msg, "fingerprint": base if occ == 1 else f"{base}@{occ}"}


def _bucket(rel: str) -> str:
    parts = {p.lower() for p in Path(rel).parts[:-1]}
    if parts & ARCHIVE_SEGMENTS: return "archive"
    if parts & VENDOR_SEGMENTS: return "vendor_or_skills"
    return "content" if (parts & CONTENT_SEGMENTS) else "engineering"


def _inspect_codegraph(db_path: Path, prefixes: list[str]) -> tuple[dict[str, Any], list[tuple[str, str, int]], str | None]:
    stats: dict[str, Any] = {"present": False, "total_files": 0, "total_nodes": 0, "forbidden_hits": {}}
    hits: list[tuple[str, str, int]] = []
    if not db_path.is_file(): return stats, hits, None
    stats["present"] = True
    try:
        con = sqlite3.connect(db_path.resolve().as_uri() + "?mode=ro", uri=True)
        try:
            for tbl, dcol in (("files", "path"), ("nodes", "file_path")):
                cols = {r[1] for r in con.execute(f"PRAGMA table_info({tbl})").fetchall()}
                col = dcol if dcol in cols else ("path" if "path" in cols else "")
                if not col: continue
                stats[f"total_{tbl}"] = int(con.execute(f"SELECT count(*) FROM {tbl}").fetchone()[0])
                for pref in prefixes:
                    norm = pref.strip().rstrip("/") + "/"
                    if (cnt := int(con.execute(f"SELECT count(*) FROM {tbl} WHERE {col} LIKE ? OR {col} LIKE ?", (f"{norm}%", f"%/{norm}%")).fetchone()[0])) > 0:
                        hits.append((tbl, norm, cnt)); stats["forbidden_hits"][f"{tbl}:{norm}"] = cnt
        finally: con.close()
    except sqlite3.Error as exc: return stats, hits, f"Could not inspect {db_path.name}: {exc}"
    return stats, hits, None


def run_audit(root: Path, *, today: _dt.date | None = None) -> dict[str, Any]:
    root, today = root.resolve(), (today or _dt.date.today())
    now_ts = int(_dt.datetime.combine(today, _dt.time(23, 59, 59)).timestamp())
    buckets = {b: {"files": 0, "lines": 0, "bytes": 0} for b in ("engineering", "vendor_or_skills", "content", "archive")}
    eng: list[Path] = []
    for p in _walk_md(root):
        b, raw = _bucket(p.relative_to(root).as_posix()), p.read_bytes()
        buckets[b]["files"] += 1; buckets[b]["lines"] += len(raw.decode("utf-8", "replace").splitlines()); buckets[b]["bytes"] += len(raw)
        if b == "engineering": eng.append(p)
    ep = next((p for p in (root / "AGENTS.md", root / "CLAUDE.md") if p.is_file()), None)
    entry_info = {"path": ep.relative_to(root).as_posix(), "exists": True, "lines": len(ep.read_bytes().decode("utf-8", "replace").splitlines()), "bytes": ep.stat().st_size} if ep else {"path": "AGENTS.md", "exists": False, "lines": 0, "bytes": 0}
    broken = [{"source": p.relative_to(root).as_posix(), "href": h} for p in eng for h in _extract_links(p.read_text(encoding="utf-8", errors="replace")) if h and not h.startswith("#") and not h.startswith(EXTERNAL_SCHEMES) and (tp := h.partition("#")[0]) and _resolve_target(p, tp) is None]
    gm: dict[str, int] = {}
    if glog := _git(root, ["log", "--name-only", "--format=DATE:%ct", "--", "*.md"]):
        cur = 0
        for ln in glog.splitlines():
            if ln.startswith("DATE:"): cur = int(ln[5:]) if ln[5:].isdigit() else 0
            elif ln.strip() and cur > 0: gm.setdefault(ln.strip(), cur)
    stale = sorted([{"path": (r := p.relative_to(root).as_posix()), "age_days": max(0, (now_ts - (gm.get(r) or int(p.stat().st_mtime))) // 86400)} for p in eng], key=lambda x: (-x["age_days"], x["path"]))
    churn = None
    if cout := _git(root, ["log", "-n", "50", "--numstat", "--format=COMMIT:%H"]):
        cs = cc = dc = mic = cmd = co = 0; inc = False
        for ln in [*cout.splitlines(), "COMMIT:END"]:
            if ln.startswith("COMMIT:"):
                if inc:
                    cs += 1
                    if co > 0: cc += 1; mic += cmd
                    elif cmd > 0: dc += 1
                inc, cmd, co = (ln != "COMMIT:END"), 0, 0
            elif "\t" in ln:
                fp = ln.split("\t", 2)[-1].strip()
                if fp.lower().endswith(".md"): cmd += 1
                elif fp: co += 1
        churn = {"commits_sampled": cs, "code_commits": cc, "doc_only_commits": dc, "doc_only_ratio": round(dc / cs, 3) if cs else 0.0, "avg_md_per_code_commit": round(mic / cc, 2) if cc else 0.0}
    ht = None
    if tout := _git(root, ["ls-tree", "-r", "-l", "HEAD"]):
        tb = ab = 0
        for ln in tout.splitlines():
            if "\t" not in ln: continue
            meta, pp = ln.split("\t", 1); flds = meta.split()
            if len(flds) >= 4 and flds[3].isdigit():
                sz = int(flds[3]); tb += sz
                if _bucket(pp) == "archive": ab += sz
        ht = {"total_bytes": tb, "archive_bytes": ab, "archive_share": round(ab / tb, 4) if tb else 0.0}
    cg, _, _ = _inspect_codegraph(root / ".codegraph" / "codegraph.db", ["archive/"])
    return {"schema_version": SCHEMA_VERSION, "tool_version": TOOL_VERSION, "command": "audit", "repo_root": str(root), "repo_sha": _repo_sha(root), "passed": True, "exit_code": 0, "metrics": {"markdown_buckets": buckets, "entrypoint": entry_info, "broken_engineering_links_count": len(broken), "broken_engineering_links_sample": broken[:50], "engineering_staleness": {"over_30d": sum(1 for x in stale if x["age_days"] > 30), "over_60d": sum(1 for x in stale if x["age_days"] > 60), "oldest_sample": stale[:10]}, "git_churn_last_50": churn, "head_tree": ht, "codegraph": cg}, "errors": [], "warnings": []}


def _check_adr_single(root: Path, cfg: dict[str, Any], errors: list[dict[str, str]], seen: dict[str, int]):
    rel, path = str(cfg.get("path", "docs/adr.md")), root / str(cfg.get("path", "docs/adr.md"))
    are = re.compile(cfg.get("anchor_pattern", r'<a\s+id="(adr-\d+)"\s*>\s*</a>'))
    lre = re.compile(cfg.get("index_link_pattern", r"#(adr-\d+)"))
    sre = re.compile(cfg.get("superseded_pattern", r"\[STATUS:\s*SUPERSEDED\b"))
    ih = cfg.get("active_index_heading", "## Active ADR Index")
    if not path.is_file():
        if not cfg.get("optional"): errors.append(_issue("adr_missing", rel, f"Missing {rel}", rel, seen))
        return path, set(), lre
    text = path.read_text(encoding="utf-8", errors="replace")
    all_a = {m.group(1) if m.lastindex else m.group(0) for m in are.finditer(text)}
    if (pos := text.find(ih)) == -1:
        errors.append(_issue("adr_index_missing", rel, f"{rel} missing section header {ih!r}", rel, seen)); return path, all_a, lre
    rest = text[pos + len(ih) :]; nxt = re.search(r"\n##\s+", rest)
    idx_ids = [m.group(1) if m.lastindex else m.group(0) for m in lre.finditer(rest[: nxt.start()] if nxt else rest)]
    if not idx_ids:
        errors.append(_issue("adr_index_empty", rel, f"{rel} Active Index contains no indexed ADR entries", rel, seen)); return path, all_a, lre
    headings = {(m.group(1) if m.lastindex else m.group(0)): ln for ln in text.splitlines() if re.match(r"^#{2,3}\s+", ln) and (m := are.search(ln))}
    for aid in idx_ids:
        if aid not in headings: errors.append(_issue("adr_index_broken_anchor", rel, f"{rel} Active Index references missing anchor #{aid}", f"{rel}#{aid}", seen))
        elif sre.search(headings[aid]): errors.append(_issue("adr_superseded_in_index", rel, f"Superseded ADR #{aid} must not remain in Active Index", f"{rel}#{aid}", seen))
    idx_set = set(idx_ids)
    errors.extend(_issue("adr_missing_from_index", rel, f"Active/partial ADR #{aid} missing from {ih!r}", f"{rel}#{aid}", seen) for aid, h in headings.items() if not sre.search(h) and aid not in idx_set)
    return path, all_a, lre


def _check_adr_dir(root: Path, cfg: dict[str, Any], errors: list[dict[str, str]], seen: dict[str, int]) -> None:
    drel, adir = str(cfg.get("dir", "docs/adr")), root / str(cfg.get("dir", "docs/adr"))
    if not adir.is_dir():
        if not cfg.get("optional"): errors.append(_issue("adr_dir_missing", drel, f"Missing {drel}", drel, seen))
        return
    sre, idx_rel, idx_txt = re.compile(cfg.get("superseded_pattern", r"\[STATUS:\s*SUPERSEDED\b")), cfg.get("index_file"), ""
    if idx_rel:
        if not (ip := root / str(idx_rel)).is_file():
            errors.append(_issue("adr_index_missing", str(idx_rel), f"Missing {idx_rel}", str(idx_rel), seen)); return
        idx_txt = ip.read_text(encoding="utf-8", errors="replace")
    for p in sorted(adir.iterdir()):
        if not p.is_file() or p.name.startswith(".") or not p.name.lower().endswith(".md") or (idx_rel and (root / str(idx_rel)).resolve() == p.resolve()):
            continue
        is_sup = bool(sre.search("\n".join(p.read_text(encoding="utf-8", errors="replace").splitlines()[:15])))
        if idx_rel:
            rel = p.relative_to(root).as_posix()
            if not is_sup and p.name not in idx_txt: errors.append(_issue("adr_missing_from_index", rel, f"Active ADR {rel} missing from {idx_rel}", rel, seen))
            elif is_sup and p.name in idx_txt: errors.append(_issue("adr_superseded_in_index", rel, f"Superseded ADR {rel} must not remain in {idx_rel}", rel, seen))


def _check_backlog(root: Path, cfg: dict[str, Any], today: _dt.date, errors: list[dict[str, str]], warnings: list[dict[str, str]], seen: dict[str, int]) -> list[dict[str, Any]]:
    stale: list[dict[str, Any]] = []; mode = str(cfg.get("mode", "external"))
    if mode == "external": return stale
    rel, bp = str(cfg.get("path", "docs/backlog.md")), root / str(cfg.get("path", "docs/backlog.md"))
    if not bp.is_file():
        if not cfg.get("optional"): errors.append(_issue("backlog_missing", rel, f"Missing {rel}", rel, seen))
        return stale
    raw = bp.read_bytes()
    if isinstance(cfg.get("max_bytes"), int) and len(raw) > cfg["max_bytes"]:
        errors.append(_issue("backlog_max_bytes", rel, f"{rel} exceeds {cfg['max_bytes']} bytes ({len(raw)})", rel, seen))
    text, stale_days = raw.decode("utf-8", "replace"), int(cfg.get("stale_days", 30))
    if mode == "checklist":
        if cfg.get("forbid_checked", True):
            errors.extend(_issue("backlog_checked_item", rel, f"{rel}:{i} completed checklist item must be deleted from active backlog", f"{rel}|{ln.strip()}", seen) for i, ln in enumerate(text.splitlines(), 1) if re.match(r"^\s*[-*]\s+\[[xX]\]\s+(.+)$", ln))
        return stale
    if mode != "table":
        errors.append(_issue("backlog_invalid_mode", rel, f"Unsupported backlog mode {mode!r}", rel, seen)); return stale
    id_re = re.compile(str(cfg.get("id_pattern", r"^[A-Z]+-\d+$")))
    pri_re = re.compile(str(cfg["priority_pattern"])) if cfg.get("priority_pattern") else None
    allowed, chk_ep, seen_ids = set(cfg.get("allowed_statuses", ["OPEN", "BLOCKED", "VERIFYING"])), bool(cfg.get("check_entrypoints", True)), set()
    for i, ln in enumerate(text.splitlines(), 1):
        s = ln.strip()
        if not s.startswith("|"): continue
        cells = [c.strip() for c in s.strip("|").split("|")]
        if len(cells) != 6 or cells[0] == "ID" or set("".join(cells)).issubset({"-", ":", " "}): continue
        bid, pri, st, _, eps, rev = cells
        if not id_re.match(bid): errors.append(_issue("backlog_invalid_id", rel, f"{rel}:{i} invalid ID {bid!r}", f"{rel}|{bid}", seen))
        elif bid in seen_ids: errors.append(_issue("backlog_duplicate_id", rel, f"{rel}:{i} duplicate ID {bid!r}", f"{rel}|{bid}", seen))
        seen_ids.add(bid)
        if pri_re and not pri_re.match(pri): errors.append(_issue("backlog_invalid_priority", rel, f"{rel}:{i} invalid priority {pri!r}", f"{rel}|{bid}|{pri}", seen))
        if st not in allowed: errors.append(_issue("backlog_invalid_status", rel, f"{rel}:{i} invalid status {st!r} (must be one of {sorted(allowed)}; delete closed rows)", f"{rel}|{bid}|{st}", seen))
        try:
            if (age := (today - _dt.date.fromisoformat(rev)).days) > stale_days:
                warnings.append(_issue("backlog_stale", rel, f"Doc-GC notice: {bid} in {rel} not reviewed for {age} days ({rev})", f"{rel}|{bid}", seen))
                stale.append({"id": bid, "path": rel, "reviewed": rev, "age_days": age})
        except ValueError: errors.append(_issue("backlog_invalid_date", rel, f"{rel}:{i} invalid Last-Reviewed date {rev!r}", f"{rel}|{bid}|date", seen))
        if chk_ep:
            ep_items = [x.strip().strip("`") for x in eps.split(",") if x.strip()]
            if not ep_items: errors.append(_issue("backlog_empty_entrypoint", rel, f"{rel}:{i} empty Entrypoint", f"{rel}|{bid}|ep", seen))
            errors.extend(_issue("backlog_missing_entrypoint", rel, f"{rel}:{i} missing entrypoint {ep!r}", f"{rel}|{bid}|{ep}", seen) for ep in ep_items if not (root / ep).exists())
    return stale


def _check_plans(root: Path, cfg: dict[str, Any], errors: list[dict[str, str]], seen: dict[str, int]) -> list[dict[str, str]]:
    bad: list[dict[str, str]] = []; drel = str(cfg.get("dir", "docs/plans")); pdir = root / drel
    if not pdir.is_dir(): return bad
    nre = re.compile(str(cfg.get("filename_pattern", r"^\d{4}-\d{2}-\d{2}-[a-z0-9-]+\.md$")))
    sre = re.compile(str(cfg.get("status_pattern", r"\bStatus:\s*(ACTIVE|PARTIAL)\b")))
    hl = int(cfg.get("header_lines", 10))
    for p in sorted(pdir.iterdir()):
        if not p.is_file() or p.name.startswith("."): continue
        rel = p.relative_to(root).as_posix()
        if not nre.match(p.name):
            errors.append(_issue("plan_invalid_filename", rel, f"Invalid plan filename in {drel}/: {p.name}", rel, seen)); bad.append({"path": rel, "reason": "invalid_filename"})
        if not sre.search("\n".join(p.read_text(encoding="utf-8", errors="replace").splitlines()[:hl])):
            errors.append(_issue("plan_missing_active_status", rel, f"{rel} must declare 'Status: ACTIVE' or 'Status: PARTIAL' in its top {hl} lines", rel, seen)); bad.append({"path": rel, "reason": "non_active_status"})
    return bad


def run_check(root: Path, *, config_path: Path | None = None, ratchet: bool = False, update_baseline: bool = False, baseline_path_override: Path | None = None, today: _dt.date | None = None) -> dict[str, Any]:
    root, today, cfg_path = root.resolve(), (today or _dt.date.today()), (config_path or (root.resolve() / "zero-drift.toml")).resolve()
    _cfg_err = lambda msg: {"schema_version": SCHEMA_VERSION, "tool_version": TOOL_VERSION, "command": "check", "repo_root": str(root), "repo_sha": _repo_sha(root), "passed": False, "exit_code": 2, "metrics": {}, "errors": [{"code": "config_error", "path": str(cfg_path), "message": msg, "fingerprint": f"config_error|{cfg_path.name}"}], "warnings": []}
    if not cfg_path.is_file(): return _cfg_err(f"Config file not found: {cfg_path}")
    try: cfg = load_toml(cfg_path)
    except Exception as exc: return _cfg_err(f"Invalid TOML config {cfg_path}: {exc}")
    if isinstance(mv := cfg.get("meta", {}).get("min_tool_version"), str) and _ver(TOOL_VERSION) < _ver(mv):
        return _cfg_err(f"zero_drift {TOOL_VERSION} is older than required min_tool_version {mv}")

    raw_errors: list[dict[str, str]] = []; warnings: list[dict[str, str]] = []; seen: dict[str, int] = {}
    scope = cfg.get("scope", {})
    for rel in scope.get("forbid_paths", []):
        if (root / (r := str(rel).strip())).exists():
            raw_errors.append(_issue("forbid_path", r, f"Forbidden path must not exist in HEAD: {r}", r, seen))

    entry_metrics: dict[str, Any] = {}
    if isinstance(ecfg := cfg.get("entrypoint"), dict) and ecfg:
        erel, ep = str(ecfg.get("path", "AGENTS.md")), root / str(ecfg.get("path", "AGENTS.md"))
        if not ep.is_file():
            raw_errors.append(_issue("entrypoint_missing", erel, f"Missing {erel}", erel, seen)); entry_metrics = {"path": erel, "exists": False, "lines": 0, "bytes": 0}
        else:
            raw = ep.read_bytes(); lc, bc = len(raw.decode("utf-8", "replace").splitlines()), len(raw)
            entry_metrics = {"path": erel, "exists": True, "lines": lc, "bytes": bc}
            if isinstance(ecfg.get("max_lines"), int) and lc > ecfg["max_lines"]: raw_errors.append(_issue("entrypoint_max_lines", erel, f"{erel} exceeds {ecfg['max_lines']} lines ({lc})", erel, seen))
            if isinstance(ecfg.get("max_bytes"), int) and bc > ecfg["max_bytes"]: raw_errors.append(_issue("entrypoint_max_bytes", erel, f"{erel} exceeds {ecfg['max_bytes']} bytes ({bc})", erel, seen))

    compat = cfg.get("compat", {}); copt = bool(compat.get("optional", False))
    for rf in compat.get("required_files", []):
        if not (root / str(rf)).is_file() and not copt: raw_errors.append(_issue("compat_file_missing", str(rf), f"Missing compat file {rf}", str(rf), seen))
    for ra in compat.get("required_anchors", []):
        spec = str(ra); fp, _, aid = spec.partition("#"); fpath = root / fp
        if not fpath.is_file():
            if not copt: raw_errors.append(_issue("compat_anchor_file_missing", fp, f"Missing compat anchor file {fp}", spec, seen))
            continue
        ft = fpath.read_text(encoding="utf-8", errors="replace")
        if f'id="{aid}"' not in ft and f"id='{aid}'" not in ft: raw_errors.append(_issue("compat_anchor_missing", fp, f"{fp} missing compat anchor id={aid!r}", spec, seen))

    adr_cfg = cfg.get("adr", {}); adr_file, adr_anchors, adr_lre = None, set(), None
    if str(adr_cfg.get("mode", "none")) == "single-file": adr_file, adr_anchors, adr_lre = _check_adr_single(root, adr_cfg, raw_errors, seen)
    elif str(adr_cfg.get("mode", "none")) == "directory": _check_adr_dir(root, adr_cfg, raw_errors, seen)

    inc_res = [_glob_re(str(g)) for g in scope.get("include_globs", ["AGENTS.md", "README.md", "docs/**/*.md"])]
    exc_res = [_glob_re(str(g)) for g in scope.get("exclude_globs", [])]
    scoped_md = sorted(p for p in _walk_md(root) if any(r.match(p.relative_to(root).as_posix()) for r in inc_res) and not any(r.match(p.relative_to(root).as_posix()) for r in exc_res))
    for md in scoped_md:
        rsrc = md.relative_to(root).as_posix()
        for h in _extract_links(md.read_text(encoding="utf-8", errors="replace")):
            if not h or h.startswith(EXTERNAL_SCHEMES): continue
            if h.startswith("#"):
                if adr_file and md.resolve() == adr_file.resolve() and adr_lre and (m := adr_lre.fullmatch(h)) and (m.group(1) if m.lastindex else m.group(0)) not in adr_anchors:
                    raw_errors.append(_issue("broken_adr_anchor", rsrc, f"Broken ADR anchor in {rsrc}: {h}", f"{rsrc}|{h}", seen))
                continue
            tp, _, frag = h.partition("#")
            if not tp: continue
            if (res_p := _resolve_target(md, tp)) is None:
                (warnings if copt else raw_errors).append(_issue("broken_relative_link", rsrc, f"Broken relative link in {rsrc}: {h}", f"{rsrc}|{h}", seen)); continue
            if frag and adr_file and res_p == adr_file.resolve() and adr_lre and (m := adr_lre.fullmatch("#" + frag)) and (m.group(1) if m.lastindex else m.group(0)) not in adr_anchors:
                raw_errors.append(_issue("broken_adr_fragment", rsrc, f"Broken ADR fragment in {rsrc}: {h}", f"{rsrc}|{h}", seen))

    if isinstance(cfg.get("backlog"), dict) and cfg["backlog"]: _check_backlog(root, cfg["backlog"], today, raw_errors, warnings, seen)
    if isinstance(cfg.get("plans"), dict) and cfg["plans"]: _check_plans(root, cfg["plans"], raw_errors, seen)

    cg_cfg = cfg.get("codegraph", {}); cg_en, cg_rel, cg_stats = cg_cfg.get("enabled", "auto"), str(cg_cfg.get("db_path", ".codegraph/codegraph.db")), {"present": False}
    if cg_en is not False and str(cg_en).lower() != "false":
        if not (dbp := root / cg_rel).is_file():
            if cg_en is True or str(cg_en).lower() == "true": raw_errors.append(_issue("codegraph_missing", cg_rel, f"Missing CodeGraph database {cg_rel}", cg_rel, seen))
        else:
            cg_stats, cg_hits, cg_w = _inspect_codegraph(dbp, [str(p) for p in cg_cfg.get("forbid_prefixes", ["archive/"])])
            if cg_w: warnings.append(_issue("codegraph_inspect_warn", cg_rel, cg_w, cg_rel, seen))
            raw_errors.extend(_issue("codegraph_polluted", cg_rel, f"{cg_rel} table {t} contains {cnt} stale {nm} rows; run 'codegraph index'", f"{t}|{nm}", seen) for t, nm, cnt in cg_hits)

    rcfg = cfg.get("ratchet", {}); bl_rel = str(baseline_path_override or rcfg.get("baseline_file", ".zero-drift-baseline.json"))
    bl_p = Path(bl_rel) if Path(bl_rel).is_absolute() else (root / bl_rel); use_r = ratchet or bool(rcfg.get("enabled", False))
    if update_baseline:
        fps = sorted({e["fingerprint"] for e in raw_errors})
        bl_p.write_text(json.dumps({"schema_version": SCHEMA_VERSION, "tool_version": TOOL_VERSION, "updated_at": _dt.datetime.now(_dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"), "fingerprints": fps}, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        return {"schema_version": SCHEMA_VERSION, "tool_version": TOOL_VERSION, "command": "check", "mode": "update-baseline", "repo_root": str(root), "repo_sha": _repo_sha(root), "passed": True, "exit_code": 0, "metrics": {"scoped_markdown_files": len(scoped_md), "entrypoint": entry_metrics, "baseline_file": str(bl_p), "baseline_recorded": len(fps)}, "errors": [], "warnings": warnings}
    sup, res_bl, active, mlbl = [], [], raw_errors, "strict"
    if use_r:
        mlbl = "ratchet"
        if not bl_p.is_file(): return _cfg_err(f"Ratchet enabled but baseline file missing: {bl_p}")
        try: bl_fps = set(json.loads(bl_p.read_text(encoding="utf-8")).get("fingerprints", []))
        except (OSError, ValueError, TypeError) as exc: return _cfg_err(f"Invalid baseline file {bl_p}: {exc}")
        sup, active, res_bl = [e for e in raw_errors if e["fingerprint"] in bl_fps], [e for e in raw_errors if e["fingerprint"] not in bl_fps], sorted(bl_fps - {e["fingerprint"] for e in raw_errors})
    passed = not active
    res: dict[str, Any] = {"schema_version": SCHEMA_VERSION, "tool_version": TOOL_VERSION, "command": "check", "mode": mlbl, "repo_root": str(root), "repo_sha": _repo_sha(root), "passed": passed, "exit_code": 0 if passed else 1, "metrics": {"scoped_markdown_files": len(scoped_md), "entrypoint": entry_metrics, "error_count": len(active), "warning_count": len(warnings), "suppressed_count": len(sup), "resolved_from_baseline_count": len(res_bl), "codegraph": cg_stats}, "errors": active, "warnings": warnings}
    if use_r: res["suppressed_by_baseline"], res["resolved_from_baseline"] = sup, res_bl
    return res


def run_gc(root: Path, *, config_path: Path | None = None, today: _dt.date | None = None) -> dict[str, Any]:
    root, today, cfg_path, cfg = root.resolve(), (today or _dt.date.today()), (config_path or (root.resolve() / "zero-drift.toml")).resolve(), {}
    if cfg_path.is_file():
        try: cfg = load_toml(cfg_path)
        except Exception as exc: return {"schema_version": SCHEMA_VERSION, "tool_version": TOOL_VERSION, "command": "gc", "repo_root": str(root), "repo_sha": _repo_sha(root), "passed": False, "exit_code": 2, "metrics": {}, "errors": [{"code": "config_error", "path": str(cfg_path), "message": str(exc), "fingerprint": f"config_error|{cfg_path.name}"}], "warnings": []}
    sd, errs, warns, seen = int(cfg.get("backlog", {}).get("stale_days", 30)), [], [], {}
    sbl = _check_backlog(root, cfg["backlog"], today, errs, warns, seen) if isinstance(cfg.get("backlog"), dict) and cfg["backlog"] else []
    spl = _check_plans(root, cfg["plans"], errs, seen) if isinstance(cfg.get("plans"), dict) and cfg["plans"] else []
    sdocs = [x for x in run_audit(root, today=today)["metrics"]["engineering_staleness"]["oldest_sample"] if x["age_days"] > sd]
    return {"schema_version": SCHEMA_VERSION, "tool_version": TOOL_VERSION, "command": "gc", "repo_root": str(root), "repo_sha": _repo_sha(root), "passed": True, "exit_code": 0, "metrics": {"stale_threshold_days": sd, "stale_backlog_count": len(sbl), "non_active_plans_count": len(spl), "stale_engineering_docs_count": len(sdocs)}, "candidates": {"backlog": sbl, "plans": spl, "engineering_docs": sdocs}, "errors": [], "warnings": warns}


def _print_human(res: dict[str, Any], *, gc_report: bool = False) -> None:
    cmd = res["command"]
    if cmd == "audit":
        m = res["metrics"]
        print(f"AUDIT zero-drift v{TOOL_VERSION} root={res['repo_root']} sha={res['repo_sha']}")
        for n, b in m["markdown_buckets"].items(): print(f"  bucket[{n}]: files={b['files']} lines={b['lines']} bytes={b['bytes']}")
        ep = m["entrypoint"]; print(f"  entrypoint[{ep['path']}]: exists={ep['exists']} lines={ep['lines']} bytes={ep['bytes']}")
        print(f"  broken_engineering_links: {m['broken_engineering_links_count']}")
        for s in m["broken_engineering_links_sample"][:10]: print(f"    - {s['source']}: {s['href']}")
        st = m["engineering_staleness"]; print(f"  staleness: >30d={st['over_30d']} >60d={st['over_60d']}")
        if ch := m["git_churn_last_50"]: print(f"  churn(last {ch['commits_sampled']}): code={ch['code_commits']} doc_only={ch['doc_only_commits']} ({ch['doc_only_ratio']*100:.1f}%) avg_md_per_code={ch['avg_md_per_code_commit']}")
        if ht := m["head_tree"]: print(f"  head_tree: total={ht['total_bytes']}B archive={ht['archive_bytes']}B ({ht['archive_share']*100:.1f}%)")
        if (cg := m["codegraph"]).get("present"): print(f"  codegraph: files={cg['total_files']} nodes={cg['total_nodes']} hits={cg['forbidden_hits']}")
    elif cmd == "check":
        if gc_report:
            for w in res["warnings"]: print(f"WARN: {w['message']}", file=sys.stderr)
        if res["exit_code"] != 0:
            for e in res["errors"]: print(f"FAIL: {e['message']}", file=sys.stderr)
            return
        m = res["metrics"]
        if res.get("mode") == "update-baseline": print(f"OK: baseline updated ({m.get('baseline_recorded', 0)} fingerprints -> {m.get('baseline_file')})."); return
        extra = f", ratchet suppressed={m['suppressed_count']}, resolved={m['resolved_from_baseline_count']}" if res.get("mode") == "ratchet" else ""
        print(f"OK: zero-drift check passed ({m['scoped_markdown_files']} scoped docs{extra}).")
    elif cmd == "gc":
        if res["exit_code"] != 0:
            for e in res["errors"]: print(f"FAIL: {e['message']}", file=sys.stderr)
            return
        m, c = res["metrics"], res["candidates"]
        print(f"GC candidates (threshold >{m['stale_threshold_days']}d):\n  backlog_stale: {m['stale_backlog_count']}")
        for x in c["backlog"]: print(f"    - {x['id']} ({x['reviewed']}, {x['age_days']}d)")
        print(f"  non_active_plans: {m['non_active_plans_count']}")
        for x in c["plans"]: print(f"    - {x['path']} ({x['reason']})")
        print(f"  stale_engineering_docs: {m['stale_engineering_docs_count']}")
        for x in c["engineering_docs"]: print(f"    - {x['path']} ({x['age_days']}d)")


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="zero_drift", description="Config-driven documentation & AI context hygiene harness.")
    parser.add_argument("--version", action="version", version=f"%(prog)s {TOOL_VERSION}")
    sub = parser.add_subparsers(dest="command", required=True)
    for name in ("audit", "check", "gc"):
        p = sub.add_parser(name); p.add_argument("--root", type=Path, default=Path.cwd()); p.add_argument("--json", action="store_true")
        if name in ("check", "gc"): p.add_argument("--config", type=Path, default=None)
        if name == "check":
            for flg in ("--ratchet", "--update-baseline", "--gc-report"): p.add_argument(flg, action="store_true")
            p.add_argument("--baseline-file", type=Path, default=None)
    args = parser.parse_args(argv)
    res = run_audit(args.root) if args.command == "audit" else (run_check(args.root, config_path=args.config, ratchet=args.ratchet, update_baseline=args.update_baseline, baseline_path_override=args.baseline_file) if args.command == "check" else run_gc(args.root, config_path=args.config))
    print(json.dumps(res, indent=2, ensure_ascii=False)) if args.json else _print_human(res, gc_report=getattr(args, "gc_report", False))
    return res["exit_code"]


if __name__ == "__main__":
    raise SystemExit(main())
