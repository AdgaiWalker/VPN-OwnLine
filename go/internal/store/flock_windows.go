//go:build windows

package store

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	var ol windows.Overlapped
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &ol); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		var uol windows.Overlapped
		_ = windows.UnlockFileEx(h, 0, 1, 0, &uol)
		_ = f.Close()
	}, nil
}

func lockFileCtx(ctx context.Context, path string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		var ol windows.Overlapped
		err = windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
		if err == nil {
			if cerr := ctx.Err(); cerr != nil {
				var uol windows.Overlapped
				_ = windows.UnlockFileEx(h, 0, 1, 0, &uol)
				_ = f.Close()
				return nil, cerr
			}
			return func() {
				var uol windows.Overlapped
				_ = windows.UnlockFileEx(h, 0, 1, 0, &uol)
				_ = f.Close()
			}, nil
		}
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			_ = f.Close()
			return nil, err
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

const rawCacheSupported = false

func fileStamp(fi os.FileInfo) (dev, ino uint64, mtimeNS, size int64) {
	return 0, 0, fi.ModTime().UnixNano(), fi.Size()
}
