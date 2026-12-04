import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ApiError, api, HTTP_TOKEN_KEY } from '../src/api';
import type { SkillOccurrence, SkillSchedule } from '../src/api';

const schedule: SkillSchedule = {
  id: 'sched /?#雪%',
  session_id: 'ses_task',
  skill: 'review',
  prompt: '检查文档',
  minutes: 60,
  paused: false,
  last_at: 0,
  next_at: 1_774_200_000_000,
};
const occurrence: SkillOccurrence = {
  schedule_id: schedule.id,
  skill: schedule.skill,
  started_at: schedule.next_at,
  status: 'START_FAILED',
};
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
  if (path === '/v1/tasks/schedules' && (init?.method || 'GET') === 'POST') {
    return body?.skill === 'missing'
      ? Response.json({ error: { message: '技能不存在' } }, { status: 400 })
      : Response.json(schedule, { status: 201 });
  }
  if (path === '/v1/tasks/schedules' || path === '/v1/tasks/inbox') {
    return Response.json(path.endsWith('/inbox') ? [occurrence] : [schedule]);
  }
  return new Response(null, { status: 204 });
};

try {
  await test('task center client uses only schedule configure, paused PUT, delete and inbox contracts', async () => {
    values.set(HTTP_TOKEN_KEY, 'synthetic-task-token');
    const scheduleController = new AbortController();
    const inboxController = new AbortController();
    const input = { skill: schedule.skill, prompt: schedule.prompt, minutes: schedule.minutes };

    assert.deepEqual(await api.listSkillSchedules(scheduleController.signal), [schedule]);
    assert.deepEqual(await api.createSkillSchedule(input), schedule);
    assert.equal(await api.configureSkillSchedule(schedule.id, input), undefined);
    assert.equal(await api.setSkillSchedulePaused(schedule.id, true), undefined);
    assert.equal(await api.deleteSkillSchedule(schedule.id), undefined);
    assert.deepEqual(await api.listTaskInbox(inboxController.signal), [occurrence]);

    const encoded = '/v1/tasks/schedules/' + encodeURIComponent(schedule.id);
    assert.deepEqual(calls, [
      { path: '/v1/tasks/schedules', method: 'GET', body: undefined, contentType: null, authorization: 'Bearer synthetic-task-token', signal: scheduleController.signal },
      { path: '/v1/tasks/schedules', method: 'POST', body: input, contentType: 'application/json', authorization: 'Bearer synthetic-task-token', signal: undefined },
      { path: encoded + '/configure', method: 'POST', body: input, contentType: 'application/json', authorization: 'Bearer synthetic-task-token', signal: undefined },
      { path: encoded, method: 'PUT', body: { paused: true }, contentType: 'application/json', authorization: 'Bearer synthetic-task-token', signal: undefined },
      { path: encoded, method: 'DELETE', body: undefined, contentType: null, authorization: 'Bearer synthetic-task-token', signal: undefined },
      { path: '/v1/tasks/inbox', method: 'GET', body: undefined, contentType: null, authorization: 'Bearer synthetic-task-token', signal: inboxController.signal },
    ]);
    assert.equal(calls.some((call) => /\/(pause|resume|run|run-now)(\/|$)/.test(call.path)), false);
  });

  await test('task center validation errors remain typed ApiError values with backend guidance', async () => {
    await assert.rejects(api.createSkillSchedule({ skill: 'missing', prompt: '检查文档', minutes: 60 }), (reason: unknown) => {
      assert.ok(reason instanceof ApiError);
      assert.equal(reason.status, 400);
      assert.equal(reason.message, '技能不存在');
      return true;
    });
  });
} finally {
  globalThis.fetch = originalFetch;
  if (originalStorage) Object.defineProperty(globalThis, 'localStorage', originalStorage);
  else Reflect.deleteProperty(globalThis, 'localStorage');
}
