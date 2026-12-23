import { workspaceUrl, type WorkspaceScope } from './workspacePaths';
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
const MAX_UPLOAD_BYTES = 20 * 1024 * 1024;

function bytesToBase64(bytes: Uint8Array): string {
  let binary = '';
  const step = 0x8000;
  for (let i = 0; i < bytes.length; i += step) {
    binary += String.fromCharCode(...bytes.subarray(i, i + step));
  }
  return btoa(binary);
}

export function workspaceRawFileUrl(options: WorkspaceScope & { path: string; download?: boolean }): string {
  const params = new URLSearchParams();
  if (options.sessionId) params.set('session_id', options.sessionId);
  params.set('path', options.path);
  if (options.download) params.set('download', '1');
  return workspaceUrl('/v1/workspace-files/raw', options, params);
}

// Share directory metadata across transcript links for one session revision.
export function workspaceFileLookup({ sessionId, draftWorkspace }: WorkspaceScope & {
  sessionRevision: string;
  connectionRevision: number;
}) {
  const directories = new Map<string, Promise<Set<string>>>();
  return async (path: string) => {
    const parent = path.slice(0, Math.max(0, path.lastIndexOf('/')));
    let files = directories.get(parent);
    if (!files) {
      if (directories.size >= 64) return false;
      files = workspaceFileApi.listTree({ sessionId, draftWorkspace, path: parent, showHidden: true })
        .then(tree => new Set(tree.entries.filter(entry => !entry.is_dir).map(entry => entry.path)))
        .catch(() => new Set<string>());
      directories.set(parent, files);
    }
    return (await files).has(path);
  };
}

export const workspaceFileApi = {
  listTree: (options: WorkspaceScope & { path?: string; q?: string; showHidden?: boolean; signal?: AbortSignal } = {}) => {
    const params = new URLSearchParams();
    if (options.sessionId) params.set('session_id', options.sessionId);
    if (options.path) params.set('path', options.path);
    if (options.q) params.set('q', options.q);
    if (options.showHidden) params.set('show_hidden', '1');
    return req<WorkspaceTreeResponse>(workspaceUrl('/v1/workspace-files/tree', options, params), { signal: options.signal });
  },

  readContent: (options: WorkspaceScope & { path: string; signal?: AbortSignal }) => {
    const params = new URLSearchParams();
    if (options.sessionId) params.set('session_id', options.sessionId);
    params.set('path', options.path);
    return req<WorkspaceFileContentResponse>(workspaceUrl('/v1/workspace-files/content', options, params), { signal: options.signal });
  },

  fetchBlob: async (options: WorkspaceScope & { path: string; download?: boolean; signal?: AbortSignal }): Promise<Blob> => {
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

  downloadFile: async (options: WorkspaceScope & { path: string }): Promise<void> => {
    const blob = await workspaceFileApi.fetchBlob({ ...options, download: true });
    const name = options.path.split('/').filter(Boolean).at(-1) || 'download';
    saveDownload(blob, name);
  },

  mkdir: (options: WorkspaceScope & { path: string }) =>
    req<WorkspaceFileEntry>(workspaceUrl('/v1/workspace-files/mkdir', options), {
      method: 'POST',
      body: JSON.stringify({ session_id: options.sessionId || undefined, path: options.path }),
    }),

  uploadFile: async (options: WorkspaceScope & { dir?: string; file: File; signal?: AbortSignal; onProgress?: (ratio: number) => void }): Promise<WorkspaceFileEntry> => {
    const targetPath = options.dir ? `${options.dir.replace(/\/+$/u, '')}/${options.file.name}` : options.file.name;
    const total = options.file.size;
    if (total > MAX_UPLOAD_BYTES) throw new Error('单文件上传大小不能超过 20 MiB');
    const writeId = Array.from(crypto.getRandomValues(new Uint8Array(16)), (byte) => byte.toString(16).padStart(2, '0')).join('');
    let offset = 0;
    let result: WorkspaceFileEntry;
    do {
      options.signal?.throwIfAborted();
      const end = Math.min(offset + UPLOAD_CHUNK_BYTES, total);
      const chunk = new Uint8Array(await options.file.slice(offset, end).arrayBuffer());
      result = await req<WorkspaceFileEntry>(workspaceUrl('/v1/workspace-files/upload', options), {
        method: 'POST',
        signal: options.signal,
        body: JSON.stringify({
          session_id: options.sessionId || undefined,
          path: targetPath,
          offset,
          total_size: total,
          data: bytesToBase64(chunk),
          atomic: true,
          write_id: writeId,
        }),
      });
      offset = end;
      options.onProgress?.(total === 0 ? 1 : offset / total);
    } while (offset < total);
    return result;
  },

  rename: (options: WorkspaceScope & { from: string; to: string }) =>
    req<WorkspaceFileEntry>(workspaceUrl('/v1/workspace-files/rename', options), {
      method: 'PATCH',
      body: JSON.stringify({ session_id: options.sessionId || undefined, from: options.from, to: options.to }),
    }),

  remove: (options: WorkspaceScope & { path: string }) => {
    const params = new URLSearchParams();
    if (options.sessionId) params.set('session_id', options.sessionId);
    params.set('path', options.path);
    return req<void>(workspaceUrl('/v1/workspace-files', options, params), { method: 'DELETE' });
  },
};

export function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10 * 1024 ? 1 : 0)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function saveDownload(blob: Blob, name: string) {
  const objectUrl = URL.createObjectURL(blob);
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
}
