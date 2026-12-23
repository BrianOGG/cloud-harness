import { workspaceUrl, type WorkspaceScope } from './workspacePaths';
import { fetchWithToken, req } from './api';
import { EventStreamDecoder } from './sse';

export interface TerminalSessionView {
  id: string;
  workspace: string;
  shell: string;
  cols: number;
  rows: number;
  running: boolean;
  exit_code: number;
}

function base64ToBytes(b64: string): Uint8Array {
  if (!b64) return new Uint8Array(0);
  const raw = atob(b64);
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
  return bytes;
}

export const terminalApi = {
  ensure: (options: WorkspaceScope & { cols: number; rows: number; restart?: boolean }) =>
    req<TerminalSessionView>(workspaceUrl('/v1/terminal/sessions', options), {
      method: 'POST',
      body: JSON.stringify({
        session_id: options.sessionId || undefined,
        cols: options.cols,
        rows: options.rows,
        restart: options.restart || undefined,
      }),
    }),

  sendInput: (terminalId: string, data: string) =>
    req<void>(`/v1/terminal/sessions/${encodeURIComponent(terminalId)}/input`, {
      method: 'POST',
      body: JSON.stringify({ data }),
    }),

  resize: (terminalId: string, cols: number, rows: number) =>
    req<TerminalSessionView>(`/v1/terminal/sessions/${encodeURIComponent(terminalId)}/resize`, {
      method: 'POST',
      body: JSON.stringify({ cols, rows }),
    }),

  close: (terminalId: string) =>
    req<void>(`/v1/terminal/sessions/${encodeURIComponent(terminalId)}`, {
      method: 'DELETE',
    }),

  stream: async (
    terminalId: string,
    signal: AbortSignal,
    handlers: {
      onSnapshot: (bytes: Uint8Array, running: boolean, exitCode: number) => void;
      onOutput: (bytes: Uint8Array) => void;
      onExit: (exitCode: number) => void;
      onError: (message: string) => void;
    },
  ): Promise<void> => {
    try {
      const response = await fetchWithToken(`/v1/terminal/sessions/${encodeURIComponent(terminalId)}/stream`, { signal });
      if (!response.ok || !response.body) {
        handlers.onError(response.status === 404 ? '终端会话不存在或已关闭。' : '无法连接终端输出流。');
        return;
      }
      const reader = response.body.getReader();
      const decoder = new EventStreamDecoder();
      let exited = false;
      while (!signal.aborted) {
        const { done, value } = await reader.read();
        if (done) break;
        for (const event of decoder.push(value)) {
          try {
            const payload = JSON.parse(event.data) as { data?: string; running?: boolean; exit_code?: number };
            if (event.type === 'terminal.snapshot') {
              exited = payload.running === false;
              handlers.onSnapshot(base64ToBytes(payload.data || ''), Boolean(payload.running), payload.exit_code || 0);
            } else if (event.type === 'terminal.output') {
              handlers.onOutput(base64ToBytes(payload.data || ''));
            } else if (event.type === 'terminal.exit') {
              exited = true;
              handlers.onExit(payload.exit_code || 0);
            }
          } catch { /* Ignore malformed SSE frames. */ }
        }
      }
      reader.releaseLock();
      if (!signal.aborted && !exited) handlers.onError('终端输出连接已断开，可重新连接当前终端。');
    } catch (reason) {
      if (!signal.aborted) {
        handlers.onError(reason instanceof Error ? reason.message : '终端连接已断开。');
      }
    }
  },
};
