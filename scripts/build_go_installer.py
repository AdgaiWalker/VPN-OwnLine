#!/usr/bin/env python3
"""Build, smoke-test, and verify reproducible pure Go 6-arch OwnLine installers (zero PyInstaller)."""
from __future__ import annotations

import argparse
from concurrent.futures import ThreadPoolExecutor
import hashlib
import http.client
import json
import os
import platform
import shutil
import stat
import subprocess
import sys
import tempfile
import time
import urllib.parse
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
GO_DIR = ROOT / "go"

ALL_TARGETS = (
    ("darwin", "arm64"),
    ("darwin", "amd64"),
    ("windows", "amd64"),
    ("windows", "arm64"),
    ("linux", "amd64"),
    ("linux", "arm64"),
)


def _normalize_installer_arch(raw_arch: str) -> str:
    norm = (raw_arch or "").strip().lower()
    if norm in ("arm64", "aarch64"):
        return "arm64"
    if norm in ("x86_64", "amd64", "x64"):
        return "x64"
    return norm or "unknown"


def _host_target() -> tuple[str, str]:
    sys_map = {"darwin": "darwin", "windows": "windows", "linux": "linux"}
    goos = sys_map.get(platform.system().lower(), "linux")
    arch = _normalize_installer_arch(platform.machine())
    goarch = "amd64" if arch == "x64" else arch
    return goos, goarch


def _version_ldflags(version: str, extra: str = "") -> str:
    base = f"-s -w -X github.com/AdgaiWalker/VPN-OwnLine/go/internal/contracts.Version={version}"
    return f"{base} {extra}".strip()


def _go_build(pkg: str, out_path: Path, *, goos: str, goarch: str, ldflags: str) -> None:
    out_path.parent.mkdir(parents=True, exist_ok=True)
    env = dict(os.environ, CGO_ENABLED="0", GOPROXY="off", GOOS=goos, GOARCH=goarch)
    cmd = ["go", "build", "-mod=vendor", "-trimpath", "-buildvcs=false", f"-ldflags={ldflags}", "-o", str(out_path), pkg]
    subprocess.run(cmd, cwd=str(GO_DIR), env=env, check=True)
    if goos != "windows":
        os.chmod(out_path, 0o755)


def _zip_add_file(zf: zipfile.ZipFile, src: Path, arcname: str, executable: bool = False) -> None:
    zi = zipfile.ZipInfo(arcname)
    zi.compress_type = zipfile.ZIP_DEFLATED
    zi.date_time = (2026, 1, 1, 0, 0, 0)
    zi.create_system = 3
    mode = (stat.S_IFREG | 0o755) if executable else (stat.S_IFREG | 0o644)
    zi.external_attr = (mode & 0xFFFF) << 16
    zf.writestr(zi, src.read_bytes())


def _codesign_macos_app(app_dir: Path) -> None:
    subprocess.run(["codesign", "--force", "--sign", "-", str(app_dir)], check=True)


def _zip_add_app_bundle(zf: zipfile.ZipFile, app_dir: Path) -> None:
    prefix = app_dir.name
    for path in sorted(app_dir.rglob("*")):
        if not path.is_file():
            continue
        rel = path.relative_to(app_dir).as_posix()
        _zip_add_file(zf, path, f"{prefix}/{rel}", executable=(rel == "Contents/MacOS/OwnLine-Setup"))


def _render_info_plist(version: str) -> str:
    clean_ver = version.lstrip("vV")
    return (
        '<?xml version="1.0" encoding="UTF-8"?>\n'
        '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n'
        '<plist version="1.0"><dict>\n'
        '  <key>CFBundleExecutable</key><string>OwnLine-Setup</string>\n'
        '  <key>CFBundleIdentifier</key><string>com.evergreen.ownline.setup</string>\n'
        '  <key>CFBundleName</key><string>OwnLine-Setup</string>\n'
        f'  <key>CFBundleShortVersionString</key><string>{clean_ver}</string>\n'
        '  <key>CFBundlePackageType</key><string>APPL</string>\n'
        '  <key>LSUIElement</key><true/>\n'
        '</dict></plist>\n'
    )


