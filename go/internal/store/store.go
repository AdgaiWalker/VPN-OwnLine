package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
)

type cachedRawEntry struct {
	dev     uint64
	ino     uint64
	mtimeNS int64
	size    int64
	raw     []byte
}

type refMutex struct {
	mu   sync.Mutex
	refs int
}

const lockShards = 256

var (
	pathMuGuard      sync.Mutex
	pathMutexes      = make(map[string]*refMutex)
	pathEpochs       [lockShards]atomic.Uint64
	rawCacheMu       sync.RWMutex
	rawCache         = make(map[string]cachedRawEntry)
	writeEpoch       atomic.Uint64
	skipFsyncForTest atomic.Bool
)

// RawCacheSupported reports whether the current OS exposes reliable file identity
// stamps (dev, ino, mtime_ns, size) for StatMeta-validated in-memory caches.
func RawCacheSupported() bool {
	return rawCacheSupported
}

// isGoTestBinary detects `go test` executables without importing "testing" into
// production binaries (which would register global -test.* flags and bloat deps).
func isGoTestBinary() bool {
	if len(os.Args) == 0 {
		return false
	}
	base := strings.ToLower(filepath.Base(os.Args[0]))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}

// SetSkipFsyncForTest disables tmp.Sync() during unit/property tests to avoid
// APFS fsync amplification while leaving store's own durability tests untouched.
// It is a hard no-op outside `go test`.
func SetSkipFsyncForTest(skip bool) {
	if !isGoTestBinary() {
		return
	}
	skipFsyncForTest.Store(skip)
}

// WriteEpoch returns a monotonic counter incremented on every in-process store write.
func WriteEpoch() uint64 {
	return writeEpoch.Load()
}

func pathShard(absPath string) uint64 {
	cleaned := filepath.Clean(absPath)
	var h uint64 = 14695981039346656037 // FNV-1a 64-bit offset basis
	for i := 0; i < len(cleaned); i++ {
		h ^= uint64(cleaned[i])
		h *= 1099511628211 // FNV-1a 64-bit prime
	}
	return h % lockShards
}

// PathEpoch returns an O(1) lock-free monotonic write counter for the shard containing path.
func PathEpoch(path string) uint64 {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	return pathEpochs[pathShard(abs)].Load()
}

func canonicalLockKey(absPath string) string {
	cleaned := filepath.Clean(absPath)
	if runtime.GOOS == "windows" {
		return strings.ToLower(cleaned)
	}
	return cleaned
}

func lockPath(absPath string) func() {
	key := canonicalLockKey(absPath)
	pathMuGuard.Lock()
	rm := pathMutexes[key]
	if rm == nil {
		rm = &refMutex{}
		pathMutexes[key] = rm
	}
	rm.refs++
	pathMuGuard.Unlock()

	rm.mu.Lock()
	return func() {
		rm.mu.Unlock()
		pathMuGuard.Lock()
		rm.refs--
		if rm.refs == 0 {
			delete(pathMutexes, key)
		}
		pathMuGuard.Unlock()
	}
}

func invalidateRawCache(absPath string) {
	rawCacheMu.Lock()
	delete(rawCache, absPath)
	rawCacheMu.Unlock()
}

func sameFileStamp(a, b os.FileInfo) bool {
	if a == nil || b == nil {
		return false
	}
	da, ia, ma, sa := fileStamp(a)
	db, ib, mb, sb := fileStamp(b)
	return da == db && ia == ib && ma == mb && sa == sb
}

func fileMetaFromInfo(fi os.FileInfo) FileMeta {
	if fi == nil {
		return FileMeta{}
	}
	dev, ino, mtimeNS, size := fileStamp(fi)
	return FileMeta{
		Exists:  true,
		Dev:     dev,
		Ino:     ino,
		MtimeNS: mtimeNS,
		Size:    size,
	}
}

func storeRawCache(absPath string, fi os.FileInfo, raw []byte) {
	if !rawCacheSupported {
		return
	}
	dev, ino, mtimeNS, size := fileStamp(fi)
	cp := make([]byte, len(raw))
	copy(cp, raw)
	rawCacheMu.Lock()
	if len(rawCache) > 512 {
		clear(rawCache)
	}
	rawCache[absPath] = cachedRawEntry{
		dev:     dev,
		ino:     ino,
		mtimeNS: mtimeNS,
		size:    size,
		raw:     cp,
	}
	rawCacheMu.Unlock()
}

