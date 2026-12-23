package storage

import "context"

type provisionalAnswerKey struct{}

type provisionalAnswer struct {
	runID      string
	responseID string
}

// WithProvisionalAnswer identifies the draft final response awaiting the
// current run's Stop decision. It is not a persisted chat message reference.
func WithProvisionalAnswer(ctx context.Context, runID, responseID string) context.Context {
	return context.WithValue(ctx, provisionalAnswerKey{}, provisionalAnswer{runID: runID, responseID: responseID})
}

func ProvisionalAnswer(ctx context.Context, runID string) (string, bool) {
	draft, ok := ctx.Value(provisionalAnswerKey{}).(provisionalAnswer)
	return draft.responseID, ok && draft.runID == runID && draft.responseID != ""
}
