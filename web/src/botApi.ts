import { ApiError, fetchWithToken, req } from './api';

export interface Host { id: string; name: string; url: string }
export interface Peer extends Host { workspace: string; capabilities: string }
export interface BotConfig {
  id: string;
  name: string;
  enabled: boolean;
  main_id: string;
  peers: Peer[];
  auto_fetch_mb: number;
}
export type BotPatch = Partial<Pick<BotConfig, 'main_id' | 'enabled' | 'auto_fetch_mb'>>;
export interface Device { id: string; name: string; scope: 'client' | 'dispatch' | 'approve' }
export interface BotTask {
  id: string;
  host_id: string;
  host: string;
  status: string;
  project: string;
  approval?: { id: string; operation: string; details: string };
  question?: string;
}
export interface FeedMessage {
  id: string;
  run_id: string;
  created_at: string;
  text: string;
  reply_to?: string;
  file?: { name: string; size: number; state: 'ready' | 'available' | 'transferring' | 'failed' };
  task?: BotTask;
}
export type TaskAction = { action: 'approve' | 'deny'; approval_id: string; token: string }
  | { action: 'answer' | 'append'; text: string } | { action: 'cancel' };

export function loopback(hostname: string) {
  return hostname === 'localhost' || hostname === '[::1]' || /^127(\.\d+){3}$/.test(hostname);
}

export function hostOrigin(value: string) {
  try {
    const url = new URL(value);
    if (url.username || url.password || url.search || url.hash || !['/', '/ui/', '/ui'].includes(url.pathname)) return '';
    return url.protocol === 'https:' || (url.protocol === 'http:' && loopback(url.hostname)) ? url.origin : '';
  } catch { return ''; }
}

function segment(id: string) {
  if (!id || id === '.' || id === '..') throw new Error('标识无效');
  return encodeURIComponent(id);
}

// Some mutations return an empty 200/202. Never display a token-bearing echo.
async function checked(path: string, init?: RequestInit) {
  const response = await fetchWithToken(path, { cache: 'no-store', ...init });
  if (!response.ok) throw new ApiError(response.status, '服务请求失败');
  return response;
}

function post(path: string, body: unknown, approval?: string) {
  const headers = new Headers({ 'Content-Type': 'application/json' });
  if (approval) headers.set('X-Approval-Token', approval);
  return checked(path, { method: 'POST', body: JSON.stringify(body), headers });
}

function requireLocal() {
  if (!loopback(window.location.hostname)) throw new Error('请在本机管理设备。');
}

export function botError(reason: unknown) {
  if (reason instanceof ApiError) {
    if (reason.status === 401) return '凭据无效，请检查服务连接或审批令牌。';
    if (reason.status === 403) return '权限不足，请检查令牌用途或在本机操作。';
    if (reason.status === 404) return '资源不存在或当前服务不支持此功能。';
    if (reason.status === 409) return '状态已变化，请刷新后再试。';
    return '请求失败（' + reason.status + '），请检查配置后重试。';
  }
  return '无法连接服务，请检查网络和服务版本。';
}

export const botApi = {
  config: (signal?: AbortSignal) => req<BotConfig>('/v1/bot', { signal, cache: 'no-store' }),
  patch: (patch: BotPatch) => req<BotConfig>('/v1/bot', { method: 'PATCH', body: JSON.stringify(patch) }),
  link: (peer: Omit<Peer, 'id'> & { token: string }) => post('/v1/bot/peers', peer),
  unlink: (id: string) => checked('/v1/bot/peers/' + segment(id), { method: 'DELETE' }),
  devices: async (signal: AbortSignal) => {
    requireLocal();
    return req<Device[]>('/v1/devices', { signal, cache: 'no-store' });
  },
  createDevice: async (name: string, scope: Device['scope']) => {
    requireLocal();
    return req<Device & { token: string }>('/v1/devices', { method: 'POST', cache: 'no-store', body: JSON.stringify({ name, scope }) });
  },
  revoke: async (id: string) => {
    requireLocal();
    return checked('/v1/devices/' + segment(id), { method: 'DELETE' });
  },
  createTopic: async () => {
    const { id } = await req<{ id: string }>('/v1/sessions', { method: 'POST', body: JSON.stringify({ bot: true }) });
    const now = new Date().toISOString();
    return { id, bot: true, created_at: now, updated_at: now, run_count: 0 };
  },
  feed: (id: string, signal: AbortSignal) => req<FeedMessage[]>('/v1/sessions/' + segment(id) + '/bot-feed', { signal, cache: 'no-store' }),
  download: async (id: string) => (await checked('/v1/bot/files/' + segment(id))).blob(),
  fetchFile: (id: string) => post('/v1/bot/files/' + segment(id), {}),
  task: (task: Pick<BotTask, 'id' | 'host_id'>, input: TaskAction) => {
    const path = '/v1/bot/tasks/' + segment(task.id);
    if ('approval_id' in input) {
      const local = task.host_id === 'local';
      if ((!local && !input.token) || !input.approval_id) throw new Error('需要审批令牌和审批编号');
      return post(path, { action: input.action, approval_id: input.approval_id }, local ? undefined : input.token);
    }
    if (input.action === 'cancel') return post(path, { action: 'cancel' });
    return post(path, { action: input.action, text: input.text });
  },
};
