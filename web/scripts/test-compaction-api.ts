import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ApiError, api, HTTP_TOKEN_KEY } from '../src/api';
import type { CompactionJob } from '../src/api';

const job: CompactionJob = {
  id: 'cmp /?#雪%',
  session_id: 'ses /?#雪%',
  kind: 'compact',
  status: 'running',
  attempts: 1,
  last_error: '',
  result: '',
  created_at: '2026-12-04T10:00:00Z',
  updated_at: '2026-12-04T10:00:01Z',
};
const originalFetch = globalThis.fetch;
const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
const values = new Map<string, string>();
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
  getItem: (key: string) => values.get(key) ?? null,
  setItem: (key: string, value: string) => values.set(key, value),
} });
const calls: { path: string; method: string; authorization: string | null; signal: AbortSignal | null | undefined }[] = [];
globalThis.fetch = async (input, init) => {
  const path = String(input);
  calls.push({ path, method: init?.method || 'GET', authorization: new Headers(init?.headers).get('Authorization'), signal: init?.signal });
  if (path.includes('/ses_conflict/compact')) return Response.json({ error: { message: 'active run' } }, { status: 409 });
  return Response.json(job);
};

try {
  await test('compaction HTTP client preserves the public contract and encodes ids', async () => {
    values.set(HTTP_TOKEN_KEY, 'synthetic-compaction-token');
    const controller = new AbortController();
    assert.deepEqual(await api.compactSession(job.session_id), job);
    assert.deepEqual(await api.getCompaction(job.id, controller.signal), job);
    assert.deepEqual(await api.retryCompaction(job.id), job);
    assert.deepEqual(calls, [
      { path: '/v1/sessions/' + encodeURIComponent(job.session_id) + '/compact', method: 'POST', authorization: 'Bearer synthetic-compaction-token', signal: undefined },
      { path: '/v1/compactions/' + encodeURIComponent(job.id), method: 'GET', authorization: 'Bearer synthetic-compaction-token', signal: controller.signal },
      { path: '/v1/compactions/' + encodeURIComponent(job.id) + '/retry', method: 'POST', authorization: 'Bearer synthetic-compaction-token', signal: undefined },
    ]);
  });

  await test('compaction conflicts remain typed 409 ApiError values for the UI', async () => {
    await assert.rejects(api.compactSession('ses_conflict'), (reason: unknown) => {
      assert.ok(reason instanceof ApiError);
      assert.equal(reason.status, 409);
      assert.equal(reason.message, 'active run');
      return true;
    });
  });
} finally {
  globalThis.fetch = originalFetch;
  if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage);
  else Reflect.deleteProperty(globalThis, 'localStorage');
}
