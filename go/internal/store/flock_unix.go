//go:build unix

package store

import (
	"os"
	"syscall"
)

func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

const rawCacheSupported = true

func fileStamp(fi os.FileInfo) (dev, ino uint64, mtimeNS, size int64) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		return uint64(st.Dev), st.Ino, fi.ModTime().UnixNano(), fi.Size()
	}
	return 0, 0, fi.ModTime().UnixNano(), fi.Size()
}