def verify_stage_prerequisites(root: Path = ROOT) -> None:
    for script, args in (
        ("scripts/sync_contracts.py", ["--check"]),
        ("scripts/build_web.py", ["--check"]),
        ("scripts/sync_embed.py", ["--check"]),
    ):
        sp = root / script
        if sp.is_file():
            res = subprocess.run([sys.executable, str(sp), *args], cwd=str(root), capture_output=True, text=True)
            if res.returncode != 0:
                raise RuntimeError(res.stdout or res.stderr or f"{script} failed")


def build_target(*, goos: str, goarch: str, version: str, out_dir: Path) -> dict:
    out_dir.mkdir(parents=True, exist_ok=True)
    arch_label = "x64" if goarch == "amd64" else goarch
    os_label = {"darwin": "macOS", "windows": "Windows", "linux": "Linux"}[goos]
    zip_path = out_dir / f"OwnLine-Setup-{version}-{os_label}-{arch_label}.zip"
    host_os, host_arch = _host_target()
    is_host = (goos == host_os and goarch == host_arch)

    with tempfile.TemporaryDirectory(prefix=f"ownline-go-{goos}-{goarch}-") as td:
        tp = Path(td)
        if goos == "windows":
            gui_bin = tp / "OwnLine-Setup.exe"
            _go_build("./cmd/ownline-setup", gui_bin, goos=goos, goarch=goarch, ldflags=_version_ldflags(version, "-H=windowsgui"))
            with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
                _zip_add_file(zf, gui_bin, "OwnLine-Setup.exe", executable=True)
            if is_host:
                shutil.copy2(gui_bin, out_dir / "OwnLine-Setup.exe")
            raw_size = gui_bin.stat().st_size
        elif goos == "darwin":
            app_dir = tp / "OwnLine-Setup.app"
            gui_bin = app_dir / "Contents" / "MacOS" / "OwnLine-Setup"
            plist = app_dir / "Contents" / "Info.plist"
            _go_build("./cmd/ownline-setup", gui_bin, goos=goos, goarch=goarch, ldflags=_version_ldflags(version))
            plist.parent.mkdir(parents=True, exist_ok=True)
            plist.write_text(_render_info_plist(version), encoding="utf-8")
            if host_os == "darwin":
                _codesign_macos_app(app_dir)
            with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
                _zip_add_app_bundle(zf, app_dir)
            if is_host:
                dst_app = out_dir / "OwnLine-Setup.app"
                if dst_app.exists():
                    shutil.rmtree(dst_app)
                shutil.copytree(app_dir, dst_app)
            raw_size = gui_bin.stat().st_size
        else:
            gui_bin = tp / "OwnLine-Setup"
            _go_build("./cmd/ownline-setup", gui_bin, goos=goos, goarch=goarch, ldflags=_version_ldflags(version))
            with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
                _zip_add_file(zf, gui_bin, "OwnLine-Setup", executable=True)
            if is_host:
                shutil.copy2(gui_bin, out_dir / "OwnLine-Setup")
                os.chmod(out_dir / "OwnLine-Setup", 0o755)
            raw_size = gui_bin.stat().st_size

    return {
        "target": f"{goos}/{goarch}",
        "zip": str(zip_path),
        "zip_bytes": zip_path.stat().st_size,
        "raw_bytes": raw_size,
        "sha256": hashlib.sha256(zip_path.read_bytes()).hexdigest(),
    }


