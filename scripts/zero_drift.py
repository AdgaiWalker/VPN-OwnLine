#!/usr/bin/env python3
"""zero-drift: config-driven documentation and AI context hygiene harness (stdlib only)."""
from __future__ import annotations

import os, re, sys
from pathlib import Path

TOOL_VERSION, SCHEMA_VERSION = "0.1.0", 1
DEFAULT_SKIP_DIRS = frozenset({".git", ".hg", ".svn", "node_modules", ".venv", "venv", "__pycache__", ".pytest_cache", ".mypy_cache", ".next", ".nuxt", "dist", "build", "out", ".ops-private", ".backups-private"})
ARCHIVE_SEGMENTS = frozenset({"archive", "archives", "historical", "deprecated", "归档"})
VENDOR_SEGMENTS = frozenset({".agents", ".claude", ".cursor", ".codex", "vendor", "third_party", "skills"})
CONTENT_SEGMENTS = frozenset({"content", "contents", "public", "static", "output", "outputs", "posts", "blog", "articles"})
FENCED_BLOCK_RE, MD_LINK_RE = re.compile(r"(```.*?```|~~~.*?~~~)", re.DOTALL), re.compile(r"\[([^\]]*)\]\(([^)]+)\)")
BARE_KEY_RE, INT_RE = re.compile(r"[A-Za-z0-9_-]+"), re.compile(r"^[+-]?(?:0|[1-9](?:_?[0-9])*)$")
EXTERNAL_SCHEMES = ("http://", "https://", "mailto:", "file://", "data:", "tel:", "javascript:")
_ESC = {'"': '"', "\\": "\\", "b": "\b", "f": "\f", "n": "\n", "r": "\r", "t": "\t"}
_rtxt = lambda p: p.read_text(encoding="utf-8", errors="replace")


def _ws(t: str, p: int, nl: bool = False) -> int:
    n = len(t)
    while p < n:
        if t[p] in " \t\r" or (nl and t[p] == "\n"): p += 1
        elif t[p] == "#":
            p = t.find("\n", p); p = n if p < 0 else p
            if not nl: break
        else: break
    return p


def _pstr(t: str, p: int) -> tuple[str, int]:
    q, p, n = t[p], p + 1, len(t)
    if q == "'":
        e = t.find("'", p)
        if e < 0 or "\n" in t[p:e] or "\r" in t[p:e]: raise ValueError("Unterminated literal string")
        return t[p:e], e + 1
    out = []
    while p < n:
        ch = t[p]
        if ch == '"': return "".join(out), p + 1
        if ch in "\n\r": raise ValueError("Unterminated basic string")
        if ch == "\\":
            p += 1; e = t[p] if p < n else ""
            if e in _ESC: out.append(_ESC[e]); p += 1
            elif e in ("u", "U") and len(hx := t[p + 1 : p + 1 + (w := 4 if e == "u" else 8)]) == w:
                out.append(chr(int(hx, 16))); p += 1 + w
            else: raise ValueError(f"Unsupported escape \\{e}")
        else: out.append(ch); p += 1
    raise ValueError("Unterminated basic string at EOF")


def _pkey(t: str, p: int) -> tuple[list[str], int]:
    parts = []
    while True:
        p = _ws(t, p)
        if p >= len(t): raise ValueError("Expected TOML key")
        if t[p] in "\"'": seg, p = _pstr(t, p)
        elif m := BARE_KEY_RE.match(t, p): seg, p = m.group(0), m.end()
        else: raise ValueError(f"Invalid TOML key at {p}")
        parts.append(seg); p = _ws(t, p)
        if p < len(t) and t[p] == ".": p += 1; continue
        return parts, p


def _pval(t: str, p: int):
    n = len(t)
    if p >= n: raise ValueError("Expected TOML value")
    if t[p] in "\"'": return _pstr(t, p)
    if t[p] == "[":
        p += 1; items = []
        while (p := _ws(t, p, True)) < n:
            if t[p] == "]": return items, p + 1
            v, p = _pval(t, p); items.append(v); p = _ws(t, p, True)
            if p < n and t[p] == ",": p += 1; continue
            if p < n and t[p] == "]": return items, p + 1
            raise ValueError(f"Expected ',' or ']' at {p}")
        raise ValueError("Unterminated array")
    s = p
    while p < n and t[p] not in " \t\r\n#,]": p += 1
    tok = t[s:p]
    if tok in ("true", "false"): return tok == "true", p
    if INT_RE.match(tok): return int(tok.replace("_", "")), p
    raise ValueError(f"Unsupported TOML value {tok!r}")


