import { useEffect, useMemo, useState } from 'react';
import type { RunView, SessionMessage } from './api';
import { botApi, botError, type BotTask, type FeedMessage, type TaskAction } from './botApi';
import { botTimeline } from './botTimeline';
import { approvalToken, rememberApproval } from './credentials';
import { statusName } from './format';
import { startVisiblePolling } from './polling';
import { formatFileSize, saveDownload } from './workspaceFileApi';
import { MessageList } from './MessageList';
import { WaitCard, type TurnActions } from './Chat';
import { Markdown } from './Markdown';
import { Icon } from './Icon';
import { Button } from './components/ui/button';
import { Skeleton } from './components/ui/skeleton';
import { useToast } from './components/ui/toastContext';
import { ConfirmAction } from './components/shared/ConfirmAction';
import { maskUserText } from './secretFormats';

function BotFile({ id, file, refresh }: { id: string; file: NonNullable<FeedMessage['file']>; refresh: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const labels = { ready: '下载文件', available: '取回文件', transferring: '正在传输…', failed: '重试传输' };
  const toast = useToast();
  async function receive() {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      if (file.state === 'ready') {
        const blob = await botApi.download(id);
        saveDownload(blob, file.name.split(/[/\\]/).pop() || 'download');
      } else {
        await botApi.fetchFile(id);
        refresh();
        toast.show('已请求取回文件');
      }
    } catch (reason) { setError(botError(reason)); }
    finally { setBusy(false); }
  }
  return <div>
    <div className="flex max-w-md items-center gap-3 rounded-lg bg-muted p-4">
      <Icon name="file" />
      <div className="min-w-0 flex-1 text-sm">
        <div className="break-words">{file.name}</div>
        <div className="text-xs text-muted-foreground">{formatFileSize(file.size)}</div>
      </div>
      <Button disabled={busy || file.state === 'transferring'} onClick={() => void receive()}>
        {busy ? '处理中…' : error ? '重试' : labels[file.state]}
      </Button>
    </div>
    {error && <p role="alert" className="settings-error">{error}</p>}
  </div>;
}

function TaskControls({ task, refresh }: { task: BotTask; refresh: () => void }) {
  const [text, setText] = useState('');
  const [editing, setEditing] = useState(false);
  const [token, setToken] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const toast = useToast();
  const local = task.host_id === 'local';
  const cached = approvalToken(task.host_id);
  const credential = local ? '' : token.trim() || cached || '';
  const terminal = ['COMPLETED', 'COMPLETE', 'SUCCEEDED', 'FAILED', 'CANCELLED', 'CANCELED', 'DENIED', 'DONE'].includes(task.status.toUpperCase());
  const { approval, question } = task;
  async function submit(input: TaskAction) {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await botApi.task(task, input);
      if ('approval_id' in input && !local) await rememberApproval(task.host_id, input.token);
      setToken('');
      setText('');
      setEditing(false);
      toast.show('已提交任务操作');
      refresh();
    } catch (reason) {
      if ('approval_id' in input && !local) await rememberApproval(task.host_id);
      setError(botError(reason));
    } finally { setBusy(false); }
  }
  return <div className="space-y-2 text-sm">
    <div className="flex flex-wrap items-center gap-x-2 break-words text-xs text-muted-foreground">
      <span>{[task.host, task.project, statusName(task.status)].filter(Boolean).join(' · ')}</span>
      {!terminal && <>
        {!question && !editing && <Button variant="ghost" onClick={() => setEditing(true)}>补充要求</Button>}
        <ConfirmAction label="停止任务" disabled={busy} onConfirm={() => void submit({ action: 'cancel' })}>
          将停止「{task.host}」上的这项任务。
        </ConfirmAction>
      </>}
    </div>
    {!terminal && approval && <section aria-label="任务审批" className="space-y-2 rounded-md bg-muted p-4">
      <strong>{approval.operation}</strong>
      <pre className="whitespace-pre-wrap break-words">{maskUserText(typeof approval.details === 'string' ? approval.details : JSON.stringify(approval.details) || '')}</pre>
      {!local && <label className="block">「{task.host}」审批令牌
        <input type="password" autoComplete="one-time-code" spellCheck={false} className="mt-1 block w-full rounded-md border border-solid border-border bg-sheet px-3 py-2 text-foreground"
          placeholder={cached ? '已验证，可输入新令牌' : '执行主机的 approve 令牌'} value={token} onChange={e => setToken(e.target.value)} />
      </label>}
      <div className="flex flex-wrap gap-2">
        {(['deny', 'approve'] as const).map(action => <Button key={action}
          disabled={busy || (!local && !/^[!-~]+$/.test(credential))}
          onClick={() => void submit({ action, approval_id: approval.id, token: credential })}>
          {action === 'approve' ? '批准操作' : '拒绝操作'}
        </Button>)}
      </div>
    </section>}
    {!terminal && (question || editing) && <form className="space-y-2" onSubmit={event => {
      event.preventDefault();
      if (text.trim()) void submit({ action: question ? 'answer' : 'append', text: text.trim() });
    }}>
      {question && <Markdown text={question} />}
      <div className="flex flex-wrap items-center gap-2">
        <input className="min-w-0 flex-1 rounded-md border border-solid border-border bg-sheet px-3 py-2 text-foreground" aria-label={question ? '回答任务问题' : '补充任务要求'} autoFocus={editing}
          disabled={busy} placeholder={'回复 ' + task.host} value={text} onChange={event => setText(event.target.value)} />
        <Button disabled={busy || !text.trim()}>{question ? '发送回答' : '发送补充'}</Button>
        {!question && <Button type="button" variant="ghost" onClick={() => setEditing(false)}>收起</Button>}
      </div>
    </form>}
    {busy && <span role="status">正在提交…</span>}
    {error && <p role="alert" className="settings-error">{error}<Button variant="ghost" onClick={refresh}>刷新任务</Button></p>}
  </div>;
}

