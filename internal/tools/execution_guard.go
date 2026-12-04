package tools

import "context"

// executionGuardKey carries an optional run-scoped check that must pass before
// any broker dispatch. The agent binds it to the run's wall-clock budget so
// nested poll and program calls cannot bypass the same boundary as direct tools.
type executionGuardKey struct{}

// WithExecutionGuard returns a context whose broker invocations first call
// guard. A nil guard leaves the context unchanged. The guard must be safe for
// concurrent calls and must not invoke the broker itself.
func WithExecutionGuard(ctx context.Context, guard func() error) context.Context {
	if guard == nil {
		return ctx
	}
	return context.WithValue(ctx, executionGuardKey{}, guard)
}

// CheckExecutionGuard runs the context's dispatch guard, if any.
func CheckExecutionGuard(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	guard, _ := ctx.Value(executionGuardKey{}).(func() error)
	if guard == nil {
		return nil
	}
	return guard()
}
