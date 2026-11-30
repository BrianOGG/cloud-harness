import { Icon } from './Icon';
import { Button } from './components/ui/button';
import { useEffect, useRef, useState } from 'react';
import type { MemoryDraft, ProjectMemory } from './projectMemoryApi';
import { memoryApi } from './projectMemoryApi';
import { errorText, shortId } from './format';
import { Select } from './components/ui/select';

const kindLabel = { fact: '事实', decision: '决定' };

function MemoryForm({ initial, onSave, onCancel }: {
  initial: MemoryDraft;
  onSave: (draft: MemoryDraft) => Promise<void>;
  onCancel: () => void;
}) {
  const [kind, setKind] = useState(initial.kind);
  const [content, setContent] = useState(initial.content);
  const [saving, setSaving] = useState(false);
  const length = Array.from(content.trim()).length;
  const [error, setError] = useState('');
  return <form className="memory-form" aria-label="确认项目记忆" onSubmit={async event => {
    event.preventDefault();
    setSaving(true);
    setError('');
    try { await onSave({ kind, content: content.trim() }); }
    catch (reason) { setError(errorText(reason)); }
    finally { setSaving(false); }
  }}>
    <label>类型 <Select menuLabel="类型" value={kind} disabled={saving} onChange={value => setKind(value as MemoryDraft['kind'])} options={[
      { value: 'fact', label: '事实' }, { value: 'decision', label: '决定' },
    ]} /></label>
    <textarea aria-label="记忆内容" placeholder="写下供本项目后续对话参考的内容，请勿填写密钥。" value={content} rows={3}
      disabled={saving} onChange={event => setContent(event.target.value)} autoFocus />
    {error && <p role="alert" className="settings-error">{error}</p>}
    <div className="memory-actions">
      <span className="memory-length">{length} / 500</span>
      <Button type="button" size="small" disabled={saving} onClick={onCancel}>取消</Button>
      <Button type="submit" variant="primary" size="small" disabled={saving || length === 0 || length > 500}>{saving ? '保存中…' : '确认保存'}</Button>
    </div>
  </form>;
}

function selectedReplyText(button: HTMLButtonElement) {
  const selection = window.getSelection();
  const reply = button.closest('article')?.querySelector('.turn-final');
  if (!selection?.rangeCount || selection.isCollapsed || !reply?.contains(selection.getRangeAt(0).commonAncestorContainer)) return '';
  return selection.toString().trim();
}

export function ConfirmMemory({ sessionId, runId }: { sessionId: string; runId: string }) {
  const [draft, setDraft] = useState<MemoryDraft | null>(null);
  const [saved, setSaved] = useState(false);
  if (draft) return <MemoryForm initial={draft} onCancel={() => setDraft(null)} onSave={async value => {
    await memoryApi.confirm(value, sessionId, runId);
    setDraft(null);
    setSaved(true);
  }} />;
  return <div className="memory-promotion">
    <button type="button" className="icon-button" title="存为项目记忆" onMouseDown={event => {
      // Keep the selected passage when this button would take pointer focus.
      if (selectedReplyText(event.currentTarget)) event.preventDefault();
    }} onClick={event => {
      setDraft({ kind: 'fact', content: selectedReplyText(event.currentTarget) });
      setSaved(false);
    }}><Icon name="bookmark" size={17} /><span className="sr-only">存为项目记忆</span></button>
    {saved && <span role="status">已保存，可在设置中查看</span>}
  </div>;
}

function MemoryList() {
  const [items, setItems] = useState<ProjectMemory[]>([]);
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(true);
  const [editing, setEditing] = useState('');
  const [deleting, setDeleting] = useState('');
  const [removing, setRemoving] = useState(false);
  const [deleteError, setDeleteError] = useState('');
  const [error, setError] = useState('');
  const lastWrite = useRef(0);
  useEffect(() => {
    const controller = new AbortController();
    const version = lastWrite.current;
    memoryApi.list(controller.signal).then(rows => {
      if (!controller.signal.aborted && version === lastWrite.current) { setItems(rows); setError(''); }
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
    } catch (reason) { setDeleteError(errorText(reason)); }
    finally { setRemoving(false); }
  };

  return <>
    {loading && <p role="status">正在加载记忆…</p>}
    {error && <p className="settings-error" role="alert">{error} <button type="button" className="link-button" onClick={reload}>重新加载记忆</button></p>}
    {!loading && !error && items.length === 0 && <p>还没有项目记忆。在历史答复下选择「存为项目记忆」。</p>}
    <ul className="memory-list">
      {items.map(row => <li key={row.id}>
        <span className="chip">{kindLabel[row.kind]}</span>
        {editing === row.id ? <MemoryForm initial={row} onCancel={() => setEditing('')} onSave={async draft => {
          await memoryApi.correct(row.id, draft);
          lastWrite.current++;
          setItems(previous => previous.some(item => item.id === row.id)
            ? [{ ...row, ...draft }, ...previous.filter(item => item.id !== row.id)] : previous);
          setEditing(current => current === row.id ? '' : current);
        }} /> : <p className="memory-text">{row.content}</p>}
        <div className="memory-actions">
          {row.source_available
            ? <a className="link-button" title={row.source_session_id + ' / ' + row.source_run_id}
                href={'?' + new URLSearchParams({ session: row.source_session_id, run: row.source_run_id })}>来源对话 · {shortId(row.source_run_id)}</a>
            : <span title={row.source_session_id + ' / ' + row.source_run_id}>来源运行已清理 · {shortId(row.source_run_id)}</span>}
          {editing !== row.id && deleting !== row.id && <>
            <button type="button" className="link-button" disabled={removing} onClick={() => { setDeleting(''); setEditing(row.id); }}>修改</button>
            <button type="button" className="link-button" disabled={removing} onClick={() => { setEditing(''); setDeleteError(''); setDeleting(row.id); }}>删除</button>
          </>}
          {deleting === row.id && <>
            {deleteError && <p className="settings-error" role="alert">{deleteError}</p>}
            <Button type="button" size="small" disabled={removing} onClick={() => setDeleting('')}>取消</Button>
            <Button type="button" size="small" disabled={removing} onClick={() => void remove(row.id)}>{deleteError ? '重试删除' : '确认删除'}</Button>
          </>}
        </div>
      </li>)}
    </ul>
  </>;
}

export function ProjectMemories() {
  return <section aria-label="项目记忆"><div className="page-head"><h2>项目记忆</h2></div><MemoryList /></section>;
}
