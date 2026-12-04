import { useCallback, useEffect, useRef, useState } from 'react';
import { errorText } from './format';
import { followUps, type FollowUpItem, type FollowUpMode } from './followUpApi';
import { Icon } from './Icon';
import { Select } from './components/ui/select';
import { useToast } from './components/ui/toastContext';

export interface FollowUpContext {
  session: string;
  targets: { id: string; running: boolean }[];
  onDispatched?: (id: string) => void;
  clearSentDraft: (text: string) => void;
}

export interface FollowUpState {
  target?: { id: string; running: boolean };
  targets: { id: string; running: boolean }[];
  setSelectedId: (id: string) => void;
  waiting: FollowUpItem[];
  finished: FollowUpItem[];
  merge: (item: FollowUpItem) => void;
  sending: boolean;
  loadError: string;
  sendError: string;
  load: () => Promise<void>;
  send: (mode: FollowUpMode) => Promise<void>;
  submitPrimary: () => void;
}

const labels = {
  pending: '待处理',
  starting: '正在派发',
  applied: '已加入本轮',
  dispatched: '已开始下一轮',
  cancelled: '已撤回',
  missed: '本轮已结束，未送达',
  failed: '未能启动',
};
const keyOf = (item: FollowUpItem) => JSON.stringify([item.run_id, item.id]);
const emptyItems: FollowUpItem[] = [];

function FollowUpRow({ item, changed }: { item: FollowUpItem; changed: (item: FollowUpItem) => void }) {
  const toast = useToast();
  const [editing, setEditing] = useState<FollowUpItem | null>(null);
  const [text, setText] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const change = async (value?: string) => {
    if (saving) return;
    setSaving(true);
    setError('');
    try {
      const updated = await followUps.change(editing || item, value);
      changed(updated);
      setEditing(null);
      if (value === undefined && updated.status === 'cancelled') {
        toast.show('已撤回待发消息');
      }
    } catch (reason) { setError(errorText(reason)); }
    finally { setSaving(false); }
  };
  const pending = item.status === 'pending' || item.status === 'starting';
  return <li className="follow-up-row">
    <div className="follow-up-row-head">
      <span className="follow-up-badge">{item.mode === 'steer' ? '插话本轮' : '下一轮'}</span>
      <small>{labels[item.status]}</small>
      {pending && !editing && <div className="follow-up-row-tools">
        <button type="button" disabled={saving} onClick={() => { setEditing(item); setText(item.content); setError(''); }}>编辑</button>
        <button type="button" disabled={saving} onClick={() => void change()}>撤回</button>
      </div>}
    </div>
    {editing && pending ? <div className="follow-up-edit">
      <textarea aria-label="编辑待发消息" rows={2} value={text} onChange={event => setText(event.target.value)} />
      <div className="follow-up-edit-actions">
        <button type="button" disabled={saving} onClick={() => { setEditing(null); setError(''); }}>取消编辑</button>
        <button type="button" className="follow-up-save" disabled={saving || !text.trim()} onClick={() => void change(text.trim())}>保存</button>
      </div>
    </div> : <div className="follow-up-content">{item.content}</div>}
    {item.detail && <small className="follow-up-detail">{item.detail}</small>}
    {error && <small className="follow-up-error" role="alert">{error}</small>}
  </li>;
}

