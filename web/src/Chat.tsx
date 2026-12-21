import { Button } from './components/ui/button';
import { Badge } from './components/ui/badge';
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './components/ui/dialog';
import { Popover, PopoverContent, PopoverTrigger } from './components/ui/popover';
import { Skeleton } from './components/ui/skeleton';
import { useToast } from './components/ui/toastContext';
import { memo, useCallback, useEffect, useId, useMemo, useRef, useState } from 'react';
import type { DragEvent, FormEvent, KeyboardEvent, ReactNode, RefObject } from 'react';
import { ApiError, api } from './api';
import type { Budget, BudgetExtension, CompactionJob, GoalRunLink, HarnessEvent, ModelOption, ReasoningEffort, RunView, TraceView } from './api';
import { ApprovalModeMenu } from './ApprovalMode';
import { ApprovalTakeover, type ApprovalDecisionHandler } from './ApprovalTakeover'
import { UserText } from './SecretText'
import { PlanReviewCard } from './PlanReview'
import { ToolCallCard } from './ToolCallCard'
import { QuestionOptions } from './QuestionOptions'
import { MessageFeedback } from './MessageFeedback';
import { ReasoningEffortPicker, type ReasoningPickerHandle } from './ReasoningEffort';
import { pickerCommand } from './skills';
import { approvalModeLabel, approvalOperation, approvalRequestKey, approvalWaitReason, approvalWorkingDirectory, type ApprovalRequest } from './approval';
import { MessageList } from './MessageList';
import { FollowUpTray } from './FollowUpPanel';
import { useFollowUps, type FollowUpContext } from './useFollowUps';
import { SkillInput } from './SkillInput';
import { processReplySegments, replyLaneSegments, turnSummary, workedLabel } from './transcript';
import type { ReplySegment, TranscriptTurn } from './transcript';
import { budgetExtension, getTurnReplyMetrics } from './budget';
import { actionLabels, errorText, isActive, statusName, statusTone } from './format';
import { Icon } from './Icon';
import { RunEventStatus } from './RunEventStatus';
import { Markdown } from './Markdown';
import { buildWork } from './timeline';
import type { WorkItem } from './timeline';
import { runChanges } from './runChangesApi';
import { ToolImage } from './ToolImage';
import { toolImageArtifacts, toolImagePath } from './toolImageArtifacts';
import { startVisiblePolling } from './polling';
import { sameTurnProps } from './turnProps';
import type { TurnProps } from './turnProps';

import { ContextInput, ContextMenu, ReferenceChips, type ModeActions } from './ComposerContext';
import type { WelcomeSuggestion } from './welcome';
import { checkImages, hasReferences, type DraftContext } from './composerAttachments';

const EMPTY_GOAL_RUNS: readonly GoalRunLink[] = [];

const compactionStatus = {
  pending: { label: '排队中', variant: 'warn', description: '压缩请求已提交，正在等待开始。' },
  running: { label: '压缩中', variant: 'blue', description: '正在压缩当前会话的上下文。' },
  done: { label: '已完成', variant: 'ok', description: '上下文压缩完成，可查看摘要。' },
  failed: { label: '失败', variant: 'red', description: '上下文压缩失败，可重试。' },
} as const;

function compactionRequestError(reason: unknown) {
  if (reason instanceof ApiError && reason.status === 409) return '当前会话有活跃运行，请先停止或等待当前运行完成后再压缩。';
  if (reason instanceof ApiError && reason.status === 400) return '当前会话没有可压缩的运行历史，请先完成一轮对话。';
  return `压缩请求失败：${errorText(reason)}`;
}

