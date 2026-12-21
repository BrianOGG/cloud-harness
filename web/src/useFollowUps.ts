import { useCallback, useEffect, useRef, useState } from 'react';
import { errorText } from './format';
import { followUps, type FollowUpItem, type FollowUpMode } from './followUpApi';
import { startVisiblePolling } from './polling';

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

export const keyOf = (item: FollowUpItem) => JSON.stringify([item.run_id, item.id]);
const emptyItems: FollowUpItem[] = [];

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
    const stopPolling = startVisiblePolling(() => load(ctl.signal), 1500, { immediate: true, repeat: watching });
    return () => {
      mounted.current = false;
      ctl.abort();
      stopPolling();
    };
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