def parse_toml_fallback(text: str) -> dict:
    root, n, pos = {}, len(text), 0; cur = root
    def _descend(base: dict, keys: list[str]) -> dict:
        for k in keys:
            nxt = base.setdefault(k, {})
            if not isinstance(nxt, dict): raise ValueError(f"Conflict at {k!r}")
            base = nxt
        return base
    while (pos := _ws(text, pos, True)) < n:
        if text[pos] == "[":
            parts, pos = _pkey(text, pos + 1); pos = _ws(text, pos)
            if pos >= n or text[pos] != "]": raise ValueError(f"Expected ']' at {pos}")
            pos = _ws(text, pos + 1)
            if pos < n and text[pos] != "\n": raise ValueError(f"Trailing chars at {pos}")
            cur = _descend(root, parts); continue
        kp, pos = _pkey(text, pos); pos = _ws(text, pos)
        if pos >= n or text[pos] != "=": raise ValueError(f"Expected '=' at {pos}")
        val, pos = _pval(text, _ws(text, pos + 1)); pos = _ws(text, pos)
        if pos < n and text[pos] != "\n": raise ValueError(f"Trailing chars at {pos}")
        tgt = _descend(cur, kp[:-1])
        if kp[-1] in tgt: raise ValueError(f"Duplicate key {kp[-1]!r}")
        tgt[kp[-1]] = val
    return root


def load_toml(path: Path) -> dict: return parse_toml_fallback(path.read_text(encoding="utf-8"))
_ver = lambda raw: tuple(int(m.group(1)) if (m := re.match(r"^(\d+)", p)) else 0 for p in raw.strip().split("."))


def _git(root: Path, args: list[str]) -> str | None:
    import subprocess
    try:
        p = subprocess.run(["git", "-c", "core.quotepath=false", *args], cwd=root, capture_output=True, text=True, timeout=15, check=False)
        return p.stdout if p.returncode == 0 else None
    except (OSError, subprocess.SubprocessError): return None


def _repo_sha(root: Path) -> str | None:
    gd = root / ".git"
    if gd.is_dir():
        try:
            head = (gd / "HEAD").read_text(encoding="utf-8").strip()
            if head.startswith("ref: "):
                ref = head[5:].strip()
                if (rf := gd / ref).is_file(): return rf.read_text(encoding="utf-8").strip()[:7] or None
                if (pf := gd / "packed-refs").is_file():
                    return next((ln.split(" ", 1)[0][:7] for ln in pf.read_text(encoding="utf-8").splitlines() if ln and not ln.startswith("#") and ln.endswith(" " + ref)), None)
            elif len(head) >= 7: return head[:7]
        except OSError: pass
    elif gd.is_file():
        return out.strip() if (out := _git(root, ["rev-parse", "--short", "HEAD"])) and out.strip() else None
    return None


def _glob_re(pattern: str) -> re.Pattern[str]:
    pat, i, out, n = pattern.strip().lstrip("./"), 0, ["^"], 0; n = len(pat)
    while i < n:
        if pat.startswith("**/", i): out.append("(?:.*/)?"); i += 3
        elif pat.startswith("/**", i) and i + 3 == n: out.append("(?:/.*)?"); i += 3
        elif pat.startswith("**", i): out.append(".*"); i += 2
        elif pat[i] in "*?": out.append("[^/]*" if pat[i] == "*" else "[^/]"); i += 1
        else: out.append(re.escape(pat[i])); i += 1
    return re.compile("".join(out) + "$")


def _walk_md(root: Path, subdirs: set[str] | None = None) -> list[Path]:
    found: list[Path] = []
    def _scan(d: Path) -> None:
        try: ents = sorted(os.scandir(d), key=lambda e: e.name)
        except OSError: return
        for e in ents:
            if e.is_dir(follow_symlinks=False):
                if e.name not in DEFAULT_SKIP_DIRS: _scan(Path(e.path))
            elif e.name.lower().endswith(".md"): found.append(Path(e.path))
    if subdirs is None: _scan(root); return found
    for s in sorted(subdirs):
        p = root / s
        if p.is_file(): found.append(p)
        elif p.is_dir(): _scan(p)
    return found


def _extract_links(text: str) -> list[str]:
    if "](" not in text: return []
    body = FENCED_BLOCK_RE.sub("", text) if ("```" in text or "~~~" in text) else text
    return [h[1 : h.index(">")].strip() if h.startswith("<") and ">" in h else re.sub(r"""\s+["'][^"']*["']\s*$""", "", h).strip()
            for ln in body.splitlines() if "](" in ln for m in MD_LINK_RE.finditer(ln) if ln[: m.start()].count("`") % 2 == 0 and (h := m.group(2).strip())]


