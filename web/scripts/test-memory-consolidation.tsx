import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';
import type { Root } from 'react-dom/client';
import { ApiError, api } from '../src/api';
import type { MemoryApplyResult, MemoryConsolidationScope, MemoryJob, MemoryOperation } from '../src/api';
import type { ProjectMemory } from '../src/projectMemoryApi';
import { memoryApi } from '../src/projectMemoryApi';

const dom = new JSDOM('<!doctype html><main id="root"></main>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
for (const key of ['HTMLButtonElement', 'HTMLInputElement', 'HTMLTextAreaElement']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.defineProperty(globalThis, 'requestAnimationFrame', { configurable: true, value: dom.window.requestAnimationFrame.bind(dom.window) });
Object.defineProperty(globalThis, 'cancelAnimationFrame', { configurable: true, value: dom.window.cancelAnimationFrame.bind(dom.window) });
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (value: string) => value.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLElement.prototype.focus = function () {};

const { createRoot } = await import('react-dom/client');
const { ProjectMemories } = await import('../src/ProjectMemory');
const { ToastProvider } = await import('../src/components/ui/toast');

interface Call { name: string; value?: unknown }
const container = document.getElementById('root')!;
let root: Root | undefined;
let calls: Call[] = [];
let rows: ProjectMemory[] = [];
let jobs: MemoryJob[] = [];
let listJobsImpl: (options?: { scope?: MemoryConsolidationScope; limit?: number; signal?: AbortSignal }) => Promise<MemoryJob[]> = async () => jobs;
let previewImpl: (scope: MemoryConsolidationScope) => Promise<MemoryJob> = async () => jobs[0];
let getJobImpl: (id: string, signal?: AbortSignal) => Promise<MemoryJob> = async () => jobs[0];
let retryImpl: (id: string) => Promise<MemoryJob> = async () => jobs[0];
let applyImpl: (id: string, operationIDs: string[]) => Promise<MemoryJob> = async () => jobs[0];
let restoreImpl: (id: string) => Promise<ProjectMemory> = async () => rows[0];

const originalList = memoryApi.list;
const originalListJobs = api.listMemoryJobs;
const originalPreview = api.previewMemoryConsolidation;
const originalGetJob = api.getMemoryJob;
const originalRetry = api.retryMemoryJob;
const originalApply = api.applyMemoryConsolidation;
const originalRestore = api.restoreProjectMemory;

function memory(fields: Partial<ProjectMemory> = {}): ProjectMemory {
  return {
    id: 'mem_active',
    scope: 'project',
    project_id: 'project_a',
    kind: 'fact',
    content: '当前项目使用 19447 端口',
    origin: 'auto',
    pinned: false,
    hit_count: 1,
    last_hit_at: '2026-12-03T10:00:00Z',
    status: 'active',
    archive_reason: '',
    source_session_id: 'session_a',
    source_run_id: 'run_a',
    source_available: true,
    updated_at: '2026-12-04T10:00:00Z',
    ...fields,
  };
}
function operation(fields: Partial<MemoryOperation> = {}): MemoryOperation {
  return {
    id: 'op_merge',
    type: 'merge',
    memory_id: 'mem_active',
    before: '当前项目使用 19447 端口',
    after: '当前项目使用 19447 端口；不要改动 8443',
    reason: '合并两条重复的项目约束',
    source_memory_ids: ['mem_source'],
    source_befores: { mem_source: '不要改动 8443' },
    kind: 'constraint',
    ...fields,
  };
}
function job(fields: Partial<MemoryJob> = {}): MemoryJob {
  return {
    id: 'memjob_a',
    scope: 'all',
    kind: 'preview',
    status: 'done',
    attempts: 1,
    preview: { operations: [operation()] },
    result: null,
    last_error: '',
    created_at: '2026-12-04T10:00:00Z',
    updated_at: '2026-12-04T10:00:01Z',
    ...fields,
  };
}
function appliedJob(source: MemoryJob, operationIDs = source.preview.operations.map(item => item.id)): MemoryJob {
  const result: MemoryApplyResult = {
    consolidation_id: source.id,
    applied_operation_ids: operationIDs,
    operations: source.preview.operations.filter(item => operationIDs.includes(item.id)).map(item => ({ ...item, applied_at: '2026-12-04T10:01:00Z' })),
    applied_at: '2026-12-04T10:01:00Z',
  };
  return { ...source, status: 'applied', result, updated_at: result.applied_at };
}
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => { resolve = done; });
  return { promise, resolve };
}
function reset() {
  calls = [];
  rows = [memory()];
  jobs = [];
  listJobsImpl = async () => jobs;
  previewImpl = async () => jobs[0];
  getJobImpl = async () => jobs[0];
  retryImpl = async () => jobs[0];
  applyImpl = async () => jobs[0];
  restoreImpl = async () => rows[0];
}
async function mount() {
  if (root) await act(async () => root!.unmount());
  root = createRoot(container);
  await act(async () => root!.render(<ToastProvider><ProjectMemories /></ToastProvider>));
}
function button(label: string) {
  const found = [...document.querySelectorAll<HTMLButtonElement>('button')].find(item => item.textContent?.trim() === label || item.getAttribute('aria-label') === label);
  assert.ok(found, `button not found: ${label}`);
  return found;
}
async function click(label: string) { await act(async () => button(label).click()); }
function radio(label: string) {
  const found = [...document.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find(item => item.textContent?.trim() === label);
  assert.ok(found, `radio not found: ${label}`);
  return found;
}
async function clickRadio(label: string) { await act(async () => radio(label).click()); }
function dialog() { return document.querySelector<HTMLElement>('[role="dialog"][data-slot="dialog-content"]'); }
function alertDialog() { return document.querySelector<HTMLElement>('[role="alertdialog"][data-slot="alert-dialog-content"]'); }
function toast() { return document.querySelector<HTMLElement>('[data-slot="toast"]'); }
async function openConsolidation() { await click('AI 整理记忆'); }
async function wait(ms: number) { await act(async () => { await new Promise(resolve => setTimeout(resolve, ms)); }); }

memoryApi.list = async (_signal, options) => {
  calls.push({ name: 'list', value: Boolean(options?.includeArchived) });
  return options?.includeArchived ? rows : rows.filter(row => row.status !== 'archived');
};
api.listMemoryJobs = async options => {
  calls.push({ name: 'jobs', value: options?.scope });
  return listJobsImpl(options);
};
api.previewMemoryConsolidation = async scope => {
  calls.push({ name: 'preview', value: scope });
  return previewImpl(scope);
};
api.getMemoryJob = async (id, signal) => {
  calls.push({ name: 'get-job', value: id });
  return getJobImpl(id, signal);
};
api.retryMemoryJob = async id => {
  calls.push({ name: 'retry', value: id });
  return retryImpl(id);
};
api.applyMemoryConsolidation = async (id, operationIDs) => {
  calls.push({ name: 'apply', value: { id, operationIDs } });
  return applyImpl(id, operationIDs);
};
api.restoreProjectMemory = async id => {
  calls.push({ name: 'restore', value: id });
  return restoreImpl(id);
};

try {
  await test('memory consolidation loads jobs, retries load errors, starts once, and polls pending/running to done', async () => {
    reset();
    const pending = job({ id: 'memjob_pending', status: 'pending', attempts: 1, preview: { operations: [] } });
    const running = { ...pending, status: 'running' as const };
    const done = job({ id: pending.id, status: 'done', attempts: 1 });
    const previewRequest = deferred<MemoryJob>();
    const jobsRequest = deferred<MemoryJob[]>();
    let listAttempts = 0;
    let previews = 0;
    let reads = 0;
    listJobsImpl = async () => {
      listAttempts += 1;
      if (listAttempts === 1) throw new Error('整理服务暂不可用');
      return jobsRequest.promise;
    };
    previewImpl = async () => { previews += 1; return previewRequest.promise; };
    getJobImpl = async () => {
      reads += 1;
      return reads === 1 ? running : done;
    };
    await mount();
    await openConsolidation();
    assert.match(dialog()?.textContent || '', /整理服务暂不可用/);
    await click('重新加载整理记录');
    assert.ok(dialog()?.querySelector('[aria-label="正在加载整理记录"] [data-slot="skeleton"]'));
    await act(async () => jobsRequest.resolve([]));
    assert.match(dialog()?.textContent || '', /还没有整理预览/);
    await act(async () => {
      button('开始 AI 整理').click();
      button('开始 AI 整理').click();
    });
    assert.equal(previews, 1, 'the in-flight ref prevents duplicate preview submissions');
    assert.equal(button('提交中…').disabled, true);
    await act(async () => previewRequest.resolve(pending));
    assert.match(dialog()?.textContent || '', /整理任务排队中/);
    await wait(850);
    assert.equal(reads, 1);
    assert.match(dialog()?.textContent || '', /AI 正在分析记忆/);
    await wait(850);
    assert.equal(reads, 2);
    assert.match(dialog()?.textContent || '', /预览完成/);
    assert.match(dialog()?.textContent || '', /合并两条重复的项目约束/);
    assert.match(toast()?.textContent || '', /记忆整理预览已生成/);
  });

  await test('done preview audits before/after, applies only checked operations, and persists the idempotent applied result', async () => {
    reset();
    const second = operation({ id: 'op_archive', type: 'archive', memory_id: 'mem_old', before: '长期未命中', after: '', reason: '超过 30 天零命中', source_memory_ids: [], source_befores: {} });
    const done = job({ preview: { operations: [operation(), second] } });
    const applied = appliedJob(done, ['op_merge']);
    jobs = [done];
    const applyRequest = deferred<MemoryJob>();
    applyImpl = async () => applyRequest.promise;
    await mount();
    await openConsolidation();
    assert.match(dialog()?.textContent || '', /合并/);
    assert.match(dialog()?.textContent || '', /修改前/);
    assert.match(dialog()?.textContent || '', /修改后/);
    assert.match(dialog()?.textContent || '', /当前项目使用 19447 端口；不要改动 8443/);
    assert.match(dialog()?.textContent || '', /不要改动 8443/);
    assert.equal(button('应用所选操作 (0)').disabled, true);
    const check = dialog()!.querySelector<HTMLButtonElement>('button[aria-label="选择操作 op_merge"]')!;
    assert.equal(check.getAttribute('aria-pressed'), 'false');
    await act(async () => check.click());
    assert.equal(check.getAttribute('aria-pressed'), 'true');
    await click('应用所选操作 (1)');
    assert.match(alertDialog()?.textContent || '', /应用 1 项记忆整理/);
    assert.match(alertDialog()?.textContent || '', /软归档内容仍可在「已归档」中恢复/);
    await click('确认应用 1 项');
    assert.equal(button('应用中…').disabled, true);
    assert.deepEqual(calls.find(call => call.name === 'apply')?.value, { id: done.id, operationIDs: ['op_merge'] });
    jobs = [applied];
    await act(async () => applyRequest.resolve(applied));
    assert.match(dialog()?.textContent || '', /已应用 1 项操作/);
    assert.match(dialog()?.textContent || '', /合并两条重复的项目约束/);
    assert.equal([...document.querySelectorAll<HTMLButtonElement>('button')].some(item => item.textContent?.trim() === '应用所选操作 (1)'), false);
    assert.match(toast()?.textContent || '', /已应用 1 项记忆整理操作/);
    assert.equal(calls.filter(call => call.name === 'list').length, 2, 'applying refreshes the memory list');
    await click('关闭');
    await openConsolidation();
    assert.match(dialog()?.textContent || '', /已应用 1 项操作/);
    assert.ok(button('再次整理'));
  });

  await test('a 409 apply conflict refreshes the preview and requires a fresh selection', async () => {
    reset();
    const stale = job({ id: 'memjob_stale', scope: 'project', preview: { operations: [operation({ before: '旧内容', after: '旧整理结果' })] } });
    const fresh = job({ id: 'memjob_fresh', preview: { operations: [operation({ before: '新内容', after: '新整理结果', reason: '根据最新记忆重新整理' })] } });
    jobs = [stale];
    let previews = 0;
    applyImpl = async () => { throw new ApiError(409, 'memory content changed after preview'); };
    previewImpl = async () => { previews += 1; return fresh; };
    await mount();
    await openConsolidation();
    const check = dialog()!.querySelector<HTMLButtonElement>('button[aria-label="选择操作 op_merge"]')!;
    assert.equal(check.getAttribute('aria-pressed'), 'false');
    await act(async () => check.click());
    assert.equal(check.getAttribute('aria-pressed'), 'true');
    await click('应用所选操作 (1)');
    await click('确认应用 1 项');
    assert.equal(previews, 1);
    assert.equal(calls.find(call => call.name === 'preview')?.value, 'project');
    assert.match(dialog()?.textContent || '', /已刷新整理预览，请重新检查并勾选操作/);
    assert.match(dialog()?.textContent || '', /新内容/);
    assert.match(dialog()?.textContent || '', /新整理结果/);
    assert.doesNotMatch(dialog()?.textContent || '', /旧整理结果/);
    assert.equal(button('应用所选操作 (0)').disabled, true);
    assert.equal(calls.filter(call => call.name === 'list').length, 2);
  });

  await test('failed consolidation exposes last_error and retries the same job before polling to done', async () => {
    reset();
    const failed = job({ id: 'memjob_failed', status: 'failed', attempts: 1, last_error: '模型暂时不可用', preview: { operations: [] } });
    const pending = { ...failed, status: 'pending' as const, attempts: 2, last_error: '' };
    const done = job({ id: failed.id, status: 'done', attempts: 2 });
    jobs = [failed];
    retryImpl = async () => pending;
    getJobImpl = async () => done;
    await mount();
    await openConsolidation();
    assert.match(dialog()?.textContent || '', /模型暂时不可用/);
    await click('重试整理');
    assert.deepEqual(calls.find(call => call.name === 'retry')?.value, failed.id);
    assert.match(dialog()?.textContent || '', /整理任务排队中/);
    await wait(850);
    assert.match(dialog()?.textContent || '', /预览完成/);
    assert.match(dialog()?.textContent || '', /合并两条重复的项目约束/);
  });

  await test('archived memories are opt-in, explain their archive reason, and restore with busy feedback', async () => {
    reset();
    const archived = memory({ id: 'mem_archived', content: '已归档的项目事实', status: 'archived', archive_reason: '超过 30 天零命中' });
    rows = [memory(), archived];
    const restoreRequest = deferred<ProjectMemory>();
    restoreImpl = async () => restoreRequest.promise;
    await mount();
    assert.match(container.textContent || '', /当前项目使用 19447 端口/);
    assert.doesNotMatch(container.textContent || '', /已归档的项目事实/);
    await clickRadio('已归档');
    assert.match(container.textContent || '', /已归档的项目事实/);
    assert.match(container.textContent || '', /归档原因：超过 30 天零命中/);
    await click('恢复记忆');
    assert.equal(button('恢复中…').disabled, true);
    assert.deepEqual(calls.find(call => call.name === 'restore')?.value, archived.id);
    await act(async () => restoreRequest.resolve({ ...archived, status: 'active', archive_reason: '' }));
    assert.doesNotMatch(container.textContent || '', /已归档的项目事实/);
    assert.match(container.textContent || '', /还没有已归档记忆/);
    assert.match(toast()?.textContent || '', /已恢复记忆/);
    assert.deepEqual(calls.filter(call => call.name === 'list').map(call => call.value), [false, true]);
  });
} finally {
  memoryApi.list = originalList;
  api.listMemoryJobs = originalListJobs;
  api.previewMemoryConsolidation = originalPreview;
  api.getMemoryJob = originalGetJob;
  api.retryMemoryJob = originalRetry;
  api.applyMemoryConsolidation = originalApply;
  api.restoreProjectMemory = originalRestore;
  if (root) await act(async () => root!.unmount());
  dom.window.close();
}
