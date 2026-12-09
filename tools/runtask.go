package tools

import "context"

// Fork addition: the engagement of the run box that sent an MCP request. The run-token gate
// (api/runtoken.go) sets it; the MCP server then runs the call against that engagement instead of
// the active one, so run boxes on different engagements can work at the same time.

type runTaskKey struct{}

// WithRunTask returns ctx carrying the run's engagement (task id).
func WithRunTask(ctx context.Context, taskID int64) context.Context {
	return context.WithValue(ctx, runTaskKey{}, taskID)
}

// RunTask returns the run's engagement from ctx, or 0 for a client that is not a run box.
func RunTask(ctx context.Context) int64 {
	id, _ := ctx.Value(runTaskKey{}).(int64)
	return id
}
