import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';
import type { Root } from 'react-dom/client';
import type { CompactionJob, ModelRoles, RunView, SessionPreferences } from '../src/api';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'Event', 'MouseEvent', 'FileReader']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (s: string) => s.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLDialogElement.prototype.showModal = function () { this.open = true; };
dom.window.HTMLDialogElement.prototype.close = function () { this.open = false; };
let scrolledTo: Element | null = null;
dom.window.HTMLElement.prototype.scrollIntoView = function () { scrolledTo = this; };
const { createRoot } = await import('react-dom/client');
const { default: App } = await import('../src/App');
const { api } = await import('../src/api');
api.streamEvents = async (_id, _after, _cb, signal) => { if (!signal.aborted) await new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve(), { once: true })); };

const now = '2026-11-26T16:00:00Z';
const defaultPrefs: SessionPreferences = { model_id: 'default', approval_mode: 'ask' };
const initialModels = [{ id: 'default', name: 'Default', model: 'base', provider: 'fixture' }, { id: 'profile:fast', name: 'Fast', model: 'fast', provider: 'fixture' }];
const waiting: RunView = { id: 'run_wait', session_id: 'ses_a', turn_id: 'turn_a', status: 'WAITING', wait_reason: 'APPROVAL', final_answer: '', budget: { used_model_calls: 1, max_model_calls: 20, used_tool_calls: 0, max_tool_calls: 20, used_child_runs: 0, max_child_runs: 10, used_script_calls: 0, max_script_calls: 10 }, version: 1, created_at: now, updated_at: now, pending_invocation: { tool: 'write_file', arguments: { path: 'answer.txt' } } };
const container = document.getElementById('root')!;
let root: Root | undefined;
let preferences: Record<string, SessionPreferences>;
let modelRoles: ModelRoles;
let models = [...initialModels];
let providers: { id: string; name: string; base_url: string; model: string; has_api_key: boolean }[] = [];
let seen: { path: string; method: string; body?: Record<string, string> }[] = [];
let linked = false;
let completedPlan = false;
let workspaceFixture = false;
let connectionFailure = false;
let saveFailure = false;
let compactionJob: CompactionJob = { id: 'cmp_a', session_id: 'ses_a', kind: 'compact', status: 'done', attempts: 1, last_error: '', result: '集成测试压缩摘要', created_at: now, updated_at: now };
let compactionPosts = 0;
let messageReads = 0;
let runReads = 0;

