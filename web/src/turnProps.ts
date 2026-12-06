import type { GoalRunLink, HarnessEvent } from './api';
import type { TurnActions } from './Chat';
import type { TranscriptTurn } from './transcript';
import type { LiveReply } from './timeline';

export interface TurnProps {
  turn: TranscriptTurn;
  goalRuns?: readonly GoalRunLink[];
  events: Record<string, HarnessEvent[]>;
  live: Record<string, LiveReply>;
  acting: Record<string, boolean>;
  actions: TurnActions;
  approvalMode?: string;
  canRewind?: boolean;
  canRetry?: boolean;
  canImplementPlan?: boolean;
  // The run whose approval the composer area is presenting.
  dockedApprovalRunId?: string;
}

// A stream frame changes one run's live reply. Other turns keep their exact
// transcript, event arrays, and action state, so they can bail out before React
// revisits historical Markdown.
export function sameTurnProps(previous: TurnProps, next: TurnProps): boolean {
  if (previous.turn !== next.turn || previous.goalRuns !== next.goalRuns || previous.actions !== next.actions
    || previous.approvalMode !== next.approvalMode || previous.canRewind !== next.canRewind
    || previous.canRetry !== next.canRetry || previous.canImplementPlan !== next.canImplementPlan
    || previous.dockedApprovalRunId !== next.dockedApprovalRunId) return false;
  const rootId = previous.turn.root?.id;
  if ((rootId ? previous.live[rootId] : undefined) !== (rootId ? next.live[rootId] : undefined)) return false;
  for (const run of previous.turn.runs) {
    if (previous.events[run.id] !== next.events[run.id]) return false;
    if (Boolean(previous.acting[run.id]) !== Boolean(next.acting[run.id])) return false;
  }
  return true;
}
