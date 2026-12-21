import { useCallback, useEffect, useRef, useState, type Dispatch, type FormEvent, type SetStateAction } from 'react';
import { api } from './api';
import type { SkillOccurrence, SkillSchedule, SkillScheduleInput } from './api';
import { errorText, shortId, statusName, statusTone } from './format';
import { Icon } from './Icon';
import { SettingsEmpty } from './SettingsEmpty';
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from './components/ui/alert-dialog';
import { Badge } from './components/ui/badge';
import { Button } from './components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './components/ui/dialog';
import { Select } from './components/ui/select';
import { Skeleton } from './components/ui/skeleton';
import { Tabs, TabsContent, TabsList, TabsTrigger } from './components/ui/tabs';
import { useToast } from './components/ui/toastContext';
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from './components/ui/tooltip';

interface TaskList<T> {
  rows: T[] | null;
  loading: boolean;
  error: string;
  reload: () => void;
  setRows: Dispatch<SetStateAction<T[] | null>>;
}

function useTaskList<T>(load: (signal?: AbortSignal) => Promise<T[]>) {
  const [rows, setRows] = useState<T[] | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    load(controller.signal).then((items) => {
      if (!controller.signal.aborted) setRows(items);
    }).catch((reason: unknown) => {
      if (!controller.signal.aborted) setError(errorText(reason));
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [load, revision]);
  const reload = useCallback(() => {
    setLoading(true);
    setError('');
    setRevision((value) => value + 1);
  }, []);
  return { rows, loading, error, reload, setRows };
}

const TASK_TIME_ZONE = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
const TIME_ZONES: string[] = (() => {
  const supported = (Intl as { supportedValuesOf?: (key: string) => string[] }).supportedValuesOf?.('timeZone') ?? [];
  return [...new Set(['UTC', TASK_TIME_ZONE, ...supported])];
})();
const CRON_PRESETS = [
  { label: '每天 09:00', value: '0 9 * * *' },
  { label: '工作日 09:00', value: '0 9 * * 1-5' },
  { label: '每周一 09:00', value: '0 9 * * 1' },
  { label: '每小时整点', value: '0 * * * *' },
];

const taskTimeFormat = new Intl.DateTimeFormat('zh-CN', {
  year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false,
});

function formatTaskTime(value: number) {
  if (!value) return '—';
  const date = new Date(value);
  return Number.isNaN(date.valueOf()) ? '—' : taskTimeFormat.format(date);
}

function TaskSkeleton({ label }: { label: string }) {
  return <div className="space-y-3" role="status" aria-label={label}>
    <span className="sr-only">{label}</span>
    {[0, 1].map((item) => <div key={item} className="rounded-md border border-border bg-sheet p-4">
      <Skeleton className="h-4 w-40" />
      <Skeleton className="mt-3 h-3 w-full" />
      <Skeleton className="mt-2 h-3 w-2/3" />
      <Skeleton className="mt-4 h-8 w-32" />
    </div>)}
  </div>;
}

function LoadError({ label, message, onRetry, retrying }: { label: string; message: string; onRetry: () => void; retrying: boolean }) {
  return <div className="rounded-md border border-border bg-sheet p-4" role="alert">
    <p className="m-0 text-sm font-medium text-destructive">{label}</p>
    <p className="mt-1 break-words text-sm text-secondary-foreground">{message}</p>
    <Button type="button" variant="ghost" size="small" className="mt-2" disabled={retrying} onClick={onRetry}>
      <Icon name={retrying ? 'loading' : 'retry'} />{retrying ? '重试中…' : '重试'}
    </Button>
  </div>;
}

type EditorState = { mode: 'new' } | { mode: 'edit'; schedule: SkillSchedule };

export function TaskCenter({ onOpenRun, onOpenSkills }: { onOpenRun?: (runId: string) => void; onOpenSkills?: () => void }) {
  const toast = useToast();
  const schedules = useTaskList(api.listSkillSchedules);
  const inbox = useTaskList(api.listTaskInbox);
  const [tab, setTab] = useState<'schedules' | 'inbox'>('schedules');
  const [editor, setEditor] = useState<EditorState | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const busyRef = useRef(false);
  const [toggleError, setToggleError] = useState<{ id: string; paused: boolean; message: string } | null>(null);
  const [runError, setRunError] = useState<{ id: string; message: string } | null>(null);
  const [pendingDelete, setPendingDelete] = useState<SkillSchedule | null>(null);
  const [deleting, setDeleting] = useState(false);
  const deleteRef = useRef(false);
  const [deleteError, setDeleteError] = useState('');
  const mutating = Boolean(busyId) || deleting;

  const refreshAll = () => {
    schedules.reload();
    inbox.reload();
  };
  const openEditor = (next: EditorState) => {
    setToggleError(null);
    setEditor(next);
  };
  const saveSchedule = async (value: SkillScheduleInput) => {
    if (!editor) return;
    if (editor.mode === 'edit') await api.configureSkillSchedule(editor.schedule.id, value);
    else await api.createSkillSchedule(value);
    const message = editor.mode === 'edit' ? '定时任务已保存' : '定时任务已创建';
    setEditor(null);
    toast.show(message);
    schedules.reload();
  };
  const toggleSchedule = async (schedule: SkillSchedule, paused = !schedule.paused) => {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusyId(schedule.id);
    setToggleError(null);
    try {
      await api.setSkillSchedulePaused(schedule.id, paused);
      schedules.setRows((current) => current?.map((item) => item.id === schedule.id ? { ...item, paused } : item) ?? current);
      toast.show(paused ? `已停用定时任务 ${schedule.skill}` : `已启用定时任务 ${schedule.skill}`);
      schedules.reload();
    } catch (reason) {
      setToggleError({ id: schedule.id, paused, message: errorText(reason) });
    } finally {
      busyRef.current = false;
      setBusyId(null);
    }
  };
  const runNow = async (schedule: SkillSchedule) => {
    if (busyRef.current) return;
    busyRef.current = true;
    setBusyId(schedule.id);
    setToggleError(null);
    setRunError(null);
    try {
      await api.runSkillScheduleNow(schedule.id);
      toast.show(`已开始运行 ${schedule.skill}`);
      schedules.reload();
      inbox.reload();
    } catch (reason) {
      setRunError({ id: schedule.id, message: errorText(reason) });
    } finally {
      busyRef.current = false;
      setBusyId(null);
    }
  };
  const removeSchedule = async () => {
    const schedule = pendingDelete;
    if (!schedule || deleteRef.current) return;
    deleteRef.current = true;
    setDeleting(true);
    setDeleteError('');
    try {
      await api.deleteSkillSchedule(schedule.id);
      schedules.setRows((current) => current?.filter((item) => item.id !== schedule.id) ?? current);
      setPendingDelete(null);
      toast.show(`已删除定时任务 ${schedule.skill}`);
      schedules.reload();
      inbox.reload();
    } catch (reason) {
      setDeleteError(errorText(reason));
    } finally {
      deleteRef.current = false;
      setDeleting(false);
    }
  };

  const showHeaderCreate = schedules.rows === null || schedules.rows.length > 0;
  return <TooltipProvider delayDuration={300}>
    <section className="min-w-0" aria-label="任务中心">
      <div className="page-head flex-wrap">
        <div className="min-w-0">
          <h2>任务中心</h2>
          <p>定时调用 Skill，并在同一收件箱中查看每次运行结果。</p>
        </div>
        <div className="settings-actions">
          <Button type="button" variant="ghost" disabled={schedules.loading || inbox.loading || mutating} onClick={refreshAll}>
            <Icon name={schedules.loading || inbox.loading ? 'loading' : 'refresh'} />{schedules.loading || inbox.loading ? '刷新中…' : '刷新'}
          </Button>
          {showHeaderCreate && <Button type="button" variant="primary" disabled={mutating} onClick={() => openEditor({ mode: 'new' })}>
            <Icon name="plus" />新建定时任务
          </Button>}
        </div>
      </div>
      <p className="mb-4 mt-0 text-xs leading-relaxed text-muted-foreground">
        时间按浏览器时区 {TASK_TIME_ZONE} 展示；Cron 任务按各自配置的时区触发。
      </p>

      <Tabs value={tab} onValueChange={(value) => setTab(value as 'schedules' | 'inbox')}>
        <TabsList aria-label="任务中心视图">
          <TabsTrigger value="schedules">定时任务<span className="ml-1.5 tabular-nums text-muted-foreground">{schedules.rows?.length ?? (schedules.loading ? '…' : '—')}</span></TabsTrigger>
          <TabsTrigger value="inbox">运行记录<span className="ml-1.5 tabular-nums text-muted-foreground">{inbox.rows?.length ?? (inbox.loading ? '…' : '—')}</span></TabsTrigger>
        </TabsList>

        <TabsContent value="schedules" className="mt-4">
          {schedules.error && schedules.rows !== null && <LoadError label="定时任务刷新失败" message={schedules.error} onRetry={schedules.reload} retrying={schedules.loading} />}
          {schedules.loading && schedules.rows === null ? <TaskSkeleton label="正在加载定时任务" /> : schedules.error && schedules.rows === null ?
            <LoadError label="定时任务加载失败" message={schedules.error} onRetry={schedules.reload} retrying={schedules.loading} /> : schedules.rows?.length === 0 ?
              <SettingsEmpty icon="goal" title="还没有定时任务" description="选择已安装的 Skill，设置固定间隔或 Cron 表达式与任务要求，创建第一个定时任务。">
                <Button type="button" variant="primary" disabled={mutating} onClick={() => openEditor({ mode: 'new' })}><Icon name="plus" />新建定时任务</Button>
              </SettingsEmpty> : <ul className="m-0 list-none space-y-3 p-0" aria-label="定时 Skill 列表" aria-busy={schedules.loading}>
                {schedules.rows?.map((schedule) => <li key={schedule.id} data-schedule-id={schedule.id} className="rounded-md border border-border bg-sheet p-4">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      <strong className="min-w-0 break-words font-mono text-sm font-semibold">{schedule.skill}</strong>
                      <Badge variant={schedule.paused ? 'default' : 'ok'}>{schedule.paused ? '已停用' : '已启用'}</Badge>
                    </div>
                    <Tooltip>
                      <TooltipTrigger asChild><code tabIndex={0} className="max-w-full break-all text-2xs text-muted-foreground">{shortId(schedule.id)}</code></TooltipTrigger>
                      <TooltipContent className="break-all">{schedule.id}</TooltipContent>
                    </Tooltip>
                  </div>
                  <Tooltip>
                    <TooltipTrigger asChild>
                      <p tabIndex={0} className="mt-2 line-clamp-2 cursor-default break-words text-sm leading-relaxed text-secondary-foreground">{schedule.prompt || '未填写任务要求'}</p>
                    </TooltipTrigger>
                    <TooltipContent className="whitespace-pre-wrap break-words">{schedule.prompt || '未填写任务要求'}</TooltipContent>
                  </Tooltip>
                  <dl className="m-0 mt-4 grid grid-cols-2 gap-x-4 gap-y-2">
                    <div><dt className="text-2xs text-muted-foreground">调度规则</dt><dd className="m-0 mt-0.5 break-words text-xs text-secondary-foreground">{schedule.cron ? <>Cron <code>{schedule.cron}</code></> : `每 ${schedule.minutes} 分钟`}</dd></div>
                    <div><dt className="text-2xs text-muted-foreground">时区</dt><dd className="m-0 mt-0.5 break-words text-xs text-secondary-foreground">{schedule.cron ? schedule.timezone : '不适用（固定间隔）'}</dd></div>
                    <div><dt className="text-2xs text-muted-foreground">下次运行</dt><dd className="m-0 mt-0.5 break-words text-xs text-secondary-foreground">{schedule.paused ? '已停用 · 恢复后重新计算' : formatTaskTime(schedule.next_at)}</dd></div>
                    <div><dt className="text-2xs text-muted-foreground">上次触发</dt><dd className="m-0 mt-0.5 break-words text-xs text-secondary-foreground">{schedule.last_at ? formatTaskTime(schedule.last_at) : '从未运行'}</dd></div>
                  </dl>
                  <div className="mt-3 flex flex-wrap gap-2 border-t border-border pt-3">
                    <Button type="button" size="small" disabled={mutating} aria-label={`编辑任务 ${schedule.skill}`} onClick={() => openEditor({ mode: 'edit', schedule })}><Icon name="edit" />编辑任务</Button>
                    <Button type="button" size="small" variant="ghost" disabled={mutating} aria-label={`立即运行 ${schedule.skill}`} onClick={() => void runNow(schedule)}><Icon name="bolt" />立即运行</Button>
                    <Button type="button" size="small" variant="ghost" disabled={mutating} aria-label={`${schedule.paused ? '启用任务' : '停用任务'} ${schedule.skill}`} onClick={() => void toggleSchedule(schedule)}>
                      <Icon name={busyId === schedule.id ? 'loading' : schedule.paused ? 'check' : 'stop'} />{busyId === schedule.id ? (schedule.paused ? '启用中…' : '停用中…') : schedule.paused ? '启用任务' : '停用任务'}
                    </Button>
                    <Button type="button" size="small" variant="ghost" disabled={mutating} aria-label={`删除任务 ${schedule.skill}`} onClick={() => { setDeleteError(''); setPendingDelete(schedule); }}><Icon name="trash" />删除任务</Button>
                  </div>
                  {runError?.id === schedule.id && <p className="m-0 mt-2 break-words text-sm text-destructive" role="alert">立即运行失败：{runError.message}</p>}
                  {toggleError?.id === schedule.id && <div className="mt-2 flex flex-wrap items-center gap-2 text-sm text-destructive" role="alert">
                    <span className="break-words">{toggleError.paused ? '停用' : '启用'}失败：{toggleError.message}</span>
                    <Button type="button" variant="ghost" size="small" disabled={mutating} onClick={() => void toggleSchedule(schedule, toggleError.paused)}><Icon name="retry" />重试{toggleError.paused ? '停用' : '启用'}</Button>
                  </div>}
                </li>)}
              </ul>}
        </TabsContent>

        <TabsContent value="inbox" className="mt-4">
          <TaskInboxPanel list={inbox} onOpenRun={onOpenRun} onShowSchedules={() => setTab('schedules')} />
        </TabsContent>
      </Tabs>

      {editor && <ScheduleEditor key={editor.mode === 'edit' ? editor.schedule.id : 'new'} schedule={editor.mode === 'edit' ? editor.schedule : undefined}
        onSave={saveSchedule} onCancel={() => setEditor(null)} onOpenSkills={() => { setEditor(null); onOpenSkills?.(); }} />}

      <AlertDialog open={Boolean(pendingDelete)} onOpenChange={(open) => { if (!open && !deleting) { setPendingDelete(null); setDeleteError(''); } }}>
        <AlertDialogContent onEscapeKeyDown={(event) => { if (deleting) event.preventDefault(); }}>
          <AlertDialogHeader>
            <AlertDialogTitle>删除定时任务？</AlertDialogTitle>
            <AlertDialogDescription>
              将永久删除「{pendingDelete?.skill || ''}」的定时配置，该任务不会再触发；收件箱中与该任务关联的记录也会移除。已经启动的运行不会被取消，此操作无法撤销。
            </AlertDialogDescription>
          </AlertDialogHeader>
          {deleteError && <p className="m-0 break-words text-sm text-destructive" role="alert">删除失败：{deleteError}</p>}
          <AlertDialogFooter>
            <AlertDialogCancel asChild><Button type="button" variant="ghost" disabled={deleting}>取消</Button></AlertDialogCancel>
            <AlertDialogAction asChild>
              <Button type="button" variant="destructive" disabled={deleting} onClick={(event) => { event.preventDefault(); void removeSchedule(); }}>
                <Icon name={deleting ? 'loading' : 'trash'} />{deleting ? '删除中…' : deleteError ? '重试删除' : '确认删除'}
              </Button>
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </section>
  </TooltipProvider>;
}

function TaskInboxPanel({ list, onOpenRun, onShowSchedules }: {
  list: TaskList<SkillOccurrence>;
  onOpenRun?: (runId: string) => void;
  onShowSchedules: () => void;
}) {
  return <>
    {list.error && list.rows !== null && <LoadError label="运行记录刷新失败" message={list.error} onRetry={list.reload} retrying={list.loading} />}
    {list.loading && list.rows === null ? <TaskSkeleton label="正在加载运行记录" /> : list.error && list.rows === null ?
      <LoadError label="运行记录加载失败" message={list.error} onRetry={list.reload} retrying={list.loading} /> : list.rows?.length === 0 ?
        <SettingsEmpty icon="activity" title="暂无运行记录" description="任务到达触发时间后，运行状态与失败原因会出现在这里。">
          <Button type="button" variant="secondary" onClick={onShowSchedules}>查看定时任务</Button>
        </SettingsEmpty> : <ul className="m-0 list-none p-0" aria-label="任务运行收件箱" aria-busy={list.loading}>
          {list.rows?.map((occurrence) => {
            const failed = ['FAILED', 'START_FAILED', 'INTERRUPTED', 'DENIED'].includes(occurrence.status);
            const tone = statusTone(occurrence.status);
            const variant = failed ? 'red' : tone === 'ok' ? 'ok' : tone === 'run' ? 'blue' : tone === 'wait' ? 'warn' : 'default';
            const label = occurrence.status === 'START_FAILED' ? '启动失败' : occurrence.status === 'INTERRUPTED' ? '已中断' : occurrence.status === 'RESERVED' ? '启动中' : statusName(occurrence.status);
            return <li key={`${occurrence.schedule_id}:${occurrence.started_at}:${occurrence.run_id || occurrence.status}`} className="border-b border-border py-4">
              <div className="flex flex-wrap items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex flex-wrap items-center gap-2">
                    <strong className="min-w-0 break-words font-mono text-sm font-semibold">{occurrence.skill}</strong>
                    <Badge variant={variant}>{label}</Badge>
                  </div>
                  <p className="mt-1 text-xs text-muted-foreground">开始于 {formatTaskTime(occurrence.started_at)} · 任务 <Tooltip>
                    <TooltipTrigger asChild><code tabIndex={0}>{shortId(occurrence.schedule_id)}</code></TooltipTrigger>
                    <TooltipContent className="break-all">{occurrence.schedule_id}</TooltipContent>
                  </Tooltip></p>
                </div>
                {occurrence.run_id && onOpenRun && <Button type="button" variant="ghost" size="small" aria-label={`查看运行 ${occurrence.run_id}`} onClick={() => onOpenRun(occurrence.run_id!)}><Icon name="panel" />查看运行</Button>}
              </div>
              {failed && <OccurrenceFailure occurrence={occurrence} />}
            </li>;
          })}
        </ul>}
  </>;
}

function OccurrenceFailure({ occurrence }: { occurrence: SkillOccurrence }) {
  const [revision, setRevision] = useState(0);
  const [reason, setReason] = useState('');
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(occurrence.status === 'FAILED' && Boolean(occurrence.run_id));
  useEffect(() => {
    if (occurrence.status !== 'FAILED' || !occurrence.run_id) return;
    let cancelled = false;
    api.getRun(occurrence.run_id).then((run) => {
      if (!cancelled) setReason(run.error?.message?.trim() || '运行失败，服务端未返回详细原因。');
    }).catch((reason: unknown) => {
      if (!cancelled) setError(errorText(reason));
    }).finally(() => {
      if (!cancelled) setLoading(false);
    });
    return () => { cancelled = true; };
  }, [occurrence.run_id, occurrence.status, revision]);

  if (occurrence.status === 'START_FAILED') return <p className="mt-2 text-sm leading-relaxed text-destructive">失败原因：任务已到触发时间，但启动运行失败，未创建运行。请检查 Skill 是否仍可用；后续调度会按计划继续尝试。</p>;
  if (occurrence.status === 'INTERRUPTED') return <p className="mt-2 text-sm leading-relaxed text-destructive">失败原因：服务在启动或确认运行记录前中断，该时段不会自动补跑。</p>;
  if (occurrence.status === 'DENIED') return <p className="mt-2 text-sm leading-relaxed text-destructive">失败原因：运行被策略拒绝。</p>;
  if (!occurrence.run_id) return <p className="mt-2 text-sm text-destructive">失败原因：运行失败，且没有可读取的运行详情。</p>;
  if (loading) return <p className="mt-2 flex items-center gap-1.5 text-sm text-muted-foreground" role="status"><Icon name="loading" />正在读取失败原因…</p>;
  if (error) return <div className="mt-2 flex flex-wrap items-center gap-2 text-sm text-destructive" role="alert">
    <span className="break-words">失败原因读取失败：{error}</span>
    <Button type="button" variant="ghost" size="small" onClick={() => { setLoading(true); setError(''); setReason(''); setRevision((value) => value + 1); }}><Icon name="retry" />重试失败原因</Button>
  </div>;
  return <p className="mt-2 break-words text-sm leading-relaxed text-destructive">失败原因：{reason}</p>;
}

function ScheduleEditor({ schedule, onSave, onCancel, onOpenSkills }: {
  schedule?: SkillSchedule;
  onSave: (value: SkillScheduleInput) => Promise<void>;
  onCancel: () => void;
  onOpenSkills: () => void;
}) {
  const skills = useTaskList(api.listSkills);
  const [workspace, setWorkspace] = useState('正在读取…');
  useEffect(() => {
    const controller = new AbortController();
    api.workspaceRoots(controller.signal).then(roots => setWorkspace(roots.default))
      .catch(() => { if (!controller.signal.aborted) setWorkspace('服务默认工作区（路径暂不可用）'); });
    return () => controller.abort();
  }, []);
  const [skill, setSkill] = useState(schedule?.skill || '');
  const [prompt, setPrompt] = useState(schedule?.prompt || '');
  const [trigger, setTrigger] = useState<'interval' | 'cron'>(schedule?.cron ? 'cron' : 'interval');
  const [minutes, setMinutes] = useState(String(schedule?.minutes || 60));
  const [cron, setCron] = useState(schedule?.cron || '0 9 * * *');
  const [timezone, setTimezone] = useState(schedule?.timezone || TASK_TIME_ZONE);
  const zones = TIME_ZONES.includes(timezone) ? TIME_ZONES : [timezone, ...TIME_ZONES];
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const inFlight = useRef(false);
  const options = (skills.rows || []).map((item) => ({ value: item.name, label: item.description ? `${item.name} · ${item.description}` : item.name }));
  if (schedule && !options.some((item) => item.value === schedule.skill)) options.unshift({ value: schedule.skill, label: `${schedule.skill} · 当前任务（已不在 Skill 列表中）` });

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (inFlight.current) return;
    const expression = cron.trim().split(/\s+/).join(' ');
    const value: SkillScheduleInput = trigger === 'cron'
      ? { skill, prompt: prompt.trim(), cron: expression, timezone }
      : { skill, prompt: prompt.trim(), minutes: Number(minutes) };
    if (!value.skill) { setError('请选择 Skill。'); return; }
    if (!value.prompt) { setError('请填写任务要求。'); return; }
    if (trigger === 'cron') {
      if (expression.split(' ').length !== 5) { setError('Cron 表达式应为 5 段：分 时 日 月 周。'); return; }
    } else if (!Number.isInteger(value.minutes) || value.minutes! < 1 || value.minutes! > 525600) { setError('间隔应为 1 至 525600 分钟的整数。'); return; }
    inFlight.current = true;
    setSaving(true);
    setError('');
    try {
      await onSave(value);
    } catch (reason) {
      setError(`保存失败：${errorText(reason)}`);
    } finally {
      inFlight.current = false;
      setSaving(false);
    }
  };

  return <Dialog open onOpenChange={(open) => { if (!open && !saving) onCancel(); }}>
    <DialogContent className="schedule-dialog flex max-h-[88dvh] flex-col gap-0 overflow-hidden p-0" onEscapeKeyDown={(event) => { if (saving) event.preventDefault(); }}>
      <form className="flex min-h-0 flex-col" aria-label={schedule ? '编辑定时任务' : '新建定时任务'} onSubmit={(event) => void submit(event)}>
        <DialogHeader className="px-6 pt-6">
          <DialogTitle>{schedule ? '编辑定时任务' : '新建定时任务'}</DialogTitle>
          <DialogDescription className="break-all">执行工作区 · {workspace}<br />定时任务随该工作区的服务运行。修改触发规则会重新计算下次运行时间。</DialogDescription>
        </DialogHeader>
        <div className="task-editor min-h-0 flex-1 overflow-y-auto px-4 py-4 sm:px-6">
          <fieldset className="m-0 flex min-w-0 flex-col gap-3 border-0 p-1" disabled={saving}>
            {skills.error && skills.rows !== null && <LoadError label="Skill 刷新失败" message={skills.error} onRetry={skills.reload} retrying={skills.loading} />}
            <label className="grid min-w-0 gap-1.5 text-sm text-secondary-foreground" htmlFor="task-skill">
              Skill
              {skills.loading && !skills.rows ? <Skeleton className="h-[34px] w-full" /> : <Select id="task-skill" ariaLabel="Skill" menuLabel="选择 Skill" required value={skill} onChange={setSkill} disabled={saving || !skills.rows?.length} options={options} placeholder="选择已安装的 Skill" />}
            </label>
            {skills.error && skills.rows === null && <LoadError label="Skill 加载失败" message={skills.error} onRetry={skills.reload} retrying={skills.loading} />}
            {!skills.loading && !skills.error && skills.rows?.length === 0 && <SettingsEmpty compact icon="skill" title="尚未安装 Skill" description="先安装一个 Skill，再为它创建定时任务。">
              <Button type="button" variant="secondary" onClick={onOpenSkills}>管理 Skills</Button>
              <Button type="button" variant="ghost" onClick={skills.reload}>重新加载 Skills</Button>
            </SettingsEmpty>}
            <label className="grid min-w-0 gap-1.5 text-sm text-secondary-foreground" htmlFor="task-prompt">
              任务要求
              <textarea id="task-prompt" className="min-h-20 resize-y" required maxLength={4000} value={prompt} onChange={(event) => setPrompt(event.target.value)} placeholder="例如：检查 docs 中的过期说明，并整理需要更新的段落" />
              <span className="text-xs text-muted-foreground">最多 4000 字；每次触发会将这段要求交给 Skill。</span>
            </label>
            <div className="grid min-w-0 gap-1.5 text-sm text-secondary-foreground">
              <span id="task-trigger-label">触发方式</span>
              <Tabs value={trigger} onValueChange={(value) => { setTrigger(value as 'interval' | 'cron'); setError(''); }}>
                <TabsList aria-labelledby="task-trigger-label">
                  <TabsTrigger value="interval">固定间隔</TabsTrigger>
                  <TabsTrigger value="cron">Cron 表达式</TabsTrigger>
                </TabsList>
              </Tabs>
            </div>
            {trigger === 'interval' ? <label className="grid min-w-0 gap-1.5 text-sm text-secondary-foreground" htmlFor="task-minutes">
              运行间隔（分钟）
              <input id="task-minutes" type="number" inputMode="numeric" required min={1} max={525600} step={1} value={minutes} onChange={(event) => setMinutes(event.target.value)} />
              <span className="text-xs text-muted-foreground">允许 1–525600 分钟，从保存时刻起计。</span>
            </label> : <>
              <label className="grid min-w-0 gap-1.5 text-sm text-secondary-foreground" htmlFor="task-cron">
                Cron 表达式
                <input id="task-cron" className="font-mono" required maxLength={200} spellCheck={false} autoComplete="off" value={cron} onChange={(event) => setCron(event.target.value)} placeholder="0 9 * * 1-5" />
                <span className="text-xs text-muted-foreground">5 段：分 时 日 月 周。服务停机期间错过的时段只补跑一次。</span>
              </label>
              <div className="flex flex-wrap gap-1.5" role="group" aria-label="常用 Cron 表达式">
                {CRON_PRESETS.map((preset) => <Button key={preset.value} type="button" size="small" variant={cron.trim() === preset.value ? 'secondary' : 'ghost'} aria-pressed={cron.trim() === preset.value} onClick={() => setCron(preset.value)}>{preset.label}</Button>)}
              </div>
              <label className="grid min-w-0 gap-1.5 text-sm text-secondary-foreground" htmlFor="task-timezone">
                时区
                <Select id="task-timezone" ariaLabel="时区" menuLabel="选择时区" required value={timezone} onChange={setTimezone} disabled={saving} options={zones.map((zone) => ({ value: zone, label: zone }))} />
                <span className="text-xs text-muted-foreground">表达式按该时区的本地时间触发，夏令时自动换算。</span>
              </label>
            </>}
            {error && <p className="m-0 break-words text-sm text-destructive" role="alert">{error}</p>}
          </fieldset>
        </div>
        <DialogFooter className="border-t border-border px-6 py-4">
          <Button type="button" variant="ghost" disabled={saving} onClick={onCancel}>取消</Button>
          <Button type="submit" variant="primary" disabled={saving || !skills.rows?.length}>
            <Icon name={saving ? 'loading' : 'check'} />{saving ? '保存中…' : schedule ? '保存定时任务' : '创建定时任务'}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}