globalThis.fetch = async (input, init) => {
  const path = String(input), method = init?.method || 'GET';
  const body = init?.body ? JSON.parse(String(init.body)) as Record<string, string> : undefined;
  seen.push({ path, method, body });
  if (path === '/v1/sessions' && new Headers(init?.headers).get('Authorization') === 'Bearer rejected-test-value') {
    return new Response(null, { status: 401 });
  }
  let result: unknown;
  if (path === '/healthz') result = { status: 'ok', provider: 'fixture' };
  else if (path === '/v1/mcp/management') result = { can_edit: true, can_edit_operator: false };
  else if (path === '/v1/mcp/servers' || path === '/v1/skill-definitions' || path.startsWith('/v1/skills')) result = [];
  else if (path === '/v1/settings/model-roles') {
    if (method === 'PUT') modelRoles = body as unknown as ModelRoles;
    result = modelRoles;
  }
  else if (path === '/v1/models') result = models;
  else if (path.startsWith('/v1/project-files?q=')) result = { files: ['docs/计划.md'], truncated: false };
  else if (path.endsWith('/images')) result = { id: 'img_draft' };
  else if (path === '/v1/providers') {
    if (method === 'PUT') {
      if (saveFailure) return new Response(JSON.stringify({ error: '保存失败，请重试' }), { status: 500 });
      const p = { id: body!.id, name: body!.name, base_url: body!.base_url, model: body!.model, has_api_key: true };
      providers = [...providers.filter((item) => item.id !== p.id), p]; models = [...initialModels, ...providers.map((item) => ({ id: 'custom:' + item.id, name: item.name, model: item.model, provider: 'openai' }))];
      result = p;
    } else result = providers;
  } else if (path.startsWith('/v1/providers/')) {
    if (method === 'DELETE') {
      providers = providers.filter((p) => p.id !== path.split('/')[3]);
      models = models.filter((m) => m.id !== 'custom:' + path.split('/')[3]);
      return new Response(null, { status: 204 });
    }
    if (connectionFailure) return new Response(JSON.stringify({ error: '连接失败' }), { status: 502 });
    result = { ...providers.find((p) => p.id === path.split('/')[3]), catalog: [{ id: 'custom', thinking: 'unknown' }], catalog_fetched_at: now };
  } else if (path === '/v1/sessions') result = method === 'POST' ? { id: 'ses_created' } : ['ses_a', 'ses_b'].map((id) => ({ id, ...(workspaceFixture ? { workspace: id === 'ses_a' ? '/work/alpha' : '/work/beta', workspace_exists: true } : {}), created_at: now, updated_at: now, run_count: linked && id === 'ses_a' ? 1 : 0 }));
  else if (path.endsWith('/preferences')) {
    const id = path.split('/')[3];
    if (method === 'PUT') preferences[id] = body as unknown as SessionPreferences;
    result = preferences[id] || defaultPrefs;
  } else if (path.includes('/messages')) { messageReads += 1; result = { messages: [{ id: 'msg_a', session_id: path.split('/')[3], run_id: 'run_done', turn_id: 'turn_done', role: 'assistant', kind: 'response', status: 'recorded', content: '最终回答始终可见', created_at: now }], next_cursor: '' }; }
  else if (path.endsWith('/compact') && method === 'POST') { compactionPosts += 1; result = { ...compactionJob, status: 'pending', result: '' }; }
  else if (path.startsWith('/v1/compactions/')) result = compactionJob;
  else if (path.endsWith('/runs?wait=0')) {
    if (body?.plan_run_id) {
      const id = path.split('/')[3];
      if (preferences[id]) preferences[id] = { ...preferences[id], work_mode: 'normal' };
    }
    result = { ...waiting, id: 'run_created', session_id: path.split('/')[3], status: 'COMPLETED', wait_reason: null };
  }
  else if (path.endsWith('/runs')) { runReads += 1; result = completedPlan && path.includes('ses_a') ? [{ ...waiting, id: 'run_done', turn_id: 'turn_done', status: 'COMPLETED', plan_mode: true, final_answer: '最终回答始终可见' }] : linked && path.includes('ses_a') ? [{ ...waiting, id: 'run_done', turn_id: 'turn_done', status: 'COMPLETED', final_answer: '最终回答始终可见' }, waiting] : []; }
  else if (path === '/v1/runs/run_wait') result = waiting;
  else throw new Error('Unexpected request: ' + path);
  return new Response(JSON.stringify(result), { headers: { 'Content-Type': 'application/json' } });
};
async function mount(element = <App />) { root = createRoot(container); await act(async () => { root!.render(<StrictMode>{element}</StrictMode>); }); }
async function reset(query = '') {
  if (root) await act(async () => { root!.unmount(); root = undefined; });
  localStorage.clear(); window.history.replaceState(null, '', '/ui/' + query);
  preferences = { ses_a: { model_id: 'profile:fast', approval_mode: 'safe' }, ses_b: { ...defaultPrefs } };
  modelRoles = { version: 1, executor: { model_id: '', fallback_model_id: '' }, fast: { model_id: '', fallback_model_id: '' }, planner: { model_id: '', fallback_model_id: '' } };
  models = [...initialModels]; providers = []; seen = []; linked = false; completedPlan = false; workspaceFixture = false; scrolledTo = null; connectionFailure = false; saveFailure = false;
  compactionJob = { id: 'cmp_a', session_id: 'ses_a', kind: 'compact', status: 'done', attempts: 1, last_error: '', result: '集成测试压缩摘要', created_at: now, updated_at: now };
  compactionPosts = 0; messageReads = 0; runReads = 0;
}
async function choose(label: string, value: string) {
  if (label === '审批模式') {
    await act(async () => { container.querySelector<HTMLButtonElement>('button[aria-label="审批模式"]')!.click(); });
    const index = ['ask', 'safe', 'workspace-write', 'full-auto'].indexOf(value);
    await act(async () => { container.querySelectorAll<HTMLButtonElement>('.mode-option')[index].click(); });
    if (value === 'full-auto') {
      assert.equal(container.querySelector<HTMLDialogElement>('dialog')?.open, true);
      assert.equal(container.querySelector<HTMLButtonElement>('dialog .primary')!.disabled, true);
      await act(async () => { container.querySelector<HTMLInputElement>('dialog input[type="checkbox"]')!.click(); });
      await act(async () => { container.querySelector<HTMLButtonElement>('dialog .primary')!.click(); });
    }
    return;
  }
  const trigger = container.querySelector<HTMLButtonElement>('button[aria-label="' + (label === '会话模型' ? '选择思考强度' : label) + '"]')!;
  assert.ok(trigger && !trigger.disabled);
  await act(async () => { trigger.click(); });
  if (label === '会话模型') await act(async () => { document.querySelector<HTMLButtonElement>('.reasoning-model-link')!.click(); });
  const option = [...document.querySelectorAll<HTMLButtonElement>('.reasoning-popover [role="option"]')].find((item) => item.dataset.modelId === value)!;
  assert.ok(option, 'Missing enabled model: ' + value);
  await act(async () => { option.click(); });
  if (label === '会话模型' && container.querySelector<HTMLButtonElement>('.reasoning-trigger')?.getAttribute('aria-expanded') === 'true') await act(async () => { container.querySelector<HTMLButtonElement>('.reasoning-trigger')!.click(); });
}
async function type(selector: string, value: string) {
  const input = container.querySelector<HTMLInputElement | HTMLTextAreaElement>(selector)!;
  await act(async () => {
    const proto = input.tagName === 'TEXTAREA' ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype;
    Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}
async function clickText(text: string) {
  const button = [...document.querySelectorAll<HTMLButtonElement>('button')].find((b) => b.textContent === text || b.getAttribute('aria-label') === text);
  assert.ok(button, 'Missing button: ' + text); assert.equal(button.disabled, false);
  await act(async () => { button.click(); });
}
async function submitProvider() {
  await act(async () => { container.querySelector('.provider-form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); });
}
function assertApprovalMode(mode: string, label: string) {
  const button = container.querySelector<HTMLButtonElement>('button[aria-label="审批模式"]')!;
  assert.equal(button.textContent, '');
  assert.ok(button.querySelector('svg'));
  assert.equal(button.dataset.mode, mode);
  assert.equal(button.getAttribute('aria-description'), label + ' · 下一轮生效');
}
try {
  await test('initial preference failure keeps one conversation and retries the first message there', async t => {
    await reset();
    await mount();
    const list = api.listSessions;
    let created = false;
    t.mock.method(api, 'listSessions', async () => {
      const rows = await list();
      return created ? [...rows, { id: 'ses_created', created_at: now, updated_at: now, run_count: 0 }] : rows;
    });
    const create = t.mock.method(api, 'createSession', async () => {
      created = true;
      return { id: 'ses_created' };
    });
    const originalSave = api.savePreferences;
    let writes = 0;
    t.mock.method(api, 'savePreferences', async (id: string, value: SessionPreferences) => {
      if (++writes === 1) throw new Error('fixture: preferences unavailable');
      return originalSave(id, value);
    });
    await choose('审批模式', 'safe');
    await type('.composer textarea', '重试发送的同一条消息');
    const send = async () => act(async () => container.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.click());
    await send();
    assert.equal(new URL(window.location.href).searchParams.get('session'), 'ses_created');
    assert.match(container.textContent!, /对话已创建，但保存会话偏好失败/);
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')?.value, '重试发送的同一条消息');
    assert.equal(seen.filter(x => x.path.endsWith('/runs?wait=0')).length, 0);
    await send();
    assert.equal(create.mock.callCount(), 1);
    assert.equal(writes, 2);
    const runs = seen.filter(x => x.path.endsWith('/runs?wait=0'));
    assert.equal(runs.length, 1);
    assert.equal(runs[0].path, '/v1/sessions/ses_created/runs?wait=0');
    assert.equal(runs[0].body?.approval_mode, 'safe');
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')?.value, '');
  });

  await test('image upload failure is shown even if another client creates a run while this send waits', async t => {
    await reset();
    localStorage.setItem('cloud-harness.web-session', 'ses_a');
    const pollCallbacks: Array<() => void> = [];
    const realSetInterval = globalThis.setInterval;
    t.mock.method(globalThis, 'setInterval', (cb: () => void, ms: number) => {
      if (ms === 500) pollCallbacks.push(cb);
      return realSetInterval(cb, ms);
    });
    let other = false;
    t.mock.method(api, 'listRuns', async () => other ? [{ ...waiting, id: 'other-client-run', status: 'COMPLETED' }] : []);
    const fetch = globalThis.fetch;
    const uploaded = Promise.withResolvers<Response>();
    const uploadStarted = Promise.withResolvers<void>();
    t.mock.method(globalThis, 'fetch', async (input: RequestInfo | URL, options?: RequestInit) => {
      if (String(input).endsWith('/images')) {
        uploadStarted.resolve();
        return uploaded.promise;
      }
      return fetch(input, options);
    });
    await mount();
    const photo = new dom.window.File(['pixel'], '截图.png', { type: 'image/png' });
    const fileInput = container.querySelector<HTMLInputElement>('input[type="file"]')!;
    Object.defineProperty(fileInput, 'files', { configurable: true, value: [photo] });
    await act(async () => fileInput.dispatchEvent(new Event('change', { bubbles: true })));
    await type('.composer textarea', '包含图片的消息');
    await act(async () => container.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.click());
    await uploadStarted.promise;
    other = true;
    await act(async () => { for (const tick of pollCallbacks) tick(); });
    await act(async () => uploaded.resolve(new Response(JSON.stringify({ error: '图片未上传' }), { status: 500 })));
    assert.match(container.textContent!, /图片未上传/);
    assert.equal(seen.filter(x => x.path.endsWith('/runs?wait=0')).length, 0);
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')?.value, '包含图片的消息');
    assert.ok(container.querySelector('[aria-label="移除图片 截图.png"]'));
  });

  await test('slow session list polling shares the first response instead of overlapping it', async t => {
    await reset();
    const result = Promise.withResolvers<Awaited<ReturnType<typeof api.listSessions>>>();
    const pending = t.mock.method(api, 'listSessions', () => result.promise);
    const health = Promise.withResolvers<Awaited<ReturnType<typeof api.health>>>();
    t.mock.method(api, 'health', () => health.promise);
    const callbacks: Array<() => void> = [];
    const realSetInterval = globalThis.setInterval;
    t.mock.method(globalThis, 'setInterval', (cb: () => void, ms: number) => {
      if (ms === 8000) callbacks.push(cb);
      return realSetInterval(cb, ms);
    });
    await mount();
    // StrictMode also starts/stops the initial effect once. Only the live timer may run here.
    assert.ok(callbacks.length);
    const initialCalls = pending.mock.callCount();
    await act(async () => { for (let i = 0; i < 4; i++) callbacks.at(-1)!(); });
    assert.equal(pending.mock.callCount(), initialCalls);
    await act(async () => result.resolve([{ id: 'ses_slow', title: '慢网仍可见的会话', created_at: now, updated_at: now, run_count: 0 }]));
    assert.ok(container.querySelector('[data-session-id="ses_slow"]'));
    await act(async () => { for (const tick of callbacks) tick(); });
    assert.equal(pending.mock.callCount(), initialCalls + 1, 'slow health should not block the next list request');
    await act(async () => health.resolve({ status: 'ok', provider: 'fixture' }));
  });

  await test('file and photo chips stay with their session and compose with skills and read-only plans', async () => {
    await reset();
    localStorage.setItem('cloud-harness.web-session', 'ses_a');
    await mount();
    const input = () => container.querySelector<HTMLTextAreaElement>('.composer textarea')!;
    const click = async (selector: string) => act(async () => container.querySelector<HTMLButtonElement>(selector)!.click());
    const photo = new dom.window.File(['pixel'], '截图.png', { type: 'image/png' });
    const fileInput = container.querySelector<HTMLInputElement>('input[type="file"]')!;
    assert.match(fileInput.accept, /image\//);
    Object.defineProperty(fileInput, 'files', { configurable: true, value: [photo] });
    await act(async () => fileInput.dispatchEvent(new Event('change', { bubbles: true })));
    await click('[aria-label="移除图片 截图.png"]');
    assert.equal(container.querySelector('.reference-chips button'), null);
    const pasted = new Event('paste', { cancelable: true, bubbles: true });
    Object.defineProperty(pasted, 'clipboardData', { value: {
      items: [{ kind: 'file', type: photo.type, getAsFile: () => photo }], getData: () => '',
    } });
    await act(async () => input().dispatchEvent(pasted));
    assert.equal(pasted.defaultPrevented, true);
    await type('.composer textarea', '/skill review 检查 @计');
    await act(async () => new Promise(resolve => setTimeout(resolve, 180)));
    await click('[aria-label="选择项目文件"] button');
    assert.equal(input().value.trim(), '/skill review 检查');
    await click('[data-session-id="ses_b"]');
    assert.equal(container.querySelector('.reference-chips button'), null);
    await click('[data-session-id="ses_a"]');
    assert.equal(container.querySelectorAll('.reference-chips button').length, 2);
    await click('[aria-label="添加上下文"]');
    await clickText('计划模式');
    await click('button[aria-label="发送"]');
    await act(async () => new Promise(resolve => setTimeout(resolve, 80)));
    const upload = seen.find(request => request.path === '/v1/sessions/ses_a/images');
    assert.equal(upload?.body?.data, 'cGl4ZWw=');
    const submit = seen.find(request => request.path === '/v1/sessions/ses_a/runs?wait=0')?.body;
    assert.deepEqual(submit?.files, ['docs/计划.md']);
    assert.deepEqual(submit?.image_ids, ['img_draft']);
    assert.equal(submit?.skill, 'review');
    assert.equal(submit?.message, '检查');
    assert.equal(submit?.plan, undefined);
    assert.equal(preferences.ses_a.work_mode, 'plan');
    await act(async () => { root!.unmount(); root = undefined; });
    await mount();
    assert.ok(container.querySelector('button[aria-label="工作模式：计划"]'), 'persisted plan mode restores after remount');
    assert.equal(container.querySelector('.reference-chips button'), null);
  });

  await test('implementing a completed plan uses its source run and preserves the current draft', async () => {
    await reset();
    completedPlan = true;
    preferences.ses_a = { ...preferences.ses_a, work_mode: 'plan' };
    localStorage.setItem('cloud-harness.web-session', 'ses_a');
    await mount();
    await type('.composer textarea', '先保留这条草稿');
    await clickText('批准并实施');
    const submit = seen.find(request => request.path === '/v1/sessions/ses_a/runs?wait=0')?.body;
    assert.equal(submit?.message, '开始实施');
    assert.equal(submit?.plan_run_id, 'run_done');
    assert.equal(submit?.approval_mode, 'safe');
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '先保留这条草稿');
    assert.equal(container.querySelector('.work-mode-chip'), null, 'implementation resets selector to normal');
  });

  await test('revising a completed plan uses the memoized action and preserves the draft', async () => {
    await reset();
    completedPlan = true;
    localStorage.setItem('cloud-harness.web-session', 'ses_a');
    await mount();
    await type('.composer textarea', '保留当前草稿');
    await clickText('查看完整计划');
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!;
    const area = dialog.querySelector<HTMLTextAreaElement>('textarea')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value')!.set!.call(area, 'add rollback steps');
      area.dispatchEvent(new Event('input', { bubbles: true }));
    });
    const submit = [...dialog.querySelectorAll<HTMLButtonElement>('button')].find(button => button.textContent === '请求修改')!;
    assert.ok(submit && !submit.disabled, submit?.outerHTML || 'missing revise button');
    await act(async () => submit.click());
    const request = seen.find(item => item.path === '/v1/sessions/ses_a/runs?wait=0')?.body;
    assert.equal(request?.message, 'add rollback steps');
    // The server rejects plan together with plan_run_id; a revision is a new planning turn.
    assert.equal(request?.plan_run_id, undefined);
    assert.equal(request?.plan, true);
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '保留当前草稿');
  });

  await test('failed sends restore only the submitting session and keep newer drafts and recalled prompts isolated', async () => {
    await reset();
    localStorage.setItem('cloud-harness.web-session', 'ses_a');
    await mount();
    const original = api.createRun;
    const input = () => container.querySelector<HTMLTextAreaElement>('.composer textarea')!;
    const send = async () => act(async () => container.querySelector<HTMLButtonElement>('.send')!.click());
    const select = async (id: string) => act(async () => container.querySelector<HTMLButtonElement>(`[data-session-id="${id}"]`)!.click());
    const up = async (init: KeyboardEventInit = {}) => act(async () => {
      input().dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'ArrowUp', bubbles: true, cancelable: true, ...init }));
    });
    try {
      for (const newerDraft of ['', 'A 新草稿']) {
        const delayed = Promise.withResolvers<RunView>();
        api.createRun = (id, text, options) => id === 'ses_a' ? delayed.promise : original(id, text, options);
        await type('.composer textarea', 'A 请求失败');
        await send();
        if (newerDraft) await type('.composer textarea', newerDraft);
        await select('ses_b');
        assert.equal(input().value, '');
        await type('.composer textarea', 'B 已提交');
        await send();
        await type('.composer textarea', 'B 草稿');
        await act(async () => { delayed.reject(new Error('A 请求失败')); });
        assert.equal(input().value, 'B 草稿');
        assert.equal(container.querySelector('.flash'), null);
        await up();
        assert.equal(input().value, 'B 草稿');
        await type('.composer textarea', '');
        await up({ isComposing: true }); await up({ metaKey: true });
        assert.equal(input().value, '');
        await up();
        assert.equal(input().value, 'B 已提交');
        await type('.composer textarea', '');
        await select('ses_a');
        assert.equal(input().value, newerDraft || 'A 请求失败');
        assert.match(container.querySelector('.flash')!.textContent!, /A 请求失败/);
        await type('.composer textarea', '');
        await up();
        assert.equal(input().value, '');
      }
    } finally { api.createRun = original; }
  });

  await test('finishing new-session creation after switching cannot take focus or overwrite the selected draft', async () => {
    await reset(); await mount();
    const original = api.createSession;
    const delayed = Promise.withResolvers<Awaited<ReturnType<typeof api.createSession>>>();
    api.createSession = () => delayed.promise;
    try {
      await type('textarea', '为新会话发送');
      await act(async () => container.querySelector<HTMLButtonElement>('.send')!.click());
      await act(async () => container.querySelector<HTMLButtonElement>('[data-session-id="ses_b"]')!.click());
      await type('textarea', 'B 草稿');
      await act(async () => delayed.resolve({ id: 'ses_created' }));
      assert.equal(localStorage.getItem('cloud-harness.web-session'), 'ses_b');
      assert.equal(container.querySelector('textarea')!.value, 'B 草稿');
      assert.ok(seen.some(r => r.path === '/v1/sessions/ses_created/runs?wait=0'));
    } finally { api.createSession = original; }
  });

  await test('answer focus targets the composer and replies omit manual memory saving', async () => {
    await reset();
    localStorage.setItem('cloud-harness.web-session', 'ses_a');
    const original = api.listRuns;
    api.listRuns = async () => [
      { ...waiting, id: 'run_done', turn_id: 'turn_done', status: 'COMPLETED', final_answer: '旧答复' },
      { ...waiting, wait_reason: 'USER', question: '继续？' },
    ];
    try {
      await mount();
      assert.equal(container.querySelector('[aria-label="存为项目记忆"]'), null);
      await clickText('回答这个问题');
      assert.equal(document.activeElement, container.querySelector('.composer textarea'));
      await type('.composer textarea', '继续');
      assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '继续');
    } finally { api.listRuns = original; }
  });

  await test('a delayed preference save disables reset until it settles', async () => {
    await reset();
    localStorage.setItem('cloud-harness.web-session', 'ses_a');
    await mount();
    const original = api.savePreferences;
    const delayed = Promise.withResolvers<SessionPreferences>();
    const writes: SessionPreferences[] = [];
    api.savePreferences = (_id, value) => { writes.push(value); return delayed.promise; };
    try {
      await act(async () => container.querySelector<HTMLButtonElement>('.reasoning-trigger')!.click());
      await act(async () => document.querySelector('[role="slider"]')!.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'End', bubbles: true })));
      const reset = document.querySelector<HTMLButtonElement>('.reasoning-reset')!;
      assert.equal(reset.disabled, true);
      await act(async () => reset.click());
      assert.deepEqual(writes.map(value => value.reasoning_effort), ['high']);
      await act(async () => delayed.resolve(writes[0]));
      assert.equal(reset.disabled, false);
    } finally { api.savePreferences = original; }
  });

  await test('host credentials are validated before replacing the saved credential and the chat draft survives', async () => {
    await reset(); await mount();
    await type('textarea', '继续当前对话');
    await clickText('设置'); await clickText('服务连接');
    const requests = seen.length;
    await type('#host-token', '错误令牌'); await submitProvider();
    assert.match(container.querySelector('#host-token-error')!.textContent!, /格式不正确/);
    assert.equal(seen.length, requests);
    await type('#host-token', 'rejected-test-value'); await submitProvider();
    assert.equal(localStorage.getItem('cloud-harness.http-token'), null);
    assert.match(container.textContent || '', /凭据无效/);
    await type('#host-token', 'accepted-test-value'); await submitProvider();
    assert.equal(localStorage.getItem('cloud-harness.http-token'), null);
    assert.equal((await import('../src/credentials')).clientToken(), 'accepted-test-value');
    assert.equal(container.querySelector<HTMLInputElement>('#host-token')!.value, '');
    await clickText('返回会话');
    assert.equal(container.querySelector('textarea')?.value, '继续当前对话');
  });
  await test('settings extension navigation preserves drafts and opens the MCP callback destination directly', async () => {
    await reset();
    await mount();
    await type('textarea', 'draft before managing a skill');
    await clickText('设置');
    await clickText('技能');
    assert.equal(window.location.hash, '#skills');
    await clickText('新建技能');
    await type('.skill-settings-form textarea', '未提交的技能指令');
    await act(async () => container.querySelector<HTMLButtonElement>('.skill-settings-form .select-trigger')!.click());
    await act(async () => document.querySelector<HTMLButtonElement>('.select-option[data-value="global"]')!.click());
    await clickText('MCP 服务');
    assert.equal(window.location.hash, '#mcp');
    assert.equal(container.querySelector('nav[aria-label="设置类别"] [aria-current="page"]')?.textContent, 'MCP 服务');
    await clickText('添加 MCP 服务');
    await type('.mcp-form [name="name"]', 'draft');
    await clickText('技能');
    assert.equal(container.querySelector<HTMLTextAreaElement>('.skill-settings-form textarea')?.value, '未提交的技能指令');
    assert.equal(container.querySelector<HTMLButtonElement>('.skill-settings-form .select-trigger')?.dataset.value, 'global');
    await clickText('MCP 服务');
    assert.equal(container.querySelector<HTMLInputElement>('.mcp-form [name="name"]')?.value, 'draft');
    assert.equal(seen.some(request => request.method === 'POST'), false);
    await clickText('返回会话');
    assert.equal(container.querySelector('textarea')?.value, 'draft before managing a skill');
    await reset('#mcp');
    await mount();
    assert.equal(container.querySelector('nav[aria-label="设置类别"] [aria-current="page"]')?.textContent, 'MCP 服务');
    assert.ok(seen.some(request => request.path === '/v1/mcp/servers'));
  });
  await test('session search filters by title or ID while starter tasks stay editable', async () => {
    await reset();
    localStorage.setItem('cloud-harness.web-titles', JSON.stringify({ ses_a: '检查工作区', ses_b: '部署区域' }));
    await mount();
    const visible = () => Array.from(container.querySelectorAll('.session-title'), node => node.textContent);
    await type('[aria-label="搜索对话"]', '区域');
    assert.deepEqual(visible(), ['部署区域']);
    await type('[aria-label="搜索对话"]', 'SES_A');
    assert.deepEqual(visible(), ['检查工作区']);
    await type('[aria-label="搜索对话"]', '');
    assert.equal(visible().length, 2);
    assert.equal(container.querySelector('.suggs'), null);
    await act(async () => container.querySelector<HTMLButtonElement>('.attach-trigger')!.click());
    assert.equal(container.querySelectorAll('.context-options .suggs .sugg').length, 4);
    await clickText('创建工作区文件');
    const draft = container.querySelector('textarea')!;
    assert.ok(draft.value.includes('hello.txt'));
    assert.equal(document.activeElement, draft);
    assert.equal(seen.some(request => request.method === 'POST'), false);
  });
  await test('session preferences load, save, and stay separate across conversations', async () => {
    await reset(); localStorage.setItem('cloud-harness.web-session', 'ses_a'); await mount();
    assertApprovalMode('safe', '读取自动');
    assert.equal(container.querySelector('textarea')?.placeholder, '发消息…');
    assert.equal(container.querySelector<HTMLButtonElement>('.reasoning-trigger')!.dataset.modelId, 'profile:fast');
    assert.equal(container.querySelector('.side-shortcuts'), null);
    assert.ok(container.querySelector('.side-foot [aria-label="设置"]'));
    await choose('审批模式', 'workspace-write');
    assert.deepEqual(preferences.ses_a, { model_id: 'profile:fast', approval_mode: 'workspace-write' });
    await act(async () => { container.querySelector<HTMLButtonElement>('[data-session-id="ses_b"]')!.click(); });
    assert.equal(container.querySelector<HTMLButtonElement>('.reasoning-trigger')!.dataset.modelId, 'default');
    await choose('会话模型', 'profile:fast');
    assert.deepEqual(preferences.ses_b, { model_id: 'profile:fast', approval_mode: 'ask' });
  });
  await test('new conversation keeps local choices, then persists them and passes createRun options', async () => {
    await reset(); await mount(); await choose('审批模式', 'full-auto'); await choose('会话模型', 'profile:fast');
    await clickText('添加上下文');
    await clickText('计划模式');
    assert.equal(seen.some((r) => r.method === 'PUT' && r.path.includes('/preferences')), false);
    assert.deepEqual(JSON.parse(localStorage.getItem('cloud-harness.web-draft-preferences')!), { approval_mode: 'full-auto', model_id: 'profile:fast', work_mode: 'plan' });
    await type('textarea', 'hello');
    await act(async () => { container.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.click(); });
    assert.deepEqual(preferences.ses_created, { approval_mode: 'full-auto', model_id: 'profile:fast', work_mode: 'plan' });
    assert.deepEqual(seen.find((r) => r.path.endsWith('/runs?wait=0'))?.body, { message: 'hello', approval_mode: 'full-auto', model_id: 'profile:fast' });
  });
  await test('an existing session confirms full-auto before persisting the next-turn preference', async () => {
    await reset(); localStorage.setItem('cloud-harness.web-session', 'ses_a'); await mount();
    const mode = container.querySelector<HTMLButtonElement>('button[aria-label="审批模式"]')!;
    await act(async () => { mode.click(); });
    await act(async () => { container.querySelectorAll<HTMLButtonElement>('.mode-option')[3].click(); });
    assert.equal(seen.some((r) => r.method === 'PUT' && r.path.includes('/preferences')), false);
    assert.deepEqual(preferences.ses_a, { model_id: 'profile:fast', approval_mode: 'safe' });
    assert.equal(container.querySelector<HTMLButtonElement>('dialog .primary')!.disabled, true);
    await act(async () => { container.querySelector<HTMLInputElement>('dialog input[type="checkbox"]')!.click(); });
    await act(async () => { container.querySelector<HTMLButtonElement>('dialog .primary')!.click(); });
    assert.deepEqual(preferences.ses_a, { model_id: 'profile:fast', approval_mode: 'full-auto' });
    assert.ok(seen.some((r) => r.method === 'PUT' && r.path === '/v1/sessions/ses_a/preferences' && r.body?.approval_mode === 'full-auto'));
    assert.equal(container.querySelector('dialog'), null);
  });
  await test('notification run deep link selects its conversation and visible WaitCard', async () => {
    await reset('?run=run_wait'); linked = true; await mount();
    assert.equal(localStorage.getItem('cloud-harness.web-session'), 'ses_a');
    assert.ok(container.querySelector('.wait-card'));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    assert.equal(scrolledTo, container.querySelector('.wait-card'));
    assert.ok(container.textContent?.includes('最终回答始终可见'));
  });
  await test('composer shows the current approval mode on the left and keeps model and effort controls together', async () => {
    await reset(); await mount();
    assert.equal(container.querySelector('button.brand')?.textContent, 'Cloud Harness');
    assert.ok(container.querySelector('button.brand > img.brand-logo-light[src="/ui/logo.svg"][alt=""]'));
    assert.ok(container.querySelector('button.brand > img.brand-logo-dark[src="/ui/logo-light.svg"][alt=""]'));
    for (const icon of container.querySelectorAll('button svg')) {
      assert.ok(icon.classList.contains('lucide'));
      assert.ok([14, 15, 16, 18, 20].includes(Number(icon.getAttribute('width'))));
      assert.equal(icon.getAttribute('height'), icon.getAttribute('width'));
      assert.equal(icon.getAttribute('stroke-width'), '1.75');
    }
    assert.equal(container.querySelector('.welcome h2')?.textContent, '今天想构建什么？');
    assert.equal(container.querySelector('header [aria-label="会话模型"], header .header-model, header [aria-label="思考强度"], header [role="slider"]'), null);
    const composer = container.querySelector('.composer')!;
    assert.equal(composer.querySelector('select, input:not([type=file][hidden]), form, .provider-editor'), null);
    assert.equal(composer.querySelectorAll('textarea').length, 1);
    assert.ok(composer.querySelector('button[aria-label="选择思考强度"]'));
    assert.equal(composer.querySelector('.reasoning-trigger')!.getAttribute('aria-expanded'), 'false');
    assert.equal(document.querySelector('[role="slider"][aria-label="思考强度"]'), null);
    assert.equal(composer.querySelector('.composer-hint'), null);
    assert.doesNotMatch(composer.innerHTML, /Enter|回车/);
    assert.equal(composer.querySelector('textarea')?.placeholder, '输入任务或问题');
    assert.ok(composer.querySelector('button[aria-label="发送"]'));
    assert.equal(composer.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.title, '发送');
    assertApprovalMode('ask', '按策略确认');
    const barChildren = [...(composer.querySelector('.composer-bar')?.children ?? [])].map((el) => el.className);
    assert.equal(barChildren[0], 'context-menu');
    assert.equal(composer.querySelector('.work-mode-chip'), null);
    assert.equal(barChildren[1], 'approval-mode');
    assert.equal(composer.querySelector('.approval-mode-popover'), null);
    await act(async () => { composer.querySelector<HTMLButtonElement>('.reasoning-trigger')!.click(); });
    assert.equal(document.querySelector('.reasoning-popover') !== null, true);
    assert.equal(document.querySelector<HTMLButtonElement>('.reasoning-model-link')!.textContent?.includes('默认服务'), false);
    await act(async () => { document.querySelector<HTMLButtonElement>('.reasoning-model-link')!.click(); });
    assert.equal(document.querySelector('.reasoning-model-heading strong')?.textContent, '选择模型');
    await act(async () => { document.querySelector<HTMLButtonElement>('.reasoning-trigger')!.click(); });
    assert.equal(document.querySelector('.reasoning-popover'), null);
    await act(async () => { composer.querySelector<HTMLButtonElement>('button[aria-label="审批模式"]')!.click(); });
    assert.equal(composer.querySelector('.approval-mode-popover') !== null, true);
    assert.deepEqual(Array.from(composer.querySelectorAll('.mode-option strong'), (node) => node.textContent), [
      '按策略确认', '读取自动', '工作区自动', '完全自主',
    ]);
    assertApprovalMode('ask', '按策略确认');
    await act(async () => { document.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true })); });
    assert.equal(composer.querySelector('.approval-mode-popover'), null);
    assert.equal(seen.some((r) => r.path === '/v1/providers'), false);
    await act(async () => { container.querySelector<HTMLButtonElement>('[aria-label="收起侧栏"]')!.click(); });
    const topbar = container.querySelector('.topbar')!;
    assert.deepEqual([...topbar.children].map((child) => child.tagName.toLowerCase()), ['button', 'button', 'h1', 'button']);
    assert.deepEqual([...topbar.querySelectorAll('button')].map((button) => button.getAttribute('aria-label')), ['展开侧栏', '新对话', '内置浏览器']);
    assert.equal(topbar.querySelector('.lucide-terminal'), null);
  });
  await test('saving model role routes preserves the current session model and composer draft', async () => {
    await reset();
    preferences.ses_a.model_id = 'default';
    localStorage.setItem('cloud-harness.web-session', 'ses_a');
    await mount();
    await type('.composer textarea', '保留当前会话草稿');
    await clickText('设置');
    await act(async () => { container.querySelector<HTMLButtonElement>('#model-role-executor-model')!.click(); });
    await act(async () => { document.querySelector<HTMLButtonElement>('.select-option[data-value="profile:fast"]')!.click(); });
    await clickText('保存角色路由');
    assert.deepEqual(modelRoles.executor, { model_id: 'profile:fast', fallback_model_id: '' });
    assert.deepEqual(seen.filter((request) => request.method === 'PUT').map((request) => request.path), ['/v1/settings/model-roles']);
    await clickText('返回会话');
    assert.equal(container.querySelector<HTMLButtonElement>('.reasoning-trigger')!.dataset.modelId, 'default');
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '保留当前会话草稿');
    assert.deepEqual(preferences.ses_a, { model_id: 'default', approval_mode: 'safe' });
  });
  await test('settings CRUD, blank key edits and connection checks never auto-select models or lose the draft', async () => {
    await reset(); localStorage.setItem('cloud-harness.web-session', 'ses_a'); await mount();
    await type('textarea', '保留我的草稿');
    await clickText('设置');
    assert.ok(container.querySelector('[aria-label="模型服务设置"]'));
    assert.equal(container.querySelector('textarea'), null);
    assert.equal(container.querySelector('[aria-label="搜索模型服务"]'), null);
    assert.ok(container.querySelector('.page-empty .primary'));
    await clickText('添加模型服务');
    await type('#provider-name', 'Fixture'); await type('#provider-url', 'http://127.0.0.1:1234/v1'); await type('#provider-model-search', 'custom'); await clickText('添加并勾选'); await type('#provider-key', 'test-only-form-key');
    assert.equal(container.querySelector<HTMLInputElement>('#provider-key')!.type, 'password');
    await submitProvider();
    assert.equal(providers.length, 1);
    const search = container.querySelector<HTMLButtonElement>('button[aria-label="搜索模型服务"]')!;
    assert.equal(search.getAttribute('aria-expanded'), 'false');
    await act(async () => search.click());
    assert.ok(container.querySelector('input[aria-label="搜索名称或模型"]'));
    const id = providers[0].id;
    assert.equal(container.querySelector('input[type="password"]'), null);
    assert.ok(container.textContent?.includes('密钥已配置'));
    assert.equal(container.innerHTML.includes('test-only-form-key'), false);
    assert.deepEqual(preferences.ses_a, { model_id: 'profile:fast', approval_mode: 'safe' });
    await clickText('更多操作'); await clickText('刷新模型列表'); assert.ok(container.textContent?.includes('已刷新模型列表'));
    connectionFailure = true; await clickText('更多操作'); await clickText('刷新模型列表'); assert.ok(container.querySelector('.provider-card [role="alert"]'));
    await clickText('编辑');
    assert.equal(container.querySelector<HTMLInputElement>('#provider-key')!.value, '');
    assert.equal(container.querySelector<HTMLInputElement>('#provider-key')!.placeholder, '已保存；留空保留原值');
    await type('#provider-name', 'Renamed'); await submitProvider();
    const saves = seen.filter((r) => r.path === '/v1/providers' && r.method === 'PUT');
    assert.equal(saves.length, 2); assert.equal(saves[1].body?.api_key, undefined); assert.equal(saves[1].body?.id, id);
    await clickText('返回会话');
    assert.equal(container.querySelector<HTMLTextAreaElement>('textarea')!.value, '保留我的草稿');
    assert.equal(container.querySelector<HTMLButtonElement>('.reasoning-trigger')!.dataset.modelId, 'profile:fast');
    await choose('会话模型', 'custom:' + id);
    await clickText('设置'); await clickText('更多操作'); await clickText('删除');
    assert.ok(container.textContent?.includes('当前模型可能不可用'));
    assert.equal(seen.some((r) => r.method === 'DELETE'), false);
    await clickText('取消'); assert.equal(providers.length, 1);
    await clickText('更多操作'); await clickText('删除'); await clickText('确认删除'); assert.equal(providers.length, 0);
    assert.equal(preferences.ses_a.model_id, 'custom:' + id);
    await clickText('返回会话');
    assert.equal(container.querySelector<HTMLButtonElement>('.reasoning-trigger')?.disabled, false);
    assert.ok(container.textContent?.includes('当前模型不可用，请重新选择'));
    assert.equal(container.querySelector<HTMLButtonElement>('[aria-label="发送"]')!.disabled, true);
    assert.equal(container.querySelector<HTMLButtonElement>('.composer [aria-label="选择思考强度"]')!.disabled, false);
    assert.equal(container.querySelector<HTMLTextAreaElement>('textarea')!.value, '保留我的草稿');
    await type('textarea', '/model');
    await act(async () => container.querySelector('textarea')!.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true })));
    const replacement = document.querySelector<HTMLButtonElement>('[role="option"][data-model-id="default"]');
    assert.ok(replacement, 'the picker command can replace a deleted model');
    await act(async () => replacement.click());
    await type('textarea', '继续聊天');
    assert.equal(container.querySelector<HTMLButtonElement>('[aria-label="发送"]')!.disabled, false);
  });
  await test('no configured models has a settings action and preserves the unsent draft', async () => {
    await reset(); models = []; await mount(); await type('textarea', '尚未发送');
    assert.ok(container.textContent?.includes('还没有已配置模型'));
    assert.equal(container.querySelector<HTMLButtonElement>('[aria-label="发送"]')!.disabled, true);
    assert.equal(container.querySelector<HTMLButtonElement>('.composer [aria-label="选择思考强度"]')!.disabled, true);
    await clickText('去配置模型服务'); await clickText('返回会话');
    assert.equal(container.querySelector<HTMLTextAreaElement>('textarea')!.value, '尚未发送');
    assert.equal(seen.some((r) => r.path.endsWith('/runs?wait=0')), false);
  });
  await test('provider save failure stays in settings without losing editable values', async () => {
    await reset(); await mount(); await clickText('设置'); await clickText('添加模型服务');
    await type('#provider-name', 'Fixture'); await type('#provider-url', 'https://example.invalid/v1'); await type('#provider-model-search', 'fixture'); await clickText('添加并勾选'); await type('#provider-key', 'test-only-form-key');
    saveFailure = true; await submitProvider();
    assert.ok(container.querySelector('.provider-form [role="alert"]'));
    assert.equal(container.querySelector<HTMLInputElement>('#provider-name')!.value, 'Fixture');
    assert.equal(providers.length, 0);
    assert.equal(seen.some((r) => r.method === 'PUT' && r.path.includes('/preferences')), false);
  });
  await test('manual compaction preserves draft, model preference and transcript while refreshing history and runs', async () => {
    await reset(); localStorage.setItem('cloud-harness.web-session', 'ses_a'); await mount();
    await type('.composer textarea', '压缩时保留这条草稿');
    const transcriptBefore = container.querySelector('.thread-inner')?.textContent || '';
    const modelBefore = container.querySelector<HTMLButtonElement>('.reasoning-trigger')!.dataset.modelId;
    const preferencesBefore = structuredClone(preferences.ses_a);
    const messagesBefore = messageReads;
    const runsBefore = runReads;
    await act(async () => { container.querySelector<HTMLButtonElement>('button[aria-label="更多操作"]')!.click(); });
    const entry = document.querySelector<HTMLButtonElement>('button[aria-label="压缩上下文"]')!;
    assert.ok(entry, 'one manual compaction entry in the chat top bar');
    assert.equal(document.querySelectorAll('button[aria-label="压缩上下文"]').length, 1);
    await act(async () => { entry.click(); });
    assert.equal(compactionPosts, 1);
    assert.equal(document.querySelector<HTMLButtonElement>('button[aria-label="压缩上下文"]')!.disabled, false, 'running compaction keeps the status entry reopenable');
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '压缩时保留这条草稿');
    await act(async () => { await new Promise(resolve => setTimeout(resolve, 700)); });
    assert.match(document.body.textContent || '', /集成测试压缩摘要/);
    assert.ok(messageReads > messagesBefore, 'completion refreshes session history');
    assert.ok(runReads > runsBefore, 'completion refreshes the session run list');
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '压缩时保留这条草稿');
    assert.equal(container.querySelector<HTMLButtonElement>('.reasoning-trigger')!.dataset.modelId, modelBefore);
    assert.deepEqual(preferences.ses_a, preferencesBefore);
    assert.equal(container.querySelector('.thread-inner')?.textContent, transcriptBefore);
    assert.equal(seen.some(request => request.method === 'PUT' && request.path.includes('/preferences')), false);
    assert.equal(seen.some(request => request.method === 'POST' && request.path.endsWith('/runs?wait=0')), false);
  });

  await test('durable drafts survive remount and clear only after the server accepts the run', async () => {
    await reset(); localStorage.setItem('cloud-harness.web-session', 'ses_a'); await mount();
    await type('.composer textarea', 'persist this draft');
    await act(async () => { root!.unmount(); root = undefined; });
    await mount();
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, 'persist this draft');
    await act(async () => { container.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.click(); });
    await act(async () => { await new Promise(resolve => setTimeout(resolve, 80)); });
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '');
  });

  await test('new chat inherits the selected session workspace instead of a stale label', async () => {
    await reset(); workspaceFixture = true; await mount();
    await act(async () => container.querySelector<HTMLButtonElement>('[data-session-id="ses_a"]')!.click());
    await clickText('新对话');
    assert.ok(container.querySelector('button[aria-label="工作区：/work/alpha"]'), container.querySelector('.workspace-chip')?.outerHTML || container.textContent || '');
    await act(async () => container.querySelector<HTMLButtonElement>('[data-session-id="ses_b"]')!.click());
    await clickText('新对话');
    assert.ok(container.querySelector('button[aria-label="工作区：/work/beta"]'), container.querySelector('.workspace-chip')?.outerHTML || container.textContent || '');
    await type('.composer textarea', 'use this workspace');
    await act(async () => container.querySelector<HTMLButtonElement>('button[aria-label="发送"]')!.click());
    await act(async () => new Promise(resolve => setTimeout(resolve, 80)));
    assert.equal(seen.find(request => request.path === '/v1/sessions' && request.method === 'POST')?.body?.workspace, '/work/beta');
  });

  await test('session rows support local rename, pin, and unread metadata', async () => {
    await reset(); await mount();
    const row = container.querySelector<HTMLElement>('[data-context-session-id="ses_a"]')!;
    assert.ok(row);
    async function choose(action: string) {
      await act(async () => container.querySelector<HTMLButtonElement>('[data-context-session-id="ses_a"] .session-more')!.click());
      const item = [...document.querySelectorAll<HTMLButtonElement>('.session-menu button')].find(button => button.textContent === action);
      assert.ok(item);
      await act(async () => item.click());
      assert.equal(document.querySelector('.session-menu'), null);
    }
    await choose('重命名');
    await type('.session-rename input', 'Renamed session');
    await act(async () => row.querySelector<HTMLButtonElement>('button[aria-label="保存对话名称"]')!.click());
    assert.match(row.textContent || '', /Renamed session/);
    const meta = JSON.parse(localStorage.getItem('cloud-harness.web-session-meta') || '{}');
    assert.equal(meta.ses_a.title, 'Renamed session');
    await choose('置顶');
    assert.equal(JSON.parse(localStorage.getItem('cloud-harness.web-session-meta') || '{}').ses_a.pinned, true);
    await choose('取消置顶');
    assert.equal(JSON.parse(localStorage.getItem('cloud-harness.web-session-meta') || '{}').ses_a.pinned, false);
  });
} finally {
  if (root) await act(async () => { root!.unmount(); });
  dom.window.close();
}