def _resolve_target(md: Path, tp: str) -> Path | None:
    cands = (tp,) if "%" not in tp else (tp, __import__("urllib.parse", fromlist=["unquote"]).unquote(tp))
    for cp in cands:
        try:
            if (cand := (md.parent / cp).resolve()).exists(): return cand
        except (OSError, ValueError): pass
    return None


def _issue(code: str, path: str, msg: str, key: str, seen: dict[str, int]) -> dict[str, str]:
    base = f"{code}|{key}"; occ = seen.get(base, 0) + 1; seen[base] = occ
    return {"code": code, "path": path, "message": msg, "fingerprint": base if occ == 1 else f"{base}@{occ}"}


def _bucket(rel: str) -> str:
    parts = {p.lower() for p in Path(rel).parts[:-1]}
    return "archive" if (parts & ARCHIVE_SEGMENTS) else ("vendor_or_skills" if (parts & VENDOR_SEGMENTS) else ("content" if (parts & CONTENT_SEGMENTS) else "engineering"))


def _env(cmd: str, root: Path, passed: bool, exit_code: int, metrics: dict, errors: list, warnings: list, **extra) -> dict:
    return {"schema_version": SCHEMA_VERSION, "tool_version": TOOL_VERSION, "command": cmd, "repo_root": str(root), "repo_sha": _repo_sha(root), "passed": passed, "exit_code": exit_code, "metrics": metrics, "errors": errors, "warnings": warnings, **extra}


def _inspect_codegraph(db_path: Path, prefixes: list[str]):
    stats, hits = {"present": False, "total_files": 0, "total_nodes": 0, "forbidden_hits": {}}, []
    if not db_path.is_file(): return stats, hits, None
    import sqlite3; stats["present"] = True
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


def run_audit(root: Path, *, today=None) -> dict:
    import datetime as _dt
    root, today = root.resolve(), (today or _dt.date.today())
    now_ts = int(_dt.datetime.combine(today, _dt.time(23, 59, 59)).timestamp())
    buckets = {b: {"files": 0, "lines": 0, "bytes": 0} for b in ("engineering", "vendor_or_skills", "content", "archive")}
    eng = []
    for p in _walk_md(root):
        b, raw = _bucket(p.relative_to(root).as_posix()), p.read_bytes()
        buckets[b]["files"] += 1; buckets[b]["lines"] += len(raw.decode("utf-8", "replace").splitlines()); buckets[b]["bytes"] += len(raw)
        if b == "engineering": eng.append(p)
    ep = next((p for p in (root / "AGENTS.md", root / "CLAUDE.md") if p.is_file()), None)
    entry_info = {"path": ep.relative_to(root).as_posix(), "exists": True, "lines": len(_rtxt(ep).splitlines()), "bytes": ep.stat().st_size} if ep else {"path": "AGENTS.md", "exists": False, "lines": 0, "bytes": 0}
    broken = [{"source": p.relative_to(root).as_posix(), "href": h} for p in eng for h in _extract_links(_rtxt(p)) if h and not h.startswith("#") and not h.startswith(EXTERNAL_SCHEMES) and (tp := h.partition("#")[0]) and _resolve_target(p, tp) is None]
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
                if inc: cs += 1; cc += co > 0; mic += cmd if co > 0 else 0; dc += (co == 0 and cmd > 0)
                inc, cmd, co = (ln != "COMMIT:END"), 0, 0
            elif "\t" in ln:
                fp = ln.split("\t", 2)[-1].strip(); cmd += fp.lower().endswith(".md"); co += bool(fp) and not fp.lower().endswith(".md")
        churn = {"commits_sampled": cs, "code_commits": cc, "doc_only_commits": dc, "doc_only_ratio": round(dc / cs, 3) if cs else 0.0, "avg_md_per_code_commit": round(mic / cc, 2) if cc else 0.0}
    ht = None
    if tout := _git(root, ["ls-tree", "-r", "-l", "HEAD"]):
        tb = ab = 0
        for ln in tout.splitlines():
            if "\t" in ln and len(flds := ln.split("\t", 1)[0].split()) >= 4 and flds[3].isdigit():
                sz = int(flds[3]); tb += sz; ab += sz if _bucket(ln.split("\t", 1)[1]) == "archive" else 0
        ht = {"total_bytes": tb, "archive_bytes": ab, "archive_share": round(ab / tb, 4) if tb else 0.0}
    cg, _, _ = _inspect_codegraph(root / ".codegraph" / "codegraph.db", ["archive/"])
    return _env("audit", root, True, 0, {"markdown_buckets": buckets, "entrypoint": entry_info, "broken_engineering_links_count": len(broken), "broken_engineering_links_sample": broken[:50], "engineering_staleness": {"over_30d": sum(1 for x in stale if x["age_days"] > 30), "over_60d": sum(1 for x in stale if x["age_days"] > 60), "oldest_sample": stale[:10]}, "git_churn_last_50": churn, "head_tree": ht, "codegraph": cg}, [], [])


