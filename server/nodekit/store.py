"""原子 JSON 存储器与并发同步模块。"""
from __future__ import annotations

import fcntl
import json
import marshal
import os
import tempfile
import threading
from contextlib import contextmanager
from pathlib import Path
from typing import Any, Callable, Dict, Tuple, Union

_GLOBAL_FILE_LOCKS: Dict[str, threading.Lock] = {}
_REGISTRY_LOCK = threading.Lock()
_READ_CACHE: Dict[str, Tuple[Tuple[int, int, int, int], bytes]] = {}
_CACHE_MAX = 256


def _get_lock(path_str: str) -> threading.Lock:
    lock = _GLOBAL_FILE_LOCKS.get(path_str)
    if lock is None:
        with _REGISTRY_LOCK:
            lock = _GLOBAL_FILE_LOCKS.setdefault(path_str, threading.Lock())
    return lock


def _stat_sig(st: os.stat_result) -> Tuple[int, int, int, int]:
    return (st.st_dev, st.st_ino, st.st_mtime_ns, st.st_size)


def _cache_put(key: str, sig: Tuple[int, int, int, int], val: Any) -> None:
    try:
        blob = marshal.dumps(val)
    except ValueError:
        _READ_CACHE.pop(key, None)
        return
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
            _READ_CACHE.pop(key, None)
            return default
        hit = _READ_CACHE.get(key)
        if hit is not None and hit[0] == sig:
            return marshal.loads(hit[1])
        p = Path(key)
        with _file_lock(p):
            try:
                with open(p, "r", encoding="utf-8") as f:
                    data = json.load(f)
                    sig = _stat_sig(os.fstat(f.fileno()))
                _cache_put(key, sig, data)
                return data
            except Exception:
                _READ_CACHE.pop(key, None)
                return default

    @classmethod
    def dump(cls, path: Union[str, Path], data: Any, indent: int = 1) -> None:
        key = os.path.abspath(os.fspath(path))
        p = Path(key)
        with _file_lock(p):
            _write(p, data, indent)
            try:
                _cache_put(key, _stat_sig(os.stat(key)), data)
            except OSError:
                _READ_CACHE.pop(key, None)

    @classmethod
    def update(cls, path: Union[str, Path], mutator: Callable[[Any], Any], default: Any = None) -> Any:
        key = os.path.abspath(os.fspath(path))
        p = Path(key)
        with _file_lock(p):
            current = default
            if p.exists():
                with open(p, "r", encoding="utf-8") as f:
                    current = json.load(f)
            updated = mutator(current)
            _write(p, updated, 1)
            try:
                _cache_put(key, _stat_sig(os.stat(key)), updated)
            except OSError:
                _READ_CACHE.pop(key, None)
            return updated
