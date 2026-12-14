#!/usr/bin/env python3
"""Sync and verify deterministic //go:embed assets in go/internal/assets/embedded/."""
from __future__ import annotations

import gzip
import io
import sys
import tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
EMBED_DIR = ROOT / "go" / "internal" / "assets" / "embedded"

DIRECT_MIRRORS = (
    (ROOT / "web" / "local-setup.html", EMBED_DIR / "local-setup.html"),
    (ROOT / "web" / "local-vault.html", EMBED_DIR / "local-vault.html"),
)

_ALLOWED_SCRIPTS = ("scripts/drift.py", "scripts/verify.sh", "scripts/ops/cf_origin_lock.sh")
_ALLOWED_WEB = ("web/index.html", "web/change-password.html", "web/backup-crypto.js", "web/icon.png", "web/qr-sub.png")


def _collect_payload_files(root: Path) -> list[tuple[str, Path]]:
    items: dict[str, Path] = {}

    def _add(p: Path) -> None:
        if p.is_symlink():
            raise RuntimeError(f"refusing symlink in embedded payload: {p.relative_to(root)}")
        if p.is_file():
            items[p.relative_to(root).as_posix()] = p

    def _is_test_py(p: Path) -> bool:
        n = p.name
        return n.endswith("_tests.py") or n == "tests.py" or n.startswith("test_")

    server_dir = root / "server"
    if server_dir.is_dir():
        for p in sorted(server_dir.rglob("*")):
            if "__pycache__" in p.parts or p.suffix == ".pyc":
                continue
            rel = p.relative_to(server_dir).parts
            if len(rel) == 1 and p.suffix in (".py", ".sh") and not _is_test_py(p):
                _add(p)
            elif len(rel) >= 2 and rel[0] in ("nodekit", "providers") and not _is_test_py(p):
                _add(p)

    for sub in (root / "deploy", root / "web" / "assets"):
        if sub.is_dir():
            for p in sorted(sub.rglob("*")):
                if "__pycache__" in p.parts or p.suffix == ".pyc" or p.name == "preview.html":
                    continue
                _add(p)

    for rel in (*_ALLOWED_SCRIPTS, *_ALLOWED_WEB, "requirements.lock", "contracts/dependencies.json"):
        p = root / rel
        if p.is_file():
            _add(p)

    return sorted(items.items(), key=lambda kv: kv[0])


_BINARY_SUFFIXES = frozenset({".png", ".jpg", ".jpeg", ".gif", ".ico", ".webp", ".woff", ".woff2", ".gz", ".zip", ".tgz", ".pdf"})


def _read_canonical_bytes(p: Path) -> bytes:
    data = p.read_bytes()
    if p.suffix.lower() not in _BINARY_SUFFIXES:
        data = data.replace(b"\r\n", b"\n")
    return data


def build_deterministic_payload(root: Path = ROOT) -> bytes:
    buf = io.BytesIO()
    with gzip.GzipFile(filename="", mode="wb", fileobj=buf, compresslevel=9, mtime=0) as gz:
        with tarfile.open(fileobj=gz, mode="w", format=tarfile.PAX_FORMAT) as tf:
            for rel, src in _collect_payload_files(root):
                data = _read_canonical_bytes(src)
                ti = tarfile.TarInfo(name=rel)
                ti.size = len(data)
                ti.mtime = 0
                ti.uid = 0
                ti.gid = 0
                ti.uname = ""
                ti.gname = ""
                ti.mode = 0o755 if (rel.endswith(".sh") or rel in ("scripts/drift.py",)) else 0o644
                tf.addfile(ti, io.BytesIO(data))
    raw = bytearray(buf.getvalue())
    if len(raw) > 9:
        raw[9] = 3  # Normalize gzip OS header byte to Unix across Windows/macOS/Linux
    return bytes(raw)


def main(argv: list[str] | None = None) -> int:
    args = sys.argv[1:] if argv is None else argv
    do_sync = "--sync" in args
    payload_dst = EMBED_DIR / "payload.tar.gz"
    payload_bytes = build_deterministic_payload(ROOT)

    if do_sync:
        EMBED_DIR.mkdir(parents=True, exist_ok=True)
        for src, dst in DIRECT_MIRRORS:
            if not src.is_file():
                print(f"FAIL [embed] missing source file: {src.relative_to(ROOT)}", file=sys.stderr)
                return 1
            dst.write_bytes(_read_canonical_bytes(src))
        payload_dst.write_bytes(payload_bytes)
        print(f"OK: synced {len(DIRECT_MIRRORS)} HTML files and deterministic payload.tar.gz ({len(payload_bytes)} bytes).")
        return 0

    drift: list[str] = []
    for src, dst in DIRECT_MIRRORS:
        if not dst.is_file() or _read_canonical_bytes(dst) != _read_canonical_bytes(src):
            drift.append(f"{dst.relative_to(ROOT)} out of sync with {src.relative_to(ROOT)}")
    if not payload_dst.is_file() or payload_dst.read_bytes() != payload_bytes:
        drift.append(f"{payload_dst.relative_to(ROOT)} out of sync with repository deploy payload")
    if drift:
        for d in drift:
            print(f"FAIL [embed-sync] {d}", file=sys.stderr)
        return 1
    print(f"OK: embedded Go assets in sync ({len(DIRECT_MIRRORS)} HTML + payload.tar.gz {len(payload_bytes)} bytes).")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
