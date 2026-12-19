import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';

const dom = new JSDOM('<div id="root"></div>', { url: 'http://fixture.invalid/ui' });
installRadixTestGlobals(dom);
Object.assign(globalThis, { window: dom.window, document: dom.window.document, localStorage: dom.window.localStorage, IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { RunChanges } = await import('../src/RunChanges');
const { ReviewPatch } = await import('../src/ReviewPatch');

await test('review, cancel, handle a stale restore, refresh, and confirm the selected file', async () => {
  const selection = { before: 'snap_pre', after: 'snap_post', path: 'a &[1].txt' };
  const container = document.getElementById('root')!;
  const root = createRoot(container);
  let posts = 0;
  let reads = 0;
  let status = 'M';
  const diff = '--- a/file\n+++ b/file\n@@ -1 +1 @@\n---before\r\n+++after';
  globalThis.fetch = async (input, init) => {
    const url = new URL(String(input), dom.window.location.origin);
    if (url.pathname === '/v1/runs/run_1/changes/diff') {
      assert.deepEqual(Object.fromEntries(url.searchParams), selection);
      return Response.json({ diff, truncated: true });
    }
    if (url.pathname === '/v1/runs/run_1/changes/restore') {
      assert.equal(init?.method, 'POST');
      assert.deepEqual(JSON.parse(String(init?.body)), { ...selection, confirm: true });
      posts++;
      if (posts === 1) return Response.json({ error: { message: '文件已改变' } }, { status: 409 });
      return Response.json({ safety_snapshot: 'snap_safety' });
    }
    assert.equal(url.pathname, '/v1/runs/run_1/changes');
    reads++;
    return Response.json({ terminal: true, incomplete: false, batches: [{ ...selection, number: 1, files: [{ path: selection.path, status }] }] });
  };
  async function click(label: string) {
    const button = [...container.querySelectorAll('button')].find(el => el.textContent?.includes(label));
    assert.ok(button, label);
    await act(async () => button.click());
  }
  try {
    await act(async () => root.render(<RunChanges runId="run_1" />));
    assert.equal(container.querySelector('pre')!.textContent, '---before\r\n+++after');
    assert.equal(container.querySelector('.diff-add')?.getAttribute('data-numbers')?.trim(), '1');
    assert.equal(container.querySelector('.diff-remove')!.textContent, '---before\r\n');
    assert.equal(container.querySelector('.diff-add')!.textContent, '+++after');
    assert.match(container.textContent!, /64 KiB/);
    await click('还原此文件');
    await click('取消');
    assert.equal(posts, 0);
    await click('还原此文件');
    await click('确认还原');
    assert.equal(container.querySelector('[role=alert]')?.textContent, '文件已改变');
    await click('刷新');
    assert.ok(container.querySelector('pre'));
    await click('还原此文件');
    await click('确认还原');
    assert.equal(posts, 2);
    assert.equal(reads, 3);
    assert.match(container.querySelector('[role=status]')!.textContent!, /snap_safety/);
    for (const [kind, action, confirm] of [['A', '删除新增文件', '确认删除'], ['D', '重新创建文件', '确认重新创建']]) {
      status = kind;
      await click('刷新');
        await click(action);
      assert.ok(container.querySelector('.changes-confirm p')?.textContent?.includes(action + ' ' + selection.path));
      await click(confirm);
      assert.equal(container.querySelector('[role=status]')!.textContent, `已${action} ${selection.path}。安全快照 snap_safety`);
    }
  } finally {
    await act(async () => root.unmount());
  }
});

await test('line feedback anchors old/new coordinates and exact whitespace, and keeps the comment on retry', async () => {
  const file = { before: 'snap_1', after: 'snap_2', path: 'demo.ts' };
  const diff = '@@ -4 +9,2 @@\n-old\n+new\n+extra  \n\\ No newline at end of file\n@@ -40 +82 @@\n-a\n+b\n';
  const container = document.getElementById('root')!;
  const root = createRoot(container);
  const messages: string[] = [];
  const submit = async (message: string) => {
    messages.push(message);
    if (messages.length === 1) throw new Error('暂时无法发送');
  };
  const button = (text: string) => [...container.querySelectorAll('button')].find(b => b.textContent === text)!;
  try {
    await act(async () => root.render(<ReviewPatch runId="run_A" file={file} diff={diff} submit={submit} />));
    await act(async () => button('添加行评').click());
    const end = container.querySelectorAll<HTMLButtonElement>('.line-review .select-trigger')[1];
    await act(async () => { end.click(); await new Promise(resolve => setTimeout(resolve, 20)); });
    assert.deepEqual([...document.querySelectorAll('.select-popover .select-option')].map(o => o.textContent), ['原 4', '新 9', '新 10']);
    await act(async () => document.querySelector<HTMLButtonElement>('.select-option[data-value="3"]')!.click());
    await act(async () => {
      const input = container.querySelector('textarea')!;
      Object.getOwnPropertyDescriptor(dom.window.HTMLTextAreaElement.prototype, 'value')!.set!.call(input, '请保留旧 API');
      input.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
    });
    await act(async () => button('请 Agent 修改').click());
    assert.equal(container.querySelector('[role=alert]')?.textContent, '暂时无法发送');
    assert.equal(container.querySelector('textarea')!.value, '请保留旧 API');
    await act(async () => button('请 Agent 修改').click());
    assert.equal(messages.length, 2);
    assert.equal(messages[0], messages[1]);
    assert.match(messages[0], /demo\.ts（原文件第 4 行，新文件第 9–10 行）/);
    assert.match(messages[0], /运行：run_A\n快照：snap_1 → snap_2/);
    assert.ok(messages[0].includes('-old\n+new\n+extra  \n\\ No newline at end of file'));
    assert.equal(container.querySelector('form'), null);
  } finally {
    await act(async () => root.unmount());
    dom.window.close();
  }
});
