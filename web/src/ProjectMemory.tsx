import { Button } from './components/ui/button';
import { Skeleton } from './components/ui/skeleton';
import { SegmentedControl } from './components/ui/segmented-control';
import { Select } from './components/ui/select';
import { useToast } from './components/ui/toastContext';
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from './components/ui/dialog';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from './components/ui/alert-dialog';
import { AlertTriangle, Archive, ArrowDownLeft, ArrowUpRight, Check, FolderGit2, Globe, Loader2, Pin, Plus, RotateCcw, Sparkles } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import type { MemoryDraft, MemoryKind, MemoryScope, ProjectMemory } from './projectMemoryApi';
import { memoryApi } from './projectMemoryApi';
import { ApiError, api } from './api';
import type { MemoryConsolidationScope, MemoryJob, MemoryJobStatus, MemoryOperation } from './api';
import { errorText, shortId } from './format';

type ScopeFilter = 'all' | MemoryScope;
type MemoryStatusFilter = 'active' | 'archived';

const kindLabel: Record<MemoryKind, string> = {
  preference: '偏好',
  constraint: '约束',
  decision: '决定',
  fact: '事实',
  lesson: '教训',
};

const kindOptions: { value: MemoryKind; label: string }[] = [
  { value: 'preference', label: '偏好' },
  { value: 'constraint', label: '约束' },
  { value: 'decision', label: '决定' },
  { value: 'fact', label: '事实' },
  { value: 'lesson', label: '教训' },
];

const scopeOptions: { value: MemoryScope; label: string }[] = [
  { value: 'global', label: '全局（跨所有项目生效）' },
  { value: 'project', label: '当前项目' },
];

const consolidationScopeOptions: { value: MemoryConsolidationScope; label: string }[] = [
  { value: 'all', label: '全部记忆' },
  { value: 'global', label: '仅全局记忆' },
  { value: 'project', label: '仅当前项目' },
];

const operationLabels: Record<MemoryOperation['type'], string> = {
  merge: '合并',
  compress: '压缩',
  archive: '归档',
  promote: '提升为全局',
  update: '更新',
};

const jobStatusLabels: Record<MemoryJobStatus, string> = {
  pending: '排队中',
  running: '正在整理',
  done: '预览完成',
  failed: '整理失败',
  applied: '已应用',
};

function rowScope(row: ProjectMemory): MemoryScope {
  return row.scope === 'global' ? 'global' : 'project';
}

function isArchived(row: ProjectMemory): boolean {
  return row.status === 'archived';
}

function sortMemories(items: ProjectMemory[]): ProjectMemory[] {
  return [...items].sort((a, b) => {
    const pinDiff = Number(Boolean(b.pinned)) - Number(Boolean(a.pinned));
    if (pinDiff !== 0) return pinDiff;
    const scopeDiff = Number(rowScope(b) === 'global') - Number(rowScope(a) === 'global');
    if (scopeDiff !== 0) return scopeDiff;
    return (b.updated_at || '').localeCompare(a.updated_at || '');
  });
}

function MemoryForm({ mode, initial, onSave, onCancel }: {
  mode: 'create' | 'edit';
  initial: { kind: MemoryKind; content: string; scope: MemoryScope; pinned: boolean };
  onSave: (draft: MemoryDraft) => Promise<void>;
  onCancel: () => void;
}) {
  const [scope, setScope] = useState<MemoryScope>(initial.scope);
  const [kind, setKind] = useState<MemoryKind>(initial.kind);
  const [pinned, setPinned] = useState<boolean>(initial.pinned);
  const [content, setContent] = useState(initial.content);
  const [saving, setSaving] = useState(false);
  const length = Array.from(content.trim()).length;
  const [error, setError] = useState('');

  return <form className="memory-form" aria-label={mode === 'create' ? '添加记忆' : '编辑项目记忆'} onSubmit={async event => {
    event.preventDefault();
    setSaving(true);
    setError('');
    try {
      const payload: MemoryDraft = { kind, content: content.trim() };
      if (mode === 'create') {
        payload.scope = scope;
        if (pinned) payload.pinned = true;
      } else {
        if (scope !== initial.scope) payload.scope = scope;
        if (pinned !== initial.pinned) payload.pinned = pinned;
      }
      await onSave(payload);
    } catch (reason) {
      setError(errorText(reason));
    } finally {
      setSaving(false);
    }
  }}>
    <div className="memory-form-row">
      <label>
        <span>作用域</span>
        <Select menuLabel="作用域" value={scope} disabled={saving} onChange={value => setScope(value as MemoryScope)} options={scopeOptions} />
      </label>
      <label>
        <span>类型</span>
        <Select menuLabel="类型" value={kind} disabled={saving} onChange={value => setKind(value as MemoryKind)} options={kindOptions} />
      </label>
      <label className="memory-pin-check">
        <input type="checkbox" checked={pinned} disabled={saving} onChange={event => setPinned(event.target.checked)} />
        <span>置顶优先注入</span>
      </label>
    </div>
    <textarea
      aria-label="记忆内容"
      placeholder={scope === 'global'
        ? '例如：回复保持中文简洁风格；未经明确要求不要自动 git commit。请勿填写密钥。'
        : '例如：当前项目的预览端口使用 19447，不要改动 8443 端口。请勿填写密钥。'}
      value={content}
      rows={3}
      disabled={saving}
      onChange={event => setContent(event.target.value)}
      autoFocus
    />
    {error && <p role="alert" className="settings-error">{error}</p>}
    <div className="memory-actions">
      <span className="memory-length">{length} / 500</span>
      <Button type="button" size="small" disabled={saving} onClick={onCancel}>取消</Button>
      <Button type="submit" variant="primary" size="small" disabled={saving || length === 0 || length > 500}>
        {saving ? <><Loader2 className="h-4 w-4 animate-spin" />保存中…</> : '确认保存'}
      </Button>
    </div>
  </form>;
}

