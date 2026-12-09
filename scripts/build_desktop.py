#!/usr/bin/env python3
"""Cross-platform builder and packager for Evergreen OwnLine desktop (macOS/Windows/Linux) and CLI."""
from __future__ import annotations

import argparse
import hashlib
import os
import platform
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DESKTOP_DIR = ROOT / "desktop"
UI_DIR = ROOT / "ui"
UI_DIST_DIR = UI_DIR / "apps" / "desktop" / "dist"
FRONTEND_DIST_DIR = DESKTOP_DIR / "frontend_dist"
GO_DIR = ROOT / "go"

CLI_MATRIX = (
    ("darwin", "arm64"),
    ("darwin", "amd64"),
    ("windows", "amd64"),
    ("windows", "arm64"),
    ("linux", "amd64"),
    ("linux", "arm64"),
)

LINUX_INSTALL_SH = """#!/bin/sh
set -eu
DIR="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
BIN_DIR="${HOME}/.local/bin"
APP_DIR="${HOME}/.local/share/applications"
ICON_DIR="${HOME}/.local/share/icons/hicolor/512x512/apps"
mkdir -p "$BIN_DIR" "$APP_DIR" "$ICON_DIR"
install -m 755 "$DIR/OwnLine" "$BIN_DIR/OwnLine"
install -m 644 "$DIR/ownline.png" "$ICON_DIR/ownline.png"
sed "s|^Exec=.*|Exec=$BIN_DIR/OwnLine|" "$DIR/ownline.desktop" > "$APP_DIR/ownline.desktop"
echo "Installed OwnLine to $BIN_DIR/OwnLine and $APP_DIR/ownline.desktop"
"""


def _run(cmd: list[str], cwd: Path | None = None, env: dict[str, str] | None = None) -> None:
    print(f"[build_desktop] $ {' '.join(cmd)}", flush=True)
    subprocess.run(cmd, cwd=str(cwd) if cwd else None, env=env, check=True)


def _find_wails() -> str:
    found = shutil.which("wails")
    if found:
        return found
    gopath = subprocess.check_output(["go", "env", "GOPATH"], text=True).strip()
    suffix = ".exe" if os.name == "nt" else ""
    cand = Path(gopath) / "bin" / f"wails{suffix}"
    if cand.is_file():
        return str(cand)
    raise RuntimeError("wails CLI not found in PATH or $(go env GOPATH)/bin; install with: go install github.com/wailsapp/wails/v2/cmd/wails@v2.9.2")


def _sync_frontend(skip_ui: bool) -> None:
    if not skip_ui:
        pnpm = shutil.which("pnpm")
        if not pnpm:
            raise RuntimeError("pnpm not found in PATH; install pnpm or pass --skip-ui after building ui/apps/desktop/dist")
        _run([pnpm, "--dir", str(UI_DIR), "build"])
    if not (UI_DIST_DIR / "index.html").is_file():
        raise RuntimeError(f"missing built desktop UI at {UI_DIST_DIR / 'index.html'}")
    FRONTEND_DIST_DIR.mkdir(parents=True, exist_ok=True)
    for child in list(FRONTEND_DIST_DIR.iterdir()):
        if child.name == ".gitkeep":
            continue
        if child.is_dir():
            shutil.rmtree(child)
        else:
            child.unlink()
    for item in UI_DIST_DIR.iterdir():
        dst = FRONTEND_DIST_DIR / item.name
        if item.is_dir():
            shutil.copytree(item, dst)
        else:
            shutil.copy2(item, dst)


def _has_webkit2_41() -> bool:
    if not shutil.which("pkg-config"):
        return False
    res = subprocess.run(["pkg-config", "--exists", "webkit2gtk-4.1"], capture_output=True)
    return res.returncode == 0


def _zip_dir(src_dir: Path, out_zip: Path) -> None:
    if out_zip.exists():
        out_zip.unlink()
    if platform.system() == "Darwin" and shutil.which("ditto"):
        _run(["ditto", "-c", "-k", "--sequesterRsrc", "--keepParent", str(src_dir), str(out_zip)])
        return
    with zipfile.ZipFile(out_zip, "w", compression=zipfile.ZIP_DEFLATED) as zf:
        base = src_dir.parent
        for p in sorted(src_dir.rglob("*")):
            if p.is_file():
                zf.write(p, p.relative_to(base).as_posix())


