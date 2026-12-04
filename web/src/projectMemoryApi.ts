import { req } from './api';

export type MemoryScope = 'global' | 'project';
export type MemoryKind = 'preference' | 'constraint' | 'fact' | 'decision' | 'lesson';
export type MemoryOrigin = 'manual' | 'auto';
export type MemoryStatus = 'active' | 'archived';

export interface MemoryListOptions {
  includeArchived?: boolean;
}

export interface MemoryDraft {
  kind: MemoryKind;
  content: string;
  scope?: MemoryScope;
  pinned?: boolean;
}

export interface ProjectMemory {
  id: string;
  scope?: MemoryScope;
  project_id?: string;
  kind: MemoryKind;
  content: string;
  origin?: MemoryOrigin;
  pinned?: boolean;
  hit_count?: number;
  last_hit_at?: string;
  status?: MemoryStatus;
  archive_reason?: string;
  source_session_id: string;
  source_run_id: string;
  source_available: boolean;
  updated_at: string;
}

const path = '/v1/project-memories';
const item = (id: string) => path + '/' + encodeURIComponent(id);

export const memoryApi = {
  list: (signal: AbortSignal, options?: MemoryListOptions) => req<ProjectMemory[]>(path + (options?.includeArchived ? '?include_archived=true' : ''), { signal }),
  create: (draft: MemoryDraft) => req<ProjectMemory>(path, { method: 'POST', body: JSON.stringify(draft) }),
  correct: (id: string, draft: MemoryDraft) => req<void>(item(id), { method: 'PUT', body: JSON.stringify(draft) }),
  remove: (id: string) => req<void>(item(id), { method: 'DELETE' }),
};
