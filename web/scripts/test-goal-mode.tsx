import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode, useEffect } from 'react';
import type { Root } from 'react-dom/client';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'HTMLButtonElement', 'Event', 'MouseEvent']) Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (s: string) => s.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLDialogElement.prototype.showModal = function () { this.open = true; };
dom.window.HTMLDialogElement.prototype.close = function () { this.open = false; };
dom.window.HTMLElement.prototype.scrollIntoView = function () {};
const { createRoot } = await import('react-dom/client');
const { default: App } = await import('../src/App');
const { GoalCard } = await import('../src/GoalCard');
const { WorkModeSelector } = await import('../src/WorkModeSelector');
const { useSessionGoal } = await import('../src/goalUtils');
const { api } = await import('../src/api');
api.streamEvents = async (_id, _after, _cb, signal) => { if (!signal.aborted) await new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve(), { once: true })); };

const now = '2026-11-30T12:00:00Z';
const container = document.getElementById('root')!;
let root: Root | undefined;
let requests: { path: string; method: string; body?: any }[] = [];
let goal: any;
let goalRuns: any[] = [];
const baseGoal = {
  id: 'goal_1', session_id: 'ses_a', objective: '完成发布检查', success_criteria: '测试通过\n截图齐全', status: 'active',
  max_turns: 20, max_seconds: 7200, max_tokens: 2000000, turns_used: 3, seconds_used: 600, tokens_used: 120000,
  blocker_streak: 0, last_blocker: '', last_run_id: 'run_goal', last_verdict: '', pause_reason: '', version: 7, created_at: now, updated_at: now,
};
function response(value: unknown, status = 200) { return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } }); }
globalThis.fetch = async (input, init) => {
  const path = String(input), method = init?.method || 'GET';
  const body = init?.body ? JSON.parse(String(init.body)) : undefined;
  requests.push({ path, method, body });
  if (path === '/healthz') return response({ status: 'ok', provider: 'fixture' });
  if (path === '/v1/mcp/management') return response({ can_edit: true, can_edit_operator: false });
  if (path === '/v1/mcp/servers' || path === '/v1/skill-definitions' || path.startsWith('/v1/skills')) return response([]);
  if (path === '/v1/models') return response([{ id: 'default', name: 'Default', model: 'base', provider: 'fixture' }]);
  if (path === '/v1/workspace-roots') return response({ roots: [{ path: '/srv/workspace', label: 'workspace' }], default: '/srv/workspace', recent: [] });
  if (path === '/v1/sessions' && method === 'POST') return response({ id: 'ses_new' }, 201);
  if (path === '/v1/sessions') return response([{ id: 'ses_a', created_at: now, updated_at: now, run_count: 0 }]);
  if (path.endsWith('/preferences')) return response({ model_id: 'default', approval_mode: 'safe' });
  if (path.endsWith('/messages')) return response({ messages: [], next_cursor: '' });
  if (path.endsWith('/runs')) return response([]);
  if (path.endsWith('/goal/runs')) return response(goalRuns);
  if (path.endsWith('/goal') && method === 'GET') return response(goal);
  if (path.endsWith('/goal') && method === 'POST') return response(goal = { ...baseGoal, ...body, session_id: path.split('/')[3], id: 'goal_created', version: 1 }, 201);
  throw new Error('Unexpected request: ' + method + ' ' + path);
};
async function flush(ms = 0) { await act(async () => { await new Promise((resolve) => setTimeout(resolve, ms)); }); }
async function mount(element: React.ReactElement) { if (root) await act(async () => root!.unmount()); root = createRoot(container); await act(async () => root!.render(<StrictMode>{element}</StrictMode>)); await flush(20); }
async function click(node: Element | null | undefined) { assert.ok(node); await act(async () => { (node as HTMLElement).click(); }); await flush(); }
async function type(selector: string, value: string, scope: ParentNode = container) {
  const input = scope.querySelector<HTMLInputElement | HTMLTextAreaElement>(selector)!;
  const proto = input.tagName === 'TEXTAREA' ? dom.window.HTMLTextAreaElement.prototype : dom.window.HTMLInputElement.prototype;
  await act(async () => { Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(input, value); input.dispatchEvent(new Event('input', { bubbles: true })); });
}
const textButton = (text: string, scope: ParentNode = document) => [...scope.querySelectorAll<HTMLButtonElement>('button')].find((item) => item.textContent?.includes(text));

