package provenance

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// Property P3: K concurrent goroutines calling LoadMasterSecret(dir, true) on an
// empty directory must converge to the exact same 32-byte secret with 0600 mode
// and leave zero stray temp files behind.
func TestPBT_P3_LoadMasterSecretConcurrentConvergence(t *testing.T) {
	const trials = 20
	const workers = 16

	for trial := 0; trial < trials; trial++ {
		dir := t.TempDir()
		start := make(chan struct{})
		results := make([][]byte, workers)
		errs := make([]error, workers)

		var wg sync.WaitGroup
		wg.Add(workers)
		for i := 0; i < workers; i++ {
			go func(idx int) {
				defer wg.Done()
				<-start
				results[idx], errs[idx] = LoadMasterSecret(dir, true)
			}(i)
		}
		close(start)
		wg.Wait()

		for i := 0; i < workers; i++ {
			if errs[i] != nil {
				t.Fatalf("trial %d worker %d: LoadMasterSecret error: %v", trial, i, errs[i])
			}
			if len(results[i]) != 32 {
				t.Fatalf("trial %d worker %d: expected 32-byte secret, got %d", trial, i, len(results[i]))
			}
			if !bytes.Equal(results[0], results[i]) {
				t.Fatalf("trial %d: divergent secrets between worker 0 and worker %d", trial, i)
			}
		}

		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("trial %d: ReadDir failed: %v", trial, err)
		}
		if len(entries) != 1 || entries[0].Name() != "master_secret" {
			names := make([]string, len(entries))
			for i, e := range entries {
				names[i] = e.Name()
			}
			t.Fatalf("trial %d: expected only master_secret, found %v", trial, names)
		}

		if runtime.GOOS != "windows" {
			st, err := os.Lstat(filepath.Join(dir, "master_secret"))
			if err != nil {
				t.Fatalf("trial %d: Lstat master_secret failed: %v", trial, err)
			}
			if st.Mode().Perm() != 0o600 {
				t.Fatalf("trial %d: expected 0600 on master_secret, got %o", trial, st.Mode().Perm())
			}
		}
	}
}
