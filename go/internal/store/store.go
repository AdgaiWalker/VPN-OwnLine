package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

var (
	regMu sync.Mutex
	locks = make(map[string]*sync.Mutex)
)

func memLock(absPath string) *sync.Mutex {
	regMu.Lock()
	defer regMu.Unlock()
	m, ok := locks[absPath]
	if !ok {
		m = &sync.Mutex{}
		locks[absPath] = m
	}
	return m
}

func isSensitive(path string) bool {
	low := strings.ToLower(filepath.Base(path))
	if low == "settings.json" || low == "tc.json" || low == "nodes.json" {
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
func WithFileLock(path string, fn func(abs string) error) error {
	return withLock(path, fn)
}

// AtomicWriteFile writes raw bytes atomically via temp file + fsync + rename with the requested permissions.
func AtomicWriteFile(path string, data []byte, perm os.FileMode) error {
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
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return err
	}
	cleanup = false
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
	m := memLock(abs)
	m.Lock()
	defer m.Unlock()
	unlock, err := lockFile(abs)
	if err != nil {
		return err
	}
	defer unlock()
	return fn(abs)
}

func writeAtomic(abs string, value any) error {
	raw, err := json.MarshalIndent(value, "", " ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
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
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if isSensitive(abs) {
		mode = 0o600
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return err
	}
	cleanup = false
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
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return fallback, errors.New("unexpected null JSON document")
	}
	var parsed T
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fallback, err
	}
	return parsed, nil
}

func LoadJSON[T any](path string, fallback T) (T, error) {
	out := fallback
	err := withLock(path, func(abs string) error {
		var err error
		out, err = readJSON(abs, fallback)
		return err
	})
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
