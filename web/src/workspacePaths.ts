import type { WorkspaceRoot, WorkspaceRootsResponse } from './api';

export interface WorkspaceScope {
  sessionId?: string;
  draftWorkspace?: string;
}

export function workspaceUrl(endpoint: string, scope: WorkspaceScope, params = new URLSearchParams()) {
  if (scope.draftWorkspace) params.set('workspace', scope.draftWorkspace);
  const query = params.toString();
  return query ? endpoint + '?' + query : endpoint;
}

/** The project that settings pages manage: the open conversation's, set by App. */
export const settingsProject: { scope: WorkspaceScope; path?: string } = { scope: {} };

export function settingsUrl(endpoint: string) {
  const { sessionId, draftWorkspace } = settingsProject.scope;
  const scope = sessionId ? 'session_id=' + encodeURIComponent(sessionId) : draftWorkspace ? 'workspace=' + encodeURIComponent(draftWorkspace) : '';
  return scope ? endpoint + (endpoint.includes('?') ? '&' : '?') + scope : endpoint;
}

export function projectScopeLabel() {
  return '项目 · ' + (settingsProject.path ? pathBaseName(settingsProject.path) : '当前工作区');
}

export function pathBaseName(path: string) {
  const trimmed = path.replace(/\/+$/, '');
  if (!trimmed) return '/';
  return trimmed.split('/').at(-1) || '/';
}

function parts(path: string) {
  return path.split('/').filter(Boolean);
}

function suffix(path: string, count: number) {
  return parts(path).slice(-count).join('/');
}

export function workspaceDisplay(path: string, peers: string[] = []) {
  const segments = parts(path);
  const base = segments.at(-1) || '/';
  if (base === '/') return { name: '/', detail: '' };
  const others = [...new Set(peers)].filter((peer) => peer !== path && pathBaseName(peer) === base);
  let count = 1;
  while (count < segments.length && others.some((peer) => suffix(peer, count) === suffix(path, count))) count += 1;
  const name = suffix(path, count) || base;
  const leading = segments.slice(0, Math.max(0, segments.length - count));
  return { name, detail: leading.length ? '/' + leading.join('/') : '/' };
}

export function preferredWorkspace(data: WorkspaceRootsResponse) {
  return data.recent.find((item) => item.exists)?.path || data.default;
}

export function containingRoot(path: string, roots: WorkspaceRoot[]) {
  let best: WorkspaceRoot | undefined;
  for (const root of roots) {
    const prefix = root.path.endsWith('/') ? root.path : root.path + '/';
    if (path !== root.path && !path.startsWith(prefix)) continue;
    if (!best || root.path.length > best.path.length) best = root;
  }
  return best;
}
