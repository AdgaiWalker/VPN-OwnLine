package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"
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

func TestAtomicStoreConcurrentLockExclusivity(t *testing.T) {
	dir := t.TempDir()
	counterPath := filepath.Join(dir, "settings.json")
	var wg sync.WaitGroup
	const workers = 8
	const perWorker = 15
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < perWorker; j++ {
				_, err := UpdateJSON(counterPath, map[string]int{"count": 0}, func(cur map[string]int) (map[string]int, error) {
					cur["count"]++
					return cur, nil
				})
				if err != nil {
					t.Errorf("concurrent UpdateJSON failed: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	got, err := LoadJSON(counterPath, map[string]int{"count": 0})
	if err != nil {
		t.Fatal(err)
	}
	if got["count"] != workers*perWorker {
		t.Fatalf("expected %d under exclusive lock, got %d", workers*perWorker, got["count"])
	}
}

func TestUpdateRefusesUnreadableOrMalformedDocuments(t *testing.T) {
	for _, raw := range []string{"{", "null", "", "[]"} {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := UpdateJSON(path, map[string]any{}, func(v map[string]any) (map[string]any, error) {
			t.Fatal("mutator reached on invalid input")
			return v, nil
		})
		if err == nil {
			t.Fatal("missing decode error")
		}
		after, err := os.ReadFile(path)
		if err != nil || string(after) != raw {
			t.Fatal("original input lost")
		}
	}
}

func TestWithFileLockNoHashCollisionDeadlockAndZeroLeak(t *testing.T) {
	dir := t.TempDir()
	fileA := filepath.Join(dir, "job_alpha.json")
	shardA := pathShard(fileA)
	var fileB string
	for i := 0; i < 4096; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("nodes_%d.json", i))
		if cand != fileA && pathShard(cand) == shardA {
			fileB = cand
			break
		}
	}
	if fileB == "" {
		t.Fatalf("failed to find distinct path colliding on shard %d", shardA)
	}

	done := make(chan error, 1)
	go func() {
		err := WithFileLock(fileA, func(_ string) error {
			// Nested lock on colliding shard in same goroutine must not self-deadlock.
			if err := WithFileLock(fileB, func(_ string) error {
				return nil
			}); err != nil {
				return err
			}
			// Concurrent lock on colliding shard from another goroutine while fileA is held.
			childErr := make(chan error, 1)
			go func() {
				childErr <- WithFileLock(fileB, func(_ string) error {
					return nil
				})
			}()
			return <-childErr
		})
		done <- err
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("colliding shard WithFileLock failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("deadlock on colliding shard %d (%s vs %s)", shardA, fileA, fileB)
	}

	pathMuGuard.Lock()
	remaining := len(pathMutexes)
	pathMuGuard.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 0 leaked path mutex entries, got %d", remaining)
	}
}

func TestPBT_P9_ConcurrentNestedLocksNoDeadlockAndZeroLeak(t *testing.T) {
	dir := t.TempDir()
	paths := make([]string, 16)
	for i := range paths {
		paths[i] = filepath.Join(dir, fmt.Sprintf("p_%02d.json", i))
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for g := 0; g < 16; g++ {
			wg.Add(1)
			go func(id int) {
				defer wg.Done()
				for step := 0; step < 30; step++ {
					i1 := (id + step*3) % len(paths)
					i2 := (id + step*7 + 1) % len(paths)
					if i1 > i2 {
						i1, i2 = i2, i1
					}
					if i1 == i2 {
						i2 = (i1 + 1) % len(paths)
						if i1 > i2 {
							i1, i2 = i2, i1
						}
					}
					_ = WithFileLock(paths[i1], func(_ string) error {
						return WithFileLock(paths[i2], func(_ string) error {
							return nil
						})
					})
				}
			}(g)
		}
		wg.Wait()
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock in concurrent ordered nested WithFileLock")
	}

	pathMuGuard.Lock()
	remaining := len(pathMutexes)
	pathMuGuard.Unlock()
	if remaining != 0 {
		t.Fatalf("expected 0 leaked path mutex entries, got %d", remaining)
	}
}

func TestUpdateJSONErrNoChangeSkipsWriteAndEpochs(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "state.json")
	if err := DumpJSON(p, map[string]int{"v": 42}); err != nil {
		t.Fatal(err)
	}
	beforeMeta := StatMeta(p)
	beforePathEpoch := PathEpoch(p)
	beforeWriteEpoch := WriteEpoch()

	got, err := UpdateJSON(p, map[string]int{}, func(cur map[string]int) (map[string]int, error) {
		return cur, ErrNoChange
	})
	if err != nil {
		t.Fatalf("UpdateJSON ErrNoChange returned error: %v", err)
	}
	if got["v"] != 42 {
		t.Fatalf("unexpected returned value: %+v", got)
	}
	if afterPathEpoch := PathEpoch(p); afterPathEpoch != beforePathEpoch {
		t.Fatalf("PathEpoch bumped on ErrNoChange: before=%d after=%d", beforePathEpoch, afterPathEpoch)
	}
	if afterWriteEpoch := WriteEpoch(); afterWriteEpoch != beforeWriteEpoch {
		t.Fatalf("WriteEpoch bumped on ErrNoChange: before=%d after=%d", beforeWriteEpoch, afterWriteEpoch)
	}
	if afterMeta := StatMeta(p); afterMeta != beforeMeta {
		t.Fatalf("file metadata changed on ErrNoChange: before=%+v after=%+v", beforeMeta, afterMeta)
	}
}