try {
  await test('mode selector is keyboard operable', async () => {
    let mode = '';
    await mount(<WorkModeSelector value="normal" onChange={next => { mode = next; }} />);
    const trigger = container.querySelector<HTMLButtonElement>('[aria-label="工作模式：普通"]')!;
    await click(trigger);
    const menu = document.querySelector<HTMLElement>('.work-mode-popover')!;
    assert.deepEqual([...menu.querySelectorAll('[role="menuitemradio"]')].map((item) => item.querySelector('.workspace-menu-name')?.textContent), ['普通', '计划', '目标']);
    menu.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
    (document.activeElement || menu).dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
    (document.activeElement || menu).dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
    await flush();
    assert.equal(mode, 'goal');
  });
  await test('the plus menu starts goal creation via session then goal APIs', async () => {
    goal = null; goalRuns = []; requests = [];
    await mount(<App />);
    await click(container.querySelector('[aria-label="添加上下文"]'));
    assert.ok(textButton('计划模式', container));
    await click(textButton('持久目标', container));
    assert.ok(container.querySelector('.goal-editor'), 'goal editor opens');
    assert.equal(requests.some((item) => item.method === 'PUT' && item.path.endsWith('/preferences') && item.body?.work_mode === 'goal'), false, 'goal is not persisted as work_mode');
    await click(textButton('取消', container));
    assert.equal(container.querySelector('.goal-editor'), null, 'cancel closes the goal editor');
    assert.equal(container.querySelector('.work-mode-chip'), null);
    await click(container.querySelector('[aria-label="添加上下文"]'));
    await click(textButton('持久目标', container));
    assert.ok(container.querySelector('.goal-editor'), 'goal editor reopens');
    await act(async () => { container.querySelector('.goal-editor')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); });
    await flush();
    assert.match(container.querySelector('.goal-editor')!.textContent!, /请填写目标/);
    assert.equal(requests.some((item) => item.method === 'POST' && item.path === '/v1/sessions'), false);
    await type('.goal-editor label:nth-of-type(1) textarea', '交付目标界面');
    await type('.goal-editor label:nth-of-type(2) textarea', '测试通过\n截图齐全');
    await click(textButton('上限', container));
    const inputs = [...container.querySelectorAll<HTMLInputElement>('.goal-limits-grid input')];
    await type('.goal-limits-grid label:nth-child(1) input', '5');
    await type('.goal-limits-grid label:nth-child(2) input', '30');
    await type('.goal-limits-grid label:nth-child(3) input', '20万');
    assert.equal(inputs.length, 3);
    requests = [];
    await act(async () => { container.querySelector('.goal-editor')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); });
    await flush(80);
    const sessionPost = requests.find((item) => item.method === 'POST' && item.path === '/v1/sessions');
    assert.equal(sessionPost?.body?.workspace, '/srv/workspace');
    const goalPost = requests.find((item) => item.method === 'POST' && item.path === '/v1/sessions/ses_new/goal');
    assert.deepEqual(goalPost?.body, { objective: '交付目标界面', success_criteria: '测试通过\n截图齐全', max_turns: 5, max_seconds: 1800, max_tokens: 200000 });
    assert.equal(requests.some((item) => item.path.includes('/runs?wait=0')), false);
    assert.equal(container.querySelector('.goal-editor'), null);
  });

  await test('goal retry keeps the allocated conversation and visible editor after initial preferences fail', async t => {
    requests = []; goal = null;
    localStorage.clear(); window.history.replaceState(null, '', '/ui/');
    const save = api.savePreferences;
    let attempts = 0;
    t.mock.method(api, 'savePreferences', async (id: string, value: Parameters<typeof save>[1]) => {
      if (++attempts === 1) throw new Error('写入偏好失败');
      return save(id, value);
    });
    await mount(<App />);
    await click(container.querySelector('[aria-label="添加上下文"]'));
    await click(textButton('持久目标', container));
    await type('.goal-editor label:nth-of-type(1) textarea', '保留目标草稿');
    const submit = async () => act(async () => {
      container.querySelector('.goal-editor')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    });
    await submit();
    assert.match(container.querySelector('.goal-editor')!.textContent!, /对话已创建，但保存会话偏好失败/);
    assert.equal(container.querySelector<HTMLTextAreaElement>('.goal-editor textarea')?.value, '保留目标草稿');
    assert.equal(requests.some(x => x.method === 'POST' && x.path.endsWith('/goal')), false);
    await submit();
    assert.equal(requests.filter(x => x.method === 'POST' && x.path === '/v1/sessions').length, 1);
    assert.equal(requests.filter(x => x.method === 'POST' && x.path === '/v1/sessions/ses_new/goal').length, 1);
    assert.equal(attempts, 2);
    assert.equal(container.querySelector('.goal-editor'), null);
  });

  await test('an existing session without a goal stays empty without requesting goal runs', async () => {
    goal = null; goalRuns = []; requests = [];
    function Probe() {
      const state = useSessionGoal('ses_a', '');
      useEffect(() => { (window as any).__goalProbeState = state; });
      return null;
    }
    await mount(<Probe />);
    await flush(20);
    const state = (window as any).__goalProbeState;
    assert.equal(state.goal, undefined);
    assert.deepEqual(state.runs, []);
    assert.equal(state.loading, false);
    assert.equal(state.error, '');
    assert.ok(requests.some((item) => item.method === 'GET' && item.path === '/v1/sessions/ses_a/goal'));
    assert.equal(requests.some((item) => item.path === '/v1/sessions/ses_a/goal/runs'), false);
  });

  await test('goal card renders statuses, verdict details, controls, pause/resume and versioned edit', async () => {
    const calls: any[] = [];
    api.pauseGoal = async (session, version) => { calls.push(['pause', session, version]); return { ...goal, status: 'paused' }; };
    api.resumeGoal = async (session, version) => { calls.push(['resume', session, version]); return { ...goal, status: 'active' }; };
    api.patchGoal = async (_session, patch) => { calls.push(['patch', patch]); return { ...goal, ...patch, version: goal.version + 1 }; };
    api.clearGoal = async (session) => { calls.push(['clear', session]); return { ...goal, status: 'cleared' }; };
    for (const [status, label, control] of [
      ['active', '进行中', '暂停'], ['waiting', '等待你的操作', '暂停'], ['paused', '已暂停', '继续'], ['blocked', '受阻', '继续'],
      ['budget_limited', '已到上限', '提高上限并继续'], ['complete', '已完成', '新目标'], ['cleared', '已清除', '新目标'],
    ] as const) {
      goal = { ...baseGoal, status, pause_reason: status === 'waiting' ? 'wait_approval' : status === 'paused' ? 'server_restart' : '', last_blocker: status === 'blocked' ? '依赖服务不可用' : '' };
      goalRuns = [{ ...baseGoal, run_id: 'run_goal', seq: 2, trigger: 'continue', verdict: status === 'blocked' ? 'impossible' : 'not_met', verdict_reason: '缺少证据', verdict_missing: ['测试证据', '截图证据'] }];
      await mount(<GoalCard goal={goal} runs={goalRuns} onRefresh={() => {}} onOpenRun={() => {}} onNewGoal={() => {}} />);
      assert.match(container.textContent!, new RegExp(label));
      assert.ok(textButton(control, container), `${status} control ${control}`);
      assert.match(container.textContent!, /3 \/ 20/);
      if (status === 'blocked') assert.match(container.textContent!, /不可能完成|缺少证据|测试证据|依赖服务不可用/);
    }
    goal = { ...baseGoal, status: 'active' };
    await mount(<GoalCard goal={goal} runs={[]} onRefresh={() => {}} onOpenRun={() => {}} onNewGoal={() => {}} />);
    await click(textButton('暂停', container));
    assert.deepEqual(calls.at(-1), ['pause', 'ses_a', 7]);
    await click(textButton('编辑', container));
    const dialog = document.querySelector('dialog.goal-dialog')!;
    await type('textarea', '更新后的目标', dialog);
    await click(textButton('保存目标', dialog));
    assert.equal(calls.find((call) => call[0] === 'patch')?.[1].version, 7);
    assert.equal(calls.find((call) => call[0] === 'patch')?.[1].objective, '更新后的目标');
  });

  await test('clear confirmation and budget-limited raise-limits resume use custom dialogs and versioned requests', async () => {
    const calls: any[] = [];
    api.patchGoal = async (_session, patch) => { calls.push(['patch', patch]); return { ...goal, ...patch, version: goal.version + 1 }; };
    api.resumeGoal = async (_session, version) => { calls.push(['resume', version]); return { ...goal, status: 'active' }; };
    api.clearGoal = async (session) => { calls.push(['clear', session]); return { ...goal, status: 'cleared' }; };
    goal = { ...baseGoal, status: 'budget_limited', turns_used: 20, seconds_used: 7200, tokens_used: 2000000 };
    await mount(<GoalCard goal={goal} runs={[]} onRefresh={() => {}} onOpenRun={() => {}} onNewGoal={() => {}} />);
    await click(textButton('提高上限并继续', container));
    let dialog = document.querySelector('dialog.goal-dialog')!;
    await type('.goal-limits-grid label:nth-child(1) input', '30', dialog);
    await type('.goal-limits-grid label:nth-child(2) input', '150', dialog);
    await type('.goal-limits-grid label:nth-child(3) input', '300万', dialog);
    await click(textButton('保存并继续', dialog));
    assert.deepEqual(calls[0], ['patch', { version: 7, max_turns: 30, max_seconds: 9000, max_tokens: 3000000 }]);
    assert.deepEqual(calls[1], ['resume', 8]);
    goal = { ...baseGoal, status: 'active' };
    await mount(<GoalCard goal={goal} runs={[]} onRefresh={() => {}} onOpenRun={() => {}} onNewGoal={() => {}} />);
    await click(textButton('清除目标', container));
    dialog = document.querySelector('dialog.goal-dialog')!;
    assert.match(dialog.textContent!, /清除目标/);
    await click(textButton('确认清除', dialog));
    assert.deepEqual(calls.at(-1), ['clear', 'ses_a']);
  });

  await test('persisted plan is disabled with the goal conflict reason', async () => {
    await mount(<WorkModeSelector value="plan" onChange={() => {}} planDisabledReason="目标进行中，不能进入计划模式；请先暂停目标" />);
    const trigger = container.querySelector<HTMLButtonElement>('.work-mode-chip')!;
    assert.equal(trigger.disabled, false, 'the selector stays operable so the user can leave plan mode');
    assert.equal(trigger.getAttribute('aria-description'), '目标进行中，不能进入计划模式；请先暂停目标');
    assert.equal(trigger.getAttribute('aria-label'), '工作模式：计划');
    await click(trigger);
    const planItem = [...document.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]')].find((item) => item.textContent?.includes('计划'))!;
    assert.equal(planItem.disabled, true);
    assert.match(planItem.textContent!, /目标进行中，不能进入计划模式；请先暂停目标/);
  });

  await test('polling stops for terminal goals and is cleaned up when the session changes', async () => {
    const intervals = new Set<ReturnType<typeof setInterval>>();
    const originalSet = globalThis.setInterval, originalClear = globalThis.clearInterval;
    globalThis.setInterval = ((fn: TimerHandler, ms?: number) => { const id = originalSet(fn, ms); intervals.add(id); return id; }) as typeof globalThis.setInterval;
    globalThis.clearInterval = ((id: ReturnType<typeof setInterval>) => { intervals.delete(id); return originalClear(id); }) as typeof globalThis.clearInterval;
    try {
      goal = { ...baseGoal, status: 'complete' };
      function Probe({ session }: { session: string }) {
        const state = useSessionGoal(session, '');
        useEffect(() => { (window as any).__goalProbeState = state; });
        return null;
      }
      await mount(<Probe session="ses_a" />);
      await flush(20);
      assert.equal(intervals.size, 0, 'terminal goal must not poll');
      goal = { ...baseGoal, status: 'active' };
      await mount(<Probe session="ses_a" />);
      await flush(30);
      assert.equal(intervals.size, 1, 'open goal polls');
      const oldTimer = [...intervals][0];
      goal = { ...baseGoal, status: 'complete' };
      await mount(<Probe session="ses_b" />);
      await flush(30);
      assert.equal(intervals.has(oldTimer), false, 'session change clears old timer');
    } finally {
      globalThis.setInterval = originalSet;
      globalThis.clearInterval = originalClear;
    }
  });
} finally {
  if (root) await act(async () => root!.unmount());
}
