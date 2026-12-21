package agent

import "context"

// MockReadOnly is stateless. A successful invocation only exercises the
// interface, never a real diagnostic, plan, status check or log read.
type MockReadOnly struct{}

var _ ReadOnlyAPI = MockReadOnly{}

func (MockReadOnly) Doctor(ctx context.Context) (DoctorView, error) {
	return DoctorView{}, ctx.Err()
}

func (MockReadOnly) Status(ctx context.Context) (StatusView, error) {
	return StatusView{}, ctx.Err()
}

func (MockReadOnly) Plan(ctx context.Context, _ string) (PlanView, error) {
	return PlanView{}, ctx.Err()
}

func (MockReadOnly) Logs(ctx context.Context, _ int) (LogsView, error) {
	return LogsView{}, ctx.Err()
}
