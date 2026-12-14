#!/usr/bin/env python3
"""Official release transport and transactional runtime replacement."""
import ast, ctypes, errno, fcntl, grp, hashlib, hmac, importlib.util, json, os, platform, pwd, re, shutil, signal, stat, subprocess, sys, tarfile, tempfile, time, urllib.error, urllib.parse, urllib.request
from pathlib import Path, PurePosixPath
from runtime_manifest import stage_runtime

REPOSITORY, MAX_ARCHIVE, MAX_EXPANDED = "AdgaiWalker/VPN-OwnLine", 100 * 1024 * 1024, 300 * 1024 * 1024
OFFICIAL_HOSTS = {
    "github.com",
    "codeload.github.com",
    "objects.githubusercontent.com",
    "release-assets.githubusercontent.com",
}

def official_url(target, branch="main"):
    ref = branch if target in (None, "", "latest") else target
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._/-]{0,127}", ref) or any(p in ("", ".", "..") for p in ref.split("/")):
        raise ValueError("invalid release reference")
    kind = "heads" if target in (None, "", "latest") else "tags"
    return f"https://codeload.github.com/{REPOSITORY}/tar.gz/refs/{kind}/{urllib.parse.quote(ref, safe='')}"

def _official_https(url):
    p = urllib.parse.urlsplit(url)
    return p.scheme == "https" and p.hostname in OFFICIAL_HOSTS and p.port in (None, 443) and not p.username and not p.password

class _OfficialRedirects(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, resp, code, msg, hdrs, new_url):
        if not _official_https(new_url): raise ValueError("release redirected outside official HTTPS hosts")
        return super().redirect_request(req, resp, code, msg, hdrs, new_url)

def download_official(target, destination, branch=None, opener=None):
    opener = opener or urllib.request.build_opener(_OfficialRedirects()).open
    req = urllib.request.Request(official_url(target, os.environ.get("LADDER_BRANCH", "main") if branch is None else branch), headers={"User-Agent": "OwnLine-Updater"})
    digest, size = hashlib.sha256(), 0
    try:
        with opener(req, timeout=120) as resp:
            if not _official_https(resp.geturl()): raise ValueError("release redirected outside official HTTPS hosts")
            with open(destination, "wb") as out:
                while (chunk := resp.read(65536)):
                    size += len(chunk)
                    if size > MAX_ARCHIVE: raise ValueError("release archive is too large")
                    digest.update(chunk); out.write(chunk)
                out.flush(); os.fsync(out.fileno())
        if not size: raise ValueError("empty release archive")
    except BaseException:
        Path(destination).unlink(missing_ok=True); raise
    return digest.hexdigest()


def download_verified_asset(url, destination, *, expected_digest, alg="sha256", max_bytes=MAX_ARCHIVE, opener=None):
    alg_norm = str(alg or "").strip().lower()
    expected_len = {"sha256": 64, "sha512": 128}.get(alg_norm)
    if expected_len is None:
        raise ValueError(f"unsupported hash algorithm: {alg}")
    digest_norm = str(expected_digest or "").strip().lower()
    if not re.fullmatch(rf"[0-9a-f]{{{expected_len}}}", digest_norm):
        raise ValueError(f"missing or invalid {alg_norm} digest")
    if not _official_https(url):
        raise ValueError("asset URL is outside official HTTPS hosts")
    opener = opener or urllib.request.build_opener(_OfficialRedirects()).open
    dest = Path(destination)
    dest.parent.mkdir(parents=True, exist_ok=True)
    req = urllib.request.Request(url, headers={"User-Agent": "OwnLine-Updater"})
    fd, tmp = tempfile.mkstemp(prefix=".ownline-asset-", dir=dest.parent)
    hasher, size = hashlib.new(alg_norm), 0
    try:
        with os.fdopen(fd, "wb") as out:
            with opener(req, timeout=180) as resp:
                if not _official_https(resp.geturl()):
                    raise ValueError("release redirected outside official HTTPS hosts")
                while (chunk := resp.read(65536)):
                    size += len(chunk)
                    if size > max_bytes:
                        raise ValueError("asset archive is too large")
                    hasher.update(chunk)
                    out.write(chunk)
            out.flush()
            os.fsync(out.fileno())
        if not size:
            raise ValueError("empty asset download")
        actual = hasher.hexdigest().lower()
        if not hmac.compare_digest(actual, digest_norm):
            raise ValueError(f"asset {alg_norm} mismatch: expected {digest_norm[:12]}, got {actual[:12]}")
        os.replace(tmp, dest)
        _fsync_directory(dest.parent)
        return actual
    except BaseException:
        Path(tmp).unlink(missing_ok=True)
        raise


