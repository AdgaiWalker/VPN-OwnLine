package guard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEvaluateQuota(t *testing.T) {
	if st := EvaluateQuota(50, 100, 75, 85); st.State != "ok" || st.ShouldPause {
		t.Fatalf("expected ok, got %+v", st)
	}
	if st := EvaluateQuota(76, 100, 75, 85); st.State != "warning" || st.ShouldPause {
		t.Fatalf("expected warning, got %+v", st)
	}
	if st := EvaluateQuota(86, 100, 75, 85); st.State != "tripped" || !st.ShouldPause {
		t.Fatalf("expected tripped, got %+v", st)
	}
}

func TestEvaluateQuotaWithSentinel(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "quota-paused")

	if IsQuotaPaused(sentinel) {
		t.Fatalf("expected sentinel to be absent initially")
	}
	st := EvaluateQuotaWithSentinel(20, 100, 75, 85, sentinel)
	if st.State != "ok" || st.Paused || st.ShouldPause {
		t.Fatalf("expected ok/unpaused when sentinel missing, got %+v", st)
	}

	if err := os.WriteFile(sentinel, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !IsQuotaPaused(sentinel) {
		t.Fatalf("expected sentinel to be detected after creation")
	}
	st = EvaluateQuotaWithSentinel(20, 100, 75, 85, sentinel)
	if !st.Paused || !st.ShouldPause || st.State != "tripped" {
		t.Fatalf("expected tripped/paused when sentinel exists, got %+v", st)
	}

	// Verify package-level QuotaPausedPath override works when no explicit path is passed.
	orig := QuotaPausedPath
	QuotaPausedPath = sentinel
	t.Cleanup(func() { QuotaPausedPath = orig })

	if !IsQuotaPaused() {
		t.Fatalf("expected IsQuotaPaused() to use overridden QuotaPausedPath")
	}
	st2 := EvaluateQuotaWithSentinel(10, 100, 75, 85)
	if !st2.Paused || st2.SentinelPath != sentinel {
		t.Fatalf("expected paused with sentinel path %q, got %+v", sentinel, st2)
	}
}
