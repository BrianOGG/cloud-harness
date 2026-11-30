import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';

const dom = new JSDOM('<div id="root"></div>', { url: 'http://fixture.invalid/ui' });
installRadixTestGlobals(dom);
Object.assign(globalThis, { window: dom.window, document: dom.window.document, localStorage: dom.window.localStorage, IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { GitHubTasks } = await import('../src/tasks/GitHubTasks');
const { Schedules } = await import('../src/tasks/Schedules');
const rootEl = document.getElementById('root')!;
async function click(label: string) {
  const button = [...rootEl.querySelectorAll('button')].find(el => el.textContent === label);
  assert.ok(button && !button.disabled, label);
  await act(async () => button.click());
}
async function enter(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = el.tagName === 'TEXTAREA' ? dom.window.HTMLTextAreaElement.prototype : dom.window.HTMLInputElement.prototype;
  await act(async () => {
    Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(el, value);
    el.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
  });
}

await test('schedule pause and resume survive remount and inbox links open ordinary runs', async () => {
  const schedule = { id: 's', skill: 'review', minutes: 5, paused: false, session_id: 'ses', prompt: '核对', next_at: 60000, last_at: 0 };
  const writes: boolean[] = [];
  globalThis.fetch = async (input, init) => {
    switch (String(input)) {
      case '/v1/tasks/schedules': return Response.json([schedule]);
      case '/v1/skills': return Response.json([{ name: 'review', description: '核对' }]);
      case '/v1/tasks/inbox': return Response.json([{ schedule_id: 's', skill: 'review', started_at: 60000, status: 'WAITING', run_id: 'r' }]);
      case '/v1/tasks/schedules/s': {
        assert.equal(init?.method, 'PUT');
        schedule.paused = JSON.parse(String(init?.body)).paused;
        writes.push(schedule.paused);
        return new Response(null, { status: 204 });
      }
      default: throw Error(String(input));
    }
  };
  let root = createRoot(rootEl);
  try {
    await act(async () => root.render(<Schedules />));
    await click('暂停');
    await act(async () => root.unmount());
    root = createRoot(rootEl);
    await act(async () => root.render(<Schedules />));
    assert.match(rootEl.textContent!, /已暂停/);
    assert.match(rootEl.textContent!, /等待处理/);
    assert.equal(rootEl.querySelector('a[href="?run=r"]')?.textContent, '查看运行');
    await click('恢复');
    assert.deepEqual(writes, [true, false]);
  } finally { await act(async () => root.unmount()); }
});

await test('external Issue text stays in preview and publishing requires reviewing the draft', async () => {
  const entry = { id: 'work', repo: 'team/demo', issue: 14, run_id: '', run_status: '', pr: 0, publishing: false };
  const items: typeof entry[] = [];
  let publishes = 0;
  globalThis.fetch = async (input, init) => {
    const path = String(input);
    const body = init?.body ? JSON.parse(String(init.body)) : null;
    if (path === '/v1/tasks/github/work' && init?.method !== 'POST') return Response.json({ items, can_publish: true });
    if (path === '/v1/tasks/github/issue?repo=team%2Fdemo&issue=14') return Response.json({ title: '外部标题', body: '<script>外部内容</script>', state: 'open' });
    if (path === '/v1/tasks/github/work') { items.push(entry); return Response.json(entry); }
    if (path.endsWith('/run')) {
      assert.deepEqual(body, { approved: true, message: '本地审核内容' });
      Object.assign(entry, { run_id: 'result', run_status: 'COMPLETED' });
      return Response.json(entry);
    }
    if (path.endsWith('/publish')) {
      assert.deepEqual(body, { approved: true, title: '调整文档', head: 'docs', base: 'dev' });
      publishes++; entry.pr = 10; return Response.json({ pr: 10 });
    }
    throw Error(path);
  };
  const root = createRoot(rootEl);
  try {
    await act(async () => root.render(<GitHubTasks />));
    await enter(rootEl.querySelector('[placeholder="owner/repo"]')!, 'team/demo');
    await enter(rootEl.querySelector('input[type="number"]')!, '14');
    await click('读取 Issue');
    assert.equal(rootEl.querySelector('pre')?.textContent, '<script>外部内容</script>');
    assert.equal(rootEl.querySelector('script'), null);
    assert.equal(items.length, 0);
    await click('添加工作请求');
    const message = rootEl.querySelector('textarea')!;
    assert.equal(message.value, '');
    await enter(message, '本地审核内容');
    await click('确认要求并启动隔离会话');
    const inputs = rootEl.querySelectorAll<HTMLInputElement>('details input');
    for (const [i, value] of ['调整文档', 'docs', 'dev'].entries()) await enter(inputs[i], value);
    await click('核对发布内容');
    assert.equal(publishes, 0);
    await click('返回编辑');
    assert.equal(publishes, 0);
    await click('核对发布内容');
    await click('确认发布到 GitHub');
    assert.equal(publishes, 1);
    assert.equal(rootEl.querySelector('a[href="https://github.com/team/demo/pull/10"]')?.textContent, '打开 PR #10');
  } finally { await act(async () => root.unmount()); dom.window.close(); }
});
