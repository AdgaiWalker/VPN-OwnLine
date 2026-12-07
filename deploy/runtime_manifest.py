#!/usr/bin/env python3
"""Canonical source-to-runtime layout shared by first install and upgrades."""
import ast, json, os, shutil, subprocess, sys
from pathlib import Path

REQUIRED = ("admin.py", "addnode.sh", "nodekit/__init__.py", "nodekit/system_updater.py",
            "index.html", "change-password.html", "backup-crypto.js", "requirements.lock",
            "deploy/install.sh", "deploy/upgrade.sh", "deploy/runtime_manifest.py", "deploy/release.py")
WEB_FILES = ("index.html", "change-password.html", "backup-crypto.js", "icon.png", "qr-sub.png")
SUBDIRS = (("server/nodekit", "nodekit"), ("server/providers", "providers"), ("web/assets", "assets"), ("deploy", "deploy"), ("scripts", "scripts"))

def runtime_files(source):
    source, files = Path(source), {}
    for p in sorted((source / "server").glob("*")):
        if p.suffix in (".py", ".sh") and p.is_file(): files[p.name] = p
    for origin, target in SUBDIRS:
        directory = source / origin
        for p in sorted(directory.rglob("*")) if directory.exists() else ():
            if "__pycache__" in p.parts or p.suffix == ".pyc": continue
            if p.is_symlink(): raise ValueError(f"release contains a symlink: {p.relative_to(source)}")
            if p.is_file(): files[str(Path(target) / p.relative_to(directory))] = p
    for name in WEB_FILES:
        if (source / "web" / name).is_file(): files[name] = source / "web" / name
    if (source / "requirements.lock").is_file(): files["requirements.lock"] = source / "requirements.lock"
    missing = set(REQUIRED) - files.keys()
    if missing: raise ValueError("release is incomplete: " + ", ".join(sorted(missing)))
    for p in files.values():
        if p.is_symlink(): raise ValueError(f"release contains a symlink: {p.relative_to(source)}")
    return files

def _destination(root, relative):
    path, parts = root, Path(relative).parts
    for part in parts[:-1]:
        path = path / part
        if path.is_symlink() or (path.exists() and not path.is_dir()): path.unlink()
        path.mkdir(exist_ok=True)
    path = path / parts[-1]
    if path.is_symlink(): path.unlink()
    return path

def validate_runtime(directory):
    directory = Path(directory)
    for name in REQUIRED:
        if not (directory / name).is_file(): raise ValueError("runtime is incomplete: " + name)
    for name in json.loads((directory / ".runtime-manifest.json").read_text()):
        p = directory / name
        if p.suffix == ".py": ast.parse(p.read_bytes(), filename=name)
        elif p.suffix == ".sh": subprocess.run(["/bin/bash", "-n", str(p)], check=True, capture_output=True)

def _deploy_files(files, destination):
    for name, src in files.items():
        dst = _destination(destination, name); shutil.copy2(src, dst)
        os.chmod(dst, 0o755 if (dst.suffix == ".sh" or (dst.suffix == ".py" and "/" not in name)) else 0o644)
    manifest = _destination(destination, ".runtime-manifest.json")
    manifest.write_text(json.dumps(sorted(files)) + "\n"); os.chmod(manifest, 0o644)
    validate_runtime(destination)

def stage_runtime(source, destination, preserve=None):
    files, destination = runtime_files(source), Path(destination)
    if destination.exists(): raise ValueError("staging directory already exists")
    if preserve is not None: shutil.copytree(preserve, destination, symlinks=True)
    else: destination.mkdir(parents=True)
    _deploy_files(files, destination); return destination

def install_runtime(source, destination):
    files, destination = runtime_files(source), Path(destination)
    destination.mkdir(parents=True, exist_ok=True); _deploy_files(files, destination)

if __name__ == "__main__":
    if len(sys.argv) != 3: raise SystemExit("usage: runtime_manifest.py SOURCE_REPOSITORY DESTINATION")
    install_runtime(*sys.argv[1:])
