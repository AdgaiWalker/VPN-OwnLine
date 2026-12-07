"""Cross-platform path resolution for source checkouts and frozen installers."""
from contextlib import suppress
import os, sys
from pathlib import Path


def is_frozen() -> bool:
    return bool(getattr(sys, "frozen", False) and getattr(sys, "_MEIPASS", None))


def bundle_root() -> Path:
    if is_frozen():
        meipass = Path(sys._MEIPASS).resolve()
        if sys.platform == "darwin" and meipass.name == "Frameworks":
            resources = meipass.parent / "Resources"
            admin_py = resources / "server" / "admin.py"
            if admin_py.is_file() and not admin_py.is_symlink():
                return resources.resolve()
        return meipass
    return Path(__file__).resolve().parents[2]


def writable_state_dir(root=None) -> Path:
    if root is not None:
        return Path(root) / ".ops-private"
    override = os.environ.get("OWNLINE_STATE_DIR", "").strip()
    if override or is_frozen():
        path = Path(override) if override else Path.home() / ".ownline"
        path.mkdir(parents=True, exist_ok=True)
        if os.name == "posix":
            with suppress(OSError):
                os.chmod(path, 0o700)
        return path
    return bundle_root() / ".ops-private"