// FileMeta is a zero-allocation, cross-process file identity snapshot.
type FileMeta struct {
	Exists  bool
	Dev     uint64
	Ino     uint64
	MtimeNS int64
	Size    int64
}

// StatMeta returns the current (exists, dev, ino, mtime_ns, size) for path with zero heap allocations
// when path is already absolute.
func StatMeta(path string) FileMeta {
	if !filepath.IsAbs(path) {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	fi, err := os.Stat(path)
	if err != nil {
		return FileMeta{}
	}
	dev, ino, mtimeNS, size := fileStamp(fi)
	return FileMeta{
		Exists:  true,
		Dev:     dev,
		Ino:     ino,
		MtimeNS: mtimeNS,
		Size:    size,
	}
}

func isSensitive(path string) bool {
	low := strings.ToLower(filepath.Base(path))
	switch low {
	case "settings.json", "tc.json", "nodes.json",
		"billing.json", "telemetry.json", "local_nic_state.json",
		"traffic_history.json", "quota_state.json", "usage.json",
		"fleet_state.json":
		return true
	}
	for _, tok := range []string{"secret", "token", "cred"} {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

// WithFileLock executes fn under both an in-process mutex and a cross-process flock on path+".lock".
func lockPathCtx(ctx context.Context, absPath string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := canonicalLockKey(absPath)
	pathMuGuard.Lock()
	rm := pathMutexes[key]
	if rm == nil {
		rm = &refMutex{}
		pathMutexes[key] = rm
	}
	rm.refs++
	pathMuGuard.Unlock()

	releaseRef := func() {
		pathMuGuard.Lock()
		rm.refs--
		if rm.refs == 0 {
			delete(pathMutexes, key)
		}
		pathMuGuard.Unlock()
	}

	var stateMu sync.Mutex
	cancelled := false
	acquired := make(chan struct{})
	go func() {
		rm.mu.Lock()
		stateMu.Lock()
		if cancelled {
			stateMu.Unlock()
			rm.mu.Unlock()
			releaseRef()
			return
		}
		stateMu.Unlock()
		close(acquired)
	}()
	select {
	case <-acquired:
		if err := ctx.Err(); err != nil {
			rm.mu.Unlock()
			releaseRef()
			return nil, err
		}
		return func() {
			rm.mu.Unlock()
			releaseRef()
		}, nil
	case <-ctx.Done():
		stateMu.Lock()
		cancelled = true
		stateMu.Unlock()
		select {
		case <-acquired:
			rm.mu.Unlock()
			releaseRef()
		default:
		}
		return nil, ctx.Err()
	}
}

func WithFileLock(path string, fn func(abs string) error) error {
	return withLock(path, fn)
}

func WithFileLockCtx(ctx context.Context, path string, fn func(abs string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	unlockMem, err := lockPathCtx(ctx, abs)
	if err != nil {
		return err
	}
	defer unlockMem()
	unlock, err := lockFileCtx(ctx, abs)
	if err != nil {
		return err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(abs)
}

// ErrNoChange signals UpdateJSON to skip writing to disk when mutate made no edits.
var ErrNoChange = errors.New("store: no change")

// AtomicWriteFile writes raw bytes atomically via temp file + fsync + rename with the requested permissions.
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
	return AtomicWriteFileWithPrepare(path, data, perm, nil)
}

// AtomicWriteFileWithPrepare writes raw bytes atomically via temp file + fsync + chmod +
// optional prepare(tmpPath) hook strictly before rename. If prepare fails, the temp file is
// removed and the target path remains untouched.
func AtomicWriteFileWithPrepare(path string, data []byte, perm os.FileMode, prepare func(tmpPath string) error) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), "."+filepath.Base(abs)+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if !skipFsyncForTest.Load() {
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	if prepare != nil {
		if err := prepare(tmpName); err != nil {
			return err
		}
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return err
	}
	cleanup = false
	invalidateRawCache(abs)
	pathEpochs[pathShard(abs)].Add(1)
	writeEpoch.Add(1)
	return nil
}

func withLock(path string, fn func(abs string) error) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	unlockMem := lockPath(abs)
	defer unlockMem()
	unlock, err := lockFile(abs)
	if err != nil {
		return err
	}
	defer unlock()
	return fn(abs)
}

func writeAtomic(abs string, value any) error {
	_, err := writeAtomicWithMeta(abs, value)
	return err
}

func writeAtomicWithMeta(abs string, value any) (FileMeta, error) {
	raw, err := json.MarshalIndent(value, "", " ")
	if err != nil {
		return FileMeta{}, err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(abs), "."+filepath.Base(abs)+"-*")
	if err != nil {
		return FileMeta{}, err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return FileMeta{}, err
	}
	if !skipFsyncForTest.Load() {
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return FileMeta{}, err
		}
	}
	if err := tmp.Close(); err != nil {
		return FileMeta{}, err
	}
	mode := os.FileMode(0o644)
	if isSensitive(abs) {
		mode = 0o600
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return FileMeta{}, err
	}
	tmpFI, tmpStatErr := os.Stat(tmpName)
	if err := os.Rename(tmpName, abs); err != nil {
		return FileMeta{}, err
	}
	cleanup = false
	var meta FileMeta
	if absFI, serr := os.Stat(abs); serr == nil && tmpStatErr == nil && sameFileStamp(tmpFI, absFI) {
		storeRawCache(abs, absFI, raw)
		meta = fileMetaFromInfo(absFI)
	} else {
		invalidateRawCache(abs)
	}
	pathEpochs[pathShard(abs)].Add(1)
	writeEpoch.Add(1)
	return meta, nil
}

func decodeJSON[T any](raw []byte, fallback T) (T, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fallback, errors.New("unexpected null JSON document")
	}
	var parsed T
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fallback, err
	}
	return parsed, nil
}