function MemoryList({ creating, onCloseCreate, onCreate, revision, onMemoriesChanged }: {
  creating: boolean;
  onCloseCreate: () => void;
  onCreate: () => void;
  revision: number;
  onMemoriesChanged: () => void;
}) {
  const toast = useToast();
  const [items, setItems] = useState<ProjectMemory[]>([]);
  const [filter, setFilter] = useState<ScopeFilter>('all');
  const [statusFilter, setStatusFilter] = useState<MemoryStatusFilter>('active');
  const [loadedKey, setLoadedKey] = useState('');
  const [editing, setEditing] = useState('');
  const [pendingDelete, setPendingDelete] = useState<ProjectMemory | null>(null);
  const [busyId, setBusyId] = useState('');
  const [removing, setRemoving] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const [error, setError] = useState('');
  const lastWrite = useRef(0);
  const requestKey = `${revision}:${statusFilter}`;
  const loading = loadedKey !== requestKey;

  useEffect(() => {
    const controller = new AbortController();
    const version = lastWrite.current;
    memoryApi.list(controller.signal, { includeArchived: statusFilter === 'archived' }).then(rows => {
      if (!controller.signal.aborted && version === lastWrite.current) {
        setItems(rows);
        setError('');
      }
    }).catch(reason => {
      if (!controller.signal.aborted) setError(errorText(reason));
    }).finally(() => {
      if (!controller.signal.aborted) setLoadedKey(requestKey);
    });
    return () => controller.abort();
  }, [revision, statusFilter, requestKey]);

  const reload = () => {
    setError('');
    onMemoriesChanged();
  };

  const remove = async (row: ProjectMemory) => {
    setRemoving(true);
    setDeleteError('');
    try {
      await memoryApi.remove(row.id);
      lastWrite.current++;
      setItems(previous => previous.filter(item => item.id !== row.id));
      setPendingDelete(null);
      toast.show('已删除记忆');
    } catch (reason) {
      setDeleteError(errorText(reason));
    } finally {
      setRemoving(false);
    }
  };

  const restore = async (row: ProjectMemory) => {
    setBusyId(row.id);
    setError('');
    try {
      const restored = await api.restoreProjectMemory(row.id);
      lastWrite.current++;
      setItems(previous => previous.map(item => item.id === restored.id ? restored : item));
      toast.show('已恢复记忆，将重新参与召回');
    } catch (reason) {
      setError(errorText(reason));
    } finally {
      setBusyId('');
    }
  };

  const quickUpdate = async (row: ProjectMemory, patch: Partial<MemoryDraft>, message: string) => {
    setBusyId(row.id);
    setError('');
    try {
      const payload: MemoryDraft = {
        kind: patch.kind ?? row.kind,
        content: patch.content ?? row.content,
        ...(patch.scope !== undefined ? { scope: patch.scope } : {}),
        ...(patch.pinned !== undefined ? { pinned: patch.pinned } : {}),
      };
      await memoryApi.correct(row.id, payload);
      lastWrite.current++;
      setItems(previous => sortMemories(previous.map(item => item.id === row.id ? {
        ...item,
        kind: payload.kind,
        content: payload.content,
        ...(payload.scope !== undefined ? { scope: payload.scope } : {}),
        ...(payload.pinned !== undefined ? { pinned: payload.pinned } : {}),
      } : item)));
      toast.show(message);
    } catch (reason) {
      setError(errorText(reason));
    } finally {
      setBusyId('');
    }
  };

  const statusItems = items.filter(row => isArchived(row) === (statusFilter === 'archived'));
  const globalCount = statusItems.filter(row => rowScope(row) === 'global').length;
  const projectCount = statusItems.length - globalCount;
  const visibleItems = loading ? [] : filter === 'all'
    ? statusItems
    : statusItems.filter(row => rowScope(row) === filter);

  const defaultCreateScope: MemoryScope = filter === 'project' ? 'project' : 'global';

  return <>
    <div className="memory-toolbar">
      <div className="memory-filters">
        <SegmentedControl<MemoryStatusFilter>
          label="记忆状态筛选"
          value={statusFilter}
          onChange={value => { setError(''); setStatusFilter(value); }}
          options={[
            { value: 'active', label: '有效记忆' },
            { value: 'archived', label: '已归档' },
          ]}
        />
        <SegmentedControl<ScopeFilter>
          label="记忆范围筛选"
          value={filter}
          onChange={setFilter}
          options={[
            { value: 'all', label: `全部 (${statusItems.length})` },
            { value: 'global', label: `全局偏好 (${globalCount})` },
            { value: 'project', label: `当前项目 (${projectCount})` },
          ]}
        />
      </div>
      <p className="memory-hint">
        全局记忆会在所有项目和日常对话中自动生效；项目记忆仅对当前工作区隔离生效。归档记忆不参与召回，可随时恢复。
      </p>
    </div>

    {creating && <MemoryForm
      mode="create"
      initial={{
        scope: defaultCreateScope,
        kind: defaultCreateScope === 'global' ? 'preference' : 'fact',
        content: '',
        pinned: defaultCreateScope === 'global',
      }}
      onCancel={onCloseCreate}
      onSave={async draft => {
        const created = await memoryApi.create(draft);
        lastWrite.current++;
        setItems(previous => sortMemories([created, ...previous.filter(item => item.id !== created.id)]));
        onCloseCreate();
        toast.show(created.scope === 'global' ? '已添加全局记忆' : '已添加项目记忆');
      }}
    />}

    {loading && <div className="space-y-3 py-3" role="status" aria-label="正在加载记忆">
      <span className="sr-only">正在加载记忆…</span>
      <Skeleton className="h-16 w-full rounded-xl" />
      <Skeleton className="h-16 w-full rounded-xl" />
    </div>}

    {!loading && error && <p className="settings-error" role="alert">
      {error} <button type="button" className="link-button" onClick={reload}>重新加载记忆</button>
    </p>}

    {!loading && !error && visibleItems.length === 0 && !creating && <div className="memory-empty" role="status">
      <Archive size={20} aria-hidden="true" />
      <p>
        {statusFilter === 'archived'
          ? '还没有已归档记忆。AI 整理后的归档条目会保留在这里，便于审计与恢复。'
          : filter === 'global'
            ? '还没有全局偏好或约束。点击「添加记忆」，或在对话中告诉 Agent 你的习惯，它会在所有项目中持续遵守。'
            : '还没有项目记忆。Agent 在对话中自动学习沉淀的习惯、决策与项目上下文会集中展示在这里，供你随时查看、提升为全局或清理。'}
      </p>
      {statusFilter === 'archived'
        ? <Button type="button" size="small" onClick={() => setStatusFilter('active')}>查看有效记忆</Button>
        : <Button type="button" size="small" onClick={onCreate}><Plus size={14} />添加记忆</Button>}
    </div>}

    <ul className="memory-list" aria-label={statusFilter === 'archived' ? '已归档记忆' : '有效记忆'}>
      {visibleItems.map(row => {
        const scope = rowScope(row);
        const archived = isArchived(row);
        const isBusy = removing || busyId === row.id;
        return <li key={row.id} className={row.pinned ? 'memory-item pinned' : 'memory-item'}>
          <div className="memory-badges">
            <span className={`memory-scope-badge ${scope}`}>
              {scope === 'global' ? <Globe size={12} /> : <FolderGit2 size={12} />}
              {scope === 'global' ? '全局' : '当前项目'}
            </span>
            <span className="chip">{kindLabel[row.kind] || row.kind}</span>
            {archived && <span className="memory-meta-badge archived"><Archive size={11} />已归档</span>}
            {row.origin === 'auto' && <span className="memory-meta-badge auto"><Sparkles size={11} />自动学习</span>}
            {row.pinned && <span className="memory-meta-badge pinned"><Pin size={11} />已置顶</span>}
            {(row.hit_count ?? 0) > 0 && <span className="memory-hit-count">已命中 {row.hit_count} 次</span>}
            {row.last_hit_at && <span className="memory-hit-count">最近命中 {row.last_hit_at}</span>}
          </div>

          {editing === row.id ? <MemoryForm
            mode="edit"
            initial={{
              scope,
              kind: row.kind,
              content: row.content,
              pinned: Boolean(row.pinned),
            }}
            onCancel={() => setEditing('')}
            onSave={async draft => {
              await memoryApi.correct(row.id, draft);
              lastWrite.current++;
              setItems(previous => previous.some(item => item.id === row.id)
                ? sortMemories([{ ...row, ...draft }, ...previous.filter(item => item.id !== row.id)])
                : previous);
              setEditing(current => current === row.id ? '' : current);
              toast.show('记忆已更新');
            }}
          /> : <p className="memory-text">{row.content}</p>}

          {archived && row.archive_reason && <p className="memory-archive-reason">归档原因：{row.archive_reason}</p>}

          <div className="memory-actions">
            {row.source_run_id ? (row.source_available
              ? <a className="link-button" title={row.source_session_id + ' / ' + row.source_run_id}
                  href={'?' + new URLSearchParams({ session: row.source_session_id, run: row.source_run_id })}>来源对话 · {shortId(row.source_run_id)}</a>
              : <span title={row.source_session_id + ' / ' + row.source_run_id}>来源运行已清理 · {shortId(row.source_run_id)}</span>)
              : <span>手动添加</span>}
            {editing !== row.id && <>
              {archived ? <button type="button" className="link-button" disabled={isBusy} onClick={() => void restore(row)}>
                {busyId === row.id ? <><Loader2 className="h-3.5 w-3.5 animate-spin" />恢复中…</> : <><RotateCcw size={12} />恢复记忆</>}
              </button> : <>
                <button
                  type="button"
                  className="link-button"
                  disabled={isBusy}
                  onClick={() => void quickUpdate(row, { pinned: !row.pinned }, row.pinned ? '已取消置顶' : '已置顶，将优先注入')}
                >{row.pinned ? '取消置顶' : '置顶'}</button>
                <button
                  type="button"
                  className="link-button memory-scope-toggle"
                  disabled={isBusy}
                  onClick={() => void quickUpdate(
                    row,
                    { scope: scope === 'global' ? 'project' : 'global' },
                    scope === 'global' ? '已转为当前项目记忆' : '已提升为全局记忆，跨项目生效',
                  )}
                >
                  {scope === 'global'
                    ? <><ArrowDownLeft size={12} />转为项目</>
                    : <><ArrowUpRight size={12} />提升为全局</>}
                </button>
                <button type="button" className="link-button" disabled={isBusy} onClick={() => { setPendingDelete(null); setEditing(row.id); }}>修改</button>
              </>}
              <button type="button" className="link-button" disabled={isBusy} onClick={() => { setEditing(''); setDeleteError(''); setPendingDelete(row); }}>删除</button>
            </>}
          </div>
        </li>;
      })}
    </ul>

    <AlertDialog open={Boolean(pendingDelete)} onOpenChange={open => { if (!open && !removing) { setPendingDelete(null); setDeleteError(''); } }}>
      <AlertDialogContent onEscapeKeyDown={event => { if (removing) event.preventDefault(); }}>
        <AlertDialogHeader>
          <AlertDialogTitle>删除记忆？</AlertDialogTitle>
          <AlertDialogDescription>
            将永久删除「{pendingDelete?.content.slice(0, 80) || '此记忆'}」。此操作无法撤销；如果只是暂时不想使用，建议先在 AI 整理中软归档。
          </AlertDialogDescription>
        </AlertDialogHeader>
        {deleteError && <p className="settings-error" role="alert">删除失败：{deleteError}</p>}
        <AlertDialogFooter>
          <AlertDialogCancel asChild><Button type="button" variant="ghost" disabled={removing}>取消</Button></AlertDialogCancel>
          <AlertDialogAction asChild>
            <Button type="button" variant="destructive" disabled={removing} onClick={event => { event.preventDefault(); if (pendingDelete) void remove(pendingDelete); }}>
              {removing ? <><Loader2 className="h-4 w-4 animate-spin" />删除中…</> : deleteError ? '重试删除' : '确认删除'}
            </Button>
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  </>;
}

