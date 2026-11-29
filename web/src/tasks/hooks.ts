import { useCallback, useEffect, useRef, useState } from 'react';
import { errorText } from '../format';

export function useRows<T>(load: (signal: AbortSignal) => Promise<T>, poll = false) {
  const [rows, setRows] = useState<T>();
  const [error, setError] = useState('');
  const [revision, revise] = useState(0);
  const refresh = useCallback(() => revise(n => n + 1), []);
  useEffect(() => {
    const controller = new AbortController();
    load(controller.signal).then(value => {
      if (!controller.signal.aborted) { setRows(value); setError(''); }
    }, reason => { if (!controller.signal.aborted) setError(errorText(reason)); });
    return () => controller.abort();
  }, [load, revision]);
  useEffect(() => {
    if (!poll) return;
    const timer = window.setInterval(() => { if (!document.hidden) refresh(); }, 15000);
    return () => window.clearInterval(timer);
  }, [poll, refresh]);
  return { rows, error, refresh };
}

export function useTaskAction() {
  const lock = useRef(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function act(action: () => Promise<unknown>) {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setError('');
    try { await action(); }
    catch (reason) { setError(errorText(reason)); }
    finally { lock.current = false; setBusy(false); }
  }
  return { busy, error, act };
}