export function useFollowUps(context: FollowUpContext | undefined, draft: string): FollowUpState | null {
  const session = context?.session ?? '';
  const targets = context?.targets ?? [];
  const clearSentDraft = context?.clearSentDraft;
  const onDispatched = context?.onDispatched;

  const [selected, setSelected] = useState<{ session: string; id: string }>({ session, id: '' });
  const selectedId = selected.session === session ? selected.id : '';
  const target = selectedId ? targets.find(run => run.id === selectedId) : targets.length === 1 ? targets[0] : undefined;

  const [store, setStore] = useState<{ session: string; items: FollowUpItem[]; loadError: string; sendError: string }>({
    session, items: emptyItems, loadError: '', sendError: '',
  });
  const items = store.session === session ? store.items : emptyItems;
  const loadError = store.session === session ? store.loadError : '';
  const sendError = store.session === session ? store.sendError : '';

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

  const [sending, setSending] = useState(false);
  const locked = useRef(false);
  const retry = useRef<{ session: string; run: string; id: string; mode: FollowUpMode; content: string } | null>(null);
  const mounted = useRef(false);
  const reads = useRef(0);

  const merge = useCallback((item: FollowUpItem) => {
    setStore(prev => {
      const rows = prev.session === session ? prev.items : [];
      const key = keyOf(item);
      const existing = rows.find(row => keyOf(row) === key);
      const nextRows = existing
        ? rows.map(row => keyOf(row) === key && row.revision <= item.revision ? item : row)
        : [...rows, item];
      return { session, items: nextRows, loadError: prev.session === session ? prev.loadError : '', sendError: '' };
    });
    reads.current++;
  }, [session]);

  const load = useCallback(async (signal?: AbortSignal) => {
    if (!session) return;
    const seq = ++reads.current;
    try {
      const rows = await followUps.list(session, signal);
      if (mounted.current && seq === reads.current && !signal?.aborted) {
        setStore(prev => ({
          session,
          items: rows,
          loadError: '',
          sendError: prev.session === session ? prev.sendError : '',
        }));
      }
    } catch (reason) {
      if (mounted.current && seq === reads.current && !signal?.aborted) {
        setStore(prev => ({
          session,
          items: prev.session === session ? prev.items : [],
          loadError: errorText(reason),
          sendError: prev.session === session ? prev.sendError : '',
        }));
      }
    }
  }, [session]);

  const waiting = items.filter(item => item.status === 'pending' || item.status === 'starting');
  const watching = Boolean(session && (targets.length || waiting.length));

  useEffect(() => {
    if (!session) return;
    mounted.current = true;
    const ctl = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      await load(ctl.signal);
      if (!ctl.signal.aborted && watching) timer = setTimeout(poll, 1500);
    };
    void poll();
    return () => { mounted.current = false; ctl.abort(); clearTimeout(timer); };
  }, [session, load, watching, target?.id]);

  const send = async (mode: FollowUpMode) => {
    const content = draft.trim();
    if (!session || !target || !content || locked.current || (mode === 'steer' && !target.running)) return;
    locked.current = true;
    setSending(true);
    setStore(prev => ({ ...prev, session, sendError: '' }));
    const previous = retry.current;
    const attempt = previous && previous.session === session && previous.run === target.id && previous.mode === mode && previous.content === content
      ? previous
      : { session, run: target.id, id: Array.from(crypto.getRandomValues(new Uint32Array(4)), word => word.toString(16).padStart(8, '0')).join(''), content, mode };
    retry.current = attempt;
    try {
      const item = await followUps.send(session, attempt.run, attempt.id, mode, content);
      clearSentDraft?.(draft);
      if (mounted.current) { merge(item); retry.current = null; }
    } catch (reason) {
      if (mounted.current) {
        setStore(prev => ({
          session,
          items: prev.session === session ? prev.items : [],
          loadError: prev.session === session ? prev.loadError : '',
          sendError: errorText(reason),
        }));
      }
    } finally {
      locked.current = false;
      if (mounted.current) setSending(false);
    }
  };

  if (!context) return null;
  // Cancelled (revoked) items are intentionally discarded and should not linger above the composer.
  const finished = items.filter(
    item => item.status !== 'pending' && item.status !== 'starting' && item.status !== 'cancelled',
  );
  return {
    target,
    targets,
    setSelectedId: (id: string) => setSelected({ session, id }),
    waiting,
    finished,
    merge,
    sending,
    loadError,
    sendError,
    load: () => load(),
    send,
    submitPrimary: () => { if (target) void send('next'); },
  };
}

export function FollowUpTray({ state }: { state: FollowUpState }) {
  const { targets, target, setSelectedId, waiting, finished, merge, sendError, loadError, load } = state;
  const needsTargetSelect = targets.length > 1 || (targets.length === 1 && !target);
  if (!waiting.length && !finished.length && !needsTargetSelect && !sendError && !loadError) return null;
  const row = (item: FollowUpItem) => <FollowUpRow key={keyOf(item)} item={item} changed={merge} />;
  return <div className="follow-up-tray">
    {waiting.length > 0 && <ul className="follow-up-list" aria-label="待发消息">{waiting.map(row)}</ul>}
    {finished.length > 0 && <details className="follow-up-history"><summary><Icon name="queue" size={13} /><span>已处理消息 · {finished.length}</span></summary><ul className="follow-up-list">{finished.map(row)}</ul></details>}
    {needsTargetSelect && <label className="follow-up-target">目标运行 <Select compact ariaLabel="目标运行" menuLabel="目标运行" placeholder="选择运行" value={target?.id ?? ''} onChange={setSelectedId} options={
      targets.map(run => ({ value: run.id, label: run.id, title: run.id }))
    } /></label>}
    {(sendError || loadError) && <div className="follow-up-alert" role="alert">
      <span>{sendError || loadError}</span>
      {loadError && <button type="button" onClick={() => void load()}>重试</button>}
    </div>}
  </div>;
}