def _check_adr(root: Path, cfg: dict, errors: list, seen: dict):
    mode, sre = str(cfg.get("mode", "none")), re.compile(cfg.get("superseded_pattern", r"\[STATUS:\s*SUPERSEDED\b"))
    if mode == "directory":
        drel, adir = str(cfg.get("dir", "docs/adr")), root / str(cfg.get("dir", "docs/adr"))
        if not adir.is_dir():
            if not cfg.get("optional"): errors.append(_issue("adr_dir_missing", drel, f"Missing {drel}", drel, seen))
            return None, set(), None
        idx_rel, idx_txt = cfg.get("index_file"), ""
        if idx_rel:
            if not (ip := root / str(idx_rel)).is_file(): errors.append(_issue("adr_index_missing", str(idx_rel), f"Missing {idx_rel}", str(idx_rel), seen)); return None, set(), None
            idx_txt = _rtxt(ip)
        for p in sorted(adir.iterdir()):
            if not p.is_file() or p.name.startswith(".") or not p.name.lower().endswith(".md") or (idx_rel and (root / str(idx_rel)).resolve() == p.resolve()): continue
            is_sup = bool(sre.search("\n".join(_rtxt(p).splitlines()[:15])))
            if idx_rel:
                rel = p.relative_to(root).as_posix()
                if not is_sup and p.name not in idx_txt: errors.append(_issue("adr_missing_from_index", rel, f"Active ADR {rel} missing from {idx_rel}", rel, seen))
                elif is_sup and p.name in idx_txt: errors.append(_issue("adr_superseded_in_index", rel, f"Superseded ADR {rel} must not remain in {idx_rel}", rel, seen))
        return None, set(), None
    if mode != "single-file": return None, set(), None
    rel, path = str(cfg.get("path", "docs/adr.md")), root / str(cfg.get("path", "docs/adr.md"))
    are, lre, ih = re.compile(cfg.get("anchor_pattern", r'<a\s+id="(adr-\d+)"\s*>\s*</a>')), re.compile(cfg.get("index_link_pattern", r"#(adr-\d+)")), cfg.get("active_index_heading", "## Active ADR Index")
    if not path.is_file():
        if not cfg.get("optional"): errors.append(_issue("adr_missing", rel, f"Missing {rel}", rel, seen))
        return path, set(), lre
    text = _rtxt(path); grp = lambda m: m.group(1) if m.lastindex else m.group(0)
    all_a = {grp(m) for m in are.finditer(text)}
    if (pos := text.find(ih)) == -1: errors.append(_issue("adr_index_missing", rel, f"{rel} missing section header {ih!r}", rel, seen)); return path, all_a, lre
    rest = text[pos + len(ih) :]; nxt = re.search(r"\n##\s+", rest)
    idx_ids = [grp(m) for m in lre.finditer(rest[: nxt.start()] if nxt else rest)]
    if not idx_ids: errors.append(_issue("adr_index_empty", rel, f"{rel} Active Index contains no indexed ADR entries", rel, seen)); return path, all_a, lre
    headings = {grp(m): ln for ln in text.splitlines() if re.match(r"^#{2,3}\s+", ln) and (m := are.search(ln))}
    for aid in idx_ids:
        if aid not in headings: errors.append(_issue("adr_index_broken_anchor", rel, f"{rel} Active Index references missing anchor #{aid}", f"{rel}#{aid}", seen))
        elif sre.search(headings[aid]): errors.append(_issue("adr_superseded_in_index", rel, f"Superseded ADR #{aid} must not remain in Active Index", f"{rel}#{aid}", seen))
    idx_set = set(idx_ids)
    errors.extend(_issue("adr_missing_from_index", rel, f"Active/partial ADR #{aid} missing from {ih!r}", f"{rel}#{aid}", seen) for aid, h in headings.items() if not sre.search(h) and aid not in idx_set)
    return path, all_a, lre


