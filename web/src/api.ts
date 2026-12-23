import { clientToken } from './credentials';
// Same-origin API client. Requests carry the optional bearer token used by serve.

import { EventStreamDecoder, parseEventStream } from './sse';
import type { BrowserInputEvent } from './browserInput';
import type { MCPInput } from './mcpDraft';
import type { SkillSummary } from './skills';
import type { ProjectMemory } from './projectMemoryApi';
import type { HarnessEvent } from './sse';
export { parseEventStream } from './sse';
export type { HarnessEvent } from './sse';

export interface Budget {
  max_model_calls: number;
  used_model_calls: number;
  max_tool_calls: number;
  used_tool_calls: number;
  max_script_calls: number;
  used_script_calls: number;
  max_child_runs: number;
  used_child_runs: number;
  max_child_concurrency?: number;
  // Wall-clock run limit in seconds. Optional for older servers; 0 is unlimited.
  max_duration_sec?: number;
  // Token and estimated-cost usage. A limit of 0 is unlimited.
  max_tokens?: number;
  used_input_tokens?: number;
  used_output_tokens?: number;
  reply_usage?: Pick<Budget, 'used_input_tokens' | 'used_output_tokens' | 'used_cached_input_tokens' | 'used_reasoning_tokens' | 'used_model_latency_ms' | 'cache_reported'>;
  used_cached_input_tokens?: number;
  used_cache_creation_input_tokens?: number;
  used_reasoning_tokens?: number;
  used_model_latency_ms?: number;
  cache_reported?: boolean;
  reasoning_reported?: boolean;
  max_cost_usd?: number;
  used_cost_usd?: number;
  priced_model_calls?: number;
}

export interface BudgetExtension {
  extra_model_calls?: number;
  extra_tokens?: number;
  extra_cost_usd?: number;
  extra_duration_seconds?: number;
}

export interface PendingInvocation {
  id?: string;
  invocation_id?: string;
  name?: string;
  tool?: string;
  args_summary?: string;
  arguments?: unknown;
  resources?: string[];
  status?: string;
  ordinal?: number;
  warnings?: string[];
}

export interface RunView {
  updated_at?: string;
  plan_mode?: boolean;
  plan_source_run_id?: string;
  id: string;
  session_id: string;
  turn_id?: string;
  // Set on a child run started by delegate_task.
  parent_id?: string;
  // Frozen runtime choices from this run's checkpoint, never session preferences.
  approval_mode?: string;
  reasoning_effort?: ReasoningEffort;
  workspace?: string;
  status: 'RUNNING' | 'WAITING' | 'COMPLETED' | 'FAILED' | 'CANCELLED' | string;
  wait_reason?: 'USER' | 'APPROVAL' | 'CHILD' | 'BUDGET' | 'RECONCILIATION' | string;
  wait_kind?: string;
  limit_kind?: string;
  question?: string;
  pending_invocation?: PendingInvocation;
  unknown_invocations?: PendingInvocation[];
  budget: Budget;
  final_answer?: string;
  error?: { code?: string; message?: string; limit_kind?: string };
  version: number;
  // Not sent by serve today. Shown instead of the locally saved text when present.
  message?: string;
}

export interface BrowserControlState { owner: 'agent' | 'user' | string; control_token?: string; expires_at?: string; }
export interface BrowserStatus { enabled: boolean; available: boolean; active: boolean; starting?: boolean; ready: boolean; url?: string; title?: string; error?: string; control?: BrowserControlState; }
export interface BrowserPage { url: string; title: string; ok: boolean; }
export interface ListeningPort { port: number; process?: string; address: string; }
export interface PreviewStatus {
  enabled: boolean;
  public_url?: string;
  preview_url?: string;
  active_port: number;
  active_path?: string;
  listening_ports: ListeningPort[];
}

export interface SessionView {
  bot?: boolean;
  isolated?: boolean;
  project_workspace?: string;
  id: string;
  title?: string;
  workspace?: string;
  workspace_exists?: boolean;
  created_at: string;
  updated_at: string;
  archived_at?: string;
  run_count: number;
  latest_run_status?: string;
  latest_run_at?: string;
}

export interface WorkspaceRoot {
  path: string;
  label: string;
}

export interface WorkspaceRecent {
  path: string;
  last_used_at: string;
  exists: boolean;
}

export interface WorkspaceRootsResponse {
  roots: WorkspaceRoot[];
  default: string;
  recent: WorkspaceRecent[];
}

export interface WorkspaceCrumb {
  name: string;
  path: string;
}

export interface WorkspaceDirEntry {
  name: string;
  path: string;
  hidden: boolean;
  git: boolean;
  symlink: boolean;
  selectable: boolean;
}

