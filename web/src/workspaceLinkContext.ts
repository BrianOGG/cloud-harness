import { createContext, useContext } from 'react';

export interface WorkspaceLinkActions {
  workspace?: string;
  fileExists?: (path: string) => Promise<boolean>;
  openFile: (relPath: string) => void;
  downloadFile: (relPath: string) => void;
  openUrl?: (url: string) => void;
}

export const WorkspaceLinkContext = createContext<WorkspaceLinkActions | null>(null);

export function useWorkspaceLinks(): WorkspaceLinkActions | null {
  return useContext(WorkspaceLinkContext);
}

// resolveWorkspaceFileHref extracts a clean relative workspace file path from
// Markdown link targets such as "index.html", "./dist/report.html#top",
// "file:///workspace/index.html", or "<workspace>/index.html".
export function resolveWorkspaceFileHref(rawHref?: string, workspace?: string): string | undefined {
  if (!rawHref) return undefined;
  let value = rawHref.trim();
  if (!value || value.startsWith('#')) return undefined;
  if (/^(?:https?:|mailto:|tel:|javascript:|data:|blob:)/i.test(value)) return undefined;

  // Strip fragment and query parameters (e.g. docs/README.md#usage -> docs/README.md).
  const hashIdx = value.indexOf('#');
  if (hashIdx >= 0) value = value.slice(0, hashIdx);
  const queryIdx = value.indexOf('?');
  if (queryIdx >= 0) value = value.slice(0, queryIdx);
  if (!value) return undefined;

  if (/^file:\/\//i.test(value)) {
    try {
      value = decodeURIComponent(new URL(value).pathname);
    } catch {
      return undefined;
    }
  } else {
    try {
      value = decodeURIComponent(value);
    } catch { /* Keep raw value if percent-encoding is malformed. */ }
  }

  value = value.replace(/\\/gu, '/');
  if (value.startsWith('/workspace/')) {
    value = value.slice('/workspace/'.length);
  } else if (workspace) {
    const cleanWs = workspace.replace(/\\/gu, '/').replace(/\/+$/u, '');
    if (cleanWs && value.startsWith(`${cleanWs}/`)) {
      value = value.slice(cleanWs.length + 1);
    }
  }

  // Reject API / UI / absolute host paths outside the workspace.
  if (value.startsWith('/')) return undefined;
  while (value.startsWith('./')) value = value.slice(2);
  value = value.replace(/\/+$/u, '');
  if (!value || value === '.') return undefined;

  const segments = value.split('/');
  if (segments.some(seg => seg === '..' || seg === '')) return undefined;
  return segments.join('/');
}
