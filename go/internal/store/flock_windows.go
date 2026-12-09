//go:build windows

package store

import (
	"os"
)

func lockFile(path string) (func(), error) {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	return func() {
		_ = f.Close()
	}, nil
}