export interface WorkspaceDirsResponse {
  path: string;
  parent?: string;
  crumbs: WorkspaceCrumb[];
  entries: WorkspaceDirEntry[];
  truncated: boolean;
  selectable: boolean;
}

export type ReasoningEffort = 'default' | 'off' | 'minimal' | 'low' | 'medium' | 'high' | 'xhigh' | 'max';
export type ProviderProtocol = 'openai' | 'anthropic' | 'gemini';
export type ModelSpecSource = 'provider' | 'models.dev' | 'mixed' | 'manual';
export interface CatalogModel {
  id: string;
  display_name?: string;
  thinking?: 'supported' | 'unsupported' | 'unknown';
  reasoning_type?: 'toggle' | 'effort';
  reasoning_values?: string[];
  category?: 'chat' | 'other';
  context_window?: number;
  max_output_tokens?: number;
  input_modalities?: string[];
  spec_source?: ModelSpecSource;
}
export interface ModelDetection { protocol: ProviderProtocol; models: CatalogModel[]; fetched_at: string; alternatives?: ProviderProtocol[]; }
export interface SessionPreferences { approval_mode: string; model_id: string; reasoning_effort?: ReasoningEffort; work_mode?: 'normal' | 'plan'; }
export type ModelRole = 'executor' | 'fast' | 'planner';
export interface ModelRoleConfig { model_id: string; fallback_model_id: string; }
export interface ModelRoles {
  version: number;
  executor: ModelRoleConfig;
  fast: ModelRoleConfig;
  planner: ModelRoleConfig;
}
export interface ModelOption {
  supports_images?: boolean;
  id: string;
  name: string;
  model: string;
  fallback_model?: string;
  provider: string;
  provider_id?: string;
  provider_name?: string;
  legacy_id?: string;
  thinking?: CatalogModel['thinking'];
  reasoning_type?: CatalogModel['reasoning_type'];
  reasoning_values?: string[];
  category?: CatalogModel['category'];
  display_name?: string;
  context_window?: number;
  max_output_tokens?: number;
  input_modalities?: string[];
  spec_source?: ModelSpecSource;
}
export interface CustomProvider { id: string; name: string; base_url: string; model: string; has_api_key: boolean; key_storage?: 'keychain' | 'file'; keychain_available?: boolean; protocol?: ProviderProtocol; protocol_source?: 'auto' | 'manual'; models?: string[]; catalog?: CatalogModel[]; catalog_fetched_at?: string; }


export type GoalStatus = 'active' | 'waiting' | 'paused' | 'blocked' | 'budget_limited' | 'complete' | 'cleared';
export interface SessionGoal {
  id: string;
  session_id: string;
  objective: string;
  success_criteria: string;
  status: GoalStatus;
  max_turns: number;
  max_seconds: number;
  max_tokens: number;
  turns_used: number;
  seconds_used: number;
  tokens_used: number;
  blocker_streak: number;
  last_blocker: string;
  last_run_id: string;
  last_verdict: string;
  pause_reason: string;
  version: number;
  created_at: string;
  updated_at: string;
}
export interface GoalRunLink {
  run_id: string;
  goal_id: string;
  session_id: string;
  seq: number;
  trigger: 'start' | 'continue' | 'user' | 'wrap_up' | string;
  goal_version: number;
  objective_hash: string;
  accounted: boolean;
  outcome: string;
  report_status?: string;
  report_summary?: string;
  report_blocker?: string;
  verdict?: string;
  verdict_reason?: string;
  verdict_missing?: string[];
  verifier_model?: string;
  verifier_tokens?: number;
  created_at: string;
}
export interface GoalInput {
  objective: string;
  success_criteria?: string;
  max_turns?: number;
  max_seconds?: number;
  max_tokens?: number;
}

export interface SessionMessage {
  id: string;
  session_id: string;
  run_id: string | null;
  turn_id: string | null;
  role: 'user' | 'assistant' | 'system';
  kind: 'input' | 'steer' | 'response' | 'question' | 'answer' | 'approval_requested' | 'approval_decision' | 'run_status';
  status: 'recorded' | 'failed' | 'cancelled';
  content: string;
  event: string;
  created_at: string;
}

export interface SkillSchedule {
  id: string;
  session_id: string;
  skill: string;
  prompt: string;
  /** 0 when the schedule uses a Cron expression. */
  minutes: number;
  cron: string;
  /** IANA zone the Cron expression is evaluated in; empty for intervals. */
  timezone: string;
  paused: boolean;
  last_at: number;
  next_at: number;
}

export interface SkillScheduleInput {
  skill: string;
  prompt: string;
  /** Exactly one of minutes or cron. */
  minutes?: number;
  cron?: string;
  timezone?: string;
}

export interface SkillOccurrence {
  schedule_id: string;
  skill: string;
  started_at: number;
  status: string;
  run_id?: string;
}

