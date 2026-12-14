//go:build unix

package installer

import "syscall"

func diskFreeMB(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return (st.Bavail * uint64(st.Bsize)) / (1024 * 1024), nil
}