def _check_backlog(root: Path, cfg: dict, today, errors: list, warnings: list, seen: dict) -> list:
    stale, mode = [], str(cfg.get("mode", "external"))
    if mode == "external": return stale
    rel, bp = str(cfg.get("path", "docs/backlog.md")), root / str(cfg.get("path", "docs/backlog.md"))
    if not bp.is_file():
        if not cfg.get("optional"): errors.append(_issue("backlog_missing", rel, f"Missing {rel}", rel, seen))
        return stale
    raw = bp.read_bytes()
    if isinstance(cfg.get("max_bytes"), int) and len(raw) > cfg["max_bytes"]: errors.append(_issue("backlog_max_bytes", rel, f"{rel} exceeds {cfg['max_bytes']} bytes ({len(raw)})", rel, seen))
    text, stale_days = raw.decode("utf-8", "replace"), int(cfg.get("stale_days", 30))
    if mode == "checklist":
        if cfg.get("forbid_checked", True):
            errors.extend(_issue("backlog_checked_item", rel, f"{rel}:{i} completed checklist item must be deleted from active backlog", f"{rel}|{ln.strip()}", seen) for i, ln in enumerate(text.splitlines(), 1) if re.match(r"^\s*[-*]\s+\[[xX]\]\s+(.+)$", ln))
        return stale
    if mode != "table": errors.append(_issue("backlog_invalid_mode", rel, f"Unsupported backlog mode {mode!r}", rel, seen)); return stale
    import datetime as _dt; today = today or _dt.date.today()
    id_re, pri_re = re.compile(str(cfg.get("id_pattern", r"^[A-Z]+-\d+$"))), (re.compile(str(cfg["priority_pattern"])) if cfg.get("priority_pattern") else None)
    allowed, chk_ep, seen_ids = set(cfg.get("allowed_statuses", ["OPEN", "BLOCKED", "VERIFYING"])), bool(cfg.get("check_entrypoints", True)), set()
    for i, ln in enumerate(text.splitlines(), 1):
        if not (s := ln.strip()).startswith("|"): continue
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
                warnings.append(_issue("backlog_stale", rel, f"Doc-GC notice: {bid} in {rel} not reviewed for {age} days ({rev})", f"{rel}|{bid}", seen)); stale.append({"id": bid, "path": rel, "reviewed": rev, "age_days": age})
        except ValueError: errors.append(_issue("backlog_invalid_date", rel, f"{rel}:{i} invalid Last-Reviewed date {rev!r}", f"{rel}|{bid}|date", seen))
        if chk_ep:
            ep_items = [x.strip().strip("`") for x in eps.split(",") if x.strip()]
            if not ep_items: errors.append(_issue("backlog_empty_entrypoint", rel, f"{rel}:{i} empty Entrypoint", f"{rel}|{bid}|ep", seen))
            errors.extend(_issue("backlog_missing_entrypoint", rel, f"{rel}:{i} missing entrypoint {ep!r}", f"{rel}|{bid}|{ep}", seen) for ep in ep_items if not (root / ep).exists())
    return stale


def _check_plans(root: Path, cfg: dict, errors: list, seen: dict) -> list:
    bad, drel = [], str(cfg.get("dir", "docs/plans")); pdir = root / drel
    if not pdir.is_dir(): return bad
    nre, sre, hl = re.compile(str(cfg.get("filename_pattern", r"^\d{4}-\d{2}-\d{2}-[a-z0-9-]+\.md$"))), re.compile(str(cfg.get("status_pattern", r"\bStatus:\s*(ACTIVE|PARTIAL)\b"))), int(cfg.get("header_lines", 10))
    for p in sorted(pdir.iterdir()):
        if not p.is_file() or p.name.startswith("."): continue
        rel = p.relative_to(root).as_posix()
        if not nre.match(p.name): errors.append(_issue("plan_invalid_filename", rel, f"Invalid plan filename in {drel}/: {p.name}", rel, seen)); bad.append({"path": rel, "reason": "invalid_filename"})
        if not sre.search("\n".join(_rtxt(p).splitlines()[:hl])):
            errors.append(_issue("plan_missing_active_status", rel, f"{rel} must declare 'Status: ACTIVE' or 'Status: PARTIAL' in its top {hl} lines", rel, seen)); bad.append({"path": rel, "reason": "non_active_status"})
    return bad


