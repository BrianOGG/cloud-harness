import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ApiError, api } from '../src/api';

await test('session archive sends exactly one guarded PATCH, with no unsafe fallback', async () => {
  const original = globalThis.fetch;
  const requests: { path: string; method?: string; type: string | null; body: unknown }[] = [];
  const id = 'conversation /雪';
  globalThis.fetch = async (input, init) => {
    const body = JSON.parse(String(init?.body));
    requests.push({
      path: String(input), method: init?.method,
      type: new Headers(init?.headers).get('Content-Type'), body,
    });
    if (body.run_policy === 'require_idle') {
      return Response.json({ error: { message: 'current run active' } }, { status: 409 });
    }
    if (body.run_policy === 'stop_active') {
      return Response.json({ error: { message: 'unknown field "run_policy"' } }, { status: 400 });
    }
    return Response.json({ archived: false, id });
  };
  try {
    await assert.rejects(api.setSessionArchived(id, true, 'require_idle'),
      (error: unknown) => error instanceof ApiError && error.status === 409);
    await assert.rejects(api.setSessionArchived(id, true, 'stop_active'),
      (error: unknown) => error instanceof ApiError && error.status === 400);
    assert.deepEqual(await api.setSessionArchived(id, false), { archived: false, id });
    assert.deepEqual(requests.map(({ path, method, type, body }) => [path, method, type, body]), [
      ['/v1/sessions/' + encodeURIComponent(id), 'PATCH', 'application/json', { archived: true, run_policy: 'require_idle' }],
      ['/v1/sessions/' + encodeURIComponent(id), 'PATCH', 'application/json', { archived: true, run_policy: 'stop_active' }],
      ['/v1/sessions/' + encodeURIComponent(id), 'PATCH', 'application/json', { archived: false }],
    ]);
  } finally {
    globalThis.fetch = original;
  }
});
