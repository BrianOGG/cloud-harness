import { useCallback, useEffect, useImperativeHandle, useRef, useState } from 'react';
import type { Ref } from 'react';
import { errorText } from './format';
import { followUps, type FollowUpItem, type FollowUpMode } from './followUpApi';
import { Select } from './components/ui/select';

export interface FollowUpContext {
  session: string;
  targets: { id: string; running: boolean }[];
  onDispatched?: (id: string) => void;
  clearSentDraft: (text: string) => void;
}
export interface FollowUpHandle { submit: () => void }
const labels = { pending: '待处理', starting: '正在派发', applied: '已加入本轮', dispatched: '已开始下一轮', cancelled: '已撤回', missed: '本轮已结束，未送达', failed: '未能启动' };
const keyOf = (item: FollowUpItem) => JSON.stringify([item.run_id, item.id]);

function FollowUpRow({ item, changed }: { item: FollowUpItem; changed: (item: FollowUpItem) => void }) {
  const [editing, setEditing] = useState<FollowUpItem | null>(null);
  const [text, setText] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const change = async (value?: string) => {
    if (saving) return;
    setSaving(true);
    setError('');
    try {
      changed(await followUps.change(editing || item, value));
      setEditing(null);
    } catch (reason) { setError(errorText(reason)); }
    finally { setSaving(false); }
  };
  const pending = item.status === 'pending' || item.status === 'starting';
  return <li className="follow-up-row">
    <small>{item.mode === 'steer' ? '本轮补充' : '下一轮'} · {labels[item.status]}</small>
    {editing && pending ? <div>
      <textarea aria-label="编辑待发消息" value={text} onChange={event => setText(event.target.value)} />
      <button type="button" disabled={saving || !text.trim()} onClick={() => void change(text.trim())}>保存</button>
      <button type="button" disabled={saving} onClick={() => { setEditing(null); setError(''); }}>取消编辑</button>
    </div> : <div><span>{item.content}</span>{pending && <>
      <button type="button" disabled={saving} onClick={() => { setEditing(item); setText(item.content); setError(''); }}>编辑</button>
      <button type="button" disabled={saving} onClick={() => void change()}>撤回</button>
    </>}</div>}
    {item.detail && <small>{item.detail}</small>}
    {error && <small role="alert">{error}</small>}
  </li>;
}

export function FollowUpPanel({ context, draft, handle }: { context: FollowUpContext; draft: string; handle: Ref<FollowUpHandle> }) {
  const { session, targets, clearSentDraft, onDispatched } = context;
  const [selectedId, setSelectedId] = useState('');
  const target = selectedId ? targets.find(run => run.id === selectedId) : targets.length === 1 ? targets[0] : undefined;
  const [items, setItems] = useState<FollowUpItem[]>([]);
  const seenRuns = useRef(new Set<string>());
  useEffect(() => {
    for (const item of items) {
      const id = item.dispatched_run_id;
      if (id && !seenRuns.current.has(id)) {
        seenRuns.current.add(id);
        onDispatched?.(id);
      }
    }
  }, [items, onDispatched]);
  const [loadError, setLoadError] = useState('');
  const [sendError, setSendError] = useState('');
  const [sending, setSending] = useState(false);
  const locked = useRef(false);
  const retry = useRef<{ run: string; id: string; mode: FollowUpMode; content: string } | null>(null);
  const mounted = useRef(false);
  const reads = useRef(0);
  const merge = useCallback((item: FollowUpItem) => {
    setItems(rows => {
      const key = keyOf(item);
      const existing = rows.find(row => keyOf(row) === key);
      return existing ? rows.map(row => keyOf(row) === key && row.revision <= item.revision ? item : row) : [...rows, item];
    });
    reads.current++;
  }, []);
  const load = useCallback(async (signal?: AbortSignal) => {
    const seq = ++reads.current;
    try {
      const rows = await followUps.list(session, signal);
      if (mounted.current && seq === reads.current && !signal?.aborted) {
        setLoadError('');
        setItems(rows);
      }
    } catch (reason) {
      if (mounted.current && seq === reads.current && !signal?.aborted) setLoadError(errorText(reason));
    }
  }, [session]);
  const waiting = items.filter(item => ['pending', 'starting'].includes(item.status));
  const watching = Boolean(targets.length || waiting.length);
  useEffect(() => {
    mounted.current = true;
    const ctl = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      await load(ctl.signal);
      if (!ctl.signal.aborted && watching) timer = setTimeout(poll, 1500);
    };
    void poll();
    return () => { mounted.current = false; ctl.abort(); clearTimeout(timer); };
  }, [load, watching, target?.id]);
  const send = async (mode: FollowUpMode) => {
    const content = draft.trim();
    if (!target || !content || locked.current || (mode === 'steer' && !target.running)) return;
    locked.current = true;
    setSending(true);
    setSendError('');
    const previous = retry.current;
    const attempt = previous && previous.run === target.id && previous.mode === mode && previous.content === content
      ? previous : { run: target.id, id: Array.from(crypto.getRandomValues(new Uint32Array(4)), word => word.toString(16).padStart(8, '0')).join(''), content, mode };
    retry.current = attempt;
    try {
      const item = await followUps.send(session, attempt.run, attempt.id, mode, content);
      clearSentDraft(draft);
      if (mounted.current) { merge(item); retry.current = null; }
    } catch (reason) { if (mounted.current) setSendError(errorText(reason)); }
    finally { locked.current = false; if (mounted.current) setSending(false); }
  };
  useImperativeHandle(handle, () => ({ submit: () => { if (target) void send(target.running ? 'steer' : 'next'); } }));
  const finished = items.filter(item => item.status !== 'pending' && item.status !== 'starting');
  const row = (item: FollowUpItem) => <FollowUpRow key={keyOf(item)} item={item} changed={merge} />;
  if (!targets.length && !items.length && !loadError && !sendError) return null;
  return <div className="follow-ups">
    {waiting.length > 0 && <ul aria-label="待发消息">{waiting.map(row)}</ul>}
    {finished.length > 0 && <details><summary>已处理消息 · {finished.length}</summary><ul>{finished.map(row)}</ul></details>}
    {(targets.length > 1 || (targets.length === 1 && !target)) && <label>目标运行 <Select compact ariaLabel="目标运行" menuLabel="目标运行" placeholder="选择运行" value={target?.id ?? ''} onChange={setSelectedId} options={
      targets.map(run => ({ value: run.id, label: run.id, title: run.id }))
    } /></label>}
    {target && <div className="follow-up-actions">
      {target.running && <button type="button" disabled={sending || !draft.trim()} onClick={() => void send('steer')}>补充本轮</button>}
      <button type="button" disabled={sending || !draft.trim()} onClick={() => void send('next')}>排入下一轮</button>
    </div>}
    {(sendError || loadError) && <small role="alert">{sendError || loadError}{loadError && <button type="button" onClick={() => void load()}>重试</button>}</small>}
  </div>;
}
