package scheduler

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/core"
	"github.com/AdgaiWalker/VPN-OwnLine/go/internal/guard"
)

func TestRegressionQuotaRecovery(t *testing.T) {
	for _, fail := range []bool{false, true} {
		d := t.TempDir()
		p := filepath.Join(d, "quota-paused")
		var actions []string
		s := New(Options{DataDir: d, QuotaSentinelPath: p, ControlServiceFn: func(_ context.Context, a string) error {
			actions = append(actions, a)
			if fail && len(actions) == 1 {
				return errors.New("mock service unavailable")
			}
			return nil
		}})
		n := core.Node{Name: "local", Host: "192.0.2.10", Local: true, QuotaControlManaged: true, Source: "builtin"}
		run := func(used float64) {
			s.enforceLocalQuotaBreaker(context.Background(), []core.Node{n}, map[string]any{n.Host: map[string]any{"used": used, "total": 100.0}}, 85)
		}
		run(90)
		if fail {
			run(91)
			if strings.Join(actions, ",") != "stop,stop" {
				t.Errorf("failed stop not retried, actions=%v paused=%v", actions, guard.IsQuotaPaused(p))
			}
		} else {
			run(5)
			if strings.Join(actions, ",") != "stop,start" || guard.IsQuotaPaused(p) {
				t.Errorf("90%% -> 5%%, actions=%v paused=%v", actions, guard.IsQuotaPaused(p))
			}
		}
	}
}

func TestQuotaRetryStartAndIgnoreMissingOrUnmanagedSamples(t *testing.T) {
	dir := t.TempDir()
	flag := filepath.Join(dir, "paused")
	calls := []string{}
	s := New(Options{DataDir: dir, QuotaSentinelPath: flag, ControlServiceFn: func(_ context.Context, action string) error {
		calls = append(calls, action)
		if len(calls) == 2 {
			return errors.New("mock transient failure")
		}
		return nil
	}})
	local := core.Node{Host: "a", Local: true, QuotaControlManaged: true}
	run := func(n core.Node, used float64) error {
		return s.enforceLocalQuotaBreaker(context.Background(), []core.Node{n}, map[string]any{"a": map[string]any{"used": used, "total": 100.0}}, 85)
	}
	windows := local
	windows.OS = "windows"
	if err := run(windows, 95); err != nil || len(calls) != 0 {
		t.Fatal("Windows should not be stopped")
	}
	if err := run(local, 90); err != nil {
		t.Fatal(err)
	}
	if err := run(local, 93); err != nil {
		t.Fatal(err)
	}
	if err := run(local, 80); err != nil {
		t.Fatal(err)
	}
	if err := s.enforceLocalQuotaBreaker(context.Background(), []core.Node{local}, map[string]any{}, 85); err != nil {
		t.Fatal(err)
	}
	if err := run(local, 5); err == nil || !guard.IsQuotaPaused(flag) {
		t.Fatal("failed start must leave a retryable pause")
	}
	if err := run(local, 6); err != nil {
		t.Fatal(err)
	}
	if err := run(local, 6); err != nil {
		t.Fatal(err)
	}
	if strings.Join(calls, ",") != "stop,start,start" || guard.IsQuotaPaused(flag) {
		t.Fatalf("unexpected transitions: %v", calls)
	}
}
