import { ApiError, fetchWithToken, req } from './api';

export type WorkspaceFileKind = 'dir' | 'html' | 'svg' | 'image' | 'markdown' | 'pdf' | 'text' | 'binary';

export interface WorkspaceFileEntry {
  name: string;
  path: string;
  is_dir: boolean;
  size: number;
  mod_time: string;
  mime_type?: string;
  kind: WorkspaceFileKind;
}

export interface WorkspaceTreeResponse {
  workspace: string;
  path: string;
  parent?: string;
  has_parent: boolean;
  entries: WorkspaceFileEntry[];
  truncated?: boolean;
}

export interface WorkspaceFileContentResponse {
  workspace: string;
  path: string;
  name: string;
  size: number;
  mod_time: string;
  mime_type: string;
  kind: WorkspaceFileKind;
  content?: string;
  truncated?: boolean;
  binary?: boolean;
  preview_url?: string;
}

const UPLOAD_CHUNK_BYTES = 512 * 1024;

function bytesToBase64(bytes: Uint8Array): string {
  let binary = '';
  const step = 0x8000;
  for (let i = 0; i < bytes.length; i += step) {
    binary += String.fromCharCode(...bytes.subarray(i, i + step));
  }
  return btoa(binary);
}

export function workspaceRawFileUrl(options: { sessionId?: string; path: string; download?: boolean }): string {
  const params = new URLSearchParams();
  if (options.sessionId) params.set('session_id', options.sessionId);
  params.set('path', options.path);
  if (options.download) params.set('download', '1');
  return `/v1/workspace-files/raw?${params.toString()}`;
}

export const workspaceFileApi = {
  listTree: (options: { sessionId?: string; path?: string; q?: string; showHidden?: boolean; signal?: AbortSignal } = {}) => {
    const params = new URLSearchParams();
    if (options.sessionId) params.set('session_id', options.sessionId);
    if (options.path) params.set('path', options.path);
    if (options.q) params.set('q', options.q);
    if (options.showHidden) params.set('show_hidden', '1');
    const query = params.toString();
    return req<WorkspaceTreeResponse>(`/v1/workspace-files/tree${query ? `?${query}` : ''}`, { signal: options.signal });
  },

  readContent: (options: { sessionId?: string; path: string; signal?: AbortSignal }) => {
    const params = new URLSearchParams();
    if (options.sessionId) params.set('session_id', options.sessionId);
    params.set('path', options.path);
    return req<WorkspaceFileContentResponse>(`/v1/workspace-files/content?${params.toString()}`, { signal: options.signal });
  },

  fetchBlob: async (options: { sessionId?: string; path: string; download?: boolean; signal?: AbortSignal }): Promise<Blob> => {
    const url = workspaceRawFileUrl(options);
    const response = await fetchWithToken(url, { signal: options.signal });
    if (!response.ok) {
      let message = `${response.status} 文件获取失败`;
      try {
        const body = await response.json();
        if (typeof body?.error === 'string') message = body.error;
        else if (body?.error?.message) message = body.error.message;
      } catch { /* Ignore non-JSON error bodies. */ }
      throw new ApiError(response.status, message);
    }
    return response.blob();
  },

  downloadFile: async (options: { sessionId?: string; path: string }): Promise<void> => {
    const blob = await workspaceFileApi.fetchBlob({ ...options, download: true });
    const objectUrl = URL.createObjectURL(blob);
    const name = options.path.split('/').filter(Boolean).at(-1) || 'download';
    try {
      const link = document.createElement('a');
      link.href = objectUrl;
      link.download = name;
      link.style.display = 'none';
      document.body.appendChild(link);
      link.click();
      link.remove();
    } finally {
      window.setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
    }
  },

  mkdir: (options: { sessionId?: string; path: string }) =>
    req<WorkspaceFileEntry>('/v1/workspace-files/mkdir', {
      method: 'POST',
      body: JSON.stringify({ session_id: options.sessionId || undefined, path: options.path }),
    }),

  uploadFile: async (options: { sessionId?: string; dir?: string; file: File; onProgress?: (ratio: number) => void }): Promise<WorkspaceFileEntry> => {
    const buffer = new Uint8Array(await options.file.arrayBuffer());
    const targetPath = options.dir ? `${options.dir.replace(/\/+$/u, '')}/${options.file.name}` : options.file.name;
    const total = buffer.byteLength;
    if (total === 0) {
      options.onProgress?.(1);
      return req<WorkspaceFileEntry>('/v1/workspace-files/upload', {
        method: 'POST',
        body: JSON.stringify({ session_id: options.sessionId || undefined, path: targetPath, offset: 0, total_size: 0, data: '' }),
      });
    }
    let last: WorkspaceFileEntry | undefined;
    for (let offset = 0; offset < total; offset += UPLOAD_CHUNK_BYTES) {
      const slice = buffer.subarray(offset, Math.min(total, offset + UPLOAD_CHUNK_BYTES));
      last = await req<WorkspaceFileEntry>('/v1/workspace-files/upload', {
        method: 'POST',
        body: JSON.stringify({
          session_id: options.sessionId || undefined,
          path: targetPath,
          offset,
          total_size: total,
          data: bytesToBase64(slice),
        }),
      });
      options.onProgress?.(Math.min(1, (offset + slice.byteLength) / total));
    }
    return last!;
  },

  rename: (options: { sessionId?: string; from: string; to: string }) =>
    req<WorkspaceFileEntry>('/v1/workspace-files/rename', {
      method: 'PATCH',
      body: JSON.stringify({ session_id: options.sessionId || undefined, from: options.from, to: options.to }),
    }),

  remove: (options: { sessionId?: string; path: string }) => {
    const params = new URLSearchParams();
    if (options.sessionId) params.set('session_id', options.sessionId);
    params.set('path', options.path);
    return req<void>(`/v1/workspace-files?${params.toString()}`, { method: 'DELETE' });
  },
};

export function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10 * 1024 ? 1 : 0)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}
