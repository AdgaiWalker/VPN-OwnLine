#!/usr/bin/env python3
"""Stage minimal payload and build zero-Python standalone OwnLine installers."""
from __future__ import annotations

import argparse, http.client, io, json, os, platform, shutil, subprocess, sys, tempfile, time, urllib.parse, zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
if str(ROOT) not in sys.path:
    sys.path.insert(0, str(ROOT))

from server.nodekit.installations import emit_bundle

_ALLOWED_SCRIPTS = ("scripts/drift.py", "scripts/verify.sh", "scripts/ops/cf_origin_lock.sh")
_ALLOWED_WEB_FILES = (
    "web/index.html", "web/local-setup.html", "web/local-vault.html",
    "web/change-password.html", "web/backup-crypto.js", "web/icon.png",
)
_HIDDEN_IMPORTS = (
    "server.ownline_cli", "server.local_setup", "server.tencent_discovery", "server.nodekit",
    "server.nodekit.local_diag", "server.nodekit.local_setup_guard", "server.nodekit.local_setup_progress",
    "server.nodekit.local_setup_runner", "server.nodekit.local_setup_session", "server.nodekit.local_vault",
    "server.nodekit.installations", "server.nodekit.capabilities", "server.nodekit.topology_plan",
    "server.nodekit.sshcheck.first_check", "server.nodekit.sshcheck.node_check",
    "server.nodekit.sshcheck.transport", "server.nodekit.sshcheck.problem",
)


def _copy_regular(src: Path, dst: Path) -> None:
    if src.is_symlink() or not src.is_file():
        raise RuntimeError(f"refusing non-regular or symlinked file: {src}")
    dst.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(src, dst)


def stage_payload(root: Path, stage_dir: Path) -> Path:
    """Copy the exact deployable source + built web payload without secrets or caches."""
    build_web = root / "scripts" / "build_web.py"
    if build_web.is_file():
        res = subprocess.run([sys.executable, str(build_web), "--check"], cwd=str(root), capture_output=True, text=True)
        if res.returncode != 0:
            raise RuntimeError(res.stdout or res.stderr or "web/index.html is out of sync with web/src/")
    if stage_dir.exists():
        shutil.rmtree(stage_dir)
    stage_dir.mkdir(parents=True, exist_ok=True)

    for sub, pred in (
        (root / "server", lambda p: (len(r := p.relative_to(root / "server").parts) == 1 and p.suffix in (".py", ".sh")) or (len(r) >= 2 and r[0] in ("nodekit", "providers"))),
        (root / "deploy", lambda p: True),
        (root / "web" / "assets", lambda p: True),
    ):
        if sub.is_dir():
            for p in sorted(sub.rglob("*")):
                if "__pycache__" not in p.parts and p.suffix != ".pyc" and p.is_file() and pred(p):
                    _copy_regular(p, stage_dir / p.relative_to(root))
    for rel_str in (*_ALLOWED_SCRIPTS, "requirements.lock"):
        _copy_regular(root / rel_str, stage_dir / rel_str)
    for rel_str in _ALLOWED_WEB_FILES:
        if (root / rel_str).is_file():
            _copy_regular(root / rel_str, stage_dir / rel_str)

    if any(item.is_symlink() for item in stage_dir.rglob("*")):
        raise RuntimeError("staged payload must not contain symlinks")
    buf = io.BytesIO()
    emit_bundle(stage_dir / "server", buf)
    if buf.tell() <= 0:
        raise RuntimeError("emit_bundle verification produced an empty archive")
    return stage_dir


def resolve_smoke_binary(target: Path) -> Path:
    """Resolve executable inside a macOS .app bundle, output directory, or direct path."""
    path = Path(os.path.abspath(target))
    if path.is_dir() and path.suffix != ".app":
        for name in ("OwnLine-Setup.app", "OwnLine-Setup.exe", "OwnLine-Setup"):
            if (cand := path / name).exists():
                path = cand
                break
    if path.is_dir() and path.suffix == ".app":
        if (cand := path / "Contents" / "MacOS" / "OwnLine-Setup").is_file():
            return cand
    if path.is_file():
        return path
    raise FileNotFoundError(f"smoke binary not found: {target}")


