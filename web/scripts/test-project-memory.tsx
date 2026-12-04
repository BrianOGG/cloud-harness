import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';
import type { ProjectMemory } from '../src/projectMemoryApi';

const dom = new JSDOM('<div id="root"></div>', { url: 'http://fixture.invalid/ui/' });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'Event']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const memoryModule = await import('../src/ProjectMemory');
const { ProjectMemories } = memoryModule;

await test('project memories are managed in Settings without manual chat-side creation', async () => {
  assert.equal('ConfirmMemory' in memoryModule, false, 'manual chat-side memory promotion button should be removed');
  const container = document.getElementById('root')!;
  const root = createRoot(container);
  const click = async (label: string) => {
    const button = [...document.querySelectorAll('button')].find(b => b.textContent?.startsWith(label));
    assert.ok(button && !button.disabled, label);
    await act(async () => button.click());
  };
  const content = async (value: string) => {
    const field = container.querySelector('textarea')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value')!.set!.call(field, value);
      field.dispatchEvent(new Event('input', { bubbles: true }));
    });
  };
  let saved: ProjectMemory | undefined = {
    id: 'mem',
    kind: 'fact',
    content: 'auto recorded fact',
    source_session_id: 'session',
    source_run_id: 'run',
    source_available: true,
    updated_at: '2026-01-01T00:00:00Z',
  };
  let failDelete = true;
  const calls: string[] = [];
  globalThis.fetch = async (input, init) => {
    const method = init?.method || 'GET';
    calls.push(method);
    assert.equal(String(input), '/v1/project-memories' + (['PUT', 'DELETE'].includes(method) ? '/mem' : ''));
    if (method === 'GET') return Response.json(saved ? [saved] : []);
    const body = init?.body && JSON.parse(String(init.body));
    if (method === 'PUT') {
      assert.deepEqual(body, { kind: 'fact', content: 'corrected fact' });
      saved = { ...saved!, ...body };
    } else if (method === 'DELETE') {
      if (failDelete) return Response.json({ error: '删除失败' }, { status: 503 });
      saved = undefined;
    } else assert.fail(method);
    return new Response(null, { status: 204 });
  };
  try {
    await act(async () => root.render(<ProjectMemories />));
    const link = () => new URL(container.querySelector('a')!.href);
    assert.equal(link().searchParams.get('run'), 'run');
    assert.equal(link().searchParams.get('session'), 'session');
    await click('修改');
    await content('corrected fact');
    await click('确认保存');
    assert.equal(container.querySelector('.memory-text')!.textContent, 'corrected fact');
    assert.equal(link().searchParams.get('run'), 'run');
    await click('删除');
    await click('确认删除');
    assert.match(document.querySelector('[role="alertdialog"] [role="alert"]')!.textContent!, /删除失败/);
    failDelete = false;
    await click('重试删除');
    assert.deepEqual(calls, ['GET', 'PUT', 'DELETE', 'DELETE']);
    assert.ok(container.textContent?.includes('还没有项目记忆'));
  } finally {
    await act(async () => root.unmount());
  }
});

await test('memory center supports creating global preferences, filtering, pinning, and scope promotion', async () => {
  const container = document.getElementById('root')!;
  const root = createRoot(container);
  const click = async (label: string) => {
    const button = [...container.querySelectorAll('button')].find(b => b.textContent?.trim().startsWith(label));
    assert.ok(button && !button.disabled, label);
    await act(async () => button.click());
  };
  const setTextarea = async (value: string) => {
    const field = container.querySelector('textarea')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value')!.set!.call(field, value);
      field.dispatchEvent(new Event('input', { bubbles: true }));
    });
  };

  const rows: ProjectMemory[] = [{
    id: 'mem_proj',
    scope: 'project',
    kind: 'lesson',
    content: '不要修改 8443 端口',
    origin: 'auto',
    pinned: false,
    hit_count: 3,
    source_session_id: 'ses_1',
    source_run_id: 'run_1',
    source_available: true,
    updated_at: '2026-12-04T00:00:00Z',
  }];
  const putPayloads: unknown[] = [];
  const postPayloads: unknown[] = [];

  globalThis.fetch = async (input, init) => {
    const method = init?.method || 'GET';
    const url = String(input);
    if (method === 'GET' && url === '/v1/project-memories') {
      return Response.json(rows);
    }
    if (method === 'POST' && url === '/v1/project-memories') {
      const body = JSON.parse(String(init?.body));
      postPayloads.push(body);
      const created: ProjectMemory = {
        id: 'mem_global_new',
        scope: body.scope,
        kind: body.kind,
        content: body.content,
        origin: 'manual',
        pinned: Boolean(body.pinned),
        hit_count: 0,
        source_session_id: '',
        source_run_id: '',
        source_available: false,
        updated_at: '2026-12-04T01:00:00Z',
      };
      rows.unshift(created);
      return Response.json(created, { status: 201 });
    }
    if (method === 'PUT' && url === '/v1/project-memories/mem_proj') {
      const body = JSON.parse(String(init?.body));
      putPayloads.push(body);
      const target = rows.find(r => r.id === 'mem_proj')!;
      Object.assign(target, body);
      return new Response(null, { status: 204 });
    }
    assert.fail(`unexpected request: ${method} ${url}`);
  };

  try {
    await act(async () => root.render(<ProjectMemories />));
    assert.ok(container.textContent?.includes('自动学习'));
    assert.ok(container.textContent?.includes('已命中 3 次'));

    // Create a global preference from the Memory Center form.
    await click('添加记忆');
    await setTextarea('回复始终使用简洁中文');
    await click('确认保存');
    assert.equal(postPayloads.length, 1);
    assert.deepEqual(postPayloads[0], { scope: 'global', kind: 'preference', content: '回复始终使用简洁中文', pinned: true });
    assert.ok(container.textContent?.includes('回复始终使用简洁中文'));

    // Promote the project lesson to global.
    await click('提升为全局');
    assert.deepEqual(putPayloads[0], { kind: 'lesson', content: '不要修改 8443 端口', scope: 'global' });
  } finally {
    await act(async () => root.unmount());
    dom.window.close();
  }
});