// DecodeJSON parses raw JSON bytes strictly, rejecting "null" and malformed payloads.
func DecodeJSON[T any](raw []byte, fallback T) (T, error) {
	return decodeJSON(raw, fallback)
}

// ReadJSONExistingLocked reads and strictly decodes abs while the caller holds WithFileLock on abs.
// Returns (fallback, false, nil) only when the file does not exist on disk.
// Bytes and FileInfo are bound to the same open file descriptor and the pathname is
// revalidated before publishing into rawCache so concurrent external replacements
// cannot poison the cache with stale bytes under a newer inode stamp.
func ReadJSONExistingLocked[T any](abs string, fallback T) (T, bool, error) {
	parsed, _, exists, err := readJSONExistingLockedWithMeta(abs, fallback)
	return parsed, exists, err
}

func readJSONExistingLockedWithMeta[T any](abs string, fallback T) (T, FileMeta, bool, error) {
	f, err := os.Open(abs)
	if os.IsNotExist(err) {
		invalidateRawCache(abs)
		return fallback, FileMeta{}, false, nil
	}
	if err != nil {
		return fallback, FileMeta{}, true, err
	}
	fi, ferr := f.Stat()
	if ferr != nil {
		_ = f.Close()
		return fallback, FileMeta{}, true, ferr
	}
	raw, rerr := io.ReadAll(f)
	_ = f.Close()
	if rerr != nil {
		return fallback, FileMeta{}, true, rerr
	}
	parsed, derr := decodeJSON(raw, fallback)
	if derr != nil {
		return fallback, FileMeta{}, true, derr
	}
	meta := fileMetaFromInfo(fi)
	if curFI, serr := os.Stat(abs); serr == nil && sameFileStamp(fi, curFI) {
		storeRawCache(abs, fi, raw)
		return parsed, meta, true, nil
	}
	invalidateRawCache(abs)
	return parsed, FileMeta{}, true, nil
}

// WriteJSONLocked atomically writes value to abs while the caller holds WithFileLock on abs.
func WriteJSONLocked(abs string, value any) error {
	return writeAtomic(abs, value)
}

