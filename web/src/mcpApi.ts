import { req } from './api';

export type MCPServer = {
  name: string;
  transport: string;
  auth: string;
  readonly: boolean;
  state: string;
  tools?: string[];
  resources?: boolean;
  prompts?: boolean;
  warnings?: string[];
  error?: string;
};

export type MCPForm = {
  name: string;
  url?: string;
  command?: string;
  args?: string[];
  readonly: boolean;
  oauth?: { issuer: string; client_id: string; redirect_uri: string; scopes?: string[] };
};
export type MCPManagement = { can_edit: boolean; can_edit_operator: boolean; can_edit_local?: boolean };

const endpoint = (name: string) => '/v1/mcp/servers/' + encodeURIComponent(name);
export const mcpApi = {
  management: (signal?: AbortSignal) => req<MCPManagement>('/v1/mcp/management', { signal }),
  configuration: (name: string) => req<MCPForm>(endpoint(name)),
  create: (value: MCPForm) => req<void>('/v1/mcp/servers', { method: 'POST', body: JSON.stringify(value) }),
  edit: (value: MCPForm) => req<void>(endpoint(value.name), { method: 'PUT', body: JSON.stringify(value) }),
  remove: (name: string) => req<void>(endpoint(name), { method: 'DELETE' }),
  list: (signal?: AbortSignal) => req<MCPServer[]>('/v1/mcp/servers', { signal }),
  connect: (name: string) => req<void>(endpoint(name) + '/connect', { method: 'POST' }),
  disconnect: (name: string) => req<void>(endpoint(name) + '/disconnect', { method: 'POST' }),
  authorize: (name: string) => req<{ url: string }>(endpoint(name) + '/authorize', {
    method: 'POST',
    body: window.__cloudHarnessDesktopToken
      ? JSON.stringify({ desktop: true })
      : undefined,
  }),
};
