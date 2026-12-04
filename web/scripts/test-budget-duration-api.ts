import assert from 'node:assert/strict';
import { test } from 'node:test';
import { api, HTTP_TOKEN_KEY } from '../src/api';
import type { BudgetExtension, RunView } from '../src/api';

const run: RunView = {
  id: 'run /?#雪%',
  session_id: 'ses_duration',
  status: 'WAITING',
  wait_reason: 'BUDGET',
  wait_kind: 'duration',
  limit_kind: 'duration',
  error: { code: 'budget_exhausted', limit_kind: 'duration' },
  budget: {
    max_model_calls: 20,
    used_model_calls: 1,
    max_tool_calls: 20,
    used_tool_calls: 0,
    max_script_calls: 10,
    used_script_calls: 0,
    max_child_runs: 10,
    used_child_runs: 0,
    max_duration_sec: 300,
  },
  version: 4,
};
const originalFetch = globalThis.fetch;
const originalStorage = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
const values = new Map<string, string>();
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
  getItem: (key: string) => values.get(key) ?? null,
  setItem: (key: string, value: string) => values.set(key, value),
} });
const calls: { path: string; method: string; contentType: string | null; body: unknown }[] = [];
globalThis.fetch = async (input, init) => {
  calls.push({
    path: String(input),
    method: init?.method || 'GET',
    contentType: new Headers(init?.headers).get('Content-Type'),
    body: init?.body ? JSON.parse(String(init.body)) : undefined,
  });
  return Response.json(run);
};

try {
  await test('duration budget and response clients send extra_duration_seconds and preserve RunView fields', async () => {
    calls.length = 0;
    values.set(HTTP_TOKEN_KEY, 'synthetic-duration-token');
    const extension: BudgetExtension = { extra_duration_seconds: 90 };
    assert.deepEqual(await api.addBudget(run.id, extension), run);
    assert.deepEqual(await api.respond(run.id, { extra_duration_seconds: 90 }), run);
    assert.deepEqual(calls, [
      {
        path: '/v1/runs/' + encodeURIComponent(run.id) + '/budget?wait=0',
        method: 'POST',
        contentType: 'application/json',
        body: { extra_duration_seconds: 90 },
      },
      {
        path: '/v1/runs/' + encodeURIComponent(run.id) + '/responses?wait=0',
        method: 'POST',
        contentType: 'application/json',
        body: { extra_duration_seconds: 90 },
      },
    ]);
  });

  await test('duration extension keeps the non-negative API contract while the UI requires a positive increase', async () => {
    calls.length = 0;
    await api.addBudget(run.id, { extra_duration_seconds: 0 });
    assert.deepEqual(calls[0]?.body, { extra_duration_seconds: 0 });
  });

  await test('existing model, token, and cost budget extensions remain unchanged', async () => {
    calls.length = 0;
    const extension: BudgetExtension = { extra_model_calls: 10, extra_tokens: 550, extra_cost_usd: 0.75 };
    await api.addBudget(run.id, extension);
    await api.respond(run.id, { decision: 'approve', extra_model_calls: 10 });
    assert.deepEqual(calls.map(({ body }) => body), [extension, { decision: 'approve', extra_model_calls: 10 }]);
  });
} finally {
  globalThis.fetch = originalFetch;
  if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage);
  else Reflect.deleteProperty(globalThis, 'localStorage');
}