function MemoryOperationView({ operation }: { operation: MemoryOperation }) {
  const sourceIDs = operation.source_memory_ids || [];
  return <article className="memory-operation" aria-label={`${operationLabels[operation.type]}操作 ${operation.id}`}>
    <div className="memory-operation-head">
      <span className={`memory-operation-type ${operation.type}`}>{operationLabels[operation.type]}</span>
      <code title={operation.memory_id}>{shortId(operation.memory_id)}</code>
      {operation.kind && <span className="chip">{kindLabel[operation.kind as MemoryKind] || operation.kind}</span>}
      {operation.scope && <span className="chip">{operation.scope === 'global' ? '全局' : '当前项目'}</span>}
      {operation.pinned !== undefined && <span className="chip">{operation.pinned ? '置顶' : '取消置顶'}</span>}
    </div>
    <p className="memory-operation-reason">{operation.reason}</p>
    <div className="memory-diff">
      <section>
        <h4>修改前</h4>
        <pre>{operation.before}</pre>
      </section>
      <section>
        <h4>修改后</h4>
        <pre>{operation.type === 'archive' && !operation.after ? '软归档：内容保留，但从默认列表与召回中隐藏。' : operation.after}</pre>
      </section>
    </div>
    {sourceIDs.length > 0 && <div className="memory-operation-sources">
      <h4>关联来源（应用时一并校验）</h4>
      <ul>
        {sourceIDs.map(id => <li key={id}>
          <code title={id}>{id}</code>
          {operation.source_befores?.[id] && <p>{operation.source_befores[id]}</p>}
        </li>)}
      </ul>
    </div>}
  </article>;
}

