//go:build !unix

package installer

func diskFreeMB(path string) (uint64, error) {
	return 1024, nil
}