def smoke_test_binary(target: Path, *, timeout_sec: float = 20.0) -> dict:
    """Run the frozen installer under an empty PATH (zero external Python) and exercise HTTP lifecycle."""
    binary = resolve_smoke_binary(target)
    with tempfile.TemporaryDirectory() as tmp:
        tp = Path(tmp)
        empty_bin, fake_home = tp / "empty_bin", tp / "home"
        empty_bin.mkdir(); fake_home.mkdir()
        state_file, diag_log = tp / "state" / "local_agent.json", tp / "state" / "local_diag.jsonl"
        env = {k: os.environ[k] for k in ("SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR") if k in os.environ}
        env.update(PATH=str(empty_bin), HOME=str(fake_home), USERPROFILE=str(fake_home), PYTHONUTF8="1", OWNLINE_DIAG_LOG=str(diag_log))
        if shutil.which("python3", path=env["PATH"]) or shutil.which("python", path=env["PATH"]):
            raise AssertionError("smoke environment must not expose python on PATH")

        doc = subprocess.run([str(binary), "doctor", "--json"], cwd=str(tp), env=env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=20, check=False)
        if doc.returncode != 0 or not diag_log.is_file():
            raise AssertionError(f"frozen doctor failed (rc={doc.returncode}): {doc.stdout}\n{doc.stderr}")
        evs = [json.loads(ln) for ln in diag_log.read_text(encoding="utf-8").splitlines() if ln.strip()]
        det = next((e.get("detail") for e in reversed(evs) if e.get("event") == "local_cli_doctor"), None)
        if not isinstance(det, dict) or not (det.get("ok") and det.get("frozen") and det.get("bundle_ready") and det.get("ca_bundle_ready")):
            raise AssertionError(f"frozen doctor diagnostic invalid: {det}")

        proc = subprocess.Popen(
            [str(binary), "ui", "--no-browser", "--force-new", "--port", "0", "--state-file", str(state_file), "--diag-log", str(diag_log)],
            cwd=str(tp), env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
        )
        try:
            deadline, state = time.monotonic() + timeout_sec, None
            while time.monotonic() < deadline and state is None:
                if proc.poll() is not None:
                    out, err = proc.communicate(timeout=2)
                    raise RuntimeError(f"installer exited prematurely ({proc.returncode}): {out}\n{err}")
                if state_file.is_file():
                    try:
                        p = json.loads(state_file.read_text(encoding="utf-8"))
                        if isinstance(p, dict) and p.get("origin") and p.get("token"): state = p
                    except ValueError: pass
                if state is None: time.sleep(0.1)
            if state is None: raise RuntimeError("timed out waiting for frozen installer state file")
            origin, token = state["origin"], state["token"]
            pu = urllib.parse.urlsplit(origin); hdrs = {"Host": pu.netloc, "Cookie": f"ownline_setup={token}"}
            conn = http.client.HTTPConnection("127.0.0.1", pu.port, timeout=5)
            try:
                conn.request("GET", "/", headers={"Host": pu.netloc}); r1 = conn.getresponse()
                if r1.status != 200 or 'id="no-server-guide"' not in r1.read().decode("utf-8", "replace"): raise AssertionError(f"unexpected GET / status={r1.status}")
                conn.request("GET", "/api/status", headers=hdrs); r2 = conn.getresponse(); st_d = json.loads(r2.read().decode("utf-8"))
                if r2.status != 200 or st_d.get("state") != "idle": raise AssertionError(f"unexpected /api/status: {r2.status} {st_d}")
                conn.request("POST", "/api/quit", body=b"{}", headers={**hdrs, "Origin": origin, "Content-Type": "application/json", "Content-Length": "2"})
                r3 = conn.getresponse(); r3.read()
                if r3.status != 200: raise AssertionError(f"unexpected /api/quit status={r3.status}")
            finally: conn.close()
            if (rc := proc.wait(timeout=10)) != 0: raise AssertionError(f"installer did not exit cleanly (rc={rc}): {proc.communicate(timeout=2)[1]}")
            if state_file.exists(): raise AssertionError("installer did not remove its state file on /api/quit")
            return {"ok": True, "origin": origin, "binary": str(binary)}
        finally:
            if proc.poll() is None: proc.kill(); proc.wait(timeout=5)