def build_flat_release(*, goos: str, goarch: str, version: str, out_dir: Path) -> dict:
    """Build Option A minimal product release artifact (no version in filename, zero excess entities)."""
    out_dir.mkdir(parents=True, exist_ok=True)
    host_os, _ = _host_target()
    with tempfile.TemporaryDirectory(prefix=f"ownline-flat-{goos}-{goarch}-") as td:
        tp = Path(td)
        if goos == "darwin" and goarch == "universal":
            arm_bin = tp / "ownline-setup-arm64"
            amd_bin = tp / "ownline-setup-amd64"
            ldflags = _version_ldflags(version)
            with ThreadPoolExecutor(max_workers=2) as ex:
                f_arm = ex.submit(_go_build, "./cmd/ownline-setup", arm_bin, goos="darwin", goarch="arm64", ldflags=ldflags)
                f_amd = ex.submit(_go_build, "./cmd/ownline-setup", amd_bin, goos="darwin", goarch="amd64", ldflags=ldflags)
                f_arm.result()
                f_amd.result()
            app_dir = tp / "OwnLine-Setup.app"
            gui_bin = app_dir / "Contents" / "MacOS" / "OwnLine-Setup"
            plist = app_dir / "Contents" / "Info.plist"
            gui_bin.parent.mkdir(parents=True, exist_ok=True)
            subprocess.run(["lipo", "-create", str(arm_bin), str(amd_bin), "-output", str(gui_bin)], check=True)
            os.chmod(gui_bin, 0o755)
            plist.write_text(_render_info_plist(version), encoding="utf-8")
            if host_os == "darwin":
                _codesign_macos_app(app_dir)
            artifact = out_dir / "OwnLine-Setup-macOS.zip"
            with zipfile.ZipFile(artifact, "w", compression=zipfile.ZIP_DEFLATED) as zf:
                _zip_add_app_bundle(zf, app_dir)
            if host_os == "darwin":
                dst_app = out_dir / "OwnLine-Setup.app"
                if dst_app.exists():
                    shutil.rmtree(dst_app)
                shutil.copytree(app_dir, dst_app)
            raw_size = gui_bin.stat().st_size
        elif goos == "windows":
            artifact = out_dir / "OwnLine-Setup-Windows.exe"
            _go_build("./cmd/ownline-setup", artifact, goos="windows", goarch=goarch, ldflags=_version_ldflags(version, "-H=windowsgui"))
            raw_size = artifact.stat().st_size
        elif goos == "linux":
            artifact = out_dir / "OwnLine-Setup-Linux"
            _go_build("./cmd/ownline-setup", artifact, goos="linux", goarch=goarch, ldflags=_version_ldflags(version))
            raw_size = artifact.stat().st_size
        else:
            raise ValueError(f"unsupported flat release target: {goos}/{goarch}")
    return {
        "target": f"{goos}/{goarch}",
        "artifact": str(artifact),
        "bytes": artifact.stat().st_size,
        "raw_bytes": raw_size,
        "sha256": hashlib.sha256(artifact.read_bytes()).hexdigest(),
    }


def resolve_smoke_binary(target: Path) -> Path:
    path = Path(os.path.abspath(target))
    if path.is_dir() and path.suffix != ".app":
        candidates = ("OwnLine-Setup.app", "OwnLine-Setup-Windows.exe", "OwnLine-Setup-Linux", "OwnLine-Setup.exe", "OwnLine-Setup")
        path = next((c for n in candidates if (c := path / n).exists()), path)
    if path.is_dir() and path.suffix == ".app" and (c := path / "Contents" / "MacOS" / "OwnLine-Setup").is_file():
        return c
    if path.is_file():
        return path
    raise FileNotFoundError(f"smoke binary not found: {target}")


def check_static_linkage(binary: Path) -> str:
    if sys.platform == "darwin" and shutil.which("otool"):
        out = subprocess.check_output(["otool", "-L", str(binary)], text=True)
        for line in out.splitlines():
            if not line.startswith(("\t", " ")):
                continue
            lib = line.strip().split(" ", 1)[0]
            if lib and not lib.startswith(("/usr/lib/", "/System/Library/")):
                raise AssertionError(f"unexpected non-system dylib dependency on macOS: {lib}")
        return "macOS-system-only"
    if sys.platform.startswith("linux") and shutil.which("ldd"):
        proc = subprocess.run(["ldd", str(binary)], capture_output=True, text=True, check=False)
        combined = (proc.stdout + proc.stderr).lower()
        if "not a dynamic executable" not in combined and "statically linked" not in combined:
            raise AssertionError(f"Linux binary is not statically linked: {combined.strip()}")
        return "linux-static"
    return "skipped-platform"