def run_check(root: Path, *, config_path: Path | None = None, ratchet: bool = False, update_baseline: bool = False, baseline_path_override: Path | None = None, today=None) -> dict:
    root, cfg_path = root.resolve(), (config_path or (root.resolve() / "zero-drift.toml")).resolve()
    _cfg_err = lambda msg: _env("check", root, False, 2, {}, [{"code": "config_error", "path": str(cfg_path), "message": msg, "fingerprint": f"config_error|{cfg_path.name}"}], [])
    if not cfg_path.is_file(): return _cfg_err(f"Config file not found: {cfg_path}")
    try: cfg = load_toml(cfg_path)
    except Exception as exc: return _cfg_err(f"Invalid TOML config {cfg_path}: {exc}")
    if isinstance(mv := cfg.get("meta", {}).get("min_tool_version"), str) and _ver(TOOL_VERSION) < _ver(mv): return _cfg_err(f"zero_drift {TOOL_VERSION} is older than required min_tool_version {mv}")
    errs, warns, seen, scope, entry_m = [], [], {}, cfg.get("scope", {}), {}
    for rel in scope.get("forbid_paths", []):
        if (root / (r := str(rel).strip())).exists(): errs.append(_issue("forbid_path", r, f"Forbidden path must not exist in HEAD: {r}", r, seen))
    if isinstance(ecfg := cfg.get("entrypoint"), dict) and ecfg:
        erel, ep = str(ecfg.get("path", "AGENTS.md")), root / str(ecfg.get("path", "AGENTS.md"))
        if not ep.is_file(): errs.append(_issue("entrypoint_missing", erel, f"Missing {erel}", erel, seen)); entry_m = {"path": erel, "exists": False, "lines": 0, "bytes": 0}
        else:
            raw = ep.read_bytes(); lc, bc = len(raw.decode("utf-8", "replace").splitlines()), len(raw); entry_m = {"path": erel, "exists": True, "lines": lc, "bytes": bc}
            if isinstance(ecfg.get("max_lines"), int) and lc > ecfg["max_lines"]: errs.append(_issue("entrypoint_max_lines", erel, f"{erel} exceeds {ecfg['max_lines']} lines ({lc})", erel, seen))
            if isinstance(ecfg.get("max_bytes"), int) and bc > ecfg["max_bytes"]: errs.append(_issue("entrypoint_max_bytes", erel, f"{erel} exceeds {ecfg['max_bytes']} bytes ({bc})", erel, seen))
    compat = cfg.get("compat", {}); copt = bool(compat.get("optional", False))
    for rf in compat.get("required_files", []):
        if not (root / str(rf)).is_file() and not copt: errs.append(_issue("compat_file_missing", str(rf), f"Missing compat file {rf}", str(rf), seen))
    for ra in compat.get("required_anchors", []):
        spec = str(ra); fp, _, aid = spec.partition("#"); fpath = root / fp
        if not fpath.is_file():
            if not copt: errs.append(_issue("compat_anchor_file_missing", fp, f"Missing compat anchor file {fp}", spec, seen))
            continue
        if f'id="{aid}"' not in (ft := _rtxt(fpath)) and f"id='{aid}'" not in ft: errs.append(_issue("compat_anchor_missing", fp, f"{fp} missing compat anchor id={aid!r}", spec, seen))
    adr_file, adr_anchors, adr_lre = _check_adr(root, cfg.get("adr", {}), errs, seen)
    inc_globs = [str(g) for g in scope.get("include_globs", ["AGENTS.md", "README.md", "docs/**/*.md"])]
    roots = {g.strip().lstrip("./").split("/", 1)[0] for g in inc_globs}
    subdirs = None if any(not r or any(c in r for c in "*?[") for r in roots) else roots
    inc_res, exc_res = [_glob_re(g) for g in inc_globs], [_glob_re(str(g)) for g in scope.get("exclude_globs", [])]
    scoped_md = sorted(p for p in _walk_md(root, subdirs) if any(r.match(p.relative_to(root).as_posix()) for r in inc_res) and not any(r.match(p.relative_to(root).as_posix()) for r in exc_res))
    adr_res = adr_file.resolve() if adr_file else None
    for md in scoped_md:
        rsrc = md.relative_to(root).as_posix()
        for h in _extract_links(_rtxt(md)):
            if not h or h.startswith(EXTERNAL_SCHEMES): continue
            if h.startswith("#"):
                if adr_res and md.resolve() == adr_res and adr_lre and (m := adr_lre.fullmatch(h)) and (m.group(1) if m.lastindex else m.group(0)) not in adr_anchors:
                    errs.append(_issue("broken_adr_anchor", rsrc, f"Broken ADR anchor in {rsrc}: {h}", f"{rsrc}|{h}", seen))
                continue
            tp, _, frag = h.partition("#")
            if not tp: continue
            if (res_p := _resolve_target(md, tp)) is None:
                (warns if copt else errs).append(_issue("broken_relative_link", rsrc, f"Broken relative link in {rsrc}: {h}", f"{rsrc}|{h}", seen)); continue
            if frag and adr_res and res_p == adr_res and adr_lre and (m := adr_lre.fullmatch("#" + frag)) and (m.group(1) if m.lastindex else m.group(0)) not in adr_anchors:
                errs.append(_issue("broken_adr_fragment", rsrc, f"Broken ADR fragment in {rsrc}: {h}", f"{rsrc}|{h}", seen))
    if isinstance(cfg.get("backlog"), dict) and cfg["backlog"]: _check_backlog(root, cfg["backlog"], today, errs, warns, seen)
    if isinstance(cfg.get("plans"), dict) and cfg["plans"]: _check_plans(root, cfg["plans"], errs, seen)
    cg_cfg = cfg.get("codegraph", {}); cg_en, cg_rel, cg_stats = cg_cfg.get("enabled", "auto"), str(cg_cfg.get("db_path", ".codegraph/codegraph.db")), {"present": False}
    if cg_en is not False and str(cg_en).lower() != "false":
        if not (dbp := root / cg_rel).is_file():
            if cg_en is True or str(cg_en).lower() == "true": errs.append(_issue("codegraph_missing", cg_rel, f"Missing CodeGraph database {cg_rel}", cg_rel, seen))
        else:
            cg_stats, cg_hits, cg_w = _inspect_codegraph(dbp, [str(p) for p in cg_cfg.get("forbid_prefixes", ["archive/"])])
            if cg_w: warns.append(_issue("codegraph_inspect_warn", cg_rel, cg_w, cg_rel, seen))
            errs.extend(_issue("codegraph_polluted", cg_rel, f"{cg_rel} table {t} contains {cnt} stale {nm} rows; run 'codegraph index'", f"{t}|{nm}", seen) for t, nm, cnt in cg_hits)
    rcfg = cfg.get("ratchet", {}); bl_rel = str(baseline_path_override or rcfg.get("baseline_file", ".zero-drift-baseline.json"))
    bl_p, use_r = (Path(bl_rel) if Path(bl_rel).is_absolute() else (root / bl_rel)), (ratchet or bool(rcfg.get("enabled", False)))
    if update_baseline:
        import datetime as _dt, json
        fps = sorted({e["fingerprint"] for e in errs})
        bl_p.write_text(json.dumps({"schema_version": SCHEMA_VERSION, "tool_version": TOOL_VERSION, "updated_at": _dt.datetime.now(_dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"), "fingerprints": fps}, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
        return _env("check", root, True, 0, {"scoped_markdown_files": len(scoped_md), "entrypoint": entry_m, "baseline_file": str(bl_p), "baseline_recorded": len(fps)}, [], warns, mode="update-baseline")
    sup, res_bl, active, mlbl = [], [], errs, "strict"
    if use_r:
        import json; mlbl = "ratchet"
        if not bl_p.is_file(): return _cfg_err(f"Ratchet enabled but baseline file missing: {bl_p}")
        try: bl_fps = set(json.loads(bl_p.read_text(encoding="utf-8")).get("fingerprints", []))
        except (OSError, ValueError, TypeError) as exc: return _cfg_err(f"Invalid baseline file {bl_p}: {exc}")
        sup, active, res_bl = [e for e in errs if e["fingerprint"] in bl_fps], [e for e in errs if e["fingerprint"] not in bl_fps], sorted(bl_fps - {e["fingerprint"] for e in errs})
    passed = not active
    return _env("check", root, passed, 0 if passed else 1, {"scoped_markdown_files": len(scoped_md), "entrypoint": entry_m, "error_count": len(active), "warning_count": len(warns), "suppressed_count": len(sup), "resolved_from_baseline_count": len(res_bl), "codegraph": cg_stats}, active, warns, mode=mlbl, **({"suppressed_by_baseline": sup, "resolved_from_baseline": res_bl} if use_r else {}))


def run_gc(root: Path, *, config_path: Path | None = None, today=None) -> dict:
    import datetime as _dt
    root, today, cfg_path, cfg = root.resolve(), (today or _dt.date.today()), (config_path or (root.resolve() / "zero-drift.toml")).resolve(), {}
    if cfg_path.is_file():
        try: cfg = load_toml(cfg_path)
        except Exception as exc: return _env("gc", root, False, 2, {}, [{"code": "config_error", "path": str(cfg_path), "message": str(exc), "fingerprint": f"config_error|{cfg_path.name}"}], [])
    sd, errs, warns, seen = int(cfg.get("backlog", {}).get("stale_days", 30)), [], [], {}
    sbl = _check_backlog(root, cfg["backlog"], today, errs, warns, seen) if isinstance(cfg.get("backlog"), dict) and cfg["backlog"] else []
    spl = _check_plans(root, cfg["plans"], errs, seen) if isinstance(cfg.get("plans"), dict) and cfg["plans"] else []
    sdocs = [x for x in run_audit(root, today=today)["metrics"]["engineering_staleness"]["oldest_sample"] if x["age_days"] > sd]
    return _env("gc", root, True, 0, {"stale_threshold_days": sd, "stale_backlog_count": len(sbl), "non_active_plans_count": len(spl), "stale_engineering_docs_count": len(sdocs)}, [], warns, candidates={"backlog": sbl, "plans": spl, "engineering_docs": sdocs})


def _print_human(res: dict, *, gc_report: bool = False) -> None:
    cmd, m = res["command"], res["metrics"]
    if cmd == "audit":
        ep, st = m["entrypoint"], m["engineering_staleness"]
        print(f"AUDIT zero-drift v{TOOL_VERSION} root={res['repo_root']} sha={res['repo_sha']}")
        for n, b in m["markdown_buckets"].items(): print(f"  bucket[{n}]: files={b['files']} lines={b['lines']} bytes={b['bytes']}")
        print(f"  entrypoint[{ep['path']}]: exists={ep['exists']} lines={ep['lines']} bytes={ep['bytes']}\n  broken_engineering_links: {m['broken_engineering_links_count']}")
        for s in m["broken_engineering_links_sample"][:10]: print(f"    - {s['source']}: {s['href']}")
        print(f"  staleness: >30d={st['over_30d']} >60d={st['over_60d']}")
        if ch := m["git_churn_last_50"]: print(f"  churn(last {ch['commits_sampled']}): code={ch['code_commits']} doc_only={ch['doc_only_commits']} ({ch['doc_only_ratio']*100:.1f}%) avg_md_per_code={ch['avg_md_per_code_commit']}")
        if ht := m["head_tree"]: print(f"  head_tree: total={ht['total_bytes']}B archive={ht['archive_bytes']}B ({ht['archive_share']*100:.1f}%)")
        if (cg := m["codegraph"]).get("present"): print(f"  codegraph: files={cg['total_files']} nodes={cg['total_nodes']} hits={cg['forbidden_hits']}")
    elif cmd == "check":
        if gc_report:
            for w in res["warnings"]: print(f"WARN: {w['message']}", file=sys.stderr)
        if res["exit_code"] != 0:
            for e in res["errors"]: print(f"FAIL: {e['message']}", file=sys.stderr)
            return
        if res.get("mode") == "update-baseline": print(f"OK: baseline updated ({m.get('baseline_recorded', 0)} fingerprints -> {m.get('baseline_file')})."); return
        extra = f", ratchet suppressed={m['suppressed_count']}, resolved={m['resolved_from_baseline_count']}" if res.get("mode") == "ratchet" else ""
        print(f"OK: zero-drift check passed ({m['scoped_markdown_files']} scoped docs{extra}).")
    elif cmd == "gc":
        if res["exit_code"] != 0:
            for e in res["errors"]: print(f"FAIL: {e['message']}", file=sys.stderr)
            return
        c = res["candidates"]
        print(f"GC candidates (threshold >{m['stale_threshold_days']}d):\n  backlog_stale: {m['stale_backlog_count']}")
        for x in c["backlog"]: print(f"    - {x['id']} ({x['reviewed']}, {x['age_days']}d)")
        print(f"  non_active_plans: {m['non_active_plans_count']}")
        for x in c["plans"]: print(f"    - {x['path']} ({x['reason']})")
        print(f"  stale_engineering_docs: {m['stale_engineering_docs_count']}")
        for x in c["engineering_docs"]: print(f"    - {x['path']} ({x['age_days']}d)")


def main(argv: list[str] | None = None) -> int:
    raw = sys.argv[1:] if argv is None else argv
    if raw == ["check"]:
        res = run_check(Path.cwd()); _print_human(res); return res["exit_code"]
    import argparse
    parser = argparse.ArgumentParser(prog="zero_drift", description="Config-driven documentation & AI context hygiene harness.")
    parser.add_argument("--version", action="version", version=f"%(prog)s {TOOL_VERSION}")
    sub = parser.add_subparsers(dest="command", required=True)
    for name in ("audit", "check", "gc"):
        p = sub.add_parser(name); p.add_argument("--root", type=Path, default=Path.cwd()); p.add_argument("--json", action="store_true")
        if name in ("check", "gc"): p.add_argument("--config", type=Path, default=None)
        if name == "check":
            for flg in ("--ratchet", "--update-baseline", "--gc-report"): p.add_argument(flg, action="store_true")
            p.add_argument("--baseline-file", type=Path, default=None)
    args = parser.parse_args(raw)
    res = run_audit(args.root) if args.command == "audit" else (run_check(args.root, config_path=args.config, ratchet=args.ratchet, update_baseline=args.update_baseline, baseline_path_override=args.baseline_file) if args.command == "check" else run_gc(args.root, config_path=args.config))
    if args.json: import json; print(json.dumps(res, indent=2, ensure_ascii=False))
    else: _print_human(res, gc_report=getattr(args, "gc_report", False))
    return res["exit_code"]


if __name__ == "__main__":
    raise SystemExit(main())
