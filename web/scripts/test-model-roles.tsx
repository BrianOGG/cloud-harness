import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';
import type { Root } from 'react-dom/client';
import type { ModelOption, ModelRoleConfig, ModelRoles } from '../src/api';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'https://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'Event', 'MouseEvent', 'KeyboardEvent']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (value: string) => value.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLElement.prototype.scrollIntoView = function () {};

const { createRoot } = await import('react-dom/client');
const { ModelRoleSettings } = await import('../src/ModelRoleSettings');
const { ToastProvider } = await import('../src/components/ui/toast');
const { api } = await import('../src/api');

const container = document.getElementById('root')!;
const initialModels: ModelOption[] = [
  { id: 'default', name: 'Default', model: 'base', provider: 'fixture' },
  { id: 'fast', name: 'Fast', model: 'fast', provider: 'fixture' },
  { id: 'planner', name: 'Planner', model: 'planner', provider: 'fixture' },
];
const emptyRole = (): ModelRoleConfig => ({ model_id: '', fallback_model_id: '' });
const blankRoles = (version = 1): ModelRoles => ({ version, executor: emptyRole(), fast: emptyRole(), planner: emptyRole() });

let root: Root | undefined;
let roles: ModelRoles;
let models: ModelOption[];
let conflictRoles: ModelRoles;
let seen: { path: string; method: string; body?: Record<string, unknown> }[];
let loadFailure: boolean;
let saveFailure: 0 | 400 | 409 | 500;
let holdLoad: Promise<void> | undefined;
let holdSave: Promise<void> | undefined;
let releaseLoad: (() => void) | undefined;
let releaseSave: (() => void) | undefined;

globalThis.fetch = async (input, init) => {
  const path = String(input);
  const method = init?.method || 'GET';
  const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
  seen.push({ path, method, body });
  if (path === '/v1/models') {
    await holdLoad;
    if (loadFailure) return Response.json({ error: '模型列表暂不可用' }, { status: 503 });
    return Response.json(models);
  }
  if (path === '/v1/settings/model-roles') {
    if (method === 'GET') {
      await holdLoad;
      if (loadFailure) return Response.json({ error: '角色路由暂不可用' }, { status: 503 });
      return Response.json(roles);
    }
    if (method === 'PUT') {
      await holdSave;
      if (saveFailure === 400) return Response.json({ error: '非法模型 ID: missing' }, { status: 400 });
      if (saveFailure === 409) {
        roles = conflictRoles;
        return Response.json({ error: 'version conflict' }, { status: 409 });
      }
      if (saveFailure === 500) return Response.json({ error: '保存服务暂不可用' }, { status: 500 });
      roles = { ...(body as unknown as ModelRoles), version: roles.version + 1 };
      return Response.json(roles);
    }
  }
  throw new Error('Unexpected request: ' + method + ' ' + path);
};

async function reset() {
  if (root) await act(async () => { root!.unmount(); root = undefined; });
  localStorage.clear();
  window.history.replaceState(null, '', '/ui/');
  roles = blankRoles();
  conflictRoles = blankRoles(2);
  models = [...initialModels];
  seen = [];
  loadFailure = false;
  saveFailure = 0;
  holdLoad = undefined;
  holdSave = undefined;
  releaseLoad = undefined;
  releaseSave = undefined;
}

async function mount() {
  root = createRoot(container);
  await act(async () => { root!.render(<StrictMode><ToastProvider><ModelRoleSettings /></ToastProvider></StrictMode>); });
}

async function choose(id: string, value: string) {
  const trigger = container.querySelector<HTMLButtonElement>('#' + id);
  assert.ok(trigger && !trigger.disabled, 'Missing enabled select: ' + id);
  await act(async () => { trigger.click(); });
  const option = [...document.querySelectorAll<HTMLButtonElement>('.select-popover [data-select-option]')].find((item) => item.dataset.value === value);
  assert.ok(option, 'Missing option: ' + value);
  await act(async () => { option.click(); });
}

async function click(text: string) {
  const button = [...container.querySelectorAll<HTMLButtonElement>('button')].find((item) => item.textContent === text);
  assert.ok(button && !button.disabled, 'Missing enabled button: ' + text);
  await act(async () => { button.click(); });
}

