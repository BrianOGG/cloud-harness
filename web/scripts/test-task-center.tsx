import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';
import type { Root } from 'react-dom/client';
import type { SkillOccurrence, SkillSchedule, SkillScheduleInput } from '../src/api';
import type { SkillSummary } from '../src/skills';

const dom = new JSDOM('<main id="root"></main>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
for (const key of ['HTMLButtonElement', 'HTMLInputElement', 'HTMLTextAreaElement']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.defineProperty(globalThis, 'requestAnimationFrame', { configurable: true, value: dom.window.requestAnimationFrame.bind(dom.window) });
Object.defineProperty(globalThis, 'cancelAnimationFrame', { configurable: true, value: dom.window.cancelAnimationFrame.bind(dom.window) });
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (value: string) => value.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
// Radix focus scopes restore focus on unmount; JSDOM's synthetic focus events
// recurse through those scopes. These interaction tests assert DOM state, not focus.
dom.window.HTMLElement.prototype.focus = function () {};

const { createRoot } = await import('react-dom/client');
const { TaskCenter } = await import('../src/TaskCenter');
const { ToastProvider } = await import('../src/components/ui/toast');

interface Call { method: string; path: string; body?: Record<string, unknown> }
const container = document.getElementById('root')!;
let root: Root | undefined;
let calls: Call[] = [];
let scheduleRows: SkillSchedule[] = [];
let inboxRows: SkillOccurrence[] = [];
let skillRows: SkillSummary[] = [];
let responder: ((call: Call) => Response | Promise<Response> | undefined) | undefined;
const originalFetch = globalThis.fetch;

function schedule(fields: Partial<SkillSchedule> = {}): SkillSchedule {
  return {
    id: 'sched_a', session_id: 'ses_a', skill: 'review', prompt: '检查文档', minutes: 60,
    paused: false, last_at: 0, next_at: Date.UTC(2026, 11, 4, 12, 30), ...fields,
  };
}
function occurrence(fields: Partial<SkillOccurrence> = {}): SkillOccurrence {
  return { schedule_id: 'sched_a', skill: 'review', started_at: Date.UTC(2026, 11, 4, 11, 30), status: 'COMPLETED', ...fields };
}
function reset(fields: { schedules?: SkillSchedule[]; inbox?: SkillOccurrence[]; skills?: SkillSummary[] } = {}) {
  calls = [];
  scheduleRows = fields.schedules ?? [];
  inboxRows = fields.inbox ?? [];
  skillRows = fields.skills ?? [{ name: 'review', description: '检查文档' }, { name: 'summarize', description: '生成摘要' }];
  responder = undefined;
}
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { promise, resolve };
}

globalThis.fetch = async (input, init) => {
  const call: Call = {
    method: init?.method || 'GET',
    path: String(input),
    body: init?.body ? JSON.parse(String(init.body)) : undefined,
  };
  calls.push(call);
  const custom = responder?.(call);
  if (custom !== undefined) return custom;
  if (call.method === 'GET' && call.path === '/v1/tasks/schedules') return Response.json(scheduleRows);
  if (call.method === 'GET' && call.path === '/v1/tasks/inbox') return Response.json(inboxRows);
  if (call.method === 'GET' && call.path === '/v1/skills') return Response.json(skillRows);
  if (call.method === 'GET' && call.path === '/v1/runs/run_failed') {
    return Response.json({ id: 'run_failed', session_id: 'ses_a', status: 'FAILED', error: { message: '模型额度不足' }, budget: {}, version: 1 });
  }
  if (call.method === 'POST' && call.path === '/v1/tasks/schedules') {
    const body = call.body as unknown as SkillScheduleInput;
    const created = schedule({ id: 'sched_new', ...body });
    scheduleRows = [created, ...scheduleRows];
    return Response.json(created, { status: 201 });
  }
  const prefix = '/v1/tasks/schedules/';
  if (call.path.startsWith(prefix)) {
    const encoded = call.path.slice(prefix.length);
    if (call.method === 'POST' && encoded.endsWith('/configure')) {
      const id = decodeURIComponent(encoded.slice(0, -'/configure'.length));
      scheduleRows = scheduleRows.map((item) => item.id === id ? { ...item, ...(call.body as unknown as SkillScheduleInput) } : item);
      return new Response(null, { status: 204 });
    }
    const id = decodeURIComponent(encoded);
    if (call.method === 'PUT') {
      const paused = Boolean(call.body?.paused);
      scheduleRows = scheduleRows.map((item) => item.id === id ? { ...item, paused } : item);
      return new Response(null, { status: 204 });
    }
    if (call.method === 'DELETE') {
      scheduleRows = scheduleRows.filter((item) => item.id !== id);
      return new Response(null, { status: 204 });
    }
  }
  throw new Error(`Unexpected request: ${call.method} ${call.path}`);
};

async function mount(props: { onOpenRun?: (runId: string) => void; onOpenSkills?: () => void } = {}) {
  if (root) await act(async () => root!.unmount());
  root = createRoot(container);
  await act(async () => root!.render(<ToastProvider><TaskCenter {...props} /></ToastProvider>));
}
function button(label: string) {
  const found = [...document.querySelectorAll<HTMLButtonElement>('button')].find((item) => item.textContent?.trim() === label || item.getAttribute('aria-label') === label);
  assert.ok(found, `button not found: ${label}`);
  return found;
}
async function click(label: string) { await act(async () => button(label).click()); }
function tab(label: string) {
  const found = [...document.querySelectorAll<HTMLButtonElement>('[role="tab"]')].find((item) => item.textContent?.trim().startsWith(label));
  assert.ok(found, `tab not found: ${label}`);
  return found;
}
async function openTab(label: string) {
  await act(async () => {
    const trigger = tab(label);
    trigger.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, cancelable: true, button: 0 }));
    trigger.click();
  });
}
function field(label: string) {
  const found = [...document.querySelectorAll('label')].find((item) => item.textContent?.trim().startsWith(label));
  assert.ok(found, `field not found: ${label}`);
  const input = found.querySelector('input, textarea, .select-trigger') as HTMLInputElement | HTMLTextAreaElement | HTMLButtonElement | null;
  assert.ok(input, `field control not found: ${label}`);
  return input;
}
async function type(label: string, value: string) {
  const input = field(label);
  if (input.classList.contains('select-trigger')) {
    await act(async () => (input as HTMLButtonElement).click());
    const option = document.querySelector<HTMLElement>(`.select-option[data-value="${value}"]`);
    assert.ok(option, `select option not found: ${value}`);
    await act(async () => option.click());
    return;
  }
  await act(async () => {
    Object.getOwnPropertyDescriptor(Object.getPrototypeOf(input), 'value')!.set!.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"][data-slot="dialog-content"]');
const alertDialog = () => document.querySelector<HTMLElement>('[role="alertdialog"][data-slot="alert-dialog-content"]');
const toast = () => document.querySelector<HTMLElement>('[data-slot="toast"]');

try {
  await test('task center shows matched skeletons, empty states, and retries schedule and inbox load errors', async () => {
    reset();
    const schedulesRequest = deferred<Response>();
    const inboxRequest = deferred<Response>();
    responder = (call) => {
      if (call.method === 'GET' && call.path === '/v1/tasks/schedules') return schedulesRequest.promise;
      if (call.method === 'GET' && call.path === '/v1/tasks/inbox') return inboxRequest.promise;
      return undefined;
    };
    await mount();
    assert.ok(document.querySelector('[aria-label="正在加载定时任务"] [data-slot="skeleton"]'));
    await openTab('运行记录');
    assert.ok(document.querySelector('[aria-label="正在加载运行记录"] [data-slot="skeleton"]'));
    await openTab('定时任务');
    await act(async () => {
      schedulesRequest.resolve(Response.json({ error: { message: '任务服务暂不可用' } }, { status: 503 }));
      inboxRequest.resolve(Response.json({ error: { message: '收件箱暂不可用' } }, { status: 503 }));
    });
    assert.match(container.textContent || '', /定时任务加载失败/);
    assert.match(container.textContent || '', /任务服务暂不可用/);
    responder = undefined;
    await click('重试');
    assert.match(container.textContent || '', /还没有定时任务/);
    await openTab('运行记录');
    assert.match(container.textContent || '', /运行记录加载失败/);
    assert.match(container.textContent || '', /收件箱暂不可用/);
    await click('重试');
    assert.match(container.textContent || '', /暂无运行记录/);
    await click('查看定时任务');
    assert.equal(tab('定时任务').getAttribute('aria-selected'), 'true');
  });

  await test('creating a task validates input, stays single-flight while saving, retries errors, and posts only supported fields', async () => {
    reset();
    await mount();
    await click('新建定时任务');
    assert.match(dialog()?.textContent || '', /从保存时刻起计/);
    await type('Skill', 'review');
    await type('任务要求', '  检查发布文档  ');
    await type('运行间隔（分钟）', '30');
    const request = deferred<Response>();
    let posts = 0;
    responder = (call) => {
      if (call.method === 'POST' && call.path === '/v1/tasks/schedules') {
        posts += 1;
        return posts === 1 ? request.promise : undefined;
      }
      return undefined;
    };
    await click('创建定时任务');
    assert.equal(posts, 1);
    assert.equal(button('保存中…').disabled, true);
    assert.equal(dialog()?.querySelector('fieldset')?.disabled, true);
    await act(async () => button('保存中…').click());
    assert.equal(posts, 1, 'the in-flight ref prevents duplicate submits before render');
    await act(async () => request.resolve(Response.json({ error: { message: '技能不存在' } }, { status: 400 })));
    assert.match(dialog()?.textContent || '', /保存失败：技能不存在/);
    assert.equal((field('任务要求') as HTMLTextAreaElement).value, '  检查发布文档  ');
    assert.equal(button('创建定时任务').disabled, false);
    responder = undefined;
    await click('创建定时任务');
    assert.equal(calls.filter((call) => call.method === 'POST' && call.path === '/v1/tasks/schedules').length, 2);
    assert.equal(dialog(), null);
    assert.match(toast()?.textContent || '', /定时任务已创建/);
    assert.match(container.textContent || '', /检查发布文档/);
    assert.match(container.textContent || '', /每 30 分钟/);
    const writes = calls.filter((call) => call.method === 'POST' && call.path === '/v1/tasks/schedules');
    assert.deepEqual(writes.map((call) => call.body), [
      { skill: 'review', prompt: '检查发布文档', minutes: 30 },
      { skill: 'review', prompt: '检查发布文档', minutes: 30 },
    ]);
    assert.equal(writes.some((call) => 'paused' in (call.body || {}) || 'cron' in (call.body || {}) || 'enabled' in (call.body || {})), false);
  });

  await test('a Cron task posts the expression with its time zone and no interval', async () => {
    reset();
    await mount();
    await click('新建定时任务');
    await type('Skill', 'review');
    await type('任务要求', '检查发布文档');
    await openTab('Cron 表达式');
    await type('Cron 表达式', '0 9 * *');
    await click('创建定时任务');
    assert.match(dialog()?.textContent || '', /Cron 表达式应为 5 段/);
    await click('工作日 09:00');
    assert.equal((field('Cron 表达式') as HTMLInputElement).value, '0 9 * * 1-5');
    await click('创建定时任务');
    assert.equal(dialog(), null);
    const body = calls.find((call) => call.method === 'POST' && call.path === '/v1/tasks/schedules')?.body as Record<string, unknown>;
    assert.equal(body.cron, '0 9 * * 1-5');
    assert.equal(typeof body.timezone, 'string');
    assert.notEqual(body.timezone, '');
    assert.equal('minutes' in body, false);
  });

  await test('run now posts to the run endpoint, reports a conflict, and shows the Cron rule', async () => {
    reset({ schedules: [schedule({ minutes: 0, cron: '0 9 * * 1-5', timezone: 'Asia/Shanghai' })] });
    await mount();
    assert.match(container.textContent || '', /Cron 0 9 \* \* 1-5/);
    assert.match(container.textContent || '', /Asia\/Shanghai/);
    let runs = 0;
    responder = (call) => {
      if (call.method === 'POST' && call.path === '/v1/tasks/schedules/sched_a/run') {
        runs += 1;
        return runs === 1
          ? Response.json({ error: { message: '该任务的上一次运行尚未结束' } }, { status: 409 })
          : Response.json({ run_id: 'run_now', session_id: 'ses_a' }, { status: 202 });
      }
      return undefined;
    };
    await click('立即运行 review');
    assert.match(container.textContent || '', /立即运行失败：该任务的上一次运行尚未结束/);
    await click('立即运行 review');
    assert.equal(runs, 2);
    assert.match(toast()?.textContent || '', /已开始运行 review/);
    assert.doesNotMatch(container.textContent || '', /立即运行失败/);
  });

  await test('editing uses configure, preserves paused state, shows errors, and retries the same task', async () => {
    reset({ schedules: [schedule({ paused: true })] });
    await mount();
    await click('编辑任务 review');
    await type('Skill', 'summarize');
    await type('任务要求', '生成每日摘要');
    await type('运行间隔（分钟）', '120');
    let configures = 0;
    responder = (call) => {
      if (call.method === 'POST' && call.path === '/v1/tasks/schedules/sched_a/configure') {
        configures += 1;
        return configures === 1 ? Response.json({ error: { message: '任务不存在' } }, { status: 404 }) : undefined;
      }
      return undefined;
    };
    await click('保存定时任务');
    assert.match(dialog()?.textContent || '', /保存失败：任务不存在/);
    assert.equal((field('任务要求') as HTMLTextAreaElement).value, '生成每日摘要');
    await click('保存定时任务');
    assert.equal(configures, 2);
    assert.equal(dialog(), null);
    assert.match(toast()?.textContent || '', /定时任务已保存/);
    assert.match(container.textContent || '', /summarize/);
    assert.match(container.textContent || '', /每 120 分钟/);
    assert.match(container.textContent || '', /已停用/);
    const writes = calls.filter((call) => call.method === 'POST' && call.path.endsWith('/configure'));
    assert.deepEqual(writes.map((call) => call.body), [
      { skill: 'summarize', prompt: '生成每日摘要', minutes: 120 },
      { skill: 'summarize', prompt: '生成每日摘要', minutes: 120 },
    ]);
    assert.equal(calls.some((call) => call.method === 'PUT'), false, 'configure must not invent an enabled/paused write');
  });

  await test('disable and enable use paused PUT, expose busy state, and retry a failed enable', async () => {
    reset({ schedules: [schedule()] });
    await mount();
    const request = deferred<Response>();
    responder = (call) => {
      if (call.method === 'PUT' && call.path === '/v1/tasks/schedules/sched_a') {
        scheduleRows[0].paused = true;
        return request.promise;
      }
      return undefined;
    };
    await click('停用任务 review');
    assert.match(button('停用中…').textContent || '', /停用中/);
    assert.equal(button('停用中…').disabled, true);
    await act(async () => request.resolve(new Response(null, { status: 204 })));
    assert.match(container.textContent || '', /已停用/);
    assert.match(toast()?.textContent || '', /已停用定时任务 review/);
    responder = (call) => call.method === 'PUT' ? Response.json({ error: { message: '写入冲突' } }, { status: 409 }) : undefined;
    await click('启用任务 review');
    assert.match(container.textContent || '', /启用失败：写入冲突/);
    responder = undefined;
    await click('重试启用');
    assert.match(container.textContent || '', /已启用/);
    assert.match(toast()?.textContent || '', /已启用定时任务 review/);
    const writes = calls.filter((call) => call.method === 'PUT');
    assert.deepEqual(writes.map((call) => ({ path: call.path, body: call.body })), [
      { path: '/v1/tasks/schedules/sched_a', body: { paused: true } },
      { path: '/v1/tasks/schedules/sched_a', body: { paused: false } },
      { path: '/v1/tasks/schedules/sched_a', body: { paused: false } },
    ]);
    assert.equal(calls.some((call) => /\/(pause|resume|run-now)(\/|$)/.test(call.path)), false);
  });

  await test('delete requires confirmation, remains open on failure with busy state, and retries destructively', async () => {
    reset({ schedules: [schedule()] });
    await mount();
    await click('删除任务 review');
    assert.match(alertDialog()?.textContent || '', /收件箱中与该任务关联的记录也会移除/);
    await click('取消');
    assert.equal(alertDialog(), null);
    assert.equal(calls.some((call) => call.method === 'DELETE'), false);
    await click('删除任务 review');
    const request = deferred<Response>();
    responder = (call) => call.method === 'DELETE' ? request.promise : undefined;
    await click('确认删除');
    assert.equal(button('删除中…').disabled, true);
    await act(async () => request.resolve(Response.json({ error: { message: '存储忙，请重试' } }, { status: 503 })));
    assert.ok(alertDialog());
    assert.match(alertDialog()?.textContent || '', /删除失败：存储忙，请重试/);
    assert.equal(scheduleRows.length, 1);
    responder = undefined;
    await click('重试删除');
    assert.equal(alertDialog(), null);
    assert.equal(scheduleRows.length, 0);
    assert.match(container.textContent || '', /还没有定时任务/);
    assert.match(toast()?.textContent || '', /已删除定时任务 review/);
    assert.equal(calls.filter((call) => call.method === 'DELETE').length, 2);
  });

  await test('inbox explains start failures and interrupted slots, retries failed reason reads, and opens the run', async () => {
    reset({
      schedules: [schedule()],
      inbox: [
        occurrence({ status: 'START_FAILED' }),
        occurrence({ status: 'FAILED', run_id: 'run_failed', started_at: Date.UTC(2026, 11, 4, 11, 20) }),
        occurrence({ status: 'INTERRUPTED', started_at: Date.UTC(2026, 11, 4, 11, 10) }),
      ],
    });
    const opened: string[] = [];
    let reasonReads = 0;
    responder = (call) => {
      if (call.method === 'GET' && call.path === '/v1/runs/run_failed') {
        reasonReads += 1;
        return reasonReads === 1 ? Response.json({ error: { message: '详情暂不可用' } }, { status: 503 }) : undefined;
      }
      return undefined;
    };
    await mount({ onOpenRun: (runId) => opened.push(runId) });
    await openTab('运行记录');
    assert.match(container.textContent || '', /启动失败/);
    assert.match(container.textContent || '', /任务已到触发时间，但启动运行失败/);
    assert.match(container.textContent || '', /该时段不会自动补跑/);
    assert.match(container.textContent || '', /失败原因读取失败：详情暂不可用/);
    await click('重试失败原因');
    assert.equal(reasonReads, 2);
    assert.match(container.textContent || '', /失败原因：模型额度不足/);
    await click('查看运行 run_failed');
    assert.deepEqual(opened, ['run_failed']);
  });

  await test('an empty Skill catalog disables creation and offers the existing Skills settings entry', async () => {
    reset({ skills: [] });
    let opened = 0;
    await mount({ onOpenSkills: () => { opened += 1; } });
    await click('新建定时任务');
    assert.match(dialog()?.textContent || '', /尚未安装 Skill/);
    assert.equal(button('创建定时任务').disabled, true);
    await click('管理 Skills');
    assert.equal(opened, 1);
    assert.equal(dialog(), null);
  });
} finally {
  if (root) await act(async () => root!.unmount());
  globalThis.fetch = originalFetch;
  dom.window.close();
}