function MemoryConsolidationPanel({ onMemoriesChanged }: { onMemoriesChanged: () => void }) {
  const toast = useToast();
  const [scope, setScope] = useState<MemoryConsolidationScope>('all');
  const [jobs, setJobs] = useState<MemoryJob[]>([]);
  const [job, setJob] = useState<MemoryJob | null>(null);
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [loadedKey, setLoadedKey] = useState('');
  const [starting, setStarting] = useState(false);
  const [retrying, setRetrying] = useState(false);
  const [applying, setApplying] = useState(false);
  const [confirmApply, setConfirmApply] = useState(false);
  const [listRevision, setListRevision] = useState(0);
  const [pollRevision, setPollRevision] = useState(0);
  const [listError, setListError] = useState('');
  const [error, setError] = useState('');
  const [pollError, setPollError] = useState('');
  const [applyConflict, setApplyConflict] = useState('');
  const startFlight = useRef(false);
  const retryFlight = useRef(false);
  const applyFlight = useRef(false);
  const requestKey = `${scope}:${listRevision}`;
  const loading = loadedKey !== requestKey;

  useEffect(() => {
    const controller = new AbortController();
    api.listMemoryJobs({ scope, limit: 20, signal: controller.signal }).then(rows => {
      if (controller.signal.aborted) return;
      setJobs(rows);
      setJob(rows[0] || null);
      setListError('');
    }).catch(reason => {
      if (!controller.signal.aborted) setListError(errorText(reason));
    }).finally(() => {
      if (!controller.signal.aborted) setLoadedKey(requestKey);
    });
    return () => controller.abort();
  }, [scope, listRevision, requestKey]);

  const acceptJob = useCallback((next: MemoryJob) => {
    setJob(next);
    setJobs(previous => [next, ...previous.filter(item => item.id !== next.id)]);
    if (next.status === 'done' || next.status === 'applied') setSelected(new Set());
  }, []);

  const jobID = job?.id;
  const jobStatus = job?.status;
  useEffect(() => {
    if (!jobID || (jobStatus !== 'pending' && jobStatus !== 'running')) return;
    const controller = new AbortController();
    let cancelled = false;
    let timer: number | undefined;
    const poll = async () => {
      try {
        const next = await api.getMemoryJob(jobID, controller.signal);
        if (cancelled || controller.signal.aborted) return;
        acceptJob(next);
        setPollError('');
        if (next.status === 'done') toast.show('记忆整理预览已生成');
        if (next.status === 'pending' || next.status === 'running') timer = window.setTimeout(poll, 800);
      } catch (reason) {
        if (!cancelled && !controller.signal.aborted) setPollError(errorText(reason));
      }
    };
    timer = window.setTimeout(poll, 800);
    return () => {
      cancelled = true;
      controller.abort();
      if (timer !== undefined) window.clearTimeout(timer);
    };
  }, [jobID, jobStatus, pollRevision, acceptJob, toast]);

  const startPreview = async () => {
    if (startFlight.current || applying) return;
    startFlight.current = true;
    setStarting(true);
    setError('');
    setPollError('');
    setApplyConflict('');
    try {
      const next = await api.previewMemoryConsolidation(scope);
      acceptJob(next);
      if (next.status === 'done') toast.show('记忆整理预览已生成');
    } catch (reason) {
      setError(errorText(reason));
    } finally {
      startFlight.current = false;
      setStarting(false);
    }
  };

  const retryJob = async () => {
    if (!job || retryFlight.current) return;
    retryFlight.current = true;
    setRetrying(true);
    setError('');
    setPollError('');
    setApplyConflict('');
    try {
      const next = await api.retryMemoryJob(job.id);
      acceptJob(next);
    } catch (reason) {
      setError(errorText(reason));
    } finally {
      retryFlight.current = false;
      setRetrying(false);
    }
  };

  const applyOperations = async () => {
    if (!job || job.status !== 'done' || applyFlight.current || selected.size === 0) return;
    applyFlight.current = true;
    setApplying(true);
    setError('');
    setApplyConflict('');
    const operationIDs = job.preview.operations.filter(operation => selected.has(operation.id)).map(operation => operation.id);
    try {
      const next = await api.applyMemoryConsolidation(job.id, operationIDs);
      acceptJob(next);
      setConfirmApply(false);
      toast.show(`已应用 ${next.result?.applied_operation_ids.length ?? operationIDs.length} 项记忆整理操作`);
      onMemoriesChanged();
    } catch (reason) {
      setConfirmApply(false);
      if (reason instanceof ApiError && reason.status === 409) {
        setSelected(new Set());
        setApplyConflict('记忆在预览后已发生变化，旧预览不会应用。正在刷新整理预览…');
        onMemoriesChanged();
        try {
          const refreshed = await api.previewMemoryConsolidation(scope);
          acceptJob(refreshed);
          setApplyConflict('记忆在预览后已发生变化。已刷新整理预览，请重新检查并勾选操作。');
        } catch (refreshReason) {
          setError(`预览刷新失败：${errorText(refreshReason)}`);
        }
      } else {
        setError(`应用失败：${errorText(reason)}`);
      }
    } finally {
      applyFlight.current = false;
      setApplying(false);
    }
  };

  const operations = job?.preview.operations || [];
  const selectedCount = operations.filter(operation => selected.has(operation.id)).length;
  const allSelected = operations.length > 0 && selectedCount === operations.length;
  const busy = starting || retrying || applying;
  const running = job?.status === 'pending' || job?.status === 'running';
  const changeScope = (next: MemoryConsolidationScope) => {
    setError('');
    setListError('');
    setPollError('');
    setApplyConflict('');
    setJobs([]);
    setJob(null);
    setSelected(new Set());
    setScope(next);
  };
  const reloadJobs = () => {
    setError('');
    setListError('');
    setPollError('');
    setApplyConflict('');
    setJobs([]);
    setJob(null);
    setSelected(new Set());
    setListRevision(value => value + 1);
  };

  return <div className="memory-consolidation-body">
    <div className="memory-consolidation-controls">
      <label>
        <span>整理范围</span>
        <Select menuLabel="整理范围" value={scope} disabled={busy || running} onChange={value => changeScope(value as MemoryConsolidationScope)} options={consolidationScopeOptions} />
      </label>
      {jobs.length > 0 && <label>
        <span>整理记录</span>
        <Select
          menuLabel="整理记录"
          value={job?.id || ''}
          disabled={busy || running}
          onChange={value => {
            const next = jobs.find(item => item.id === value);
            if (!next) return;
            setJob(next);
            setSelected(new Set());
            setError('');
            setPollError('');
            setApplyConflict('');
          }}
          options={jobs.map(item => ({ value: item.id, label: `${jobStatusLabels[item.status]} · ${shortId(item.id)}`, title: item.id }))}
        />
      </label>}
    </div>

    {error && <p className="settings-error" role="alert">{error}</p>}
    {pollError && <p className="settings-error" role="alert">
      整理状态读取失败：{pollError} <button type="button" className="link-button" onClick={() => { setPollError(''); setPollRevision(value => value + 1); }}>重新读取状态</button>
    </p>}
    {applyConflict && <p className="settings-error" role="alert"><AlertTriangle size={14} />{applyConflict}</p>}

    {loading && <div className="space-y-3 py-3" role="status" aria-label="正在加载整理记录">
      <span className="sr-only">正在加载整理记录…</span>
      <Skeleton className="h-20 w-full rounded-xl" />
      <Skeleton className="h-28 w-full rounded-xl" />
    </div>}

    {!loading && listError && !job && <div className="memory-empty" role="alert">
      <AlertTriangle size={20} aria-hidden="true" />
      <p>整理记录加载失败：{listError}。请检查服务连接后重试。</p>
      <Button type="button" size="small" onClick={reloadJobs}>重新加载整理记录</Button>
    </div>}

    {!loading && !listError && !job && <div className="memory-empty memory-consolidation-empty" role="status">
      <Sparkles size={22} aria-hidden="true" />
      <p>还没有整理预览。AI 会扫描重复、过长、可提升或长期未命中的记忆，只生成可审计建议，不会自动修改。</p>
      <Button type="button" variant="primary" size="small" disabled={starting} onClick={() => void startPreview()}>
        {starting ? <><Loader2 className="h-4 w-4 animate-spin" />提交中…</> : '开始 AI 整理'}
      </Button>
    </div>}

    {!loading && job && <section className="memory-job" aria-label="记忆整理任务状态">
      <div className="memory-job-head">
        <div>
          <span className={`memory-job-status ${job.status}`}>{jobStatusLabels[job.status]}</span>
          <code title={job.id}>{shortId(job.id)}</code>
          <span className="memory-job-attempts">尝试 {job.attempts} 次</span>
        </div>
        {job.status === 'done' && <Button type="button" size="small" disabled={busy} onClick={() => void startPreview()}>
          {starting ? <><Loader2 className="h-4 w-4 animate-spin" />生成中…</> : '重新生成预览'}
        </Button>}
        {job.status === 'applied' && <Button type="button" variant="primary" size="small" disabled={busy} onClick={() => void startPreview()}>
          {starting ? <><Loader2 className="h-4 w-4 animate-spin" />提交中…</> : '再次整理'}
        </Button>}
      </div>

      {running && <div className="memory-job-running" role="status">
        <Loader2 className="h-5 w-5 animate-spin" aria-hidden="true" />
        <div>
          <strong>{job.status === 'pending' ? '整理任务排队中' : 'AI 正在分析记忆'}</strong>
          <p>任务在后台运行，关闭此窗口不会中断；稍后可从整理记录继续查看。</p>
        </div>
        <Skeleton className="h-16 w-full rounded-xl" />
      </div>}

      {job.status === 'failed' && <div className="memory-job-failed">
        <p className="settings-error" role="alert">整理失败：{job.last_error || '未知错误'}</p>
        <p className="memory-hint">已尝试 {job.attempts} 次{job.attempts >= 3 ? '，达到自动尝试上限。' : '，可重试当前任务。'}</p>
        <div className="memory-actions">
          {job.attempts < 3
            ? <Button type="button" variant="primary" size="small" disabled={busy} onClick={() => void retryJob()}>
                {retrying ? <><Loader2 className="h-4 w-4 animate-spin" />提交中…</> : '重试整理'}
              </Button>
            : <Button type="button" variant="primary" size="small" disabled={busy} onClick={() => void startPreview()}>
                {starting ? <><Loader2 className="h-4 w-4 animate-spin" />提交中…</> : '重新生成预览'}
              </Button>}
          {job.attempts < 3 && <Button type="button" size="small" disabled={busy} onClick={() => void startPreview()}>重新生成预览</Button>}
        </div>
      </div>}

      {job.status === 'done' && operations.length === 0 && <div className="memory-empty" role="status">
        <Check size={20} aria-hidden="true" />
        <p>没有发现需要整理的记忆。当前记忆已较为精简，或没有满足重复、压缩、提升与归档条件的条目。</p>
      </div>}

      {job.status === 'done' && operations.length > 0 && <>
        <div className="memory-operation-toolbar">
          <p>共 {operations.length} 项建议 · 已选 {selectedCount} 项</p>
          <Button type="button" size="small" disabled={busy} onClick={() => setSelected(allSelected ? new Set() : new Set(operations.map(operation => operation.id)))}>
            {allSelected ? '取消全选' : '全选'}
          </Button>
        </div>
        <ul className="memory-operation-list" aria-label="可审计整理操作">
          {operations.map(operation => <li key={operation.id} className="memory-operation-row">
            <Button
              type="button"
              size="small"
              className="memory-operation-select"
              aria-label={`选择操作 ${operation.id}`}
              aria-pressed={selected.has(operation.id)}
              disabled={busy}
              onClick={() => setSelected(previous => {
                const next = new Set(previous);
                if (next.has(operation.id)) next.delete(operation.id);
                else next.add(operation.id);
                return next;
              })}
            >
              {selected.has(operation.id) ? <><Check size={14} />已选</> : '选择'}
            </Button>
            <MemoryOperationView operation={operation} />
          </li>)}
        </ul>
        <div className="memory-consolidation-footer">
          <p className="memory-hint">仅应用勾选操作；合并/提升会校验所有来源记忆，归档不会删除内容。</p>
          <Button type="button" variant="primary" size="small" disabled={busy || selectedCount === 0} onClick={() => setConfirmApply(true)}>
            {applying ? <><Loader2 className="h-4 w-4 animate-spin" />应用中…</> : `应用所选操作 (${selectedCount})`}
          </Button>
        </div>
      </>}

      {job.status === 'applied' && <div className="memory-applied-result">
        {job.result ? <>
          <p className="memory-applied-summary" role="status"><Check size={16} />已应用 {job.result.applied_operation_ids.length} 项操作 · {job.result.applied_at}</p>
          <ul className="memory-operation-list" aria-label="已应用整理结果">
            {job.result.operations.map(operation => <li key={operation.id}><MemoryOperationView operation={operation} /></li>)}
          </ul>
        </> : <p className="settings-error" role="alert">整理结果缺失，请重新加载整理记录。</p>}
      </div>}
    </section>}

    <AlertDialog open={confirmApply} onOpenChange={open => { if (!open && !applying) setConfirmApply(false); }}>
      <AlertDialogContent onEscapeKeyDown={event => { if (applying) event.preventDefault(); }}>
        <AlertDialogHeader>
          <AlertDialogTitle>应用 {selectedCount} 项记忆整理？</AlertDialogTitle>
          <AlertDialogDescription>
            将修改、合并、提升或归档所选记忆，并保留审计结果。软归档内容仍可在「已归档」中恢复；若记忆在预览后发生变化，本次应用会安全拒绝。
          </AlertDialogDescription>
        </AlertDialogHeader>
        {error && <p className="settings-error" role="alert">{error}</p>}
        <AlertDialogFooter>
          <AlertDialogCancel asChild><Button type="button" variant="ghost" disabled={applying}>取消</Button></AlertDialogCancel>
          <AlertDialogAction asChild>
            <Button type="button" variant="destructive" disabled={applying || selectedCount === 0} onClick={event => { event.preventDefault(); void applyOperations(); }}>
              {applying ? <><Loader2 className="h-4 w-4 animate-spin" />应用中…</> : `确认应用 ${selectedCount} 项`}
            </Button>
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  </div>;
}

