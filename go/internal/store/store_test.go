package store

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestAtomicStoreSensitiveModeAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	if err := DumpJSON(settingsPath, map[string]any{"domain": "a.example.com"}); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(settingsPath)
		if err != nil {
			t.Fatal(err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 on settings.json, got %o", st.Mode().Perm())
		}
	}

	counterPath := filepath.Join(dir, "counter.json")
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := UpdateJSON(counterPath, map[string]int{"n": 0}, func(cur map[string]int) (map[string]int, error) {
				cur["n"]++
				return cur, nil
			})
			if err != nil {
				t.Errorf("UpdateJSON error: %v", err)
			}
		}()
	}
	wg.Wait()

	got, err := LoadJSON(counterPath, map[string]int{"n": 0})
	if err != nil {
		t.Fatal(err)
	}
	if got["n"] != 16 {
		t.Fatalf("expected 16, got %d", got["n"])
	}
}
