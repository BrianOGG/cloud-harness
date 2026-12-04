import { useMemo } from 'react';
import type { GoalRunLink, HarnessEvent, RunView, SessionMessage } from './api';
import { Skeleton } from './components/ui/skeleton';
import { Turn } from './Chat';
import type { TurnActions } from './Chat';
import { projectTranscript } from './transcript';
import type { LiveReply } from './timeline';

export function SessionHistory({ messages, runs = [], goalRuns = [], events = {}, live = {}, acting = {}, actions, approvalMode, loading, error, onRefresh, onInspect }: {
  messages: readonly SessionMessage[];
  runs?: readonly RunView[];
  goalRuns?: readonly GoalRunLink[];
  events?: Record<string, HarnessEvent[]>;
  live?: Record<string, LiveReply>;
  acting?: Record<string, boolean>;
  actions?: TurnActions;
  approvalMode?: string;
  loading: boolean;
  error: string;
  onRefresh: () => void;
  onInspect: (runId: string) => void;
}) {
  const turns = useMemo(() => projectTranscript(messages, runs, events), [messages, runs, events]);
  const turnActions = actions || { respond() {}, addBudget() {}, cancel() {}, inspect: onInspect, focusAnswer() {}, loadEvents() {} };
  return (
    <section className="session-history" aria-label="会话历史" aria-busy={loading}>
      {loading && turns.length === 0 && <div className="history-empty space-y-4 text-left" role="status">
        <span className="sr-only">正在加载历史…</span>
        <div className="flex justify-end"><Skeleton className="h-10 w-56 rounded-2xl" /></div>
        <div className="space-y-2"><Skeleton className="h-6 w-48 rounded-full" /><Skeleton className="h-16 w-full rounded-xl" /></div>
      </div>}
      {error && <div className="history-error" role="alert"><span>历史加载失败：{error}</span><button type="button" className="button" onClick={onRefresh}>重试</button></div>}
      {!loading && !error && turns.length === 0 && <p className="history-empty">这个会话还没有已保存的消息。</p>}
      {turns.map((turn) => <Turn key={turn.id} turn={turn} goalRuns={goalRuns} events={events} live={live} acting={acting} actions={turnActions} approvalMode={approvalMode} />)}
    </section>
  );
}