export interface CompactionJob {
  id: string;
  session_id: string;
  kind: 'compact';
  status: 'pending' | 'running' | 'done' | 'failed';
  attempts: number;
  last_error: string;
  result: string;
  created_at: string;
  updated_at: string;
}

export type MemoryConsolidationScope = 'all' | 'global' | 'project';
export type MemoryJobStatus = 'pending' | 'running' | 'done' | 'failed' | 'applied';
export type MemoryOperationType = 'merge' | 'compress' | 'archive' | 'promote' | 'update';

export interface MemoryOperation {
  id: string;
  type: MemoryOperationType;
  memory_id: string;
  before: string;
  after: string;
  reason: string;
  source_memory_ids?: string[];
  source_befores?: Record<string, string>;
  kind?: string;
  scope?: 'global' | 'project';
  project_id?: string;
  pinned?: boolean;
}

export interface MemorySourceRecord {
  id: string;
  scope: 'global' | 'project';
  project_id?: string;
  source_session_id: string;
  source_run_id: string;
  before: string;
}

export interface MemoryAppliedOperation extends MemoryOperation {
  applied_at: string;
  archived_sources?: MemorySourceRecord[];
}

export interface MemoryApplyResult {
  consolidation_id: string;
  applied_operation_ids: string[];
  operations: MemoryAppliedOperation[];
  applied_at: string;
}

export interface MemoryJob {
  id: string;
  scope: MemoryConsolidationScope;
  project_id?: string;
  kind: 'preview';
  status: MemoryJobStatus;
  attempts: number;
  preview: { operations: MemoryOperation[] };
  result: MemoryApplyResult | null;
  last_error: string;
  created_at: string;
  updated_at: string;
}

// The recall endpoint is intentionally compact and read-only. It does not
// return memory content; callers can explain ranking without copying memories.
export interface MemoryRecallItem {
  id: string;
  scope: 'global' | 'project';
  pinned: boolean;
  score: number;
  reason: string;
}

export interface SessionMessagesPage {
  messages: SessionMessage[];
  next_cursor: string;
}

export interface MessageSyncPage {
  messages: SessionMessage[];
  sync: string;
  more: boolean;
  reset: boolean;
}

export interface RewindChangedFile {
  path: string;
  status: string;
}

export interface SessionRewindPreview {
  run_id: string;
  turn_id?: string;
  prompt: string;
  truncated_turns: number;
  truncated_runs: number;
  is_latest_turn: boolean;
  has_code_changes: boolean;
  code_unavailable?: boolean;
  changed_files?: RewindChangedFile[];
  changed_files_total?: number;
  snapshot_id?: string;
}

export interface SessionRewindResponse {
  session_id: string;
  run_id: string;
  turn_id?: string;
  prompt: string;
  mode: 'chat' | 'all' | string;
  deleted_runs: number;
  deleted_turns: number;
  restored_files: number;
  safety_snapshot_id?: string;
}

export interface ApprovalView {
  run_id: string;
  session_id: string;
  status: string;
  wait_reason: 'approval' | 'ask_user' | string;
  summary: string;
  waiting_since: string;
  waiting_seconds: number;
  approval_url?: string;
}

export interface TraceCall {
  id: string;
  provider_call_id?: string;
  name: string;
  status: string;
  ordinal: number;
  arguments?: unknown;
  result?: { ok: boolean; data?: unknown; error?: { code?: string; message?: string } };
}
export interface TraceBatch {
  id: string;
  status: string;
  action: string;
  calls?: TraceCall[];
}
export interface TraceStep {
  id: string;
  action: string;
  batches?: TraceBatch[];
}
export interface TraceView {
  session_id: string;
  run: {
    plan_mode?: boolean;
    plan_source_run_id?: string;
    id: string;
    status: string;
    wait_reason?: string;
    steps?: TraceStep[];
    children?: { id: string; status: string; wait_reason?: string }[];
  };
}

export interface StatsView {
  sessions: number;
  runs: number;
  events: number;
  active_runs: number;
  failed_runs: number;
  model_calls: number;
  usage: {
    input_tokens: number;
    output_tokens: number;
    cached_tokens: number;
    cache_hit_rate: number;
    cache_reported?: boolean;
    cache_reported_input_tokens?: number;
    cost: number | null;
  };
  budget: { model_used: number; model_max: number; tool_used: number; tool_max: number };
  policy: { allow: number; ask: number; deny: number };
  hooks: { total: number; warnings: number; blocked: number };
  recent_errors: { run_id: string; session_id: string; type: string; message: string; at: string }[];
}

