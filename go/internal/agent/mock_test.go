package agent

import (
	"context"
	"errors"
	"testing"
)

func TestMockReadOnly(t *testing.T) {
	var api ReadOnlyAPI = MockReadOnly{}
	for _, cancelled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		if cancelled {
			cancel()
		}
		d, de := api.Doctor(ctx)
		s, se := api.Status(ctx)
		p, pe := api.Plan(ctx, "example")
		l, le := api.Logs(ctx, 1)
		if d.Checked || s.Observed || p.StepCount != 0 || l.EventCount != 0 {
			t.Fatal("mock reported real observations")
		}
		for _, err := range []error{de, se, pe, le} {
			if !errors.Is(err, ctx.Err()) {
				t.Fatal("mock did not preserve cancellation")
			}
		}
		cancel()
	}
}