function MemoryConsolidationDialog({ onMemoriesChanged }: { onMemoriesChanged: () => void }) {
  const [open, setOpen] = useState(false);
  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger asChild>
      <Button type="button" size="small"><Sparkles size={14} />AI 整理记忆</Button>
    </DialogTrigger>
    <DialogContent className="memory-consolidation-dialog">
      <DialogHeader>
        <DialogTitle>AI 整理记忆</DialogTitle>
        <DialogDescription>先预览可审计建议，再由你勾选并确认应用。整理过程不会自动改写记忆。</DialogDescription>
      </DialogHeader>
      <div className="memory-consolidation-dialog-actions">
        <DialogClose asChild><Button type="button" variant="ghost" size="small">关闭</Button></DialogClose>
      </div>
      {open && <MemoryConsolidationPanel onMemoriesChanged={onMemoriesChanged} />}
    </DialogContent>
  </Dialog>;
}

export function ProjectMemories() {
  const [creating, setCreating] = useState(false);
  const [memoryRevision, setMemoryRevision] = useState(0);
  return <section aria-label="记忆中心">
    <div className="page-head">
      <div>
        <h2>记忆中心</h2>
        <p>管理跨项目的个人习惯与约束，以及当前工作区自动沉淀的长期上下文。</p>
      </div>
      <div className="settings-actions">
        <MemoryConsolidationDialog onMemoriesChanged={() => setMemoryRevision(value => value + 1)} />
        <Button type="button" variant="primary" size="small" onClick={() => setCreating(value => !value)}>
          {creating ? '收起表单' : <><Plus size={14} />添加记忆</>}
        </Button>
      </div>
    </div>
    <MemoryList
      creating={creating}
      onCloseCreate={() => setCreating(false)}
      onCreate={() => setCreating(true)}
      revision={memoryRevision}
      onMemoriesChanged={() => setMemoryRevision(value => value + 1)}
    />
  </section>;
}
