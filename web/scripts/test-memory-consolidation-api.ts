import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ApiError, api, HTTP_TOKEN_KEY } from '../src/api';
import type { MemoryApplyResult, MemoryJob, MemoryOperation, MemoryRecallItem } from '../src/api';
import type { ProjectMemory } from '../src/projectMemoryApi';
import { memoryApi } from '../src/projectMemoryApi';

const operation: MemoryOperation = {
  id: 'op /?#雪%',
  type: 'merge',
  memory_id: 'mem_target',
  before: '保留端口 19447',
  after: '保留端口 19447；不要改动 8443',
  reason: '合并重复约束',
  source_memory_ids: ['mem_source'],
  source_befores: { mem_source: '不要改动 8443' },
  kind: 'constraint',
};
const job: MemoryJob = {
  id: 'job /?#雪%',
  scope: 'project',
  project_id: 'project_a',
  kind: 'preview',
  status: 'done',
  attempts: 1,
  preview: { operations: [operation] },
  result: null,
  last_error: '',
  created_at: '2026-12-04T10:00:00Z',
  updated_at: '2026-12-04T10:00:01Z',
};
const result: MemoryApplyResult = {
  consolidation_id: job.id,
  applied_operation_ids: [operation.id],
  operations: [{ ...operation, applied_at: '2026-12-04T10:00:02Z' }],
  applied_at: '2026-12-04T10:00:02Z',
};
const applied: MemoryJob = { ...job, status: 'applied', result, updated_at: result.applied_at };
const memory: ProjectMemory = {
  id: 'mem_archived',
  scope: 'project',
  project_id: 'project_a',
  kind: 'fact',
  content: '已归档内容',
  origin: 'auto',
  pinned: false,
  hit_count: 2,
  last_hit_at: '2026-12-01T10:00:00Z',
  status: 'active',
  archive_reason: '',
  source_session_id: 'session_a',
  source_run_id: 'run_a',
  source_available: true,
  updated_at: result.applied_at,
};
const recall: MemoryRecallItem[] = [{
  id: 'mem_target',
  scope: 'project',
  pinned: true,
  score: 0.92,
  reason: '项目约束与当前任务相关',
}];

const originalFetch = globalThis.fetch;
const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
const values = new Map<string, string>();
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
  getItem: (key: string) => values.get(key) ?? null,
  setItem: (key: string, value: string) => values.set(key, value),
} });
const calls: { path: string; method: string; body: unknown; contentType: string | null; authorization: string | null; signal: AbortSignal | null | undefined }[] = [];
globalThis.fetch = async (input, init) => {
  const path = String(input);
  const body = init?.body ? JSON.parse(String(init.body)) : undefined;
  calls.push({
    path,
    method: init?.method || 'GET',
    body,
    contentType: new Headers(init?.headers).get('Content-Type'),
    authorization: new Headers(init?.headers).get('Authorization'),
    signal: init?.signal,
  });
  if (path === '/v1/project-memories/consolidations/preview') return Response.json(job, { status: 202 });
  if (path === '/v1/project-memories/jobs?scope=project&limit=10') return Response.json([job]);
  if (path === '/v1/project-memories/jobs/' + encodeURIComponent(job.id)) return Response.json(job);
  if (path === '/v1/project-memories/jobs/' + encodeURIComponent(job.id) + '/retry') return Response.json({ ...job, status: 'pending' }, { status: 202 });
  if (path === '/v1/project-memories/consolidations/' + encodeURIComponent(job.id) + '/apply') return Response.json(applied);
  if (path === '/v1/project-memories/consolidations/conflict/apply') return Response.json({ error: { message: 'memory content changed after preview' } }, { status: 409 });
  if (path === '/v1/project-memories/mem_archived/restore') return Response.json(memory);
  if (path === '/v1/runs/' + encodeURIComponent('run /?#雪%') + '/memory-recall') return Response.json(recall);
  throw new Error(`Unexpected request: ${init?.method || 'GET'} ${path}`);
};