// WriteJSONLockedWithMeta atomically writes value to abs and returns the FileMeta
// verified against the renamed temp file (zeroed if pathname raced with replacement).
func WriteJSONLockedWithMeta(abs string, value any) (FileMeta, error) {
	return writeAtomicWithMeta(abs, value)
}

// RenameFileLocked renames absOld to newPath while the caller holds WithFileLock on absOld,
// invalidating cached raw payloads and advancing path epochs.
func RenameFileLocked(absOld, newPath string) error {
	absNew, err := filepath.Abs(newPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(absNew), 0o755); err != nil {
		return err
	}
	if err := os.Rename(absOld, absNew); err != nil {
		return err
	}
	invalidateRawCache(absOld)
	invalidateRawCache(absNew)
	pathEpochs[pathShard(absOld)].Add(1)
	pathEpochs[pathShard(absNew)].Add(1)
	writeEpoch.Add(1)
	return nil
}

// RemoveFileLocked removes abs while the caller holds WithFileLock on abs,
// ignoring non-existence, invalidating rawCache, and advancing path epochs.
func RemoveFileLocked(abs string) error {
	err := os.Remove(abs)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	invalidateRawCache(abs)
	pathEpochs[pathShard(abs)].Add(1)
	writeEpoch.Add(1)
	return nil
}

// readJSON runs under the caller's file lock. Only absence permits initialization.
func readJSON[T any](path string, fallback T) (T, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return fallback, nil
	}
	if err != nil {
		return fallback, err
	}
	return decodeJSON(raw, fallback)
}

// LoadJSONExistingWithMeta reads path and returns the FileMeta bound to the
// exact open file descriptor (zeroed if the pathname raced with replacement).
func LoadJSONExistingWithMeta[T any](path string, fallback T) (T, FileMeta, bool, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return fallback, FileMeta{}, false, err
	}
	if rawCacheSupported {
		if fi, serr := os.Stat(abs); serr == nil {
			dev, ino, mtimeNS, size := fileStamp(fi)
			rawCacheMu.RLock()
			e, ok := rawCache[abs]
			rawCacheMu.RUnlock()
			if ok && e.dev == dev && e.ino == ino && e.mtimeNS == mtimeNS && e.size == size {
				parsed, derr := decodeJSON(e.raw, fallback)
				return parsed, fileMetaFromInfo(fi), true, derr
			}
		} else if os.IsNotExist(serr) {
			invalidateRawCache(abs)
			return fallback, FileMeta{}, false, nil
		}
	}

	out := fallback
	var meta FileMeta
	exists := false
	err = withLock(abs, func(lockedAbs string) error {
		parsed, m, ok, rerr := readJSONExistingLockedWithMeta(lockedAbs, fallback)
		exists = ok
		meta = m
		if rerr != nil {
			return rerr
		}
		out = parsed
		return nil
	})
	return out, meta, exists, err
}

// LoadJSONExisting reads path using a stat-validated (dev, ino, mtime, size) in-memory cache
// on hits and reports whether the file exists on disk.
func LoadJSONExisting[T any](path string, fallback T) (T, bool, error) {
	out, _, exists, err := LoadJSONExistingWithMeta(path, fallback)
	return out, exists, err
}

// LoadJSON reads path using a stat-validated (dev, ino, mtime, size) in-memory cache on hits
// to avoid per-read exclusive flock and disk I/O, falling back to full locked disk read on miss.
func LoadJSON[T any](path string, fallback T) (T, error) {
	out, _, err := LoadJSONExisting(path, fallback)
	return out, err
}

func DumpJSON(path string, value any) error {
	return withLock(path, func(abs string) error {
		return writeAtomic(abs, value)
	})
}

func UpdateJSON[T any](path string, fallback T, mutate func(cur T) (T, error)) (T, error) {
	var updated T
	err := withLock(path, func(abs string) error {
		cur, err := readJSON(abs, fallback)
		if err != nil {
			return err
		}
		next, err := mutate(cur)
		if errors.Is(err, ErrNoChange) {
			updated = next
			return nil
		}
		if err != nil {
			return err
		}
		if err := writeAtomic(abs, next); err != nil {
			return err
		}
		updated = next
		return nil
	})
	return updated, err
}
