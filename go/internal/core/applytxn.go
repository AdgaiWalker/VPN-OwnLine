package core

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const defaultRollbackTimeout = 20 * time.Second

// Effect binds a side-effectful step with its explicit inverse operation.
type txnEffect struct {
	Name string
	Undo func(context.Context) error
}

// Txn executes side effects sequentially and unwinds all previously completed
// effects in strict LIFO order whenever a later step fails or Commit is not called.
type Txn struct {
	effects    []txnEffect
	committed  bool
	rolledBack bool
}

// Do runs apply and, if it succeeds, records undo to be invoked on rollback.
// If apply returns an error, all previously recorded effects are immediately
// unwound in LIFO order and any undo errors are preserved via errors.Join.
func (t *Txn) Do(ctx context.Context, name string, apply func(context.Context) error, undo func(context.Context) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if t.committed {
		return errors.New("applytxn: transaction already committed")
	}
	if t.rolledBack {
		return errors.New("applytxn: transaction already rolled back")
	}
	if apply != nil {
		if err := apply(ctx); err != nil {
			// Detach from a cancelled caller context so registered undo effects
			// still have a bounded window to restore prior state.
			rbCtx, rbCancel := context.WithTimeout(context.WithoutCancel(ctx), defaultRollbackTimeout)
			rbErr := t.Rollback(rbCtx)
			rbCancel()
			if rbErr != nil {
				return errors.Join(err, rbErr)
			}
			return err
		}
	}
	if undo != nil {
		t.effects = append(t.effects, txnEffect{Name: name, Undo: undo})
	}
	return nil
}

// Commit finalizes the transaction so subsequent Rollback calls are no-ops.
func (t *Txn) Commit() {
	if t.rolledBack {
		return
	}
	t.committed = true
	t.effects = nil
}

// Rollback unwinds all recorded effects in strict LIFO order, joining every
// undo error via errors.Join. It is a no-op after Commit and idempotent across
// repeated calls.
func (t *Txn) Rollback(ctx context.Context) error {
	if t.committed || t.rolledBack {
		return nil
	}
	t.rolledBack = true
	if ctx == nil {
		ctx = context.Background()
	}
	effects := t.effects
	t.effects = nil
	var errs []error
	for i := len(effects) - 1; i >= 0; i-- {
		eff := effects[i]
		if eff.Undo == nil {
			continue
		}
		if err := eff.Undo(ctx); err != nil {
			if eff.Name != "" {
				errs = append(errs, fmt.Errorf("rollback %s: %w", eff.Name, err))
			} else {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}
