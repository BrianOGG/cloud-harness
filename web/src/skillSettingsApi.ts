import { createContext } from 'react';
import { req } from './api';
import { pathBaseName, settingsUrl, type WorkspaceScope } from './workspacePaths';
import type { SkillSummary } from './skills';

export type SkillScope = 'project' | 'global';
export interface ScopedSkill extends SkillSummary {
  scope: SkillScope;
  effective: boolean;
}
export interface SkillOrigin { owner: string; slug: string; version: string }
export interface SkillDocument {
  origin?: SkillOrigin;
  modified?: boolean;
  name: string;
  description: string;
  scope: SkillScope;
  content: string;
  truncated: boolean;
  revision?: string;
}

const base = '/v1/skill-definitions';
const path = (scope: SkillScope, name: string) => `${base}/${scope}/${encodeURIComponent(name)}`;

export function skillSettingsFor(project: WorkspaceScope, workspace?: string) {
  const url = (endpoint: string) => settingsUrl(endpoint, project);
  return {
    url,
    projectLabel: '项目 · ' + (workspace ? pathBaseName(workspace) : '当前工作区'),
    list: (signal: AbortSignal) => req<ScopedSkill[]>(url(base), { signal }),
    open: ({ scope, name }: ScopedSkill) => req<SkillDocument>(url(path(scope, name))),
    create: (scope: SkillScope, content: string) => req<SkillDocument>(url(`${base}/${scope}`), {
      method: 'POST', body: JSON.stringify({ content }),
    }),
    update: ({ scope, name, revision }: SkillDocument, content: string) => req<SkillDocument>(url(path(scope, name)), {
      method: 'PUT', body: JSON.stringify({ content, revision }),
    }),
    remove: ({ scope, name, revision }: SkillDocument) => req<void>(url(path(scope, name)), {
      method: 'DELETE', body: JSON.stringify({ revision }),
    }),
  };
}

export const SkillSettingsContext = createContext(skillSettingsFor({}));