def parse_sha256sums(text):
    out = {}
    for line in str(text or "").splitlines():
        m = re.match(r"^\s*([0-9a-fA-F]{64})\s+\*?(\S+)\s*$", line)
        if m:
            name = m.group(2).lstrip("./")
            out[name] = m.group(1).lower()
    return out


def detect_go_arch(machine=None):
    raw = str(machine or platform.machine() or "").strip().lower()
    mapping = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}
    if raw not in mapping:
        raise ValueError(f"unsupported architecture: {raw or 'unknown'}")
    return mapping[raw]


def _fetch_official_text(url, *, max_bytes=262144, opener=None):
    if not _official_https(url):
        raise ValueError("checksum URL is outside official HTTPS hosts")
    opener = opener or urllib.request.build_opener(_OfficialRedirects()).open
    req = urllib.request.Request(url, headers={"User-Agent": "OwnLine-Updater"})
    with opener(req, timeout=30) as resp:
        if not _official_https(resp.geturl()):
            raise ValueError("checksum redirected outside official HTTPS hosts")
        raw = resp.read(max_bytes + 1)
        if len(raw) > max_bytes:
            raise ValueError("SHA256SUMS.txt exceeds size limit")
        return raw.decode("utf-8", errors="replace")


def stage_optional_ownlined(version, candidate, *, arch=None, fetch_sums=None, fetch_asset=None, runner=None):
    go_arch = detect_go_arch(arch)
    asset_name = f"ownlined-linux-{go_arch}"
    sums_url = f"https://github.com/{REPOSITORY}/releases/download/{version}/SHA256SUMS.txt"
    try:
        sums_text = fetch_sums(sums_url) if fetch_sums else _fetch_official_text(sums_url)
    except urllib.error.HTTPError as exc:
        if exc.code == 404:
            return {"staged": False, "reason": "no_sha256sums"}
        raise
    sums = parse_sha256sums(sums_text)
    expected_sha = sums.get(asset_name)
    if not expected_sha:
        return {"staged": False, "reason": "no_binary_asset"}
    asset_url = f"https://github.com/{REPOSITORY}/releases/download/{version}/{asset_name}"
    dst = Path(candidate) / "ownlined"
    if dst.is_symlink():
        dst.unlink()
    try:
        if fetch_asset:
            fetch_asset(asset_url, dst, expected_sha)
        else:
            download_verified_asset(asset_url, dst, expected_digest=expected_sha, alg="sha256")
        os.chmod(dst, 0o755)
        proc = (runner or subprocess.run)([str(dst), "--self-check"], check=False, capture_output=True, text=True, timeout=15)
        if proc.returncode != 0:
            raise RuntimeError("ownlined --self-check failed: " + (proc.stderr or proc.stdout or "")[:200])
        info = json.loads((proc.stdout or "").strip() or "{}")
        if info.get("ok") is not True or info.get("version") != version:
            raise RuntimeError(f"ownlined --self-check version mismatch: expected {version}, got {info.get('version')!r}")
    except BaseException:
        dst.unlink(missing_ok=True)
        raise
    return {"staged": True, "asset": asset_name, "sha256": expected_sha}

def extract_archive(archive, destination):
    destination = Path(destination); destination.mkdir()
    with tarfile.open(archive, "r:gz") as bundle:
        members, total, roots, names = [], 0, set(), set()
        for m in bundle.getmembers():
            rel = PurePosixPath(m.name)
            if rel.is_absolute() or ".." in rel.parts or not rel.parts or not (m.isdir() or m.isfile()) or m.name in names:
                raise ValueError("unsafe release archive member")
            names.add(m.name); roots.add(rel.parts[0]); total += m.size
            if total > MAX_EXPANDED or len(names) > 20000: raise ValueError("release expands beyond limits")
            members.append((m, rel))
        if len(roots) != 1: raise ValueError("release must contain one source tree")
        for m, rel in members:
            target = destination.joinpath(*rel.parts)
            if m.isdir(): target.mkdir(parents=True, exist_ok=True)
            else:
                target.parent.mkdir(parents=True, exist_ok=True)
                with bundle.extractfile(m) as src, open(target, "wb") as out: shutil.copyfileobj(src, out)
    return destination / roots.pop()