export interface UsageAnalyticsSummary {
  total_tokens: number;
  input_tokens: number;
  output_tokens: number;
  cached_tokens: number;
  cache_creation_tokens: number;
  reasoning_tokens: number;
  cache_reported_input_tokens: number;
  cache_hit_rate: number | null;
  model_calls: number;
  active_days: number;
  current_streak: number;
  longest_streak: number;
  peak_day?: string;
  peak_day_tokens: number;
  avg_output_tok_per_sec: number | null;
  total_latency_ms: number;
  estimated_cost_usd: number | null;
}

export interface UsageDailyPoint {
  date: string;
  total_tokens: number;
  input_tokens: number;
  output_tokens: number;
  cached_tokens: number;
  reasoning_tokens: number;
  cache_reported_input_tokens: number;
  model_calls: number;
  latency_ms: number;
  estimated_cost_usd: number | null;
  top_model?: string;
}

export interface UsageModelBreakdown {
  model: string;
  provider?: string;
  provider_name?: string;
  total_tokens: number;
  input_tokens: number;
  output_tokens: number;
  cached_tokens: number;
  reasoning_tokens: number;
  cache_reported_input_tokens: number;
  cache_hit_rate: number | null;
  model_calls: number;
  latency_ms: number;
  avg_output_tok_per_sec: number | null;
  estimated_cost_usd: number | null;
  share: number;
}

export type UsagePeriod = 'day' | 'week' | 'month' | 'all';

export interface UsageAnalyticsResponse {
  days: number;
  start_date: string;
  end_date: string;
  tz_offset_minutes: number;
  selected_model?: string;
  available_models: string[];
  summary: UsageAnalyticsSummary;
  daily: UsageDailyPoint[];
  hourly?: (Pick<UsageDailyPoint, 'total_tokens' | 'output_tokens' | 'model_calls'> & { hour: number })[];
  by_model: UsageModelBreakdown[];
}

export interface DoctorCheck {
  name: string;
  status: 'ok' | 'warn' | 'fail' | string;
  detail: string;
  run_id?: string;
}

const TOKEN_HINT = '需要有效的 HTTP token。请打开「设置 → 服务连接」更新凭据。';
export { HTTP_TOKEN_KEY } from './credentials';

declare global {
  interface Window {
    readonly __cloudHarnessDesktopToken?: string;
  }
}

export class ApiError extends Error {
  readonly status: number;