func TestAtomicWriteFileWithPrepareRunsBeforeRenameAndCleansOnError(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "cfg.txt")
	if err := os.WriteFile(target, []byte("old-content"), 0o644); err != nil {
		t.Fatal(err)
	}

	var seenTmp string
	err := AtomicWriteFileWithPrepare(target, []byte("new-content"), 0o640, func(tmpPath string) error {
		seenTmp = tmpPath
		if tmpPath == target {
			t.Fatal("prepare must receive temp path, not target path")
		}
		live, rerr := os.ReadFile(target)
		if rerr != nil {
			return rerr
		}
		if string(live) != "old-content" {
			t.Fatalf("target mutated before prepare finished: %q", string(live))
		}
		return errors.New("prepare failed")
	})
	if err == nil {
		t.Fatal("expected error when prepare fails")
	}
	if seenTmp == "" {
		t.Fatal("prepare was not called")
	}
	if _, serr := os.Stat(seenTmp); !os.IsNotExist(serr) {
		t.Fatalf("temp file %q was not cleaned up on prepare failure: %v", seenTmp, serr)
	}
	after, rerr := os.ReadFile(target)
	if rerr != nil || string(after) != "old-content" {
		t.Fatalf("target must remain old-content on prepare failure, got %q err=%v", string(after), rerr)
	}

	// Success path calls prepare strictly before rename and publishes new content.
	var okSeenTmp string
	if err := AtomicWriteFileWithPrepare(target, []byte("final-content"), 0o640, func(tmpPath string) error {
		okSeenTmp = tmpPath
		live, rerr := os.ReadFile(target)
		if rerr != nil {
			return rerr
		}
		if string(live) != "old-content" {
			t.Fatalf("target mutated before prepare finished on success path: %q", string(live))
		}
		return nil
	}); err != nil {
		t.Fatalf("unexpected error on success path: %v", err)
	}
	if okSeenTmp == "" || okSeenTmp == target {
		t.Fatalf("unexpected okSeenTmp=%q", okSeenTmp)
	}
	finalRaw, rerr := os.ReadFile(target)
	if rerr != nil || string(finalRaw) != "final-content" {
		t.Fatalf("expected final-content, got %q err=%v", string(finalRaw), rerr)
	}
}
