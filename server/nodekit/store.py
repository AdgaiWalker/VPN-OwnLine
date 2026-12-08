"""原子 JSON 存储器与并发同步模块。"""
from __future__ import annotations

import copy, fcntl, json, marshal, os, tempfile, threading
from contextlib import contextmanager
from pathlib import Path
from typing import Any, Callable, Dict, Tuple, Union

_GLOBAL_FILE_LOCKS: Dict[str, threading.Lock] = {}
_REGISTRY_LOCK = threading.Lock()
_CACHE_LOCK = threading.Lock()
_READ_CACHE: Dict[str, Tuple[Tuple[int, int, int, int], bytes]] = {}
_CACHE_MAX = 256
_SENSITIVE_NAMES = frozenset({"settings.json", "tc.json"})
_SENSITIVE_TOKENS = ("secret", "token", "cred")


def _clone_default(default: Any) -> Any:
    return copy.deepcopy(default) if isinstance(default, (dict, list, set)) else default


def _is_sensitive(path: Path) -> bool:
    low = path.name.lower()
    return low in _SENSITIVE_NAMES or any(tok in low for tok in _SENSITIVE_TOKENS)


def _get_lock(path_str: str) -> threading.Lock:
    with _REGISTRY_LOCK:
        return _GLOBAL_FILE_LOCKS.setdefault(path_str, threading.Lock())


def _stat_sig(st: os.stat_result) -> Tuple[int, int, int, int]:
    return (st.st_dev, st.st_ino, st.st_mtime_ns, st.st_size)


def _cache_get(key: str, sig: Tuple[int, int, int, int]) -> Tuple[bool, Any]:
    with _CACHE_LOCK:
        hit = _READ_CACHE.get(key)
        blob = hit[1] if (hit is not None and hit[0] == sig) else None
    return (True, marshal.loads(blob)) if blob is not None else (False, None)


def _cache_pop(key: str) -> None:
    with _CACHE_LOCK:
        _READ_CACHE.pop(key, None)


def _cache_put(key: str, sig: Tuple[int, int, int, int], val: Any) -> None:
    try:
        blob = marshal.dumps(val)
    except ValueError:
        _cache_pop(key)
        return
    with _CACHE_LOCK:
        if len(_READ_CACHE) >= _CACHE_MAX and key not in _READ_CACHE:
            _READ_CACHE.pop(next(iter(_READ_CACHE)), None)
        _READ_CACHE[key] = (sig, blob)


@contextmanager
def _file_lock(path: Path):
    path.parent.mkdir(parents=True, exist_ok=True)
    with _get_lock(str(path.resolve())):
        fd = os.open(str(path) + ".lock", os.O_CREAT | os.O_RDWR, 0o600)
        try:
            fcntl.flock(fd, fcntl.LOCK_EX)
            yield
        finally:
            fcntl.flock(fd, fcntl.LOCK_UN)
            os.close(fd)


def _write(path: Path, data: Any, indent: int) -> None:
    fd, tmp = tempfile.mkstemp(prefix="." + path.name + "-", dir=path.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as out:
            json.dump(data, out, ensure_ascii=False, indent=indent)
            out.flush()
            os.fsync(out.fileno())
        if os.name == "posix" and _is_sensitive(path):
            os.chmod(tmp, 0o600)
        os.replace(tmp, path)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


class AtomicJsonStore:
    @classmethod
    def load(cls, path: Union[str, Path], default: Any = None) -> Any:
        key = os.path.abspath(os.fspath(path))
        try:
            sig = _stat_sig(os.stat(key))
        except OSError:
            _cache_pop(key)
            return _clone_default(default)
        ok, cached = _cache_get(key, sig)
        if ok:
            return cached
        p = Path(key)
        with _file_lock(p):
            try:
                with open(p, "r", encoding="utf-8") as f:
                    data = json.load(f)
                    sig = _stat_sig(os.fstat(f.fileno()))
                _cache_put(key, sig, data)
                return data
            except Exception:
                _cache_pop(key)
                return _clone_default(default)

    @classmethod
    def dump(cls, path: Union[str, Path], data: Any, indent: int = 1) -> None:
        key, p = os.path.abspath(os.fspath(path)), Path(os.path.abspath(os.fspath(path)))
        with _file_lock(p):
            _write(p, data, indent)
            try:
                _cache_put(key, _stat_sig(os.stat(key)), data)
            except OSError:
                _cache_pop(key)

    @classmethod
    def update(cls, path: Union[str, Path], mutator: Callable[[Any], Any], default: Any = None, indent: int = 1) -> Any:
        key, p = os.path.abspath(os.fspath(path)), Path(os.path.abspath(os.fspath(path)))
        with _file_lock(p):
            current = _clone_default(default)
            if p.exists():
                try:
                    with open(p, "r", encoding="utf-8") as f:
                        current = json.load(f)
                except (OSError, ValueError):
                    current = _clone_default(default)
            updated = mutator(current)
            _write(p, updated, indent)
            try:
                _cache_put(key, _stat_sig(os.stat(key)), updated)
            except OSError:
                _cache_pop(key)
            return updated
