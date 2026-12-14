#!/usr/bin/env python3
"""Transactional master-node kernel upgrader for sing-box and Caddy (runs outside admin.service sandbox)."""
from __future__ import annotations

import argparse
import json
import os
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
from pathlib import Path, PurePosixPath

_DEPLOY_DIR = Path(__file__).resolve().parent
if str(_DEPLOY_DIR) not in sys.path:
    sys.path.insert(0, str(_DEPLOY_DIR))
import release as release_mod


def _load_dependencies(dependencies_path=None):
    cands = []
    if dependencies_path:
        cands.append(Path(dependencies_path))
    cands.extend((
        _DEPLOY_DIR.parent / "nodekit" / "dependencies.json",
        _DEPLOY_DIR.parent / "server" / "nodekit" / "dependencies.json",
        _DEPLOY_DIR.parent / "contracts" / "dependencies.json",
    ))
    for p in cands:
        if p.is_file():
            return json.loads(p.read_text(encoding="utf-8"))
    raise FileNotFoundError("dependencies.json not found")


def _component_spec(component, arch=None, dependencies_path=None):
    data = _load_dependencies(dependencies_path)
    comps = data.get("components") or {}
    if component not in comps:
        raise ValueError(f"unsupported component: {component}")
    comp = comps[component]
    go_arch = release_mod.detect_go_arch(arch)
    digest = str((comp.get("checksums") or {}).get(go_arch) or "").strip().lower()
    if not digest:
        raise ValueError(f"missing checksum for {component} ({go_arch})")
    version = str(comp["version"]).strip()
    return {
        "name": component,
        "version": version,
        "binary_path": comp["binary_path"],
        "service_name": comp["service_name"],
        "hash_algorithm": str(comp["hash_algorithm"]).strip().lower(),
        "url": comp["url_template"].format(version=version, arch=go_arch),
        "archive_member": comp["archive_member_template"].format(version=version, arch=go_arch),
        "expected_digest": digest,
        "arch": go_arch,
    }


def _extract_member_atomic(archive_path, member_name, dest_path, *, mode=0o755, uid=-1, gid=-1):
    want = PurePosixPath(member_name)
    if want.is_absolute() or ".." in want.parts:
        raise ValueError("unsafe archive member path")
    with tarfile.open(archive_path, "r:gz") as tf:
        found = None
        for m in tf.getmembers():
            rel = PurePosixPath(m.name)
            if rel.is_absolute() or ".." in rel.parts:
                raise ValueError("unsafe tarball member")
            if rel == want:
                if not m.isfile():
                    raise ValueError("target binary member is not a regular file")
                found = m
                break
        if found is None:
            raise ValueError(f"archive missing expected binary member: {member_name}")
        with tf.extractfile(found) as src:
            raw = src.read(release_mod.MAX_EXPANDED + 1)
            if not raw or len(raw) > release_mod.MAX_EXPANDED:
                raise ValueError("extracted binary size out of bounds")
    release_mod._atomic_file_write(dest_path, raw, mode, uid, gid, prefix=".ownline-bin-")


def _backup_existing(live_path, prev_path):
    if not live_path.is_file() or live_path.is_symlink():
        return False
    st = live_path.stat()
    release_mod._atomic_file_write(
        prev_path,
        live_path.read_bytes(),
        stat.S_IMODE(st.st_mode),
        st.st_uid,
        st.st_gid,
        prefix=".ownline-prev-",
    )
    return True


def _validate_candidate(component, next_path, version, runner, *, singbox_dir, caddyfile):
    ver_proc = runner([str(next_path), "version"], check=False, capture_output=True, text=True, timeout=15)
    ver_out = (ver_proc.stdout or "") + (ver_proc.stderr or "")
    if ver_proc.returncode != 0 or version not in ver_out:
        raise RuntimeError(f"{component} candidate version check failed: {ver_out[:200]}")
    if component == "sing-box":
        cfg = Path(singbox_dir) / "config.json"
        if cfg.is_file():
            chk = runner([str(next_path), "check", "-c", str(cfg)], check=False, capture_output=True, text=True, timeout=30)
            if chk.returncode != 0:
                raise RuntimeError("sing-box config check failed: " + (chk.stderr or chk.stdout or "")[:200])
    elif component == "caddy":
        cf = Path(caddyfile)
        if cf.is_file():
            val = runner([str(next_path), "validate", "--config", str(cf), "--adapter", "caddyfile"], check=False, capture_output=True, text=True, timeout=30)
            if val.returncode != 0:
                raise RuntimeError("caddy config validate failed: " + (val.stderr or val.stdout or "")[:200])


