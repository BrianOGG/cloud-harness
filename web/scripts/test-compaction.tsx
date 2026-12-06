import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';
import type { Root } from 'react-dom/client';
import { ApiError, api } from '../src/api';
import type { CompactionJob } from '../src/api';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'HTMLButtonElement', 'Event', 'MouseEvent', 'KeyboardEvent']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (s: string) => s.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });

const { createRoot } = await import('react-dom/client');
const { CompactionControl } = await import('../src/Chat');
const { ToastProvider } = await import('../src/components/ui/toast');

const container = document.getElementById('root')!;
let root: Root | undefined;
let completed = 0;
const originalCompact = api.compactSession;
const originalGet = api.getCompaction;
const originalRetry = api.retryCompaction;

function job(fields: Partial<CompactionJob> = {}): CompactionJob {
  return {
    id: 'cmp_a', session_id: 'ses_a', kind: 'compact', status: 'pending', attempts: 1,
    last_error: '', result: '', created_at: '2026-12-04T10:00:00Z', updated_at: '2026-12-04T10:00:01Z', ...fields,
  };
}
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}
async function mount() {
  if (root) await act(async () => { root!.unmount(); });
  completed = 0;
  root = createRoot(container);
  await act(async () => root!.render(<StrictMode><ToastProvider><CompactionControl sessionId="ses_a" onCompleted={() => { completed += 1; }} /></ToastProvider></StrictMode>));
  // Compaction lives in the top bar's overflow menu.
  await act(async () => { document.querySelector<HTMLButtonElement>('button[aria-label="更多操作"]')!.click(); });
}
const trigger = () => document.querySelector<HTMLButtonElement>('button[aria-label="压缩上下文"]')!;
const panel = () => document.querySelector<HTMLElement>('[aria-label="上下文压缩状态"]');
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
const button = (text: string) => [...document.querySelectorAll<HTMLButtonElement>('button')].find((item) => item.textContent?.trim() === text);
async function click(element: HTMLButtonElement) { await act(async () => { element.click(); }); }
async function wait(ms: number) { await act(async () => { await new Promise(resolve => setTimeout(resolve, ms)); }); }

try {
  await test('compaction request is single-flight, polls pending/running, then exposes the done summary', async () => {
    await mount();
    const request = deferred<CompactionJob>();
    let posts = 0;
    let reads = 0;
    api.compactSession = async () => { posts += 1; return request.promise; };
    api.getCompaction = async () => {
      reads += 1;
      return reads === 1 ? job({ status: 'running' }) : job({ status: 'done', result: '## 压缩摘要\n\n保留架构决策与当前约束。' });
    };
    await act(async () => { trigger().click(); trigger().click(); });
    assert.equal(posts, 1, 'the in-flight ref prevents duplicate submissions before render');
    assert.equal(trigger().disabled, true);
    assert.match(trigger().textContent || '', /提交中/);
    assert.ok(panel()?.querySelector('[data-slot="skeleton"]'));
    await act(async () => { request.resolve(job({ status: 'pending' })); });
    assert.equal(trigger().disabled, false, 'running jobs leave the trigger available to reopen status');
    assert.match(panel()?.textContent || '', /排队中/);
    await wait(460);
    assert.equal(reads, 1);
    assert.match(panel()?.textContent || '', /正在压缩上下文/);
    await wait(840);
    assert.equal(reads, 2);
    assert.equal(trigger().disabled, false);
    assert.match(panel()?.textContent || '', /压缩完成/);
    assert.equal(completed, 1);
    assert.match(document.querySelector('[data-slot="toast"]')?.textContent || '', /上下文压缩完成/);
    await click(button('查看摘要')!);
    assert.match(dialog()?.textContent || '', /保留架构决策与当前约束/);
  });

  await test('failed compaction shows last_error and retries the same job without duplicate requests', async () => {
    await mount();
    const retryRequest = deferred<CompactionJob>();
    let posts = 0;
    let retries = 0;
    api.compactSession = async () => { posts += 1; return job({ status: 'failed', attempts: 1, last_error: '模型暂时不可用' }); };
    api.retryCompaction = async (id) => { assert.equal(id, 'cmp_a'); retries += 1; return retryRequest.promise; };
    api.getCompaction = async () => job({ status: 'done', attempts: 2, result: '重试后的摘要' });
    await click(trigger());
    assert.equal(posts, 1);
    assert.match(panel()?.textContent || '', /模型暂时不可用/);
    assert.equal(trigger().disabled, false);
    await click(button('重试压缩')!);
    assert.equal(retries, 1);
    assert.equal(trigger().disabled, true);
    assert.ok(panel()?.querySelector('[aria-label="正在提交压缩请求"]'));
    await act(async () => { retryRequest.resolve(job({ status: 'pending', attempts: 2 })); });
    await wait(460);
    assert.match(panel()?.textContent || '', /重试后的摘要/);
    assert.equal(completed, 1);
  });

  await test('409 explains the active-run conflict and allows a fresh compression request', async () => {
    await mount();
    let posts = 0;
    api.compactSession = async () => {
      posts += 1;
      if (posts === 1) throw new ApiError(409, 'active run');
      return job({ status: 'done', result: '冲突解除后的摘要' });
    };
    api.getCompaction = async () => job({ status: 'done' });
    api.retryCompaction = async () => job({ status: 'done' });
    await click(trigger());
    assert.match(panel()?.textContent || '', /请先停止或等待当前运行完成/);
    assert.equal(trigger().disabled, false);
    await click(button('重试压缩')!);
    assert.equal(posts, 2);
    assert.match(panel()?.textContent || '', /冲突解除后的摘要/);
    assert.equal(completed, 1);
  });

  await test('400 without history shows Chinese guidance instead of the raw backend error', async () => {
    await mount();
    api.compactSession = async () => { throw new ApiError(400, 'session has no run history to compact'); };
    api.getCompaction = async () => job({ status: 'done' });
    api.retryCompaction = async () => job({ status: 'done' });
    await click(trigger());
    assert.match(panel()?.textContent || '', /没有可压缩的运行历史/);
    assert.doesNotMatch(panel()?.textContent || '', /session has no run history/);
  });

  await test('a failed status read can be retried without starting another compaction', async () => {
    await mount();
    let posts = 0;
    let reads = 0;
    api.compactSession = async () => { posts += 1; return job({ status: 'running' }); };
    api.getCompaction = async () => {
      reads += 1;
      if (reads === 1) throw new Error('网络断开');
      return job({ status: 'done', result: '恢复后的摘要' });
    };
    api.retryCompaction = async () => job({ status: 'done' });
    await click(trigger());
    await wait(460);
    assert.match(panel()?.textContent || '', /压缩状态读取失败/);
    assert.equal(trigger().disabled, false);
    await click(button('重新读取状态')!);
    await wait(460);
    assert.equal(posts, 1);
    assert.equal(reads, 2);
    assert.match(panel()?.textContent || '', /恢复后的摘要/);
  });
} finally {
  api.compactSession = originalCompact;
  api.getCompaction = originalGet;
  api.retryCompaction = originalRetry;
  if (root) await act(async () => { root!.unmount(); });
  dom.window.close();
}
