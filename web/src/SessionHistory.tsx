import { useMemo } from 'react';
import type { GoalRunLink, HarnessEvent, RunView, SessionMessage } from './api';
import { Skeleton } from './components/ui/skeleton';
import { Turn } from './Chat';
import type { TurnActions } from './Chat';
import { projectTranscript } from './transcript';
import type { LiveReply } from './timeline';

const EMPTY_RUNS: readonly RunView[] = [];
const EMPTY_GOAL_RUNS: readonly GoalRunLink[] = [];
const EMPTY_EVENTS: Record<string, HarnessEvent[]> = {};
const EMPTY_LIVE: Record<string, LiveReply> = {};
const EMPTY_ACTING: Record<string, boolean> = {};
const EMPTY_ACTIONS: TurnActions = { respond() {}, addBudget() {}, cancel() {}, inspect() {}, focusAnswer() {}, loadEvents() {} };

export function SessionHistory({ messages, runs = EMPTY_RUNS, goalRuns = EMPTY_GOAL_RUNS, events = EMPTY_EVENTS, live = EMPTY_LIVE, acting = EMPTY_ACTING, actions, approvalMode, canRewind, canRetry, canImplementPlan, dockedApprovalRunId, loading, error, onRefresh, onInspect }: {
  messages: readonly SessionMessage[];
  runs?: readonly RunView[];
  goalRuns?: readonly GoalRunLink[];
  events?: Record<string, HarnessEvent[]>;
  live?: Record<string, LiveReply>;
  acting?: Record<string, boolean>;
  actions?: TurnActions;
  approvalMode?: string;
  canRewind?: boolean;
  canRetry?: boolean;
  canImplementPlan?: boolean;
  dockedApprovalRunId?: string;
  loading: boolean;
  error: string;
  onRefresh: () => void;
  onInspect: (runId: string) => void;
}) {
  const turns = useMemo(() => projectTranscript(messages, runs, events), [messages, runs, events]);
  const turnActions = useMemo(() => actions || { ...EMPTY_ACTIONS, inspect: onInspect }, [actions, onInspect]);
  return (
    <section className="session-history" aria-label="会话历史" aria-busy={loading}>
      {loading && turns.length === 0 && <div className="history-empty space-y-4 text-left" role="status">
        <span className="sr-only">正在加载历史…</span>
        <div className="flex justify-end"><Skeleton className="h-10 w-56 rounded-lg" /></div>
        <div className="space-y-2"><Skeleton className="h-6 w-48 rounded-full" /><Skeleton className="h-16 w-full rounded-lg" /></div>
      </div>}
      {error && <div className="history-error" role="alert"><span>历史加载失败：{error}</span><button type="button" className="button" onClick={onRefresh}>重试</button></div>}
      {!loading && !error && turns.length === 0 && <p className="history-empty">这个会话还没有已保存的消息。</p>}
      {turns.map((turn) => <Turn key={turn.id} turn={turn} goalRuns={goalRuns} events={events} live={live} acting={acting} actions={turnActions} approvalMode={approvalMode} canRewind={canRewind} canRetry={canRetry} canImplementPlan={canImplementPlan} dockedApprovalRunId={dockedApprovalRunId} />)}
    </section>
  );
}