def _normalize_installer_arch(raw_arch: str) -> str:
    """Normalize host architecture tags for cross-platform release archives."""
    norm = (raw_arch or "").strip().lower()
    if norm in ("arm64", "aarch64"):
        return "arm64"
    if norm in ("x86_64", "amd64", "x64"):
        return "x64"
    return norm or "unknown"


def build_installer(*, root: Path, version: str, out_dir: Path) -> tuple[Path, Path]:
    """Build macOS .app.zip or Windows .exe.zip via PyInstaller and return (binary_or_app, zip_path)."""
    out_dir.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        tp = Path(tmp)
        stage_dir = stage_payload(root, tp / "payload")
        dist_dir = tp / "dist"
        args = [
            sys.executable, "-m", "PyInstaller", "--noconfirm", "--clean", "--windowed",
            "--name", "OwnLine-Setup", "--workpath", str(tp / "build"), "--distpath", str(dist_dir), "--specpath", str(tp / "spec"),
        ]
        if sys.platform != "darwin":
            args.append("--onefile")
        for src, dst in ((stage_dir / "server", "server"), (stage_dir / "deploy", "deploy"), (stage_dir / "web", "web"), (stage_dir / "scripts", "scripts"), (stage_dir / "requirements.lock", ".")):
            args.extend(["--add-data", f"{src}{os.pathsep}{dst}"])
        for pkg in ("paramiko", "bcrypt", "cryptography", "nacl", "certifi"):
            args.extend(["--collect-all", pkg])
        for hidden in _HIDDEN_IMPORTS:
            args.extend(["--hidden-import", hidden])
        args.append(str(root / "ownline.py"))
        subprocess.run(args, cwd=str(root), check=True)

        arch = _normalize_installer_arch(platform.machine())
        if sys.platform == "darwin":
            app = dist_dir / "OwnLine-Setup.app"
            if not app.is_dir():
                raise RuntimeError(f"missing macOS app bundle: {app}")
            zip_path, copied = out_dir / f"OwnLine-Setup-{version}-macOS-{arch}.zip", out_dir / "OwnLine-Setup.app"
            if copied.exists():
                shutil.rmtree(copied)
            shutil.copytree(app, copied, symlinks=True)
            subprocess.run(["ditto", "-c", "-k", "--sequesterRsrc", "--keepParent", str(copied), str(zip_path)], check=True)
            return copied, zip_path
        exe = "OwnLine-Setup.exe" if os.name == "nt" else "OwnLine-Setup"
        built = dist_dir / exe
        if not built.is_file():
            raise RuntimeError(f"missing standalone binary: {built}")
        os_tag = "Windows" if os.name == "nt" else platform.system()
        zip_path, copied = out_dir / f"OwnLine-Setup-{version}-{os_tag}-{arch}.zip", out_dir / exe
        shutil.copy2(built, copied)
        with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
            zf.write(copied, arcname=exe)
        return copied, zip_path


def main(argv=None) -> int:
    p = argparse.ArgumentParser(description="Stage and build standalone zero-Python installers.")
    p.add_argument("--check-stage", action="store_true")
    p.add_argument("--build", action="store_true")
    p.add_argument("--smoke")
    p.add_argument("--version", default=os.environ.get("GITHUB_REF_NAME") or "v0.9.4")
    p.add_argument("--out-dir", default="dist-installer")
    args = p.parse_args(argv)
    if args.check_stage:
        with tempfile.TemporaryDirectory() as tmp:
            stage_payload(ROOT, Path(tmp) / "stage")
        print("OK: staged installer payload verified with emit_bundle")
        return 0
    if args.build:
        target, zp = build_installer(root=ROOT, version=args.version, out_dir=ROOT / args.out_dir)
        print(json.dumps({"target": str(target), "zip": str(zp)}, ensure_ascii=False))
        return 0
    if args.smoke:
        print(json.dumps(smoke_test_binary(Path(args.smoke)), ensure_ascii=False))
        return 0
    p.print_help()
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