const trigger = (id: string) => container.querySelector<HTMLButtonElement>('#' + id)!;
const alert = () => container.querySelector<HTMLElement>('[role="alert"]');
const toast = () => container.querySelector<HTMLElement>('[data-slot="toast"]');

try {
  await test('model role API uses the versioned settings contract for GET and PUT', async () => {
    await reset();
    assert.deepEqual(await api.getModelRoles(), roles);
    const payload: ModelRoles = {
      version: 1,
      executor: { model_id: 'default', fallback_model_id: 'fast' },
      fast: { model_id: 'fast', fallback_model_id: '' },
      planner: { model_id: 'planner', fallback_model_id: 'default' },
    };
    const saved = await api.saveModelRoles(payload);
    assert.deepEqual(saved, { ...payload, version: 2 });
    assert.deepEqual(seen, [
      { path: '/v1/settings/model-roles', method: 'GET', body: undefined },
      { path: '/v1/settings/model-roles', method: 'PUT', body: payload as unknown as Record<string, unknown> },
    ]);
  });

  await test('renders executor, fast and planner with primary and fallback choices from models', async () => {
    await reset();
    roles = {
      version: 3,
      executor: { model_id: 'default', fallback_model_id: 'fast' },
      fast: { model_id: 'fast', fallback_model_id: '' },
      planner: { model_id: 'planner', fallback_model_id: 'default' },
    };
    await mount();
    assert.deepEqual([...container.querySelectorAll('[role="group"]')].map((group) => group.getAttribute('aria-label')), ['执行器（executor）', '快速任务（fast）', '规划器（planner）']);
    assert.equal(container.querySelectorAll('.model-role-settings .select-trigger').length, 6);
    assert.equal(trigger('model-role-executor-model').dataset.value, 'default');
    assert.equal(trigger('model-role-executor-fallback').dataset.value, 'fast');
    assert.equal(trigger('model-role-fast-model').dataset.value, 'fast');
    assert.equal(trigger('model-role-fast-fallback').dataset.value, '');
    assert.equal(trigger('model-role-planner-model').dataset.value, 'planner');
    assert.equal(trigger('model-role-planner-fallback').dataset.value, 'default');
    await act(async () => { trigger('model-role-executor-model').click(); });
    assert.deepEqual([...document.querySelectorAll<HTMLButtonElement>('.select-popover [data-select-option]')].map((option) => option.dataset.value), ['', 'default', 'fast', 'planner']);
    assert.equal(seen.some((request) => request.method === 'PUT'), false);
  });

  await test('fallback choices exclude the primary and clear stale cross-provider values', async () => {
    await reset();
    models = [...initialModels,
      { id: 'custom:a', name: 'Service A', model: 'a', provider: 'fixture', provider_id: 'a' },
      { id: 'custom:a/backup', name: 'Service A Backup', model: 'a-backup', provider: 'fixture', provider_id: 'a' },
      { id: 'custom:b', name: 'Service B', model: 'b', provider: 'fixture', provider_id: 'b' },
      { id: 'other', name: 'Other', model: 'other', provider: 'other' },
    ];
    roles.executor = { model_id: 'custom:a', fallback_model_id: 'other' };
    await mount();
    assert.equal(trigger('model-role-executor-fallback').dataset.value, '');
    await act(async () => { trigger('model-role-executor-fallback').click(); });
    const options = [...document.querySelectorAll<HTMLButtonElement>('.select-popover [data-select-option]')];
    assert.deepEqual(options.map((option) => option.dataset.value), ['', 'custom:a/backup']);
    assert.equal(options.find((option) => option.dataset.value === 'custom:b'), undefined, 'same protocol is not the same custom provider');
    await act(async () => { options.find((option) => option.dataset.value === 'custom:a/backup')!.click(); });
    await click('保存角色路由');
    const executor = seen.find((request) => request.method === 'PUT')?.body?.executor as ModelRoleConfig;
    assert.deepEqual(executor, { model_id: 'custom:a', fallback_model_id: 'custom:a/backup' });
    await choose('model-role-executor-model', 'custom:b');
    assert.equal(trigger('model-role-executor-fallback').dataset.value, '');
    assert.ok(trigger('model-role-executor-fallback').disabled);
  });

  await test('long model menus search by provider and select on Return', async () => {
    await reset();
    models = Array.from({ length: 14 }, (_, index) => ({ id: `id${index}`, name: `Service · Variant ${index}`, model: `model-${index}`, provider: 'fixture', provider_name: 'Service' }));
    await mount();
    await act(async () => trigger('model-role-planner-model').click());
    const input = document.querySelector<HTMLInputElement>('.role-model-list input')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')!.set!.call(input, 'service · variant 13');
      input.dispatchEvent(new window.Event('input', { bubbles: true }));
    });
    assert.equal(document.querySelector('.role-model-list [role=option]')!.textContent, 'Variant 13');
    await act(async () => { input.dispatchEvent(new window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true })); });
    assert.equal(trigger('model-role-planner-model').dataset.value, 'id13');
    assert.equal(trigger('model-role-planner-model').textContent, 'Variant 13');
  });

  await test('a removed primary must be replaced or cleared before saving', async () => {
    await reset();
    roles.fast = { model_id: 'removed', fallback_model_id: 'fast' };
    await mount();
    const save = container.querySelector<HTMLButtonElement>('.model-role-settings button[type=submit]')!;
    assert.ok(save.disabled);
    assert.equal(trigger('model-role-fast-fallback').dataset.value, '');
    await choose('model-role-fast-model', '');
    assert.equal(save.disabled, false);
    await click('保存角色路由');
    assert.deepEqual(seen.find(request => request.method === 'PUT')?.body, blankRoles());
  });

  await test('changing primary keeps compatible fallbacks but never accepts itself', async () => {
    await reset();
    await mount();
    const backup = trigger('model-role-executor-fallback');
    assert.ok(backup.disabled);
    await choose('model-role-executor-model', 'default');
    await choose('model-role-executor-fallback', 'fast');
    await choose('model-role-executor-model', 'planner');
    assert.equal(backup.dataset.value, 'fast');
    await choose('model-role-executor-model', 'fast');
    assert.equal(backup.dataset.value, '');
    await choose('model-role-executor-model', '');
    assert.ok(backup.disabled);
  });

  await test('unconfigured roles stay editable, can be cleared, and save empty strings', async () => {
    await reset();
    await mount();
    assert.match(container.querySelector('.model-role-settings [role="status"]')!.textContent!, /尚未配置角色路由/);
    for (const role of ['executor', 'fast', 'planner']) {
      assert.equal(trigger(`model-role-${role}-model`).dataset.value, '');
      assert.equal(trigger(`model-role-${role}-fallback`).dataset.value, '');
      assert.match(trigger(`model-role-${role}-model`).textContent!, /未配置/);
    }
    await choose('model-role-executor-model', 'default');
    await choose('model-role-executor-model', '');
    assert.equal(trigger('model-role-executor-model').dataset.value, '');
    await click('保存角色路由');
    assert.deepEqual(seen.find((request) => request.method === 'PUT')?.body, blankRoles());
    assert.equal(toast()?.textContent, '角色路由已保存');
    assert.equal(toast()?.dataset.open, 'true');
  });

  await test('save locks the form, shows a toast, and never changes session model preferences', async () => {
    await reset();
    localStorage.setItem('cloud-harness.web-session', 'session-a');
    localStorage.setItem('cloud-harness.web-draft-preferences', JSON.stringify({ model_id: 'fast', approval_mode: 'safe' }));
    holdSave = new Promise<void>((resolve) => { releaseSave = resolve; });
    await mount();
    await choose('model-role-executor-model', 'default');
    await choose('model-role-executor-fallback', 'fast');
    const storedSession = localStorage.getItem('cloud-harness.web-session');
    const storedPreferences = localStorage.getItem('cloud-harness.web-draft-preferences');
    await click('保存角色路由');
    const saveButton = [...container.querySelectorAll<HTMLButtonElement>('button')].find((button) => button.textContent === '保存中…')!;
    assert.ok(saveButton.disabled);
    assert.equal(container.querySelector('.model-role-settings .spinner') !== null, true);
    for (const select of container.querySelectorAll<HTMLButtonElement>('.model-role-settings .select-trigger')) assert.equal(select.disabled, true);
    await act(async () => { releaseSave!(); await holdSave; });
    assert.equal(toast()?.textContent, '角色路由已保存');
    assert.equal(localStorage.getItem('cloud-harness.web-session'), storedSession);
    assert.equal(localStorage.getItem('cloud-harness.web-draft-preferences'), storedPreferences);
    assert.equal(seen.some((request) => request.path.includes('/preferences')), false);
    assert.deepEqual(seen.find((request) => request.method === 'PUT')?.body, {
      version: 1,
      executor: { model_id: 'default', fallback_model_id: 'fast' },
      fast: { model_id: '', fallback_model_id: '' },
      planner: { model_id: '', fallback_model_id: '' },
    });
  });

  await test('invalid model IDs show the backend error, preserve the draft, and allow reload', async () => {
    await reset();
    saveFailure = 400;
    await mount();
    await choose('model-role-planner-model', 'fast');
    await click('保存角色路由');
    assert.match(alert()!.textContent!, /模型 ID 无效/);
    assert.match(alert()!.textContent!, /非法模型 ID: missing/);
    assert.equal(trigger('model-role-planner-model').dataset.value, 'fast');
    assert.equal(toast()?.dataset.open, undefined);
    assert.equal([...container.querySelectorAll<HTMLButtonElement>('button')].find((button) => button.textContent === '保存角色路由')!.disabled, false);
    await click('重新加载配置');
    assert.equal(alert(), null);
    assert.equal(trigger('model-role-planner-model').dataset.value, '');
  });

  await test('a 409 refreshes the version without discarding edits and allows a versioned retry', async () => {
    await reset();
    conflictRoles = { ...blankRoles(2), planner: { model_id: 'planner', fallback_model_id: '' } };
    saveFailure = 409;
    await mount();
    await choose('model-role-executor-model', 'default');
    await click('保存角色路由');
    assert.match(alert()!.textContent!, /其他页面更新/);
    assert.match(alert()!.textContent!, /v2/);
    assert.equal(trigger('model-role-executor-model').dataset.value, 'default', 'keep the conflicting draft editable');
    assert.equal(trigger('model-role-planner-model').dataset.value, '', 'do not silently overwrite the draft with latest roles');
    saveFailure = 0;
    await click('保存角色路由');
    const puts = seen.filter((request) => request.method === 'PUT');
    assert.deepEqual(puts.map((request) => request.body?.version), [1, 2]);
    assert.equal(puts[1].body?.executor && (puts[1].body.executor as ModelRoleConfig).model_id, 'default');
    assert.equal(alert(), null);
    assert.equal(toast()?.textContent, '角色路由已保存');
  });

  await test('loading uses layout-matched skeletons until both requests settle', async () => {
    await reset();
    holdLoad = new Promise<void>((resolve) => { releaseLoad = resolve; });
    await mount();
    assert.match(container.querySelector('.model-role-settings [role="status"]')!.textContent!, /正在加载角色路由与模型列表/);
    assert.equal(container.querySelectorAll('.model-role-settings [data-slot="skeleton"]').length, 9);
    assert.equal(container.querySelector('form[aria-label="模型角色路由配置"]'), null);
    await act(async () => { releaseLoad!(); await holdLoad; });
    assert.ok(container.querySelector('form[aria-label="模型角色路由配置"]'));
    assert.equal(container.querySelector('.model-role-settings [data-slot="skeleton"]'), null);
  });

  await test('no models shows a centered empty state with a working refresh action', async () => {
    await reset();
    models = [];
    await mount();
    assert.match(container.querySelector('.model-role-settings .page-empty')!.textContent!, /还没有可分配的模型/);
    assert.equal(container.querySelector('form[aria-label="模型角色路由配置"]'), null);
    models = [...initialModels];
    await click('刷新模型列表');
    assert.ok(container.querySelector('form[aria-label="模型角色路由配置"]'));
    assert.equal(container.querySelector('.model-role-settings .page-empty'), null);
  });

  await test('load errors show a readable Chinese reason and retry', async () => {
    await reset();
    loadFailure = true;
    await mount();
    assert.match(alert()!.textContent!, /角色路由加载失败/);
    assert.match(alert()!.textContent!, /暂不可用/);
    assert.equal(container.querySelector('form[aria-label="模型角色路由配置"]'), null);
    loadFailure = false;
    await click('重试');
    assert.equal(alert(), null);
    assert.ok(container.querySelector('form[aria-label="模型角色路由配置"]'));
  });
} finally {
  releaseLoad?.();
  releaseSave?.();
  if (root) await act(async () => { root!.unmount(); });
  dom.window.close();
}
