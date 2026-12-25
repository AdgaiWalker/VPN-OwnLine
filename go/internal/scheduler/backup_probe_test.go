package scheduler

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvariantI4RunBackupOnceNoLockFileLeak(t *testing.T) {
	dir := t.TempDir()
	sched := New(Options{DataDir: dir, DisableInitialRun: true})
	sched.RunBackupOnce(context.Background())

	backupDir := filepath.Join(dir, ".backups")
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("expected backup snapshot to be created")
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".lock") {
			t.Fatalf("unexpected orphan lock file in .backups: %s", e.Name())
		}
	}
}
