// Package agent defines the read-only seam shared by harness adapters.
// The views are closed projections. No raw node, log, intent or error text
// can be serialized through these fields.
package agent

import "context"

type ReadOnlyAPI interface {
	Doctor(context.Context) (DoctorView, error)
	Status(context.Context) (StatusView, error)
	Plan(context.Context, string) (PlanView, error)
	Logs(context.Context, int) (LogsView, error)
}

type Executor interface {
	Execute(context.Context, string, Input) Result
}

type DoctorView struct {
	Checked bool `json:"checked"`
}

type StatusView struct {
	Observed bool `json:"observed"`
}

type PlanView struct {
	StepCount int `json:"step_count"`
}

type LogsView struct {
	EventCount int `json:"event_count"`
}