// One top-bar entry owns the full manual compaction lifecycle. The server may
// reuse an open task, so the returned job id is the only polling identity.
export function CompactionControl({ sessionId, onCompleted }: { sessionId: string; onCompleted?: () => void }) {
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const [job, setJob] = useState<CompactionJob | null>(null);
  const [requesting, setRequesting] = useState(false);
  const [requestError, setRequestError] = useState('');
  const [pollError, setPollError] = useState('');
  const [pollAttempt, setPollAttempt] = useState(0);
  const [summaryOpen, setSummaryOpen] = useState(false);
  const requestInFlight = useRef(false);
  const completedJobs = useRef(new Set<string>());
  const alive = useRef(true);
  const onCompletedRef = useRef(onCompleted);

  useEffect(() => {
    alive.current = true;
    return () => { alive.current = false; };
  }, []);
  useEffect(() => { onCompletedRef.current = onCompleted; }, [onCompleted]);

  const acceptJob = useCallback((next: CompactionJob) => {
    if (!alive.current) return;
    setJob(next);
    setPollError('');
    if (next.status === 'done' && !completedJobs.current.has(next.id)) {
      completedJobs.current.add(next.id);
      toast.show('上下文压缩完成');
      onCompletedRef.current?.();
    }
  }, [toast]);

  const start = useCallback(async () => {
    if (requestInFlight.current || (job && (job.status === 'pending' || job.status === 'running'))) return;
    requestInFlight.current = true;
    setRequesting(true);
    setRequestError('');
    setPollError('');
    try {
      acceptJob(await api.compactSession(sessionId));
    } catch (reason) {
      if (alive.current) setRequestError(compactionRequestError(reason));
    } finally {
      if (alive.current) {
        requestInFlight.current = false;
        setRequesting(false);
      }
    }
  }, [acceptJob, job, sessionId]);

  const retry = useCallback(async () => {
    if (!job || job.status !== 'failed' || requestInFlight.current) return;
    requestInFlight.current = true;
    setRequesting(true);
    setRequestError('');
    setPollError('');
    try {
      acceptJob(await api.retryCompaction(job.id));
    } catch (reason) {
      if (alive.current) setRequestError(compactionRequestError(reason));
    } finally {
      if (alive.current) {
        requestInFlight.current = false;
        setRequesting(false);
      }
    }
  }, [acceptJob, job]);

  const jobId = job?.id;
  const jobStatus = job?.status;
  const compacting = jobStatus === 'pending' || jobStatus === 'running';
  useEffect(() => {
    if (!jobId || (jobStatus !== 'pending' && jobStatus !== 'running')) return;
    const controller = new AbortController();
    return startVisiblePolling(async () => {
      try {
        const next = await api.getCompaction(jobId, controller.signal);
        if (controller.signal.aborted) return;
        acceptJob(next);
      } catch (reason) {
        if (!controller.signal.aborted) setPollError(`压缩状态读取失败：${errorText(reason)}`);
      }
    }, 800, { immediate: true, initialDelayMs: 400 });
  }, [acceptJob, jobId, jobStatus, pollAttempt]);

  // Keep the trigger available while a job runs so the status popover can be
  // reopened after the user closes it. Only submission itself is disabled.
  const disabled = requesting;
  const status = jobStatus ? compactionStatus[jobStatus] : undefined;
  const title = requesting ? '正在提交压缩请求…'
    : compacting ? (pollError ? '压缩状态待确认，点击查看' : '上下文压缩正在进行，请等待完成')
      : '压缩当前会话上下文';
  const label = requesting ? '提交中…' : compacting ? (pollError ? '查看状态' : '压缩中…') : jobStatus === 'done' ? '再次压缩' : '压缩上下文';
  const retryAction = job?.status === 'failed' ? retry : start;

  return (
    <>
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <Button type="button" variant="ghost" size="icon" aria-label="更多操作" title={requesting || compacting ? title : '更多操作'}>
            <Icon name={requesting || compacting ? 'loading' : 'more'} size={16} />
          </Button>
        </PopoverTrigger>
        <PopoverContent align="end" className="w-[min(360px,calc(100vw-24px))] rounded-md p-0">
          <div className="topbar-menu" role="menu" aria-label="更多操作">
            <button type="button" role="menuitem" className="topbar-menu-item" aria-label="压缩上下文" title={title} disabled={disabled}
              onClick={() => { if ((!job || jobStatus === 'done') && !requestError && !pollError && !requesting) void start(); }}>
              <Icon name={disabled || compacting ? 'loading' : 'archive'} size={14} />
              <span>{label}</span>
            </button>
          </div>
          {(job || requesting || requestError || pollError) && <section className="border-t border-border p-4" aria-label="上下文压缩状态">
            <div className="flex items-start justify-between gap-3">
              <div className="min-w-0 space-y-1">
                <div className="flex items-center gap-2">
                  <h2 className="text-sm font-semibold text-foreground">压缩上下文</h2>
                  {status && <Badge variant={status.variant}>{status.label}</Badge>}
                </div>
                <p className="text-xs leading-relaxed text-muted-foreground">{status?.description || '手动压缩当前会话的上下文。'}</p>
              </div>
              <Button type="button" variant="ghost" size="icon" aria-label="关闭压缩状态" title="关闭压缩状态" onClick={() => setOpen(false)}>
                <Icon name="close" size={14} />
              </Button>
            </div>
            <div className="mt-4 space-y-3">
              {requesting && <div className="space-y-2" role="status" aria-label="正在提交压缩请求">
                <Skeleton className="h-3 w-4/5" />
                <Skeleton className="h-3 w-3/5" />
              </div>}
              {compacting && !pollError && <div className="space-y-2" role="status">
                <div className="flex items-center gap-2 text-sm text-foreground"><Icon name="loading" size={14} /><span>{jobStatus === 'pending' ? '等待压缩开始…' : '正在压缩上下文…'}</span></div>
                <Skeleton className="h-3 w-full" />
                <Skeleton className="h-3 w-2/3" />
                <p className="text-xs leading-relaxed text-muted-foreground">完成后会自动刷新会话历史与运行列表，不会修改草稿或会话模型偏好。</p>
              </div>}
              {jobStatus === 'done' && <div className="space-y-3" role="status">
                <div className="flex items-center gap-2 text-sm text-foreground"><Icon name="check" size={14} /><span>压缩完成</span></div>
                {job?.result && <p className="line-clamp-3 whitespace-pre-wrap break-words text-xs leading-relaxed text-secondary-foreground">{job.result}</p>}
                <Button type="button" variant="secondary" onClick={() => { setOpen(false); setSummaryOpen(true); }}><Icon name="eye" size={14} />查看摘要</Button>
              </div>}
              {jobStatus === 'failed' && <div className="space-y-3" role="alert">
                <p className="whitespace-pre-wrap break-words text-sm text-destructive">{job?.last_error || '上下文压缩失败，请重试。'}</p>
                {!requestError && <Button type="button" variant="secondary" disabled={requesting} onClick={() => void retry()}>{requesting ? '提交中…' : '重试压缩'}</Button>}
              </div>}
              {requestError && <div className="space-y-3" role="alert">
                <p className="whitespace-pre-wrap break-words text-sm text-destructive">{requestError}</p>
                <Button type="button" variant="secondary" disabled={requesting} onClick={() => void retryAction()}>{requesting ? '提交中…' : '重试压缩'}</Button>
              </div>}
              {pollError && <div className="space-y-3" role="alert">
                <p className="whitespace-pre-wrap break-words text-sm text-destructive">{pollError}</p>
                <Button type="button" variant="secondary" onClick={() => { setPollError(''); setPollAttempt(value => value + 1); }}>重新读取状态</Button>
              </div>}
            </div>
          </section>}
        </PopoverContent>
      </Popover>
      <Dialog open={summaryOpen} onOpenChange={setSummaryOpen}>
        <DialogContent className="rounded-md p-0">
          <DialogHeader className="flex-row items-start justify-between gap-3 p-4 pb-0">
            <div className="space-y-1">
              <DialogTitle>压缩摘要</DialogTitle>
              <DialogDescription className="sr-only">当前会话的上下文压缩摘要</DialogDescription>
            </div>
            <DialogClose asChild><Button type="button" variant="ghost" size="icon" aria-label="关闭压缩摘要"><Icon name="close" size={14} /></Button></DialogClose>
          </DialogHeader>
          <div className="max-h-[60dvh] overflow-y-auto p-4">
            {job?.result ? <Markdown text={job.result} /> : <p className="text-sm text-muted-foreground">压缩完成，但没有返回摘要。</p>}
          </div>
          <DialogFooter className="border-t border-border p-4"><DialogClose asChild><Button type="button">关闭</Button></DialogClose></DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}

export interface TurnActions {
  implementPlan?: (run: RunView) => void;
  revisePlan?: (run: RunView, feedback: string) => void;
  rewind?: (run: RunView) => void;
  retry?: (run: RunView) => void;
  respond: (runId: string, body: { decision?: string; answer?: string }) => void;
  addBudget: (runId: string, extension: BudgetExtension) => void;
  cancel: (runId: string) => void;
  inspect: (runId: string, tab?: 'changes' | 'trace') => void;
  focusAnswer: (runId: string) => void;
  loadEvents: (run: RunView) => void;
}

type ToolCall = { id: string; provider_call_id?: string; name: string; status: string; arguments?: unknown; result?: { ok: boolean; data?: unknown } };

const toolVerbs: [RegExp, string][] = [
  [/read|view|cat|open/i, '读取'],
  [/write|edit|patch|create|replace|delete|restore/i, '编辑'],
  [/search|grep|glob|find|list|ls/i, '搜索'],
  [/run|exec|shell|bash|command|terminal|script|program/i, '运行'],
  [/delegate|task|agent/i, '委派'],
  [/fetch|http|web|browse/i, '访问'],
];

function toolDetail(call: ToolCall | undefined) {
  const input = call?.arguments;
  if (!input || typeof input !== 'object') return '';
  const fields = input as Record<string, unknown>;
  for (const key of ['command', 'path', 'file', 'pattern', 'query', 'url', 'name']) {
    if (typeof fields[key] === 'string' && fields[key]) return fields[key] as string;
  }
  return '';
}

// Rows follow the reference step list: a short verb, then a monospaced detail.
function WorkRow({ item, call, onInspect }: { item: WorkItem; call?: ToolCall; onInspect?: () => void }) {
  if (item.kind === 'model') {
    return <li className="work-row"><b>{actionLabels[item.action] || item.action || '思考'}</b><span>{item.inputTokens + item.outputTokens} tokens · {item.latencyMs} ms</span></li>;
  }
  if (item.kind === 'tool') {
    if (call) return <li className="work-row tool-work-row"><ToolCallCard call={call} onInspect={onInspect} /></li>;
    const name = item.name || '未知工具';
    const detail = toolDetail(call);
    const done = ['COMPLETED', 'SUCCEEDED', 'OK'].includes(item.status);
    return <li className="work-row" title={name}>
      <b>{toolVerbs.find(([pattern]) => pattern.test(name))?.[1] || '调用'}</b>
      <span>{detail ? name + ' ' + detail : name}</span>
      {!done && <em className={'tone-' + statusTone(item.status)}>{statusName(item.status)}</em>}
    </li>;
  }
  if (item.kind === 'child') {
    return <li className="work-row"><b>委派</b><span>{item.agent || '子任务'}</span><em className={'tone-' + statusTone(item.status)}>{statusName(item.status)}</em></li>;
  }
  return <li className="work-row"><b>{item.label}</b></li>;
}

type ChangeSummary = { files: number; lines?: { add: number; del: number } };
const changeCache = new Map<string, Promise<ChangeSummary | null>>();

function changeStats(id: string) {
  let known = changeCache.get(id);
  if (!known) {
    const signal = new AbortController().signal;
    known = runChanges.list(id, signal).then((list) => {
      const files = list.batches.flatMap(batch => batch.files);
      if (!files.length) return null;
      const count = new Set(files.map(file => file.path)).size;
      let add = 0, del = 0;
      for (const file of files) {
        if (!file.lines || list.incomplete) return { files: count };
        add += file.lines.added;
        del += file.lines.deleted;
      }
      return { files: count, lines: { add, del } };
    }).catch(() => { changeCache.delete(id); return null; });
    if (changeCache.size >= 128) changeCache.delete(changeCache.keys().next().value!);
    changeCache.set(id, known);
  }
  return known;
}

// The reference "N files changed +a -d · Review" card; opens the run's changes.
function ChangesCard({ runId, onOpen }: { runId: string; onOpen: () => void }) {
  const [stats, setStats] = useState<ChangeSummary | null>(null);
  useEffect(() => {
    let current = true;
    void changeStats(runId).then((value) => { if (current) setStats(value); });
    return () => { current = false; };
  }, [runId]);
  if (!stats) return null;
  return <button type="button" className="changes" onClick={onOpen}>
    <Icon name="file" size={18} /><span>{stats.files} 个文件已更改</span>
    {stats.lines && <><span className="plus-n">+{stats.lines.add}</span><span className="minus-n">-{stats.lines.del}</span></>}
    <span className="pill">审查</span>
  </button>;
}

export function ProcessCall({ runId, call }: { runId: string; call: ToolCall }) {
  const [open, setOpen] = useState(false);
  const images = toolImageArtifacts(call.result?.data);
  return <details className="process-call" onToggle={(event) => setOpen(event.currentTarget.open)}>
    <summary><code>{call.name}</code> · {statusName(call.status)}</summary>
    <p className="process-note">调用 {call.id}</p>
    {open && images.map((artifact) => <ToolImage key={toolImagePath(runId, artifact.id)} runId={runId} artifact={artifact} toolName={call.name} />)}
    {call.arguments !== undefined && <><strong>参数</strong><pre>{JSON.stringify(call.arguments, null, 2)}</pre></>}
    {call.result !== undefined && <><strong>结果</strong><pre>{JSON.stringify(call.result, null, 2)}</pre></>}
  </details>;
}

const WorkBlock = memo(function WorkBlock({ turn, events, processReplies, acting, actions, approvalMode }: { turn: TranscriptTurn; events: Record<string, HarnessEvent[]>; processReplies: ReplySegment[]; acting: Record<string, boolean>; actions: TurnActions; approvalMode?: string }) {
  const inProgress = turn.runs.some((run) => !['COMPLETED', 'FAILED', 'CANCELLED'].includes(run.status));
  const [expansion, setExpansion] = useState({ inProgress, open: inProgress });
  // Only a lifecycle transition resets the toggle. Live/version refreshes keep
  // manual choices; finishing also collapses a process opened while running.
  if (expansion.inProgress !== inProgress) {
    setExpansion({ inProgress, open: inProgress });
  }
  const open = expansion.open;
  const [traces, setTraces] = useState<Record<string, { data?: TraceView; error?: string }>>({});
  const [retry, setRetry] = useState(0);
  const eventVersions = useRef(new Map<string, number>());
  const loadEvents = actions.loadEvents;
  useEffect(() => {
    if (!open) {
      eventVersions.current.clear();
      return;
    }
    for (const run of turn.runs) {
      if (eventVersions.current.get(run.id) === run.version) continue;
      eventVersions.current.set(run.id, run.version);
      loadEvents(run);
    }
  }, [open, turn.runs, loadEvents]);
  const versions = JSON.stringify(turn.runs.map((run) => [run.id, run.version]));
  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    for (const [id] of JSON.parse(versions) as [string, number][]) {
      api.getTrace(id).then((data) => {
        if (!cancelled) setTraces((previous) => ({ ...previous, [id]: { data } }));
      }).catch((reason: unknown) => {
        if (!cancelled) setTraces((previous) => ({ ...previous, [id]: { error: errorText(reason) } }));
      });
    }
    return () => { cancelled = true; };
  }, [open, versions, retry]);
  const status = turn.root?.status || '';
  const primary = turn.root || turn.runs[0];
  const active = turn.runs.filter(isActive);
  return (
    <div className={'work ' + (open ? 'open' : '')}>
      <div className="work-status-row">
        <button type="button" className="work-toggle" aria-expanded={open} onClick={() => setExpansion({ inProgress, open: !open })}>
          {(status === 'COMPLETED' || status === 'RUNNING') && <span className={`dot ${status === 'RUNNING' ? 'tone-run' : 'tone-ok'}`} aria-hidden="true" />}
          {status !== 'COMPLETED' && status !== 'RUNNING' && <span className={'work-state tone-' + statusTone(status)}><Icon name={status === 'WAITING' ? 'question' : 'alert'} /></span>}
          <span className={'work-summary' + (status === 'RUNNING' ? ' shimmer' : '')} title={turnSummary(turn)}>{workedLabel(turn)}</span><span className="work-caret"><Icon name="right" /></span>
        </button>
        {active.filter((run) => approvalMode && run.approval_mode && run.approval_mode !== approvalMode).map((run) => {
          const description = (run.parent_id ? '子任务' : '本轮') + '使用「' + approvalModeLabel(run.approval_mode) + '」，下一轮为「' + approvalModeLabel(approvalMode) + '」。当前选择不会改变本轮。';
          return <span key={run.id} className="mode-difference" role="img" tabIndex={0} title={description} aria-label={description}><Icon name="shield" /><span className="mode-tooltip" aria-hidden="true">{description}</span></span>;
        })}
        {active.length > 0 && <div className="turn-actions">
          {primary && <button type="button" className="icon-button" aria-label="运行详情" title="运行详情" onClick={() => actions.inspect(primary.id)}><Icon name="panel" size={14} /></button>}
          {active.map((run, index) => {
            const label = run.parent_id ? '取消子任务 ' + (index + 1) : '取消运行';
            return <button key={run.id} type="button" className="icon-button" aria-label={label} title={label} disabled={acting[run.id]} onClick={() => actions.cancel(run.id)}><Icon name="stop" /></button>;
          })}
        </div>}
      </div>
      {open && <div className="turn-process" aria-label="本轮过程审计">
        {turn.runs.map((run, index) => {
          const log = events[run.id] || [];
          const work = buildWork(log);
          const trace = traces[run.id];
          const calls = (trace?.data?.run?.steps || []).flatMap((step) => (step.batches || []).flatMap((batch) => batch.calls || []));
          const remaining = [...calls];
          const matchCall = (callId: string, name: string, status: string) => {
            const at = callId
              ? remaining.findIndex((call) => call.provider_call_id === callId && call.name === name)
              : remaining.findIndex((call) => !call.provider_call_id && call.name === name && call.status === status);
            return at >= 0 ? remaining.splice(at, 1)[0] : undefined;
          };
          const hasAudit = calls.length > 0 || log.length > 0 || Boolean(trace?.error);
          return <section className="process-run" key={run.id}>
            <h3>{run.parent_id ? '子任务 ' + (index + 1) : '本轮'} · {statusName(run.status)}</h3>
            {work.items.length > 0 && <ol className="work-list">{work.items.map((item) => <WorkRow key={item.kind + '-' + item.seq + '-' + (item.kind === 'tool' ? item.key : '')} item={item} call={item.kind === 'tool' ? matchCall(item.callId, item.name, item.status) : undefined} onInspect={() => actions.inspect(run.id)} />)}</ol>}
            {trace?.error && <p className="history-error" role="alert">工具明细加载失败：{trace.error}<Button type="button" variant="ghost" onClick={() => setRetry((value) => value + 1)}>重试工具明细</Button></p>}
            {!trace && !work.items.length && <p className="process-note" role="status">正在加载工具参数与结果…</p>}
            {hasAudit && <details className="process-audit">
              <summary>明细{calls.length ? ' · ' + calls.length + ' 次调用' : ''}{log.length ? ' · ' + log.length + ' 条事件' : ''}</summary>
              {remaining.map((call) => <ProcessCall key={call.id} runId={run.id} call={call} />)}
              {log.length > 0 && <details className="process-event-log"><summary>事件 · {log.length} 条</summary><ol>{log.map((event) => <li key={event.seq}><code>#{event.seq} {event.type}</code><pre>{event.data}</pre></li>)}</ol></details>}
              <RunEventStatus run={run} count={log.length} retry={() => actions.loadEvents(run)} />
            </details>}
            {run.id !== primary?.id && <Button type="button" variant="ghost" onClick={() => actions.inspect(run.id)}><Icon name="panel" size={14} /><span>子任务详情</span></Button>}
          </section>;
        })}
        {processReplies.length > 0 && <div className="process-replies" aria-label="本轮中间回复">
          {processReplies.map((segment) => <div key={segment.key} className="process-reply-segment" data-segment-id={segment.key} data-message-id={segment.messageId}><Markdown text={segment.text} /></div>)}
        </div>}
        {turn.process.length > 0 && <details className="process-audit">
          <summary>过程记录 · {turn.process.length} 条</summary>
          <MessageList messages={turn.process} />
        </details>}
      </div>}
    </div>
  );
});

function ReconciliationCard({ run, acting, actions }: { run: RunView; acting: boolean; actions: TurnActions }) {
  const [retry, setRetry] = useState(0);
  const [legacyCalls, setLegacyCalls] = useState<RunView['unknown_invocations']>();
  const [failure, setFailure] = useState('');
  const hasContext = Boolean(run.unknown_invocations?.length);
  useEffect(() => {
    if (hasContext) return;
    // Older servers expose calls in the trace only. Use the batch this decision affects.
    const ctl = new AbortController();
    api.getTrace(run.id, ctl.signal).then(({ run: trace }) => {
      if (ctl.signal.aborted) return;
      const batch = trace.steps?.flatMap(step => step.batches || []).at(-1);
      const unknown = batch?.calls?.filter(call => call.status === 'UNKNOWN');
      if (trace.id !== run.id || !unknown?.length) throw new Error('未找到等待核对的工具调用');
      setLegacyCalls(unknown.map(call => ({ invocation_id: call.id, tool: call.name, arguments: call.arguments })));
    }).catch(reason => { if (!ctl.signal.aborted) setFailure(errorText(reason)); });
    return () => ctl.abort();
  }, [hasContext, run.id, retry]);
  const calls = hasContext ? run.unknown_invocations : legacyCalls;
  const disabled = acting || !calls?.length;
  return <div className="wait-card" role="group" aria-label="等待确认工具结果">
    <div className="wait-head"><Icon name="alert" /><strong>工具调用的结果未知</strong></div>
    {calls?.map(call => <div key={call.invocation_id}>
      <code className="wait-operation">{approvalOperation(call)}</code>
      <p className="process-note">工具 <code>{call.tool || call.name || '未记录'}</code> · 调用 <code>{call.invocation_id}</code></p>
      {call.arguments !== undefined && <details className="wait-details"><summary>参数</summary><pre className="wait-args">{JSON.stringify(call.arguments, null, 2)}</pre></details>}
    </div>)}
    {!calls && (failure ? <div role="alert">{failure} <Button type="button" variant="ghost" onClick={() => { setFailure(''); setRetry(value => value + 1); }}>重新读取调用</Button></div>
      : <p role="status">正在读取待核对的调用…</p>)}
    <p className="wait-text">请核对实际结果。{(calls?.length || 0) > 1 ? '决定将应用于以上所有调用。' : ''}确认后继续运行，工具不会自动重试。</p>
    <div className="wait-actions">
      <Button type="button" disabled={disabled} onClick={() => actions.respond(run.id, { decision: 'reconcile_fail' })}>标记失败</Button>
      <Button type="button" variant="primary" disabled={disabled} onClick={() => actions.respond(run.id, { decision: 'reconcile_success' })}>标记成功</Button>
    </div>
  </div>;
}

function durationInputError(value: string): string {
  const seconds = Number(value);
  return value.trim() && Number.isSafeInteger(seconds) && seconds > 0 ? '' : '请输入大于 0 的整数秒数';
}

function DurationBudgetForm({ run, acting, actions }: { run: RunView; acting: boolean; actions: TurnActions }) {
  const [seconds, setSeconds] = useState('');
  const [error, setError] = useState('');
  const inputId = useId();
  const errorId = `${inputId}-error`;
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (acting) return;
    const nextError = durationInputError(seconds);
    setError(nextError);
    if (nextError) return;
    actions.addBudget(run.id, { extra_duration_seconds: Number(seconds) });
  };
  return (
    <form className="space-y-2" onSubmit={submit} noValidate>
      <label htmlFor={inputId} className="block text-xs font-medium text-secondary-foreground">增加运行时长（秒）</label>
      <div className="flex flex-wrap items-center gap-2">
        <input
          id={inputId}
          name="extra_duration_seconds"
          type="number"
          inputMode="numeric"
          min={1}
          step={1}
          required
          value={seconds}
          disabled={acting}
          aria-invalid={Boolean(error)}
          aria-describedby={error ? errorId : undefined}
          className="h-9 min-w-32 flex-1 rounded-sm border border-border bg-background px-3 text-sm text-foreground focus-visible:border-ring"
          onChange={(event) => {
            const value = event.currentTarget.value;
            setSeconds(value);
            if (error) setError(durationInputError(value));
          }}
          onBlur={() => setError(durationInputError(seconds))}
        />
        <Button type="submit" variant="primary" disabled={acting}>{acting ? '提交中…' : '增加运行时长并继续'}</Button>
      </div>
      {error && <p id={errorId} role="alert" className="text-xs text-destructive">{error}</p>}
    </form>
  );
}

export function WaitCard({ run, acting, actions, docked = false, questionVisible = false }: { run: RunView; acting: boolean; actions: TurnActions; docked?: boolean; questionVisible?: boolean }) {
  const pending = run.pending_invocation;
  if (run.wait_reason === 'APPROVAL') {
    if (!pending) return <div className="wait-card" role="status">正在同步待批操作…</div>;
    const args = pending.arguments && typeof pending.arguments === 'object' && !Array.isArray(pending.arguments) ? pending.arguments as Record<string, unknown> : {};
    const cwd = approvalWorkingDirectory(run.workspace, args.cwd);
    // The composer area already shows this request with its details and buttons.
    if (docked) return (
      <div className="wait-card wait-card-docked" role="status">
        <div className="wait-head"><Badge variant="warn"><Icon name="shield" size={14} />需要你的批准</Badge><span className="wait-docked-hint">在下方批准或拒绝</span></div>
      </div>
    );
    return (
      <div className="wait-card" role="group" aria-label="等待审批">
        <div className="wait-head"><Badge variant="warn"><Icon name="shield" size={14} />需要你的批准</Badge>{pending.tool && <code>{pending.tool}</code>}</div>
        <code className="wait-operation" tabIndex={0}>{approvalOperation(pending)}</code>
        {cwd && <p className="wait-cwd">工作目录 <code>{cwd}</code></p>}
        <p className="wait-text">{approvalWaitReason()}</p>
        {(pending?.warnings ?? []).map((warning) => <p key={warning} className="wait-warning" role="alert"><Icon name="alert" size={14} />{warning}</p>)}
        {pending.arguments !== undefined && <details className="wait-details"><summary>详情</summary><pre className="wait-args">{JSON.stringify(pending.arguments, null, 2)}</pre></details>}
        <div className="wait-actions">
          <Button type="button" disabled={acting} onClick={() => actions.respond(run.id, { decision: 'deny' })}>拒绝</Button>
          <Button type="button" variant="primary" disabled={acting} onClick={() => actions.respond(run.id, { decision: 'approve' })}>{acting ? '提交中…' : '批准并继续'}</Button>
        </div>
      </div>
    );
  }
  if (run.wait_reason === 'USER') {
    return (
      <div className="question">
        {!questionVisible && run.question && <div className="current-question"><Markdown text={run.question} /></div>}
        {run.question && <QuestionOptions question={run.question} disabled={acting} onAnswer={answer => actions.respond(run.id, { answer })} />}
        <p className="question-hint">
          <Icon name="question" size={14} /><span>等待你的回答</span>
          <Button type="button" variant="ghost" disabled={acting} onClick={() => actions.focusAnswer(run.id)}>回答这个问题</Button>
        </p>
      </div>
    );
  }
  if (run.wait_reason === 'BUDGET') {
    if (run.wait_kind === 'duration' || run.limit_kind === 'duration') {
      const maxDuration = run.budget.max_duration_sec ?? 0;
      return (
        <div className="wait-card" role="group" aria-label="等待补充运行时长">
          <div className="wait-head"><Badge variant="warn"><Icon name="alert" size={14} />运行时长已达上限</Badge></div>
          <p className="wait-text">运行已暂停，进度不会丢失。{maxDuration > 0 ? `当前上限为 ${maxDuration.toLocaleString('en-US')} 秒。` : ''}补充运行时长后继续。</p>
          <DurationBudgetForm run={run} acting={acting} actions={actions} />
        </div>
      );
    }
    const { title, label, extension } = budgetExtension(run.budget);
    return (
      <div className="wait-card" role="group" aria-label="等待补充预算">
        <div className="wait-head"><Badge variant="warn"><Icon name="alert" size={14} />{title}</Badge></div>
        <p className="wait-text">运行已暂停，进度不会丢失。补充预算后继续。</p>
        <div className="wait-actions"><Button type="button" variant="primary" disabled={acting} onClick={() => actions.addBudget(run.id, extension)}>{label}</Button></div>
      </div>
    );
  }
  if (run.wait_reason === 'RECONCILIATION') {
    return <ReconciliationCard key={`${run.id}:${run.version}`} run={run} acting={acting} actions={actions} />;
  }
  return null;
}

function TurnMetrics({ budget }: { budget?: Budget }) {
  const metrics = getTurnReplyMetrics(budget);
  if (!metrics) return null;
  return (
    <span className="turn-metrics" aria-label="本轮用量统计" title={metrics.tooltip}>
      {metrics.items.map((item, index) => (
        <span key={item} className="turn-metric-item">
          {index > 0 && <span className="turn-metric-sep" aria-hidden="true">·</span>}
          <span>{item}</span>
        </span>
      ))}
    </span>
  );
}

function RunFailure({ message, retry }: { message: string; retry?: () => void }) {
  let reason = message;
  const start = message.indexOf('{');
  if (start >= 0) {
    try {
      const body = JSON.parse(message.slice(start, message.lastIndexOf('}') + 1));
      const detail = body?.error?.message ?? body?.message ?? body?.error;
      reason = typeof detail === 'string' ? detail : '模型服务请求失败';
    } catch { reason = message.slice(0, start).trim() || '模型服务请求失败'; }
  }
  return <div className="run-error" role="alert">
    <strong>{reason}</strong>
    {retry && <Button type="button" variant="outline" onClick={retry}>重试本轮</Button>}
    {reason !== message && <details><summary>原始错误</summary><pre>{message}</pre></details>}
  </div>;
}

export const Turn = memo(function Turn({ turn, goalRuns = EMPTY_GOAL_RUNS, events, live, acting, actions, approvalMode, canRewind = Boolean(actions.rewind), canRetry = Boolean(actions.retry), canImplementPlan = Boolean(actions.implementPlan), dockedApprovalRunId }: TurnProps) {
  const root = turn.root;
  const goalLink = root ? goalRuns.find((run) => run.run_id === root.id) : undefined;
  const goalDriven = goalLink && ['start', 'continue', 'wrap_up'].includes(goalLink.trigger);
  const delegated = turn.conversation.filter(message => message.kind === 'input' && turn.runs.some(run => run.parent_id && run.id === message.run_id));
  const conversation = turn.conversation.filter(message => !delegated.includes(message) &&
    !(goalDriven && root && message.kind === 'input' && (message.run_id === root.id || (!message.run_id && message.turn_id === root.turn_id))));
  const terminalRoot = root && !isActive(root) && !goalDriven ? root : undefined;
  const primaryInput = terminalRoot ? conversation.find((message) => message.role === 'user' && message.kind === 'input') : undefined;
  const rewind = useCallback(() => {
    if (terminalRoot) actions.rewind?.(terminalRoot);
  }, [actions, terminalRoot]);
  const liveReply = root ? live[root.id] : undefined;
  const replies = useMemo(() => replyLaneSegments(turn, liveReply), [turn, liveReply]);
  const processReplies = useMemo(() => processReplySegments(turn, liveReply), [turn, liveReply]);
  const finalBeforeActions = useMemo(() => {
    if (!root) return undefined;
    const implementation = turn.implementation;
    if (root.plan_mode && implementation) {
      return <div className="plan-review-head">
        <span className="badge"><Icon name="check" size={16} />计划已批准</span>
        <button type="button" className="link-button" onClick={() => actions.inspect(implementation.id, 'trace')}>
          查看实施记录 · {statusName(implementation.status)}
        </button>
      </div>;
    }
    if (root.plan_mode) return root.status === 'COMPLETED'
      ? <PlanReviewCard run={root} canReview={Boolean(canImplementPlan)} canRevise={Boolean(canImplementPlan && actions.revisePlan)}
        onApprove={() => actions.implementPlan?.(root)} onRevise={feedback => actions.revisePlan?.(root, feedback)} />
      : <div className="wait-actions"><span className="process-note">只读计划</span></div>;
    if (root.status === 'COMPLETED') return <ChangesCard runId={root.id} onOpen={() => actions.inspect(root.id, 'changes')} />;
    return undefined;
  }, [actions, canImplementPlan, root, turn.implementation]);
  const finalActions = useMemo(() => <>
    {root?.status !== 'FAILED' && canRetry && terminalRoot && <button type="button" className="icon-button" aria-label="重试本轮" title="重试本轮" onClick={() => actions.retry?.(terminalRoot)}><Icon name="retry" size={15} /></button>}
    {root && !isActive(root) && <button type="button" className="icon-button" aria-label="运行详情" title="运行详情" onClick={() => actions.inspect(root.id, 'trace')}><Icon name="panel" size={16} /></button>}
    {root && !isActive(root) && <TurnMetrics budget={root.budget} />}
    {root?.status === 'COMPLETED' && <MessageFeedback key={root.id} runId={root.id} messageId={root.turn_id} />}
  </>, [actions, canRetry, root, terminalRoot]);
  const streaming = replies.some((segment) => segment.streaming);
  return (
    <article className="turn run-turn" data-run-id={root?.id} data-turn-id={turn.id} data-status={root?.status} aria-label="对话轮次">
      {goalDriven && goalLink && <div className="goal-turn-label">{goalLink.trigger === 'start' ? '开始持久目标' : goalLink.trigger === 'wrap_up' ? '收尾总结' : `目标续跑 #${goalLink.seq}`}</div>}
      <MessageList
        messages={conversation}
        rewindMessageId={canRewind ? primaryInput?.id : undefined}
        onRewind={canRewind ? rewind : undefined}
      />
      <div className="assistant">
        {delegated.map(message => <details key={message.id} className="process-audit">
          <summary>委派的子任务</summary><UserText text={message.content} />
        </details>)}
        <WorkBlock turn={turn} events={events} processReplies={processReplies} acting={acting} actions={actions} approvalMode={approvalMode} />
        <div className="reply-lane" aria-live="polite">
          {streaming && <span className="sr-only">正在回复</span>}
          {replies.map((segment) => <div key={segment.key} className={['reply-segment', segment.final ? 'turn-final' : '', segment.streaming ? 'streaming' : ''].filter(Boolean).join(' ')} data-segment-id={segment.key} data-message-id={segment.messageId} aria-label={segment.final ? 'Harness 最终答复' : undefined}>
            <Markdown text={segment.text} copyReply={segment.final}
              beforeActions={segment.final ? finalBeforeActions : undefined}
              actions={segment.final ? finalActions : undefined} />
          </div>)}
        </div>
        {!turn.finalAnswer && root?.plan_mode && <div className="wait-actions"><span className="process-note">只读计划</span></div>}
        {root?.status === 'FAILED' && <RunFailure message={root.error?.message || root.error?.code || '未生成最终答复，请查看运行详情。'}
          retry={canRetry && terminalRoot ? () => actions.retry?.(terminalRoot) : undefined} />}
        {!turn.finalAnswer && root && !isActive(root) && <div className="actions">
          {root.status !== 'FAILED' && canRetry && terminalRoot && <button type="button" className="icon-button" aria-label="重试本轮" title="重试本轮" onClick={() => actions.retry?.(terminalRoot)}><Icon name="retry" size={15} /></button>}
          <button type="button" className="icon-button" aria-label="运行详情" title="运行详情" onClick={() => actions.inspect(root.id, 'trace')}><Icon name="panel" size={16} /></button>
          <TurnMetrics budget={root.budget} />
        </div>}
        {turn.runs.filter((run) => run.status === 'WAITING' && ['APPROVAL', 'USER', 'BUDGET', 'RECONCILIATION'].includes(run.wait_reason || '')).map((run) => <section key={run.id} className="current-run" data-run-id={run.id} aria-label={(run.parent_id ? '子任务' : '本轮') + '当前操作'}>
          <WaitCard run={run} acting={Boolean(acting[run.id])} actions={actions} docked={run.id === dockedApprovalRunId} questionVisible={turn.conversation.some((message) => message.run_id === run.id && message.kind === 'question' && message.content === run.question)} />
        </section>)}
      </div>
    </article>
  );
}, sameTurnProps);

export function PendingTurn({ text }: { text: string }) {
  return (
    <article className="turn" data-status="SENDING">
      <div className="user-row"><UserText text={text} /></div>
      <div className="assistant">
        <div className="work" role="status"><div className="work-toggle static"><span className="shimmer">正在发送…</span></div></div>
      </div>
    </article>
  );
}

export function Composer({ assistant, session, draftWorkspace, context, onContext, followUp, mcpPicker, hasMCPInput, workModeControl, modeActions, suggestions, onResume, inputRef, previousPrompt, value, onChange, onSubmit, onStop, busy, stopping, placeholder, skillsEnabled = true, hint, autoFocus, approval, onApprovalDecision, approvalMode, onApprovalModeChange, preferencesBusy, models, selectedModel, modelsLoading, modelSelectionDisabled, onModelChange, reasoningEffort, onReasoningChange }: {
  assistant?: boolean;
  suggestions?: WelcomeSuggestion[];
  onResume?: (id: string) => void;
  mcpPicker?: ReactNode;
  hasMCPInput?: boolean;
  workModeControl?: ReactNode;
  modeActions?: ModeActions;
  followUp?: FollowUpContext;
  session?: string;
  draftWorkspace?: string;
  context?: DraftContext;
  onContext?: (context: DraftContext) => void;
  inputRef?: RefObject<HTMLTextAreaElement | null>;
  previousPrompt?: string;
  value: string;
  onChange: (value: string) => void;
  onSubmit: () => void;
  onStop?: () => void;
  busy: boolean;
  stopping?: boolean;
  placeholder: string;
  skillsEnabled?: boolean;
  hint?: string;
  autoFocus?: boolean;
  // The root owns selection of the single pending request and the existing
  // respond API. While present, this request replaces (not supplements) input.
  approval?: ApprovalRequest;
  onApprovalDecision?: ApprovalDecisionHandler;
  approvalMode: string;
  onApprovalModeChange: (value: string) => void;
  preferencesBusy?: boolean;
  models: ModelOption[];
  selectedModel?: ModelOption;
  modelsLoading?: boolean;
  modelSelectionDisabled?: boolean;
  onModelChange: (id: string) => void;
  reasoningEffort?: ReasoningEffort;
  onReasoningChange: (value: ReasoningEffort) => void;
}) {
  const localRef = useRef<HTMLTextAreaElement>(null);
  const ref = inputRef ?? localRef;
  const picker = useRef<ReasoningPickerHandle>(null);
  const followUpState = useFollowUps(followUp, value);
  const command = skillsEnabled && !assistant ? pickerCommand(value) : null;
  const followUpActive = Boolean(followUp?.targets.length);
  const contextProps = !followUpActive && skillsEnabled && context && onContext ? { context, onContext, imagesAllowed: selectedModel?.supports_images !== false, disabled: busy } : undefined;
  const menuContextProps = context && onContext
    ? { context, onContext, imagesAllowed: selectedModel?.supports_images !== false, disabled: busy || followUpActive || !skillsEnabled }
    : undefined;
  const imageMismatch = Boolean(contextProps && !contextProps.imagesAllowed && contextProps.context.images.length);
  const hasDraft = Boolean(value.trim());
  const canSubmit = command ? !modelSelectionDisabled && models.length > 0 : !busy && !imageMismatch && (Boolean(value.trim() || hasMCPInput) || Boolean(contextProps && hasReferences(contextProps.context)));
  const submit = () => {
    if (busy && followUpActive && !command) { followUpState?.submitPrimary(); return; }
    if (!canSubmit) return;
    if (!command) { onSubmit(); return; }
    if (picker.current?.open(command)) onChange('');
  };
  useEffect(() => {
    const node = ref.current;
    if (!node) return;
    node.style.height = 'auto';
    node.style.height = `${Math.min(node.scrollHeight, 220)}px`;
    node.style.overflowY = node.scrollHeight > 220 ? 'auto' : 'hidden';
  }, [value, ref]);
  useEffect(() => {
    if (autoFocus) ref.current?.focus();
  }, [autoFocus, ref, skillsEnabled]);
  const onKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.key === 'ArrowUp' && skillsEnabled && !value && previousPrompt
      && !event.shiftKey && !event.altKey && !event.ctrlKey && !event.metaKey) {
      event.preventDefault();
      onChange(previousPrompt);
      return;
    }
    // Default Enter while running queues for the next turn; Cmd/Ctrl+Enter explicitly steers.
    if (event.key === 'Enter' && (event.metaKey || event.ctrlKey) && !event.nativeEvent.isComposing && busy && followUpState?.target?.running && hasDraft) {
      event.preventDefault();
      void followUpState.send('steer');
      return;
    }
    // Enter confirms an IME candidate while composing; it must not send.
    if (event.key !== 'Enter' || event.shiftKey || event.nativeEvent.isComposing) return;
    event.preventDefault();
    submit();
  };
  const [dropError, setDropError] = useState('');
  const handleDrop = (event: DragEvent<HTMLDivElement>) => {
    if (!contextProps || contextProps.disabled) return;
    const files = Array.from(event.dataTransfer.files ?? []).filter(file => file.type.startsWith('image/'));
    if (!files.length) return;
    event.preventDefault();
    const images = [...contextProps.context.images, ...files];
    const reason = contextProps.imagesAllowed ? checkImages(images) : '当前模型不支持图片';
    setDropError(reason);
    if (!reason) contextProps.onContext({ ...contextProps.context, images });
  };
  const activePlaceholder = busy && followUpState?.target
    ? '发消息将排入下一轮…'
    : placeholder;
  const showFollowUpActions = Boolean(followUpState?.target && hasDraft);
  if (approval && onApprovalDecision) return <ApprovalTakeover key={approvalRequestKey(approval.run.id, approval.pending)} request={approval} onDecision={onApprovalDecision} />;
  return (
    <div className="composer-shell">
      {followUpState && <FollowUpTray state={followUpState} />}
      <div className="composer" onDragOver={event => { if (contextProps && !contextProps.disabled && Array.from(event.dataTransfer.types).includes('Files')) event.preventDefault(); }} onDrop={handleDrop}>
        {contextProps ? <>
          <ReferenceChips {...contextProps}/>
          <ContextInput key={draftWorkspace} session={session} draftWorkspace={draftWorkspace} {...contextProps} inputRef={ref} value={value} placeholder={activePlaceholder} onChange={(next) => { setDropError(''); onChange(next); }} onKeyDown={onKeyDown}/>
          {(imageMismatch || dropError) && <p className="context-notice" role="alert">{dropError || '当前模型不支持图片，请切换模型或移除图片。'}</p>}
        </> : <SkillInput sessionId={session} draftWorkspace={draftWorkspace} inputRef={ref} value={value} placeholder={activePlaceholder} enabled={skillsEnabled && !followUpActive} onChange={onChange} onKeyDown={onKeyDown} />}
        {!followUpActive && mcpPicker}
        <div className="c-bar composer-bar">
          {menuContextProps && <ContextMenu {...menuContextProps} modeActions={modeActions} suggestions={suggestions} onSuggest={({ sessionId, prompt }) => {
            if (sessionId) { onResume?.(sessionId); return; }
            onChange(prompt);
            ref.current?.focus();
          }} mention={() => {
            const next = value + (value && !/\s$/.test(value) ? ' @' : '@');
            onChange(next);
            ref.current?.focus();
            window.requestAnimationFrame(() => ref.current?.setSelectionRange(next.length, next.length));
          }} />}
          {workModeControl}
          {!assistant && <ApprovalModeMenu value={approvalMode} onChange={onApprovalModeChange} disabled={preferencesBusy} />}
          {hint && <span className="composer-hint">{hint}</span>}
          <div className="composer-controls-right">
            {!assistant && <ReasoningEffortPicker ref={picker} models={models} selectedModel={selectedModel} modelsLoading={modelsLoading} modelSelectionDisabled={modelSelectionDisabled} value={reasoningEffort} onModelChange={onModelChange} onChange={onReasoningChange} disabled={preferencesBusy} />}
            {showFollowUpActions && followUpState?.target && <>
              {busy && followUpState.target.running && (
                <button type="button" className="follow-up-pill" aria-label="插话发送" title="插话发送（立即加入本轮，⌘↵）" disabled={followUpState.sending} onClick={() => void followUpState.send('steer')}>
                  <Icon name="bolt" size={14} /><span>插话</span>
                </button>
              )}
              {busy ? (
                <button type="button" className="follow-up-pill primary" aria-label="排入下一轮" title="排入下一轮 (Enter)" disabled={followUpState.sending} onClick={() => void followUpState.send('next')}>
                  <span>排队</span><Icon name="up" size={14} />
                </button>
              ) : (
                <button type="button" className="follow-up-pill" aria-label="排入下一轮" title="排入下一轮" disabled={followUpState.sending} onClick={() => void followUpState.send('next')}>
                  <Icon name="queue" size={14} /><span>排队</span>
                </button>
              )}
            </>}
            {busy && onStop
              ? <button type="button" className="send stop" onClick={onStop} disabled={stopping} aria-label="停止运行" title="停止运行"><Icon name="stop" size={16} /></button>
              : <button type="button" className="send" onClick={submit} disabled={!canSubmit} aria-label="发送" title="发送"><Icon name="up" size={20} /></button>}
          </div>
        </div>
      </div>
    </div>
  );
}