def runtime_version(directory):
    for item in ast.parse((Path(directory) / "nodekit/system_updater.py").read_bytes()).body:
        if not isinstance(item, ast.Assign): continue
        if any(isinstance(n, ast.Name) and n.id == "CURRENT_VERSION" for n in item.targets) and isinstance(item.value, ast.Constant) and isinstance(item.value.value, str):
            return item.value.value
        if isinstance(item.value, (ast.Tuple, ast.List)):
            for tgt in item.targets:
                if isinstance(tgt, (ast.Tuple, ast.List)) and len(tgt.elts) == len(item.value.elts):
                    for name, val in zip(tgt.elts, item.value.elts):
                        if isinstance(name, ast.Name) and name.id == "CURRENT_VERSION" and isinstance(val, ast.Constant) and isinstance(val.value, str):
                            return val.value
    raise ValueError("release has no declared runtime version")

def _stamp(directory):
    try: s = json.loads((Path(directory) / ".release.json").read_text()); return s if isinstance(s, dict) else {}
    except (OSError, ValueError): return {}

def probe_runtime(expected, attempts=5):
    for _ in range(attempts):
        for port in (8099, 8000):
            try:
                with urllib.request.urlopen(f"http://127.0.0.1:{port}/api/system/version", timeout=3) as resp: info = json.loads(resp.read(16384))
                if info.get("ok") is True and info.get("version") == expected["version"] and (not expected.get("release_id") or info.get("release_id") == expected["release_id"]): return True
            except (OSError, ValueError): pass
        time.sleep(1)
    return False

def restart_admin():
    authorize_restart(); subprocess.run(["systemctl", "restart", "admin.service"], check=True, capture_output=True, timeout=30)

def _load_module(mod_name, candidates, err_cls, err_msg):
    src = next((p for p in candidates if p.is_file()), None)
    if src is None: raise err_cls(err_msg)
    spec = importlib.util.spec_from_file_location(mod_name, src)
    mod = importlib.util.module_from_spec(spec); spec.loader.exec_module(mod); return mod

def _provenance_module():
    d = Path(__file__).resolve().parent
    return _load_module("ownline_upgrade_provenance", (d / "upgrade_provenance.py", d.parent / "nodekit/provenance.py", d.parent / "server/nodekit/provenance.py"), PermissionError, "missing trusted ownership verifier")

def _reset_module(source_dir=None):
    d = Path(__file__).resolve().parent
    cands = ([Path(source_dir) / r for r in ("reset_admin_password.py", "server/reset_admin_password.py")] if source_dir else []) + [d / "reset_admin_password.py", d.parent / "reset_admin_password.py", d.parent / "server/reset_admin_password.py"]
    return _load_module("ownline_upgrade_reset_admin", cands, FileNotFoundError, "missing reset_admin_password.py helper")