def upgrade_component(
    component,
    *,
    dependencies_path=None,
    arch=None,
    opener=None,
    runner=None,
    authorize=None,
    singbox_dir="/opt/sing-box",
    caddy_bin="/usr/local/bin/caddy",
    caddyfile="/etc/caddy/Caddyfile",
    quota_pause_flag="/var/lib/ownline/quota-paused",
    dry_run=False,
):
    runner = runner or subprocess.run
    spec = _component_spec(component, arch=arch, dependencies_path=dependencies_path)
    if component == "sing-box":
        live_path = Path(singbox_dir) / "sing-box"
        next_path = Path(singbox_dir) / ".sing-box.next"
        prev_path = Path(singbox_dir) / ".sing-box.prev"
        _, sb_gid = release_mod._lookup_ugid("sing-box", "sing-box")
        uid, gid = 0, sb_gid
    elif component == "caddy":
        live_path = Path(caddy_bin)
        next_path = live_path.parent / ".caddy.next"
        prev_path = live_path.parent / ".caddy.prev"
        uid, gid = 0, 0
    else:
        raise ValueError(f"unsupported component: {component}")

    live_path.parent.mkdir(parents=True, exist_ok=True)
    tmp_dir = Path(tempfile.mkdtemp(prefix=f".ownline-{component}-", dir=live_path.parent))
    try:
        archive_path = tmp_dir / f"{component}.tar.gz"
        release_mod.download_verified_asset(
            spec["url"],
            archive_path,
            expected_digest=spec["expected_digest"],
            alg=spec["hash_algorithm"],
            opener=opener,
        )
        _extract_member_atomic(archive_path, spec["archive_member"], next_path, mode=0o755, uid=uid, gid=gid)
        try:
            _validate_candidate(component, next_path, spec["version"], runner, singbox_dir=singbox_dir, caddyfile=caddyfile)
        except BaseException:
            next_path.unlink(missing_ok=True)
            raise
        if dry_run:
            next_path.unlink(missing_ok=True)
            return {"ok": True, "dry_run": True, "component": component, "version": spec["version"], "arch": spec["arch"]}
        try:
            (authorize or release_mod.authorize_restart)()
        except BaseException:
            next_path.unlink(missing_ok=True)
            raise
        had_prev = _backup_existing(live_path, prev_path)
        os.replace(next_path, live_path)
        release_mod._fsync_directory(live_path.parent)
        quota_paused = component == "sing-box" and Path(quota_pause_flag).exists()
        try:
            if not quota_paused:
                runner(["systemctl", "restart", spec["service_name"]], check=True, capture_output=True, text=True, timeout=30)
                runner(["systemctl", "is-active", "--quiet", spec["service_name"]], check=True, capture_output=True, text=True, timeout=15)
        except BaseException as exc:
            if had_prev and prev_path.is_file():
                os.replace(prev_path, live_path)
                release_mod._fsync_directory(live_path.parent)
                if not quota_paused:
                    runner(["systemctl", "restart", spec["service_name"]], check=False, capture_output=True, text=True, timeout=30)
                raise RuntimeError(f"kernel upgrade failed; previous {component} binary restored") from exc
            raise
        return {
            "ok": True,
            "component": component,
            "version": spec["version"],
            "arch": spec["arch"],
            "quota_paused": quota_paused,
            "backup_path": str(prev_path) if had_prev else "",
        }
    finally:
        shutil.rmtree(tmp_dir, ignore_errors=True)


def main(argv=None):
    parser = argparse.ArgumentParser(description="Safe transactional master-node kernel upgrader.")
    parser.add_argument("--component", required=True, choices=("sing-box", "caddy"))
    parser.add_argument("--dependencies-file", default=None)
    parser.add_argument("--dry-run", action="store_true")
    args = parser.parse_args(argv)
    try:
        if not args.dry_run and os.geteuid() != 0:
            raise PermissionError("kernel upgrade requires root")
        release_mod.write_status("running", args.component)
        result = upgrade_component(args.component, dependencies_path=args.dependencies_file, dry_run=args.dry_run)
        release_mod.write_status("succeeded", args.component, **result)
        print(json.dumps(result, ensure_ascii=False))
        return 0
    except Exception as exc:
        release_mod.write_status("failed", args.component, error=str(exc)[:300])
        print("内核升级失败: " + str(exc), file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