def smoke_test_binary(target: Path, *, timeout_sec: float = 20.0) -> dict:
    binary = resolve_smoke_binary(target)
    linkage = check_static_linkage(binary)
    with tempfile.TemporaryDirectory() as tmp:
        tp = Path(tmp)
        empty_bin, fake_home = tp / "empty_bin", tp / "home"
        empty_bin.mkdir()
        fake_home.mkdir()
        state_file, diag_log = tp / "state" / "local_agent.json", tp / "state" / "local_diag.jsonl"
        env = {k: os.environ[k] for k in ("SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR") if k in os.environ}
        env.update(PATH=str(empty_bin), HOME=str(fake_home), USERPROFILE=str(fake_home), OWNLINE_DIAG_LOG=str(diag_log))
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
            dl, state = time.monotonic() + timeout_sec, None
            while time.monotonic() < dl and state is None:
                if proc.poll() is not None:
                    out, err = proc.communicate(timeout=2)
                    raise RuntimeError(f"installer exited prematurely ({proc.returncode}): {out}\n{err}")
                if state_file.is_file():
                    try:
                        p = json.loads(state_file.read_text(encoding="utf-8"))
                        if isinstance(p, dict) and p.get("origin") and p.get("token"):
                            state = p
                    except ValueError:
                        pass
                if state is None:
                    time.sleep(0.05)
            if state is None:
                raise RuntimeError("timed out waiting for Go installer state file")
            origin, token = state["origin"], state["token"]
            pu = urllib.parse.urlsplit(origin)
            hdrs = {"Host": pu.netloc, "Cookie": f"ownline_setup={token}"}
            conn = http.client.HTTPConnection("127.0.0.1", pu.port, timeout=5)
            try:
                conn.request("GET", "/", headers={"Host": pu.netloc})
                r1 = conn.getresponse()
                if r1.status != 200 or 'id="no-server-guide"' not in r1.read().decode("utf-8", "replace"):
                    raise AssertionError(f"unexpected GET / status={r1.status}")
                conn.request("GET", "/api/status", headers=hdrs)
                r2 = conn.getresponse()
                st_d = json.loads(r2.read().decode("utf-8"))
                if r2.status != 200 or st_d.get("state") != "idle":
                    raise AssertionError(f"unexpected /api/status: {r2.status} {st_d}")
                conn.request("GET", "/api/skill/status", headers=hdrs)
                r_sk = conn.getresponse()
                sk_d = json.loads(r_sk.read().decode("utf-8"))
                if r_sk.status != 200 or not sk_d.get("registered"):
                    raise AssertionError(f"unexpected /api/skill/status: {r_sk.status} {sk_d}")
                stub_path = fake_home / ".agents" / "skills" / "ownline-local" / "SKILL.md"
                if not stub_path.is_file() or "managed-by: ownline skill setup" not in stub_path.read_text(encoding="utf-8"):
                    raise AssertionError(f"auto-registered SKILL.md missing at {stub_path}")
                conn.request("POST", "/api/quit", body=b"{}", headers={**hdrs, "Origin": origin, "Content-Type": "application/json", "Content-Length": "2"})
                r3 = conn.getresponse()
                r3.read()
                if r3.status != 200:
                    raise AssertionError(f"unexpected /api/quit status={r3.status}")
            finally:
                conn.close()
            if (rc := proc.wait(timeout=10)) != 0:
                raise AssertionError(f"installer did not exit cleanly (rc={rc}): {proc.communicate(timeout=2)[1]}")
            if state_file.exists():
                raise AssertionError("installer did not remove state file on /api/quit")
            sk_manual = subprocess.run([str(binary), "skill"], cwd=str(tp), env=env, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=20, check=False)
            if sk_manual.returncode != 0 or "OwnLine Runtime Skill Manual" not in sk_manual.stdout:
                raise AssertionError(f"frozen skill manual failed (rc={sk_manual.returncode}): {sk_manual.stdout}\n{sk_manual.stderr}")
            if "mcp" in sk_manual.stdout.lower():
                raise AssertionError(f"frozen skill manual must not mention mcp: {sk_manual.stdout}")
            return {"ok": True, "origin": origin, "binary": str(binary), "linkage": linkage}
        finally:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=5)
            for stream in (proc.stdout, proc.stderr):
                if stream is not None and not stream.closed:
                    try:
                        stream.close()
                    except OSError:
                        pass