def _fsync_directory(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
    try: os.fsync(fd)
    finally: os.close(fd)

def _chown_quiet(path, uid, gid):
    if uid >= 0 or gid >= 0:
        try: os.chown(path, uid, gid)
        except PermissionError: pass

def _atomic_file_write(path, data_bytes, mode, uid=-1, gid=-1, prefix=".ownline-cfg-"):
    path = Path(path); fd, tmp = tempfile.mkstemp(prefix=prefix, dir=path.parent)
    try:
        with os.fdopen(fd, "wb") as out: out.write(data_bytes); out.flush(); os.fsync(out.fileno())
        os.chmod(tmp, mode); _chown_quiet(tmp, uid, gid); os.replace(tmp, path); _fsync_directory(path.parent)
    finally: Path(tmp).unlink(missing_ok=True)

def _lookup_ugid(u, g):
    try: uid = pwd.getpwnam(u).pw_uid
    except KeyError: uid = -1
    try: gid = grp.getgrnam(g).gr_gid
    except KeyError: gid = -1
    return uid, gid

def _ensure_sys_account(runner, name, home, extra=()):
    uid, gid = _lookup_ugid(name, name)
    if gid < 0: runner(["groupadd", "--system", name], check=True, capture_output=True, timeout=15)
    if uid < 0: runner(["useradd", "--system", "--gid", name, "--home-dir", str(home), *extra, "--shell", "/usr/sbin/nologin", name], check=True, capture_output=True, timeout=15)
    return _lookup_ugid(name, name)

def _ensure_service_accounts(runner, *, need_singbox, need_caddy, singbox_dir, singbox_log, caddy_lib_dir):
    if need_singbox:
        sb_uid, sb_gid = _ensure_sys_account(runner, "sing-box", "/nonexistent", ("--no-create-home",))
        lp = Path(singbox_log); lp.parent.mkdir(parents=True, exist_ok=True); lp.touch(exist_ok=True)
        if sb_uid >= 0 and sb_gid >= 0: _chown_quiet(lp, sb_uid, sb_gid)
        os.chmod(lp, 0o640)
        sb_dir = Path(singbox_dir)
        if sb_dir.is_dir():
            if sb_gid >= 0: _chown_quiet(sb_dir, 0, sb_gid)
            os.chmod(sb_dir, 0o750)
            for rel, mode in (("config.json", 0o640), ("hy2.key", 0o640), ("hy2.crt", 0o644)):
                t = sb_dir / rel
                if t.is_file():
                    if sb_gid >= 0: _chown_quiet(t, 0, sb_gid)
                    os.chmod(t, mode)
    if need_caddy:
        cd_uid, cd_gid = _ensure_sys_account(runner, "caddy", caddy_lib_dir)
        for rel in ("", ".local", ".local/share", ".local/share/caddy", ".config", ".config/caddy"):
            dp = Path(caddy_lib_dir) / rel if rel else Path(caddy_lib_dir); dp.mkdir(parents=True, exist_ok=True)
            if cd_uid >= 0 and cd_gid >= 0: _chown_quiet(dp, cd_uid, cd_gid)
            os.chmod(dp, 0o700)

LEGACY_TIMER_UNITS = (
    "probe.timer", "probe.service",
    "usage-refresh.timer", "usage-refresh.service",
    "ipcheck.timer", "ipcheck.service",
    "backup-remote.timer", "backup-remote.service",
)


def _apply_systemd_sync(runner, units_set, caddy_changed, quota_paused, *, check, retired_timers=()):
    if units_set or retired_timers: runner(["systemctl", "daemon-reload"], check=check, capture_output=True, timeout=30)
    if "caddy.service" in units_set: runner(["systemctl", "restart", "caddy"], check=check, capture_output=True, timeout=30)
    elif caddy_changed: runner(["systemctl", "reload", "caddy"], check=check, capture_output=True, timeout=30)
    if "sing-box.service" in units_set:
        runner(["systemctl", "stop" if quota_paused else "restart", "sing-box"], check=(False if quota_paused else check), capture_output=True, timeout=30)

def sync_host_config(source_dir="/opt/web", *, unit_dir="/etc/systemd/system", caddyfile="/etc/caddy/Caddyfile", singbox_dir="/opt/sing-box", singbox_log="/var/log/sing-box.log",
                     quota_pause_flag="/var/lib/ownline/quota-paused", caddy_lib_dir="/var/lib/caddy", runner=None, caddy_bin=None, singbox_bin="/opt/sing-box/sing-box", ensure_accounts=True, reset_module=None):
    runner, source, units_path, caddy_path = runner or subprocess.run, Path(source_dir), Path(unit_dir), Path(caddyfile)
    effective_caddy = caddy_bin or shutil.which("caddy") or "/usr/local/bin/caddy"
    desired_units, changed_units = {}, {}
    for name in ("admin.service", "caddy.service", "sing-box.service"):
        tpl = source / "deploy" / "systemd" / name
        if not tpl.is_file(): continue
        raw = tpl.read_text(encoding="utf-8")
        if name == "caddy.service" and effective_caddy != "/usr/local/bin/caddy": raw = raw.replace("/usr/local/bin/caddy", effective_caddy)
        desired_units[name] = raw.encode("utf-8")
        dst = units_path / name
        if (dst.read_bytes() if dst.is_file() else None) != desired_units[name]: changed_units[name] = desired_units[name]
    retire_units = [u for u in LEGACY_TIMER_UNITS if (source / "ownlined").is_file() and (units_path / u).is_file()]
    caddyfile_changed, caddyfile_skipped_custom, desired_caddy_bytes = False, False, None
    if caddy_path.is_file() and not caddy_path.is_symlink():
        raw_caddy = caddy_path.read_text(encoding="utf-8")
        try: cand = (reset_module or _reset_module(source)).render_canonical_caddyfile(raw_caddy).encode("utf-8")
        except ValueError: caddyfile_skipped_custom = True
        else:
            if cand != raw_caddy.encode("utf-8"): caddyfile_changed, desired_caddy_bytes = True, cand
    quota_paused = Path(quota_pause_flag).exists()
    if not changed_units and not caddyfile_changed and not retire_units:
        return {"changed": False, "units_updated": [], "timers_retired": [], "caddyfile_updated": False, "caddyfile_skipped_custom": caddyfile_skipped_custom, "quota_paused": quota_paused, "rollback": lambda: False}
    if ensure_accounts:
        _ensure_service_accounts(runner, need_singbox="sing-box.service" in desired_units, need_caddy="caddy.service" in desired_units or caddyfile_changed, singbox_dir=singbox_dir, singbox_log=singbox_log, caddy_lib_dir=caddy_lib_dir)
    if caddyfile_changed and desired_caddy_bytes is not None:
        fd, staged = tempfile.mkstemp(prefix=".ownline-Caddyfile-", dir=caddy_path.parent)
        try:
            with os.fdopen(fd, "wb") as h: h.write(desired_caddy_bytes); h.flush()
            val = runner([effective_caddy, "validate", "--config", staged, "--adapter", "caddyfile"], check=False, capture_output=True, text=True, timeout=30)
            if val.returncode != 0: raise RuntimeError("Caddyfile upgrade failed validation: " + (val.stderr or val.stdout or "")[:200])
        finally: Path(staged).unlink(missing_ok=True)
    sb_cfg = Path(singbox_dir) / "config.json"
    if "sing-box.service" in changed_units and Path(singbox_bin).is_file() and sb_cfg.is_file():
        chk = runner([singbox_bin, "check", "-c", str(sb_cfg)], check=False, capture_output=True, text=True, timeout=30)
        if chk.returncode != 0: raise RuntimeError("sing-box config incompatible with upgraded unit: " + (chk.stderr or chk.stdout or "")[:200])
    _snap = lambda p: (p.read_bytes(), stat.S_IMODE(p.stat().st_mode), p.stat().st_uid, p.stat().st_gid)
    unit_backups = {n: (_snap(units_path / n) if (units_path / n).is_file() else None) for n in changed_units}
    retired_backups = {u: _snap(units_path / u) for u in retire_units}
    caddy_backup = _snap(caddy_path) if caddyfile_changed else None
    def rollback():
        if not unit_backups and not retired_backups and caddy_backup is None: return False
        for n, snap in unit_backups.items():
            if snap is None: (units_path / n).unlink(missing_ok=True)
            else: _atomic_file_write(units_path / n, *snap)
        for u, snap in retired_backups.items():
            _atomic_file_write(units_path / u, *snap)
        if caddy_backup is not None: _atomic_file_write(caddy_path, *caddy_backup)
        _apply_systemd_sync(runner, unit_backups, caddy_backup is not None, Path(quota_pause_flag).exists(), check=False, retired_timers=tuple(retired_backups))
        for u in retired_backups:
            if u.endswith(".timer"):
                runner(["systemctl", "enable", "--now", u], check=False, capture_output=True, timeout=30)
        return True
    try:
        units_path.mkdir(parents=True, exist_ok=True)
        for n, data in changed_units.items(): _atomic_file_write(units_path / n, data, 0o644)
        for u in retire_units:
            if u.endswith(".timer"):
                runner(["systemctl", "disable", "--now", u], check=False, capture_output=True, timeout=30)
            (units_path / u).unlink(missing_ok=True)
        if caddyfile_changed and desired_caddy_bytes is not None:
            _, cd_gid = _lookup_ugid("caddy", "caddy")
            if cd_gid >= 0: _atomic_file_write(caddy_path, desired_caddy_bytes, 0o640, 0, cd_gid)
            else: _atomic_file_write(caddy_path, desired_caddy_bytes, 0o644)
        _apply_systemd_sync(runner, changed_units, caddyfile_changed, quota_paused, check=True, retired_timers=tuple(retire_units))
    except BaseException:
        try: rollback()
        except BaseException: pass
        raise
    return {"changed": True, "units_updated": sorted(changed_units), "timers_retired": sorted(retire_units), "caddyfile_updated": caddyfile_changed, "caddyfile_skipped_custom": caddyfile_skipped_custom, "quota_paused": quota_paused, "rollback": rollback}

def authorize_restart(data_dir=None, cfg_path="/opt/sing-box/config.json", manifest_path=None, provenance_module=None):
    prov, directory = provenance_module or _provenance_module(), Path(data_dir or os.environ.get("LADDER_DATA", "/opt/web-data"))
    try:
        secret, manifest = prov.load_master_secret(directory), json.loads(Path(manifest_path or prov.PROVENANCE_PATH_LINUX).read_bytes())
        identities = {prov.node_identity(n) for n in json.loads((directory / "nodes.json").read_bytes()) if n.get("local") is True}
        content = Path(cfg_path).read_bytes(); valid, _ = prov.verify_provenance(manifest, secret)
        if not valid or len(identities) != 1 or manifest.get("node_id") not in identities or len(content) > 2_000_000 or manifest.get("config_sha256") != prov.compute_config_sha256(content):
            raise ValueError("ownership mismatch")
    except (OSError, ValueError, KeyError, TypeError, AttributeError):
        raise PermissionError("服务归属未通过 HMAC、目标身份及配置校验，未切换或重启服务") from None

def atomic_exchange(left, right):
    lib = ctypes.CDLL(None, use_errno=True)
    op = getattr(lib, "renameat2", None) if sys.platform.startswith("linux") else (getattr(lib, "renameatx_np", None) if sys.platform == "darwin" else None)
    if op is None: raise OSError(errno.ENOTSUP, "atomic directory exchange is unavailable")
    op.argtypes, op.restype = (ctypes.c_int, ctypes.c_char_p, ctypes.c_int, ctypes.c_char_p, ctypes.c_uint), ctypes.c_int
    if op(-2 if sys.platform == "darwin" else -100, os.fsencode(left), -2 if sys.platform == "darwin" else -100, os.fsencode(right), 2) != 0:
        code = ctypes.get_errno(); raise OSError(code, os.strerror(code))

def _atomic_json(path, value): _atomic_file_write(path, json.dumps(value).encode("utf-8"), 0o600, prefix=".transaction-")
def _journal_path(active): return active.parent / f".{active.name}-upgrade-journal.json"
def _lock_path(active): return active.parent / f".{active.name}-upgrade.lock"

def _identity(directory):
    d = hashlib.sha256()
    for name in ("admin.py", "nodekit/system_updater.py", ".release.json", "ownlined"):
        p = Path(directory) / name; d.update(name.encode()); d.update(p.read_bytes() if p.is_file() else b"")
    return d.hexdigest()

def _load_journal(active):
    path = _journal_path(active)
    if not path.exists(): return None
    if path.is_symlink(): raise ValueError("upgrade journal is a symlink")
    val = json.loads(path.read_bytes()); slot = Path(val["slot"])
    if val.get("active") != str(active) or slot.name != "candidate" or slot.parent.parent != active.parent or not slot.parent.name.startswith(f".{active.name}-release-") or slot.is_symlink() or slot.parent.is_symlink() or val.get("phase") not in ("prepared", "switched", "rollback", "committed"):
        raise ValueError("invalid upgrade recovery journal")
    return val

def _finish_transaction(active, journal, status, *, recovered=False):
    _journal_path(active).unlink(); _fsync_directory(active.parent); shutil.rmtree(Path(journal["slot"]).parent, ignore_errors=True)
    if journal.get("job_id") and journal.get("status_dir"):
        write_status(status, journal.get("target"), job_id=journal["job_id"], status_dir=journal["status_dir"], recovered=recovered)

def _recover_locked(active, restart, probe, exchange):
    journal = _load_journal(active)
    if journal is None: return False
    slot, current = Path(journal["slot"]), _identity(active)
    if journal["phase"] == "committed":
        if current != journal["new_identity"]: raise RuntimeError("committed runtime identity changed; recovery requires attention")
        _finish_transaction(active, journal, "succeeded", recovered=True); return False
    changed = current == journal["new_identity"]
    if changed:
        if _identity(slot) != journal["old_identity"]: raise RuntimeError("previous runtime identity changed; recovery requires attention")
        exchange(active, slot); _fsync_directory(active.parent); _fsync_directory(slot.parent)
        journal["phase"] = "rollback"; _atomic_json(_journal_path(active), journal)
    elif current != journal["old_identity"]: raise RuntimeError("active runtime identity is unknown; recovery requires attention")
    if changed or journal["phase"] != "prepared":
        restart()
        if not probe(journal["previous"]): raise RuntimeError("restored runtime failed version verification")
    _finish_transaction(active, journal, "failed", recovered=True); return changed

def recover_release(web_dir="/opt/web", *, restart=None, probe=None, exchange=None):
    active = Path(web_dir).absolute()
    with open(_lock_path(active), "a") as lock:
        try: fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError: return False
        return _recover_locked(active, restart or restart_admin, probe or probe_runtime, exchange or atomic_exchange)

def _fsync_tree(root):
    for p in root.rglob("*"):
        if p.is_file() and not p.is_symlink():
            with p.open("rb") as h: os.fsync(h.fileno())
    for d in sorted((p for p in root.rglob("*") if p.is_dir() and not p.is_symlink()), key=lambda p: len(p.parts), reverse=True): _fsync_directory(d)
    _fsync_directory(root)

def upgrade_release(target, web_dir="/opt/web", *, fetch=None, restart=None, probe=None, stage=None, exchange=None, rename=None, sync_host=None, fetch_binary_sums=None, fetch_binary_asset=None, binary_runner=None, binary_arch=None):
    production_restart = restart is None
    use_default_fetch = fetch is None
    fetch, restart, probe, stage, exchange = fetch or download_official, restart or restart_admin, probe or probe_runtime, stage or stage_runtime, exchange or rename or atomic_exchange
    active = Path(web_dir).absolute()
    if active.is_symlink() or not active.is_dir(): raise ValueError("active runtime must be an ordinary directory")
    with open(_lock_path(active), "a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB); _recover_locked(active, restart, probe, exchange)
        previous, temporary = {**_stamp(active), "version": runtime_version(active)}, Path(tempfile.mkdtemp(prefix=f".{active.name}-release-", dir=active.parent))
        try:
            release_id, candidate = fetch(target, temporary / "release.tar.gz"), temporary / "candidate"
            stage(extract_archive(temporary / "release.tar.gz", temporary / "source"), candidate, preserve=active)
            expected = {"version": runtime_version(candidate), "release_id": release_id}
            if target not in (None, "", "latest") and expected["version"] != target: raise ValueError("release version does not match requested tag")
            if fetch_binary_sums is not None or use_default_fetch:
                stage_optional_ownlined(expected["version"], candidate, arch=binary_arch, fetch_sums=fetch_binary_sums, fetch_asset=fetch_binary_asset, runner=binary_runner)
            if (candidate / ".release.json").is_symlink(): (candidate / ".release.json").unlink()
            _atomic_json(candidate / ".release.json", {**expected, "source_ref": target or "latest"}); _fsync_tree(candidate)
            if production_restart: authorize_restart()
            journal = {"active": str(active), "slot": str(candidate), "phase": "prepared", "old_identity": _identity(active), "new_identity": _identity(candidate),
                       "previous": previous, "expected": expected, "target": target, "job_id": os.environ.get("OWNLINE_UPGRADE_JOB_ID"), "status_dir": os.environ.get("OWNLINE_UPGRADE_STATUS_DIR")}
            _atomic_json(_journal_path(active), journal); host_sync = None
            try:
                exchange(active, candidate); _fsync_directory(active.parent); _fsync_directory(candidate.parent)
                journal["phase"] = "switched"; _atomic_json(_journal_path(active), journal)
                if sync_host is not None or production_restart: host_sync = (sync_host or sync_host_config)(active)
                restart()
                if not probe(expected): raise RuntimeError("new runtime failed version verification")
                journal["phase"] = "committed"; _atomic_json(_journal_path(active), journal); _finish_transaction(active, journal, "succeeded", recovered=False)
            except BaseException as failure:
                if host_sync and callable(host_sync.get("rollback")):
                    try: host_sync["rollback"]()
                    except BaseException: pass
                try: restored = _recover_locked(active, restart, probe, exchange)
                except BaseException as err: raise RuntimeError("upgrade failed; rollback requires attention: " + str(err)) from failure
                if restored: raise RuntimeError("upgrade failed; previous runtime restored and verified") from failure
                raise
            return expected
        finally:
            if not _journal_path(active).exists(): shutil.rmtree(temporary, ignore_errors=True)

def write_status(status, target, *, job_id=None, status_dir=None, **fields):
    job_id, directory = job_id or os.environ.get("OWNLINE_UPGRADE_JOB_ID"), status_dir or os.environ.get("OWNLINE_UPGRADE_STATUS_DIR")
    if not job_id or not directory: return
    if not re.fullmatch(r"[0-9a-f]{32}", job_id): raise ValueError("invalid upgrade job id")
    path = Path(directory) / f"{job_id}.json"; path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    try: prev = json.loads(path.read_text())
    except (OSError, ValueError): prev = {}
    _atomic_file_write(path, json.dumps({**prev, "ok": True, "status": status, "target_version": target or "latest", **fields}).encode("utf-8"), 0o600, prefix=".status-")

def install_recovery_runtime(stable_dir="/opt/ownline-upgrade", unit_dir="/etc/systemd/system", runner=None):
    runner, stable, units = runner or subprocess.run, Path(stable_dir), Path(unit_dir)
    if stable.is_symlink(): raise ValueError("recovery directory is a symlink")
    stable.mkdir(mode=0o700, parents=True, exist_ok=True); os.chmod(stable, 0o700)
    cur, prov = Path(__file__).resolve().parent, _provenance_module()
    for src, name in ((cur / "release.py", "release.py"), (cur / "runtime_manifest.py", "runtime_manifest.py"), (Path(prov.__file__), "upgrade_provenance.py")):
        _atomic_file_write(stable / name, src.read_bytes(), 0o600, prefix=".helper-")
    if (cur / "kernel_upgrade.py").is_file():
        _atomic_file_write(stable / "kernel_upgrade.py", (cur / "kernel_upgrade.py").read_bytes(), 0o600, prefix=".helper-")
    _atomic_json(stable / "context.json", {"web_dir": "/opt/web", "data_dir": os.environ.get("LADDER_DATA", "/opt/web-data")})
    service = f"[Unit]\nDescription=Recover an interrupted OwnLine runtime update\nAfter=network.target\n[Service]\nType=oneshot\nExecStart=/usr/bin/python3 {stable / 'release.py'} --recover\n[Install]\nWantedBy=multi-user.target\n"
    timer = "[Unit]\nDescription=Check pending OwnLine runtime recovery\n[Timer]\nOnBootSec=20s\nOnUnitActiveSec=20s\nUnit=ownline-upgrade-recovery.service\n[Install]\nWantedBy=timers.target\n"
    units.mkdir(parents=True, exist_ok=True)
    for name, content in (("ownline-upgrade-recovery.service", service), ("ownline-upgrade-recovery.timer", timer)): _atomic_file_write(units / name, content.encode("utf-8"), 0o644, prefix=".ownline-unit-")
    for cmd in (["systemctl", "daemon-reload"], ["systemctl", "enable", "ownline-upgrade-recovery.service"], ["systemctl", "enable", "--now", "ownline-upgrade-recovery.timer"]):
        runner(cmd, check=True, capture_output=True, timeout=30)
    return stable / "release.py"

def main():
    target = sys.argv[1] if len(sys.argv) > 1 else "latest"
    for sig in (signal.SIGTERM, signal.SIGINT): signal.signal(sig, lambda *_: (_ for _ in ()).throw(RuntimeError("upgrade interrupted")))
    try:
        if os.geteuid() != 0: raise PermissionError("upgrade requires root")
        if target == "--prepare":
            stable = Path("/opt/ownline-upgrade/release.py")
            if stable.is_file(): subprocess.run([sys.executable, str(stable), "--recover"], check=True, timeout=120)
            helper = install_recovery_runtime(); os.execv(sys.executable, [sys.executable, str(helper), sys.argv[2] if len(sys.argv) > 2 else "latest"]); return 1
        if target == "--recover":
            ctx_path = Path(__file__).resolve().parent / "context.json"
            ctx = json.loads(ctx_path.read_text()) if ctx_path.is_file() else {}
            if ctx.get("data_dir"): os.environ["LADDER_DATA"] = ctx["data_dir"]
            recover_release(ctx.get("web_dir", "/opt/web")); return 0
        write_status("running", target); write_status("succeeded", target, **upgrade_release(target)); print("升级成功，已验证运行版本。"); return 0
    except Exception as error:
        write_status("failed", target, error=str(error)[:300]); print("升级失败: " + str(error), file=sys.stderr); return 1

if __name__ == "__main__": raise SystemExit(main())
