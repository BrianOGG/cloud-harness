import { Button } from './components/ui/button';
import { Skeleton } from './components/ui/skeleton';
import { SegmentedControl } from './components/ui/segmented-control';
import { Select } from './components/ui/select';
import { useToast } from './components/ui/toastContext';
import { Globe, FolderGit2, Pin, Plus, Sparkles, ArrowUpRight, ArrowDownLeft } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import type { MemoryDraft, MemoryKind, MemoryScope, ProjectMemory } from './projectMemoryApi';
import { memoryApi } from './projectMemoryApi';
import { errorText, shortId } from './format';

type ScopeFilter = 'all' | MemoryScope;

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

function rowScope(row: ProjectMemory): MemoryScope {
  return row.scope === 'global' ? 'global' : 'project';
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
        {saving ? '保存中…' : '确认保存'}
      </Button>
    </div>
  </form>;
}

function MemoryList({ creating, onCloseCreate }: { creating: boolean; onCloseCreate: () => void }) {
  const toast = useToast();
  const [items, setItems] = useState<ProjectMemory[]>([]);
  const [filter, setFilter] = useState<ScopeFilter>('all');
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(true);
  const [editing, setEditing] = useState('');
  const [deleting, setDeleting] = useState('');
  const [busyId, setBusyId] = useState('');
  const [removing, setRemoving] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const [error, setError] = useState('');
  const lastWrite = useRef(0);

  useEffect(() => {
    const controller = new AbortController();
    const version = lastWrite.current;
    memoryApi.list(controller.signal).then(rows => {
      if (!controller.signal.aborted && version === lastWrite.current) {
        setItems(rows);
        setError('');
      }
    }).catch(reason => {
      if (!controller.signal.aborted) setError(errorText(reason));
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [revision]);

  const reload = () => {
    setLoading(true);
    setError('');
    setRevision(n => n + 1);
  };

  const remove = async (id: string) => {
    setRemoving(true);
    setDeleteError('');
    try {
      await memoryApi.remove(id);
      lastWrite.current++;
      setItems(previous => previous.filter(row => row.id !== id));
      setDeleting('');
      toast.show('已删除记忆');
    } catch (reason) {
      setDeleteError(errorText(reason));
    } finally {
      setRemoving(false);
    }
  };

  const quickUpdate = async (row: ProjectMemory, patch: Partial<MemoryDraft>, message: string) => {
    setBusyId(row.id);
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

  const globalCount = items.filter(row => rowScope(row) === 'global').length;
  const projectCount = items.length - globalCount;
  const visibleItems = filter === 'all'
    ? items
    : items.filter(row => rowScope(row) === filter);

  const defaultCreateScope: MemoryScope = filter === 'project' ? 'project' : 'global';

  return <>
    <div className="memory-toolbar">
      <SegmentedControl<ScopeFilter>
        label="记忆范围筛选"
        value={filter}
        onChange={setFilter}
        options={[
          { value: 'all', label: `全部 (${items.length})` },
          { value: 'global', label: `全局偏好 (${globalCount})` },
          { value: 'project', label: `当前项目 (${projectCount})` },
        ]}
      />
      <p className="memory-hint">
        全局记忆会在所有项目和日常对话中自动生效；项目记忆仅对当前工作区隔离生效。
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

    {loading && <div className="space-y-3 py-3" role="status">
      <span className="sr-only">正在加载记忆…</span>
      <Skeleton className="h-16 w-full rounded-xl" />
      <Skeleton className="h-16 w-full rounded-xl" />
    </div>}

    {error && <p className="settings-error" role="alert">
      {error} <button type="button" className="link-button" onClick={reload}>重新加载记忆</button>
    </p>}

    {!loading && !error && visibleItems.length === 0 && !creating && <p className="muted memory-empty">
      {filter === 'global'
        ? '还没有全局偏好或约束。点击右上角「添加记忆」，或在对话中告诉 Agent 你的习惯，它会在所有项目中持续遵守。'
        : '还没有项目记忆。Agent 在对话中自动学习沉淀的习惯、决策与项目上下文会集中展示在这里，供你随时查看、提升为全局或清理。'}
    </p>}

    <ul className="memory-list">
      {visibleItems.map(row => {
        const scope = rowScope(row);
        const isBusy = removing || busyId === row.id;
        return <li key={row.id} className={row.pinned ? 'memory-item pinned' : 'memory-item'}>
          <div className="memory-badges">
            <span className={`memory-scope-badge ${scope}`}>
              {scope === 'global' ? <Globe size={12} /> : <FolderGit2 size={12} />}
              {scope === 'global' ? '全局' : '当前项目'}
            </span>
            <span className="chip">{kindLabel[row.kind] || row.kind}</span>
            {row.origin === 'auto' && <span className="memory-meta-badge auto"><Sparkles size={11} />自动学习</span>}
            {row.pinned && <span className="memory-meta-badge pinned"><Pin size={11} />已置顶</span>}
            {(row.hit_count ?? 0) > 0 && <span className="memory-hit-count">已命中 {row.hit_count} 次</span>}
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

          <div className="memory-actions">
            {row.source_run_id ? (row.source_available
              ? <a className="link-button" title={row.source_session_id + ' / ' + row.source_run_id}
                  href={'?' + new URLSearchParams({ session: row.source_session_id, run: row.source_run_id })}>来源对话 · {shortId(row.source_run_id)}</a>
              : <span title={row.source_session_id + ' / ' + row.source_run_id}>来源运行已清理 · {shortId(row.source_run_id)}</span>)
              : <span>手动添加</span>}
            {editing !== row.id && deleting !== row.id && <>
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
              <button type="button" className="link-button" disabled={isBusy} onClick={() => { setDeleting(''); setEditing(row.id); }}>修改</button>
              <button type="button" className="link-button" disabled={isBusy} onClick={() => { setEditing(''); setDeleteError(''); setDeleting(row.id); }}>删除</button>
            </>}
            {deleting === row.id && <>
              {deleteError && <p className="settings-error" role="alert">{deleteError}</p>}
              <Button type="button" size="small" disabled={removing} onClick={() => setDeleting('')}>取消</Button>
              <Button type="button" size="small" variant="destructive" disabled={removing} onClick={() => void remove(row.id)}>{deleteError ? '重试删除' : '确认删除'}</Button>
            </>}
          </div>
        </li>;
      })}
    </ul>
  </>;
}

export function ProjectMemories() {
  const [creating, setCreating] = useState(false);
  return <section aria-label="记忆中心">
    <div className="page-head">
      <div>
        <h2>记忆中心</h2>
        <p>管理跨项目的个人习惯与约束，以及当前工作区自动沉淀的长期上下文。</p>
      </div>
      <div className="settings-actions">
        <Button type="button" variant={creating ? 'secondary' : 'primary'} size="small" onClick={() => setCreating(value => !value)}>
          {creating ? '收起表单' : <><Plus size={14} />添加记忆</>}
        </Button>
      </div>
    </div>
    <MemoryList creating={creating} onCloseCreate={() => setCreating(false)} />
  </section>;
}
