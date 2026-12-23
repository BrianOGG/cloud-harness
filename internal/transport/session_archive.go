package transport

import (
	"context"

	"github.com/BrianOGG/cloud-harness/internal/domain"
)

// stopSessionRuns cancels runs belonging to the target conversation at the
// time of confirmation. Roots are stopped first so their normal cancellation
// path handles children. A run started during this pass is instead reported
// by ArchiveSessionIfIdle; it is not silently stopped.
func (s *Server) stopSessionRuns(ctx context.Context, sessionID string) error {
	if _, err := s.Manager.Store.GetSession(ctx, sessionID); err != nil {
		return err
	}
	runs, err := s.Manager.Store.ListRuns(ctx, sessionID)
	if err != nil {
		return err
	}
	for _, roots := range []bool{true, false} {
		for _, run := range runs {
			if (run.ParentRunID == "") != roots || domain.TerminalRun(run.Status) {
				continue
			}
			if !roots { // Parent cancellation may have already stopped this child.
				current, err := s.Manager.Store.GetRun(ctx, run.ID)
				if err != nil {
					return err
				}
				if domain.TerminalRun(current.Status) {
					continue
				}
			}
			if _, err := s.Manager.Cancel(ctx, run.ID); err != nil {
				// A naturally completed/failed run no longer needs stopping. Do
				// not swallow errors from a cancellation that was only partial.
				if !domain.IsCode(err, domain.CodeConflict) && !domain.IsCode(err, domain.CodeIllegalTransition) {
					return err
				}
				current, readErr := s.Manager.Store.GetRun(ctx, run.ID)
				if readErr != nil || (current.Status != domain.RunCompleted && current.Status != domain.RunFailed) {
					return err
				}
			}
			s.Notify(run.ID)
		}
	}
	return nil
}