  constructor(status: number, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

export function isNotFound(reason: unknown): boolean {
  return reason instanceof ApiError && reason.status === 404;
}

function eventsRequest(runId: string, after: number, signal: AbortSignal): Promise<Response> {
  const headers = new Headers({ Accept: 'text/event-stream' });
  if (after > 0) headers.set('Last-Event-ID', String(after));
  return fetchWithToken(`/v1/runs/${encodeURIComponent(runId)}/events`, { headers, signal });
}

function eventsError(response: Response): Error {
  return new ApiError(response.status, response.status === 401 ? TOKEN_HINT : `${response.status} ${response.statusText || '请求失败'}`);
}

export function fetchWithToken(path: string, init?: RequestInit): Promise<Response> {
  const headers = new Headers(init?.headers);
  if (!/^\/(?![/\\])/.test(path)) throw new Error('只能访问当前服务。');
  const token = globalThis.window?.__cloudHarnessDesktopToken || clientToken();
  if (token) headers.set('Authorization', `Bearer ${token}`);
  return fetch(path, { ...init, headers, redirect: 'error', mode: 'same-origin' });
}

export async function req<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  if (init?.body && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json');
  const response = await fetchWithToken(path, { ...init, headers });
  if (!response.ok) {
    let message = `${response.status} ${response.statusText || '请求失败'}`;
    try {
      const body = await response.json();
      if (typeof body?.error === 'string') message = body.error;
      else if (body?.error?.message) message = body.error.message;
    } catch {
      // Keep the HTTP status when the error response is not JSON.
    }
    if (response.status === 401) message = TOKEN_HINT;
    throw new ApiError(response.status, message);
  }
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}

const PREVIEW_PORT_CACHE_TTL_MS = 10_000;
const previewPortCache = new Map<string, { value: PreviewStatus; expiresAt: number }>();
const previewPortRequests = new Map<string, Promise<PreviewStatus>>();

export interface PreviewPortOptions {
  /** Bypass the short-lived discovery cache for an explicit rescan. */
  fresh?: boolean;
}

function previewPortKey(sessionId?: string): string {
  return sessionId || '';
}

function previewAbortReason(signal: AbortSignal): unknown {
  return signal.reason ?? new DOMException('The operation was aborted.', 'AbortError');
}

function abortablePreviewRequest(request: Promise<PreviewStatus>, signal?: AbortSignal): Promise<PreviewStatus> {
  if (!signal) return request;
  return new Promise<PreviewStatus>((resolve, reject) => {
    const cleanup = () => signal.removeEventListener('abort', onAbort);
    const onAbort = () => {
      cleanup();
      reject(previewAbortReason(signal));
    };
    if (signal.aborted) {
      onAbort();
      return;
    }
    signal.addEventListener('abort', onAbort, { once: true });
    request.then(value => { cleanup(); resolve(value); }, reason => { cleanup(); reject(reason); });
  });
}

function requestPreviewPorts(sessionId?: string): Promise<PreviewStatus> {
  const key = previewPortKey(sessionId);
  const pending = previewPortRequests.get(key);
  if (pending) return pending;
  const query = sessionId ? `?session_id=${encodeURIComponent(sessionId)}` : '';
  let request: Promise<PreviewStatus>;
  request = req<PreviewStatus>(`/v1/preview/ports${query}`).then(value => {
    // A newer manual scan may have replaced this request while it was in flight.
    if (previewPortRequests.get(key) === request) {
      previewPortCache.set(key, { value, expiresAt: Date.now() + PREVIEW_PORT_CACHE_TTL_MS });
    }
    return value;
  }).finally(() => {
    if (previewPortRequests.get(key) === request) previewPortRequests.delete(key);
  });
  previewPortRequests.set(key, request);
  return request;
}

export const api = {
  health: () => req<{ status: string; provider: string; workspace_mode?: 'per_run' }>('/healthz'),
  listSessions: () => req<SessionView[]>('/v1/sessions'),
  createSession: (workspace?: string, isolated = false) => req<{ id: string }>(isolated ? '/v1/sessions?workspace_mode=isolated' : '/v1/sessions', {
    method: 'POST',
    body: workspace && !isolated ? JSON.stringify({ workspace }) : undefined,
  }),
  setSessionArchived: (sessionId: string, archived: boolean, runPolicy?: 'require_idle' | 'stop_active') => req<{ id: string; archived: boolean; archived_at?: string }>(
    `/v1/sessions/${encodeURIComponent(sessionId)}`,
    { method: 'PATCH', body: JSON.stringify({ archived, run_policy: runPolicy }) },
  ),
  deleteSession: (sessionId: string) => req<void>(
    `/v1/sessions/${encodeURIComponent(sessionId)}`,
    { method: 'DELETE' },
  ),
  workspaceRoots: (signal?: AbortSignal) => req<WorkspaceRootsResponse>('/v1/workspace-roots', { signal }),
  workspaceDirs: (path?: string, signal?: AbortSignal) => {
    const query = path === undefined ? '' : `?path=${encodeURIComponent(path)}`;
    return req<WorkspaceDirsResponse>(`/v1/workspace-dirs${query}`, { signal });
  },
  createWorkspaceDir: (parent: string, name: string) => req<WorkspaceRoot>(
    '/v1/workspace-dirs',
    { method: 'POST', body: JSON.stringify({ parent, name }) },
  ),
  getPreferences: (sessionId: string) => req<SessionPreferences>('/v1/sessions/' + encodeURIComponent(sessionId) + '/preferences'),
  savePreferences: (sessionId: string, value: SessionPreferences) => req<SessionPreferences>('/v1/sessions/' + encodeURIComponent(sessionId) + '/preferences', { method: 'PUT', body: JSON.stringify(value) }),
  listModels: () => req<ModelOption[]>('/v1/models'),
  getModelRoles: (signal?: AbortSignal) => req<ModelRoles>('/v1/settings/model-roles', { signal }),
  saveModelRoles: (value: ModelRoles) => req<ModelRoles>('/v1/settings/model-roles', { method: 'PUT', body: JSON.stringify(value) }),
  listSkills: (signal?: AbortSignal, sessionId?: string, draftWorkspace?: string) => {
    const params = new URLSearchParams();
    if (sessionId) params.set('session_id', sessionId);
    else if (draftWorkspace) params.set('workspace', draftWorkspace);
    return req<SkillSummary[]>(params.size ? `/v1/skills?${params}` : '/v1/skills', { signal });
  },
  listSkillSchedules: (signal?: AbortSignal) => req<SkillSchedule[]>('/v1/tasks/schedules', { signal }),
  createSkillSchedule: (value: SkillScheduleInput) => req<SkillSchedule>('/v1/tasks/schedules', {
    method: 'POST',
    body: JSON.stringify(value),
  }),
  configureSkillSchedule: (id: string, value: SkillScheduleInput) => req<void>(`/v1/tasks/schedules/${encodeURIComponent(id)}/configure`, {
    method: 'POST',
    body: JSON.stringify(value),
  }),
  setSkillSchedulePaused: (id: string, paused: boolean) => req<void>(`/v1/tasks/schedules/${encodeURIComponent(id)}`, {
    method: 'PUT',
    body: JSON.stringify({ paused }),
  }),
  runSkillScheduleNow: (id: string) => req<{ run_id: string; session_id: string }>(`/v1/tasks/schedules/${encodeURIComponent(id)}/run`, { method: 'POST' }),
  deleteSkillSchedule: (id: string) => req<void>(`/v1/tasks/schedules/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listTaskInbox: (signal?: AbortSignal) => req<SkillOccurrence[]>('/v1/tasks/inbox', { signal }),
  listProviders: () => req<CustomProvider[]>('/v1/providers'),
  saveProvider: (value: { id: string; name: string; base_url: string; model: string; api_key?: string; protocol?: ProviderProtocol; protocol_source?: 'auto' | 'manual'; models?: string[]; catalog?: CatalogModel[]; catalog_fetched_at?: string }) => req<CustomProvider>('/v1/providers', { method: 'PUT', body: JSON.stringify(value) }),
  deleteProvider: (id: string) => req<void>('/v1/providers/' + encodeURIComponent(id), { method: 'DELETE' }),
  detectProvider: (value: { base_url: string; api_key?: string; provider_id?: string; protocol?: ProviderProtocol }) => req<ModelDetection>('/v1/providers/detect', { method: 'POST', body: JSON.stringify(value) }),
  enrichModels: (value: { base_url?: string; protocol?: ProviderProtocol; models: CatalogModel[] }) => req<{ models: CatalogModel[] }>('/v1/providers/enrich', { method: 'POST', body: JSON.stringify(value) }),
  refreshProviderModels: (id: string) => req<CustomProvider>('/v1/providers/' + encodeURIComponent(id) + '/refresh-models', { method: 'POST' }),
  moveProviderKeyToKeychain: (id: string) => req<CustomProvider>('/v1/providers/' + encodeURIComponent(id) + '/keychain', { method: 'POST' }),
  testProvider: (id: string) => req<{ ok: boolean; model_available: boolean }>('/v1/providers/' + encodeURIComponent(id) + '/test', { method: 'POST' }),
  listMessages: (sessionId: string, options?: { limit?: number; cursor?: string; signal?: AbortSignal }): Promise<SessionMessagesPage> => {
    const params = new URLSearchParams();
    if (options?.limit !== undefined) params.set('limit', String(options.limit));
    if (options?.cursor !== undefined) params.set('cursor', options.cursor);
    const query = params.toString();
    return req<SessionMessagesPage>(`/v1/sessions/${encodeURIComponent(sessionId)}/messages${query ? `?${query}` : ''}`, { signal: options?.signal });
  },
  syncMessages: (sessionId: string, cursor: string, signal: AbortSignal) =>
    req<MessageSyncPage | SessionMessagesPage>(`/v1/sessions/${encodeURIComponent(sessionId)}/messages?sync=${encodeURIComponent(cursor)}&limit=200`, { signal }),
  browserStatus: (sessionId: string) => req<BrowserStatus>(`/v1/sessions/${encodeURIComponent(sessionId)}/browser`),
  browserNavigate: (sessionId: string, url: string, controlToken?: string) => req<BrowserPage>(`/v1/sessions/${encodeURIComponent(sessionId)}/browser/navigate`, { method: 'POST', body: JSON.stringify({ url, control_token: controlToken || undefined }) }),
  browserControlAcquire: (sessionId: string) => req<BrowserControlState>(`/v1/sessions/${encodeURIComponent(sessionId)}/browser/control/acquire`, { method: 'POST' }),
  browserControlHeartbeat: (sessionId: string, controlToken: string) => req<BrowserControlState>(`/v1/sessions/${encodeURIComponent(sessionId)}/browser/control/heartbeat`, { method: 'POST', body: JSON.stringify({ control_token: controlToken }) }),
  browserControlRelease: (sessionId: string, controlToken: string) => req<BrowserControlState>(`/v1/sessions/${encodeURIComponent(sessionId)}/browser/control/release`, { method: 'POST', body: JSON.stringify({ control_token: controlToken }) }),
  browserInput: (sessionId: string, controlToken: string, events: BrowserInputEvent[]) => req<{ accepted: number }>(`/v1/sessions/${encodeURIComponent(sessionId)}/browser/input`, { method: 'POST', body: JSON.stringify({ control_token: controlToken, events }) }),
  previewPorts: (sessionId?: string, signal?: AbortSignal, options?: PreviewPortOptions) => {
    if (signal?.aborted) return Promise.reject(previewAbortReason(signal));
    const key = previewPortKey(sessionId);
    if (options?.fresh) {
      previewPortCache.delete(key);
      previewPortRequests.delete(key);
    } else {
      const cached = previewPortCache.get(key);
      if (cached && cached.expiresAt > Date.now()) return abortablePreviewRequest(Promise.resolve(cached.value), signal);
      previewPortCache.delete(key);
    }
    return abortablePreviewRequest(requestPreviewPorts(sessionId), signal);
  },
  previewSetTarget: async (port: number, path?: string, sessionId?: string) => {
    const value = await req<PreviewStatus>('/v1/preview/target', {
      method: 'PUT',
      body: JSON.stringify({ session_id: sessionId || undefined, port, path: path || '/' }),
    });
    const key = previewPortKey(sessionId);
    previewPortRequests.delete(key);
    previewPortCache.set(key, { value, expiresAt: Date.now() + PREVIEW_PORT_CACHE_TTL_MS });
    return value;
  },
  getGoal: (sessionId: string, signal?: AbortSignal) => req<SessionGoal | null>(`/v1/sessions/${encodeURIComponent(sessionId)}/goal`, { signal }),
  createGoal: (sessionId: string, value: GoalInput) => req<SessionGoal>(`/v1/sessions/${encodeURIComponent(sessionId)}/goal`, { method: 'POST', body: JSON.stringify(value) }),
  patchGoal: (sessionId: string, value: Partial<GoalInput> & { version: number }) => req<SessionGoal>(`/v1/sessions/${encodeURIComponent(sessionId)}/goal`, { method: 'PATCH', body: JSON.stringify(value) }),
  pauseGoal: (sessionId: string, version?: number) => req<SessionGoal>(`/v1/sessions/${encodeURIComponent(sessionId)}/goal/pause`, { method: 'POST', body: JSON.stringify(version ? { version } : {}) }),
  resumeGoal: (sessionId: string, version?: number) => req<SessionGoal>(`/v1/sessions/${encodeURIComponent(sessionId)}/goal/resume`, { method: 'POST', body: JSON.stringify(version ? { version } : {}) }),
  clearGoal: (sessionId: string) => req<SessionGoal>(`/v1/sessions/${encodeURIComponent(sessionId)}/goal`, { method: 'DELETE' }),
  listGoalRuns: (sessionId: string, signal?: AbortSignal) => req<GoalRunLink[]>(`/v1/sessions/${encodeURIComponent(sessionId)}/goal/runs`, { signal }),
  listRuns: (sessionId: string) => req<RunView[]>(`/v1/sessions/${encodeURIComponent(sessionId)}/runs`),
  compactSession: (sessionId: string) => req<CompactionJob>(`/v1/sessions/${encodeURIComponent(sessionId)}/compact`, { method: 'POST' }),
  getCompaction: (id: string, signal?: AbortSignal) => req<CompactionJob>(`/v1/compactions/${encodeURIComponent(id)}`, { signal }),
  retryCompaction: (id: string) => req<CompactionJob>(`/v1/compactions/${encodeURIComponent(id)}/retry`, { method: 'POST' }),
  previewMemoryConsolidation: (scope: MemoryConsolidationScope) => req<MemoryJob>('/v1/project-memories/consolidations/preview', {
    method: 'POST',
    body: JSON.stringify({ scope }),
  }),
  listMemoryJobs: (options?: { scope?: MemoryConsolidationScope; limit?: number; signal?: AbortSignal }) => {
    const params = new URLSearchParams();
    if (options?.scope) params.set('scope', options.scope);
    if (options?.limit !== undefined) params.set('limit', String(options.limit));
    const query = params.toString();
    return req<MemoryJob[]>(`/v1/project-memories/jobs${query ? `?${query}` : ''}`, { signal: options?.signal });
  },
  getMemoryJob: (id: string, signal?: AbortSignal) => req<MemoryJob>(`/v1/project-memories/jobs/${encodeURIComponent(id)}`, { signal }),
  retryMemoryJob: (id: string) => req<MemoryJob>(`/v1/project-memories/jobs/${encodeURIComponent(id)}/retry`, { method: 'POST' }),
  applyMemoryConsolidation: (id: string, operationIds: string[]) => req<MemoryJob>(`/v1/project-memories/consolidations/${encodeURIComponent(id)}/apply`, {
    method: 'POST',
    body: JSON.stringify({ operation_ids: operationIds }),
  }),
  restoreProjectMemory: (id: string) => req<ProjectMemory>(`/v1/project-memories/${encodeURIComponent(id)}/restore`, { method: 'POST' }),
  getRunMemoryRecall: (runId: string, signal?: AbortSignal) => req<MemoryRecallItem[]>(`/v1/runs/${encodeURIComponent(runId)}/memory-recall`, { signal }),
  previewSessionRewind: (sessionId: string, runId: string) =>
    req<SessionRewindPreview>(`/v1/sessions/${encodeURIComponent(sessionId)}/rewind?run_id=${encodeURIComponent(runId)}`),
  rewindSession: (sessionId: string, body: { run_id: string; mode: 'chat' | 'all' }) =>
    req<SessionRewindResponse>(`/v1/sessions/${encodeURIComponent(sessionId)}/rewind`, {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  createRun: (sessionId: string, message: string, options?: { model_id?: string; approval_mode?: string; reasoning_effort?: ReasoningEffort; skill?: string; mcp_context?: MCPInput[]; plan?: boolean; plan_run_id?: string; files?: string[]; image_ids?: string[] }) =>
    req<RunView>(`/v1/sessions/${encodeURIComponent(sessionId)}/runs?wait=0`, {
      method: 'POST',
      body: JSON.stringify({ message, ...options }),
    }),
  listApprovals: () => req<ApprovalView[]>('/v1/approvals'),
  getStats: (signal?: AbortSignal) => req<StatsView>('/v1/stats', { signal }),
  getUsageAnalytics: (options?: { period?: UsagePeriod; days?: number; tzOffsetMinutes?: number; model?: string; signal?: AbortSignal }) => {
    const params = new URLSearchParams();
    if (options?.period) params.set('period', options.period);
    else if (options?.days) params.set('days', String(options.days));
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (zone) params.set('timezone', zone);
    if (typeof options?.tzOffsetMinutes === 'number') params.set('tz_offset', String(options.tzOffsetMinutes));
    if (options?.model) params.set('model', options.model);
    const query = params.toString();
    return req<UsageAnalyticsResponse>(`/v1/usage${query ? `?${query}` : ''}`, { signal: options?.signal });
  },
  getDoctor: (signal?: AbortSignal) => req<DoctorCheck[]>('/v1/doctor', { signal }),
  getRun: (runId: string) => req<RunView>(`/v1/runs/${encodeURIComponent(runId)}`),
  respond: (runId: string, body: { decision?: string; answer?: string; extra_model_calls?: number; extra_duration_seconds?: number }) =>
    req<RunView>(`/v1/runs/${encodeURIComponent(runId)}/responses?wait=0`, { method: 'POST', body: JSON.stringify(body) }),
  addBudget: (runId: string, extension: BudgetExtension) =>
    req<RunView>(`/v1/runs/${encodeURIComponent(runId)}/budget?wait=0`, {
      method: 'POST',
      body: JSON.stringify(extension),
    }),
  cancel: (runId: string) => req<RunView>(`/v1/runs/${encodeURIComponent(runId)}/cancel`, { method: 'POST' }),
  getTrace: (runId: string, signal?: AbortSignal) => req<TraceView>(`/v1/runs/${encodeURIComponent(runId)}/trace`, { signal }),
  // One short read of the persistent events after `after`. serve keeps the
  // stream of a live run open, so the read stops at the first complete block
  // or after 750 ms.
  fetchEvents: async (runId: string, after: number): Promise<HarnessEvent[]> => {
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 750);
    const events: HarnessEvent[] = [];
    let reader: ReadableStreamDefaultReader<Uint8Array> | undefined;
    try {
      const response = await eventsRequest(runId, after, controller.signal);
      if (!response.ok) throw eventsError(response);
      if (!response.body) return parseEventStream(await response.text());
      reader = response.body.getReader();
      const decoder = new EventStreamDecoder();
      while (true) {
        const { done, value } = await reader.read();
        if (done) {
          events.push(...decoder.finish());
          break;
        }
        events.push(...decoder.push(value));
        if (events.length > 0) break;
      }
    } catch (reason) {
      if (!controller.signal.aborted) throw reason;
    } finally {
      window.clearTimeout(timeout);
      controller.abort();
      await reader?.cancel().catch(() => undefined);
    }
    return events;
  },
  // Follows the event stream until serve closes it or `signal` aborts, calling
  // `onEvent` for each block as it arrives. Stream deltas come through with seq 0.
  streamEvents: async (runId: string, after: number, onEvent: (event: HarnessEvent) => void, signal: AbortSignal,
    options: { onOpen?: () => void; requireComplete?: boolean } = {}): Promise<void> => {
    const response = await eventsRequest(runId, after, signal);
    if (!response.ok) throw eventsError(response);
    options.onOpen?.();
    const expectMarker = options.requireComplete && response.headers.get('X-Harness-Replay-End') === 'comment';
    if (!response.body) {
      if (expectMarker) throw new Error('事件传输中断');
      parseEventStream(await response.text()).forEach(onEvent);
      return;
    }
    const reader = response.body.getReader();
    const decoder = new EventStreamDecoder();
    try {
      while (true) {
        const { done, value } = await reader.read();
        if (done) {
          decoder.finish().forEach(onEvent);
          if ((expectMarker && !decoder.replayComplete) || (options.requireComplete && decoder.incomplete)) throw new Error('事件传输中断');
          break;
        }
        decoder.push(value).forEach(onEvent);
      }
    } catch (reason) {
      if (!signal.aborted) throw reason;
    } finally {
      await reader.cancel().catch(() => undefined);
    }
  },
};
