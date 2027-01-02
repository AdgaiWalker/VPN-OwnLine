package core

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestApplyTxnCommitPreventsRollback(t *testing.T) {
	ctx := context.Background()
	var undone []string
	var tx Txn

	if err := tx.Do(ctx, "step1", func(context.Context) error { return nil }, func(context.Context) error {
		undone = append(undone, "step1")
		return nil
	}); err != nil {
		t.Fatalf("step1 failed: %v", err)
	}
	if err := tx.Do(ctx, "step2", func(context.Context) error { return nil }, func(context.Context) error {
		undone = append(undone, "step2")
		return nil
	}); err != nil {
		t.Fatalf("step2 failed: %v", err)
	}
	tx.Commit()
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback after commit returned error: %v", err)
	}
	if len(undone) != 0 {
		t.Fatalf("expected no undo after commit, got %v", undone)
	}
	if err := tx.Do(ctx, "after_commit", func(context.Context) error { return nil }, nil); err == nil {
		t.Fatal("expected Do after Commit to return an error")
	}
}

func TestApplyTxnUnwindsLIFOOnStepFailure(t *testing.T) {
	ctx := context.Background()
	var order []string
	errBoom := errors.New("step3 boom")
	var tx Txn

	if err := tx.Do(ctx, "s0", func(context.Context) error {
		order = append(order, "apply:s0")
		return nil
	}, func(context.Context) error {
		order = append(order, "undo:s0")
		return nil
	}); err != nil {
		t.Fatalf("s0 failed: %v", err)
	}
	if err := tx.Do(ctx, "s1", func(context.Context) error {
		order = append(order, "apply:s1")
		return nil
	}, func(context.Context) error {
		order = append(order, "undo:s1")
		return nil
	}); err != nil {
		t.Fatalf("s1 failed: %v", err)
	}
	err := tx.Do(ctx, "s2", func(context.Context) error {
		order = append(order, "apply:s2")
		return errBoom
	}, func(context.Context) error {
		order = append(order, "undo:s2")
		return nil
	})
	if !errors.Is(err, errBoom) {
		t.Fatalf("expected errBoom, got %v", err)
	}
	// Repeating Rollback after Do failure must be a no-op.
	if rbErr := tx.Rollback(ctx); rbErr != nil {
		t.Fatalf("idempotent rollback returned error: %v", rbErr)
	}
	want := []string{"apply:s0", "apply:s1", "apply:s2", "undo:s1", "undo:s0"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("unexpected execution order: got %v want %v", order, want)
	}
}

func TestApplyTxnUnwindsLIFOOnMissingCommit(t *testing.T) {
	ctx := context.Background()
	var undone []string
	run := func() {
		var tx Txn
		defer func() { _ = tx.Rollback(ctx) }()
		_ = tx.Do(ctx, "a", func(context.Context) error { return nil }, func(context.Context) error {
			undone = append(undone, "a")
			return nil
		})
		_ = tx.Do(ctx, "b", func(context.Context) error { return nil }, func(context.Context) error {
			undone = append(undone, "b")
			return nil
		})
		_ = tx.Do(ctx, "c", func(context.Context) error { return nil }, func(context.Context) error {
			undone = append(undone, "c")
			return nil
		})
	}
	run()
	want := []string{"c", "b", "a"}
	if !reflect.DeepEqual(undone, want) {
		t.Fatalf("expected LIFO unwind %v, got %v", want, undone)
	}
}

func TestApplyTxnJoinsAllUndoErrorsAndIsIdempotent(t *testing.T) {
	ctx := context.Background()
	errApply := errors.New("apply failed")
	errUndo0 := errors.New("undo0 failed")
	errUndo1 := errors.New("undo1 failed")
	undoCalls := 0
	var tx Txn

	_ = tx.Do(ctx, "u0", func(context.Context) error { return nil }, func(context.Context) error {
		undoCalls++
		return errUndo0
	})
	_ = tx.Do(ctx, "u1", func(context.Context) error { return nil }, func(context.Context) error {
		undoCalls++
		return errUndo1
	})
	err := tx.Do(ctx, "u2", func(context.Context) error { return errApply }, nil)
	for _, target := range []error{errApply, errUndo0, errUndo1} {
		if !errors.Is(err, target) {
			t.Fatalf("expected joined error to contain %v, got %v", target, err)
		}
	}
	if undoCalls != 2 {
		t.Fatalf("expected 2 undo calls, got %d", undoCalls)
	}
	if rbErr := tx.Rollback(ctx); rbErr != nil {
		t.Fatalf("second Rollback must return nil, got %v", rbErr)
	}
	if undoCalls != 2 {
		t.Fatalf("second Rollback must not re-run undo callbacks, got %d calls", undoCalls)
	}
}

func TestApplyTxnExplicitRollbackIdempotent(t *testing.T) {
	ctx := context.Background()
	calls := 0
	errUndo := errors.New("undo err")
	var tx Txn

	_ = tx.Do(ctx, "x", func(context.Context) error { return nil }, func(context.Context) error {
		calls++
		return errUndo
	})
	if err := tx.Rollback(ctx); !errors.Is(err, errUndo) {
		t.Fatalf("expected errUndo on first Rollback, got %v", err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("expected nil on second Rollback, got %v", err)
	}
	if calls != 1 {
		t.Fatalf("expected undo called exactly once, got %d", calls)
	}
}

func TestApplyTxnRollbackUsesDetachedContextWhenCallerCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var tx Txn
	undoSawLiveCtx := false

	if err := tx.Do(ctx, "s0", func(context.Context) error { return nil }, func(rbCtx context.Context) error {
		undoSawLiveCtx = rbCtx.Err() == nil
		return nil
	}); err != nil {
		t.Fatalf("s0 failed: %v", err)
	}
	cancel()
	errStep := errors.New("cancelled step failed")
	err := tx.Do(ctx, "s1", func(context.Context) error { return errStep }, nil)
	if !errors.Is(err, errStep) {
		t.Fatalf("expected errStep, got %v", err)
	}
	if !undoSawLiveCtx {
		t.Fatal("expected automatic rollback undo to receive detached non-cancelled context")
	}
}