export function BotHistory({ session, messages, runs, actions, acting, loading, error, onRefresh }: {
  session: string; messages: SessionMessage[]; runs: RunView[]; actions: TurnActions;
  acting: Record<string, boolean>; loading: boolean; error: string; onRefresh: () => void;
}) {
  const [feed, setFeed] = useState<FeedMessage[]>([]);
  const [feedError, setFeedError] = useState('');
  const [revision, setRevision] = useState(0);
  const refresh = () => setRevision(value => value + 1);
  useEffect(() => {
    const controller = new AbortController();
    const stop = startVisiblePolling(async () => {
      try {
        const rows = await botApi.feed(session, controller.signal);
        if (controller.signal.aborted) return;
        if (!Array.isArray(rows)) throw new Error('无效的助手消息');
        setFeed(rows);
        setFeedError('');
      } catch (reason) {
        if (!controller.signal.aborted) setFeedError(botError(reason));
      }
    }, 3000, { immediate: true });
    return () => { controller.abort(); stop(); };
  }, [session, revision]);
  const items = useMemo(() => botTimeline(messages, runs, feed), [messages, runs, feed]);
  const thinking = runs.find(run => !run.parent_id && run.status === 'RUNNING'
    && !feed.some(row => row.run_id === run.id));
  const sources = new Map<string, string>();
  for (const item of feed) {
    sources.set(item.id, item.text || item.file?.name || '');
    if (item.task) sources.set(item.task.id, item.text || item.task.project);
  }
  return <section className="space-y-6 break-words" aria-label="助手对话">
    {loading && !items.length && <Skeleton className="h-20 w-full" />}
    {(error || feedError) && <div role="alert" className="history-error">
      {error || feedError}<Button onClick={() => { refresh(); onRefresh(); }}>重试</Button>
    </div>}
    {!loading && !error && !feedError && !items.length && !runs.length && <p className="history-empty">今天想聊点什么？</p>}
    {items.map(({ id, feed: row, message, answer, run, failure }) => {
      const reference = row?.reply_to && sources.get(row.reply_to);
      return <article key={id} className="space-y-2" data-run-id={row?.run_id || run?.id} data-bot-message={id}>
        {message && <MessageList messages={[message]} />}
        {reference && <blockquote className="m-0 border-0 border-l-2 border-solid border-border pl-3 text-sm text-muted-foreground">
          {maskUserText(reference).slice(0, 120)}
        </blockquote>}
        {answer && <Markdown text={answer} copyReply />}
        {failure && <p className="settings-error" role="alert">{failure}</p>}
        {row?.text && <Markdown text={row.text} />}
        {row?.task && <TaskControls key={[row.task.host_id, row.task.id, row.task.approval?.id, row.task.question].join(':')}
          task={row.task} refresh={refresh} />}
        {row?.file && <BotFile id={row.id} file={row.file} refresh={refresh} />}
      </article>;
    })}
    {runs.filter(run => run.status === 'WAITING').map(run =>
      <section key={run.id} className="current-run" data-run-id={run.id}>
        <WaitCard run={run} acting={Boolean(acting[run.id])} actions={actions}
          questionVisible={messages.some(m => m.run_id === run.id && m.kind === 'question' && m.content === run.question)} />
      </section>)}
    {thinking && <div key={thinking.id} className="muted flex items-center gap-2 text-sm" role="status">
      <span className="thinking-ring" aria-hidden="true" />正在思考…
    </div>}
  </section>;
}