def _build_wails_target(wails_bin: str, target: str, out_dir: Path) -> list[Path]:
    os_name, arch = target.split("/", 1)
    cmd = [wails_bin, "build", "-skipbindings", "-s", "-clean", "-platform", target]
    if os_name == "linux" and _has_webkit2_41():
        cmd.extend(["-tags", "webkit2_41"])
    _run(cmd, cwd=DESKTOP_DIR)

    bin_dir = DESKTOP_DIR / "build" / "bin"
    produced: list[Path] = []

    if os_name == "darwin":
        app_candidates = sorted(bin_dir.glob("*.app"))
        app_src = next((p for p in app_candidates if p.is_dir()), None)
        if app_src is None:
            raise RuntimeError(f"expected macOS .app bundle in {bin_dir}")
        app_dst = out_dir / "OwnLine.app"
        if app_dst.exists():
            shutil.rmtree(app_dst)
        shutil.copytree(app_src, app_dst, symlinks=True)
        out_zip = out_dir / f"OwnLine-darwin-{arch}.zip"
        _zip_dir(app_dst, out_zip)
        produced.append(out_zip)
    elif os_name == "windows":
        exe_candidates = [bin_dir / "OwnLine.exe", bin_dir / f"OwnLine-{arch}.exe"]
        exe_src = next((p for p in exe_candidates if p.is_file()), None)
        if exe_src is None:
            raise RuntimeError(f"expected Windows executable in {bin_dir}")
        out_zip = out_dir / f"OwnLine-windows-{arch}.zip"
        if out_zip.exists():
            out_zip.unlink()
        with zipfile.ZipFile(out_zip, "w", compression=zipfile.ZIP_DEFLATED) as zf:
            zf.write(exe_src, "OwnLine.exe")
        produced.append(out_zip)
    elif os_name == "linux":
        bin_src = bin_dir / "OwnLine"
        if not bin_src.is_file():
            raise RuntimeError(f"expected Linux binary at {bin_src}")
        out_tgz = out_dir / f"OwnLine-linux-{arch}.tar.gz"
        with tempfile.TemporaryDirectory() as td:
            stage = Path(td) / f"OwnLine-linux-{arch}"
            stage.mkdir()
            shutil.copy2(bin_src, stage / "OwnLine")
            (stage / "OwnLine").chmod(0o755)
            shutil.copy2(DESKTOP_DIR / "build" / "linux" / "ownline.desktop", stage / "ownline.desktop")
            shutil.copy2(DESKTOP_DIR / "build" / "appicon.png", stage / "ownline.png")
            inst = stage / "install-desktop.sh"
            inst.write_text(LINUX_INSTALL_SH, encoding="utf-8")
            inst.chmod(0o755)
            with tarfile.open(out_tgz, "w:gz") as tf:
                tf.add(stage, arcname=stage.name)
        produced.append(out_tgz)
    else:
        raise ValueError(f"unsupported target OS: {target}")

    return produced


def _build_cli_matrix(out_dir: Path) -> list[Path]:
    produced: list[Path] = []
    with tempfile.TemporaryDirectory() as td:
        for goos, goarch in CLI_MATRIX:
            ext = ".exe" if goos == "windows" else ""
            bin_name = f"ownline{ext}"
            bin_path = Path(td) / f"{goos}-{goarch}-{bin_name}"
            env = os.environ.copy()
            env.update({"CGO_ENABLED": "0", "GOOS": goos, "GOARCH": goarch})
            _run(["go", "build", "-trimpath", "-ldflags=-s -w", "-o", str(bin_path), "./cmd/ownline"], cwd=GO_DIR, env=env)
            if goos == "windows":
                arc = out_dir / f"ownline-cli-{goos}-{goarch}.zip"
                with zipfile.ZipFile(arc, "w", compression=zipfile.ZIP_DEFLATED) as zf:
                    zf.write(bin_path, bin_name)
            else:
                arc = out_dir / f"ownline-cli-{goos}-{goarch}.tar.gz"
                bin_path.chmod(stat.S_IRWXU | stat.S_IRGRP | stat.S_IXGRP | stat.S_IROTH | stat.S_IXOTH)
                with tarfile.open(arc, "w:gz") as tf:
                    tf.add(bin_path, arcname=bin_name)
            produced.append(arc)
    return produced


def _write_sha256sums(out_dir: Path, files: list[Path]) -> Path:
    lines = []
    for p in sorted(files, key=lambda x: x.name):
        digest = hashlib.sha256(p.read_bytes()).hexdigest()
        lines.append(f"{digest}  {p.name}")
    sums = out_dir / "SHA256SUMS.txt"
    sums.write_text("\n".join(lines) + "\n", encoding="utf-8")
    return sums


def _default_host_target() -> str:
    sys_name = platform.system().lower()
    mach = platform.machine().lower()
    arch = "arm64" if mach in ("arm64", "aarch64") else "amd64"
    if sys_name == "darwin":
        return "darwin/universal"
    if sys_name == "windows":
        return f"windows/{arch}"
    return f"linux/{arch}"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="Build cross-platform Evergreen OwnLine desktop apps and CLI.")
    parser.add_argument("--target", action="append", default=[], help="Wails platform target (e.g. darwin/universal, windows/amd64, linux/amd64)")
    parser.add_argument("--out-dir", type=Path, default=ROOT / "dist-desktop", help="Output directory for packaged artifacts")
    parser.add_argument("--skip-ui", action="store_true", help="Skip pnpm ui build and reuse existing ui/apps/desktop/dist")
    parser.add_argument("--cli-matrix", action="store_true", help="Also build zero-CGO ownline CLI binaries for macOS/Windows/Linux")
    args = parser.parse_args(argv)

    targets = args.target or [_default_host_target()]
    out_dir = args.out_dir.resolve()
    out_dir.mkdir(parents=True, exist_ok=True)

    _sync_frontend(skip_ui=args.skip_ui)
    wails_bin = _find_wails()

    artifacts: list[Path] = []
    for t in targets:
        artifacts.extend(_build_wails_target(wails_bin, t, out_dir))
    if args.cli_matrix:
        artifacts.extend(_build_cli_matrix(out_dir))

    sums = _write_sha256sums(out_dir, artifacts)
    print(f"[build_desktop] Built {len(artifacts)} archive(s) -> {out_dir}")
    print(f"[build_desktop] Checksums -> {sums}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