def check_reproducible_build() -> dict:
    goos, goarch = _host_target()
    version = (ROOT / "VERSION").read_text(encoding="utf-8").strip()
    ldflags = _version_ldflags(version)
    with tempfile.TemporaryDirectory(prefix="ownline-repro-1-") as d1, tempfile.TemporaryDirectory(prefix="ownline-repro-2-") as d2:
        b1, b2 = Path(d1) / "ownline-setup", Path(d2) / "ownline-setup"
        with ThreadPoolExecutor(max_workers=2) as ex:
            f1 = ex.submit(_go_build, "./cmd/ownline-setup", b1, goos=goos, goarch=goarch, ldflags=ldflags)
            f2 = ex.submit(_go_build, "./cmd/ownline-setup", b2, goos=goos, goarch=goarch, ldflags=ldflags)
            f1.result()
            f2.result()
        h1, h2 = hashlib.sha256(b1.read_bytes()).hexdigest(), hashlib.sha256(b2.read_bytes()).hexdigest()
        if h1 != h2:
            raise AssertionError(f"non-reproducible Go build: {h1} != {h2}")
        return {"ok": True, "target": f"{goos}/{goarch}", "sha256": h1, "bytes": b1.stat().st_size}


def main(argv=None) -> int:
    p = argparse.ArgumentParser(description="Build and smoke-test pure Go 6-arch OwnLine installers.")
    p.add_argument("--check-stage", action="store_true")
    p.add_argument("--build", action="store_true")
    p.add_argument("--all-targets", action="store_true")
    p.add_argument("--target", action="append", default=[])
    p.add_argument("--flat", action="store_true", help="build Option A minimal unversioned product release artifacts")
    p.add_argument("--smoke")
    p.add_argument("--check-repro", action="store_true")
    default_version = (ROOT / "VERSION").read_text(encoding="utf-8").strip()
    p.add_argument("--version", default=default_version)
    p.add_argument("--out-dir", default="dist-installer")
    args = p.parse_args(argv)

    if args.check_stage:
        verify_stage_prerequisites(ROOT)
        print("OK: Go embedded assets and contracts verified")
        return 0
    if args.build:
        verify_stage_prerequisites(ROOT)
        targets = list(ALL_TARGETS) if args.all_targets else (
            [tuple(t.split("/", 1)) for t in args.target] if args.target else [_host_target()]
        )
        builder = build_flat_release if args.flat else build_target
        results = [builder(goos=g, goarch=a, version=args.version, out_dir=ROOT / args.out_dir) for g, a in targets]
        print(json.dumps(results[0] if len(results) == 1 else {"targets": results}, ensure_ascii=False))
        return 0
    if args.smoke:
        print(json.dumps(smoke_test_binary(Path(args.smoke)), ensure_ascii=False))
        return 0
    if args.check_repro:
        print(json.dumps(check_reproducible_build(), ensure_ascii=False))
        return 0
    p.print_help()
    return 2


if __name__ == "__main__":
    raise SystemExit(main())
