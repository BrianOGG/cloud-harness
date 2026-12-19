import { getStored, persist, mergeTable } from './storage';
import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError, isNotFound } from './api';
import type { SessionMessage, SessionView } from './api';
import { errorText } from './format';
import { syncSessionMessages, type TranscriptSnapshot } from './history';

export function sessionTitle(session: SessionView | undefined, fallback?: string) {
  return session?.title || fallback || '未命名对话';
}

export function readStored<T>(key: string, fallback: T): T {
  try {
    const raw = getStored(key);
    if (!raw) return fallback;
    const value = JSON.parse(raw);
    if (value == null || typeof value !== typeof fallback || Array.isArray(value) !== Array.isArray(fallback)) return fallback;
    return value as T;
  } catch {
    return fallback;
  }
}

// State that is also written to localStorage as JSON.
export function useStored<T>(key: string, fallback: T) {
  const [value, setValue] = useState<T>(() => readStored(key, fallback));
  useEffect(() => {
    persist(key, JSON.stringify(value));
  }, [key, value]);
  return [value, setValue] as const;
}

export function useStoredTable<T>(key: string, valid: (entry: T) => boolean) {
  const [value, setValue] = useState(() => {
    const table = readStored<Record<string, T>>(key, {});
    return Object.fromEntries(Object.entries(table).filter(([, item]) => valid(item)));
  });
  const previous = useRef(value);
  useEffect(() => {
    mergeTable(key, previous.current, value);
    previous.current = value;
  }, [key, value]);
  return [value, setValue] as const;
}

export const sleep = (ms: number) => new Promise((resolve) => window.setTimeout(resolve, ms));

export function createSessionError(reason: unknown) {
  const message = errorText(reason);
  if (reason instanceof ApiError) {
    if (reason.status === 400) return message.includes('路径') ? message : `工作区路径无效：${message}`;
    if (reason.status === 403) return message.includes('允许') ? message : `此目录不在允许范围内，不能作为工作区：${message}`;
    if (reason.status === 404) return message.includes('不存在') ? message : `工作区目录不存在或不是目录：${message}`;
    if (reason.status === 409) return message.includes('工作区') || message.includes('工作树') ? message : `此目录当前不能作为工作区：${message}`;
  }
  return message;
}

export function sendRunError(reason: unknown) {
  const message = errorText(reason);
  if (reason instanceof ApiError && reason.status === 409 && message.includes('工作区目录不存在')) {
    return `${message}。请新建对话并选择其他文件夹`;
  }
  return `发送失败：${message}`;
}

// Coalesce updates while a sync is in flight. Each selected session owns its cursor.
export function useSessionMessages(sessionId: string | null, revision: string, onMissing: (sessionId: string) => void) {
  const [state, setState] = useState<{ sessionId: string | null; messages: SessionMessage[]; loading: boolean; error: string }>({ sessionId: null, messages: [], loading: false, error: '' });
  const current = useRef<{ sync: () => Promise<void> } | null>(null);
  const refresh = useCallback(() => current.current?.sync() ?? Promise.resolve(), []);

  useEffect(() => {
    if (!sessionId) return;
    const controller = new AbortController();
    let snapshot: TranscriptSnapshot = { cursor: '0.0', messages: [] };
    const request = {
      syncing: false,
      again: false,
      sync: async () => {
        if (controller.signal.aborted || current.current !== request) return;
        if (request.syncing) {
          request.again = true;
          return;
        }
        request.syncing = true;
        do {
          request.again = false;
          setState((previous) => ({ sessionId, messages: previous.sessionId === sessionId ? previous.messages : [], loading: true, error: '' }));
          try {
            const next = await syncSessionMessages(sessionId, snapshot, controller.signal);
            if (controller.signal.aborted || current.current !== request) return;
            snapshot = next;
            setState({ sessionId, messages: next.messages, loading: request.again, error: '' });
          } catch (reason) {
            if (controller.signal.aborted || current.current !== request) return;
            if (isNotFound(reason)) {
              onMissing(sessionId);
              return;
            }
            setState((previous) => ({ ...previous, loading: request.again, error: errorText(reason) }));
          }
        } while (request.again && !controller.signal.aborted);
        request.syncing = false;
      },
    };
    current.current = request;
    const onFocus = () => { void request.sync(); };
    const onVisible = () => { if (document.visibilityState === 'visible') onFocus(); };
    window.addEventListener('focus', onFocus);
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      controller.abort();
      if (current.current === request) current.current = null;
      window.removeEventListener('focus', onFocus);
      document.removeEventListener('visibilitychange', onVisible);
    };
  }, [sessionId, onMissing]);

  useEffect(() => { void refresh(); }, [sessionId, revision, refresh]);

  // Mask the previous session during the render before effect cleanup, too.
  const matches = state.sessionId === sessionId;
  return { messages: matches ? state.messages : [], loading: Boolean(sessionId) && (!matches || state.loading), error: matches ? state.error : '', refresh };
}