try {
  await test('memory consolidation client preserves routes, bodies, auth, signals, and idempotent applied results', async () => {
    values.set(HTTP_TOKEN_KEY, 'synthetic-memory-token');
    const listController = new AbortController();
    const jobController = new AbortController();
    const recallController = new AbortController();
    const operationIDs = [operation.id];

    assert.deepEqual(await api.previewMemoryConsolidation('project'), job);
    assert.deepEqual(await api.listMemoryJobs({ scope: 'project', limit: 10, signal: listController.signal }), [job]);
    assert.deepEqual(await api.getMemoryJob(job.id, jobController.signal), job);
    assert.deepEqual(await api.retryMemoryJob(job.id), { ...job, status: 'pending' });
    assert.deepEqual(await api.applyMemoryConsolidation(job.id, operationIDs), applied);
    assert.deepEqual(await api.applyMemoryConsolidation(job.id, operationIDs), applied, 'repeat apply keeps the durable applied result');
    assert.deepEqual(await api.restoreProjectMemory('mem_archived'), memory);
    assert.deepEqual(await api.getRunMemoryRecall('run /?#雪%', recallController.signal), recall);

    const encodedJob = '/v1/project-memories/jobs/' + encodeURIComponent(job.id);
    const applyPath = '/v1/project-memories/consolidations/' + encodeURIComponent(job.id) + '/apply';
    assert.deepEqual(calls, [
      { path: '/v1/project-memories/consolidations/preview', method: 'POST', body: { scope: 'project' }, contentType: 'application/json', authorization: 'Bearer synthetic-memory-token', signal: undefined },
      { path: '/v1/project-memories/jobs?scope=project&limit=10', method: 'GET', body: undefined, contentType: null, authorization: 'Bearer synthetic-memory-token', signal: listController.signal },
      { path: encodedJob, method: 'GET', body: undefined, contentType: null, authorization: 'Bearer synthetic-memory-token', signal: jobController.signal },
      { path: encodedJob + '/retry', method: 'POST', body: undefined, contentType: null, authorization: 'Bearer synthetic-memory-token', signal: undefined },
      { path: applyPath, method: 'POST', body: { operation_ids: operationIDs }, contentType: 'application/json', authorization: 'Bearer synthetic-memory-token', signal: undefined },
      { path: applyPath, method: 'POST', body: { operation_ids: operationIDs }, contentType: 'application/json', authorization: 'Bearer synthetic-memory-token', signal: undefined },
      { path: '/v1/project-memories/mem_archived/restore', method: 'POST', body: undefined, contentType: null, authorization: 'Bearer synthetic-memory-token', signal: undefined },
      { path: '/v1/runs/' + encodeURIComponent('run /?#雪%') + '/memory-recall', method: 'GET', body: undefined, contentType: null, authorization: 'Bearer synthetic-memory-token', signal: recallController.signal },
    ]);
  });

  await test('memory apply conflicts remain typed 409 ApiError values for preview refresh', async () => {
    await assert.rejects(api.applyMemoryConsolidation('conflict', [operation.id]), (reason: unknown) => {
      assert.ok(reason instanceof ApiError);
      assert.equal(reason.status, 409);
      assert.equal(reason.message, 'memory content changed after preview');
      return true;
    });
  });

  await test('memory job and memory list queries preserve optional defaults and archived opt-in', async () => {
    calls.length = 0;
    const controller = new AbortController();
    globalThis.fetch = async (input, init) => {
      calls.push({ path: String(input), method: init?.method || 'GET', body: undefined, contentType: null, authorization: null, signal: init?.signal });
      return Response.json([]);
    };
    assert.deepEqual(await api.listMemoryJobs(), []);
    assert.deepEqual(await memoryApi.list(controller.signal, { includeArchived: true }), []);
    assert.equal(calls[0].path, '/v1/project-memories/jobs');
    assert.equal(calls[1].path, '/v1/project-memories?include_archived=true');
    assert.equal(calls[1].signal, controller.signal);
  });
} finally {
  globalThis.fetch = originalFetch;
  if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage);
  else Reflect.deleteProperty(globalThis, 'localStorage');
}
