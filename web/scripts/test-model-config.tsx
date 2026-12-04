import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';
import type { Root } from 'react-dom/client';
import type { CustomProvider, ModelDetection, ModelOption, SessionPreferences } from '../src/api';
import type { MCPForm } from '../src/mcpApi';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'https://fixture.invalid/ui/' });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'Event', 'MouseEvent', 'FocusEvent']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (s: string) => s.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLElement.prototype.scrollIntoView = function () {};
const { createRoot } = await import('react-dom/client');
const { default: App } = await import('../src/App');
const { Settings } = await import('../src/Settings');
const { MCPSettings } = await import('../src/MCPSettings');
const { MCPConnectorForm } = await import('../src/MCPConnectorForm');
const { api } = await import('../src/api');
api.streamEvents = async (_id, _after, _cb, signal) => { if (!signal.aborted) await new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve(), { once: true })); };
const container = document.getElementById('root')!;
const fetchedAt = '2026-11-27T10:00:00Z';
const detection: ModelDetection = { protocol: 'anthropic', models: [{ id: 'sonnet', display_name: 'Sonnet', thinking: 'supported' }, { id: 'haiku', thinking: 'unsupported' }], fetched_at: fetchedAt };
let root: Root | undefined;
let providers: CustomProvider[] = [];
let prefs: SessionPreferences;
let failDetection = false;
let seen: { path: string; method: string; body?: Record<string, unknown> }[] = [];
let thinking: 'supported' | 'unsupported' | 'unknown' = 'unknown';
let deferred: ((value: Response) => void) | undefined;
let holdDetection = false;
let customProviderID = 'provider';
let detectionOverride: ModelDetection | undefined;
let modelOverrides: Partial<ModelOption> = {};

globalThis.fetch = async (input, init) => {
  const path = String(input), method = init?.method || 'GET';
  const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
  seen.push({ path, method, body });
  let result: unknown;
  if (path === '/v1/providers/detect') {
    if (holdDetection) return await new Promise<Response>((resolve) => { deferred = resolve; });
    if (failDetection) return new Response(JSON.stringify({ error: '模型列表获取失败' }), { status: 502 });
    result = detectionOverride || (body?.protocol ? { ...detection, protocol: body.protocol } : detection);
  } else if (path === '/v1/providers/enrich') {
    const models = Array.isArray(body?.models) ? body.models as { id: string }[] : [];
    result = {
      models: models.map((m) => m.id === 'step-5'
        ? { id: 'step-5', display_name: 'Step 5', context_window: 1000000, max_output_tokens: 65536, input_modalities: ['text', 'image', 'video'], thinking: 'supported', reasoning_type: 'effort', reasoning_values: ['low', 'medium', 'high', 'xhigh', 'max'], spec_source: 'models.dev' }
        : m),
    };
  } else if (path === '/v1/providers') {
    if (method === 'PUT') {
      const value = body!;
      const provider: CustomProvider = { id: String(value.id), name: String(value.name), base_url: String(value.base_url), model: String(value.model), has_api_key: true, protocol: value.protocol as CustomProvider['protocol'], protocol_source: value.protocol_source as CustomProvider['protocol_source'], models: value.models as string[], catalog: value.catalog as CustomProvider['catalog'], catalog_fetched_at: value.catalog_fetched_at as string };
      providers = [...providers.filter((p) => p.id !== provider.id), provider]; result = provider;
    } else result = providers;
  } else if (path.endsWith('/refresh-models')) {
    if (failDetection) return new Response(JSON.stringify({ error: '模型列表获取失败' }), { status: 502 });
    result = { ...providers[0], catalog: detection.models, catalog_fetched_at: fetchedAt };
  }
  else if (path === '/v1/mcp/servers') result = [];
  else if (path === '/v1/mcp/management') result = { can_edit: true, can_edit_operator: false };
  else if (path === '/v1/settings/model-roles') result = { version: 1, planner: { model_id: '', fallback_model_id: '' }, executor: { model_id: '', fallback_model_id: '' }, fast: { model_id: '', fallback_model_id: '' } };
  else if (path === '/healthz') result = { status: 'ok', provider: 'fixture' };
  else if (path === '/v1/models') result = [{ id: 'default', name: 'Agnes', model: 'agnes-3.0-flash', provider: 'openai', thinking, ...modelOverrides }, { id: 'custom:' + customProviderID + '/sonnet', legacy_id: 'custom:' + customProviderID, name: '服务 · sonnet', model: 'sonnet', provider: 'anthropic', provider_id: customProviderID, provider_name: '服务', thinking: 'supported' }];
  else if (path === '/v1/sessions') result = [{ id: 'session', created_at: fetchedAt, updated_at: fetchedAt, run_count: 0 }];
  else if (path.endsWith('/preferences')) { if (method === 'PUT') prefs = body as unknown as SessionPreferences; result = prefs; }
  else if (path.includes('/messages')) result = { messages: [], next_cursor: '' };
  else if (path.endsWith('/runs')) result = [];
  else throw new Error('Unexpected request: ' + path);
  return new Response(JSON.stringify(result), { headers: { 'Content-Type': 'application/json' } });
};

async function reset() {
  if (root) await act(async () => { root!.unmount(); root = undefined; });
  localStorage.clear(); window.history.replaceState(null, '', '/ui/');
  providers = []; prefs = { approval_mode: 'ask', model_id: 'default', reasoning_effort: 'default' };
  seen = []; failDetection = false; thinking = 'unknown'; holdDetection = false; deferred = undefined; customProviderID = 'provider'; detectionOverride = undefined; modelOverrides = {};
}
async function mount(element: React.ReactNode) { root = createRoot(container); await act(async () => { root!.render(<StrictMode>{element}</StrictMode>); }); }
async function click(text: string) {
  const button = [...container.querySelectorAll<HTMLButtonElement>('button')].find((b) => b.textContent === text);
  assert.ok(button, 'Missing button: ' + text); assert.equal(button.disabled, false);
  await act(async () => { button.click(); });
}
async function type(selector: string, value: string) {
  const input = container.querySelector<HTMLInputElement>(selector)!; assert.ok(input);
  await act(async () => {
    Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')!.set!.call(input, value);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
}
async function choose(selector: string, value: string) {
  const trigger = container.querySelector<HTMLButtonElement>(selector)!; assert.ok(trigger && !trigger.disabled);
  await act(async () => { trigger.click(); });
  const option = [...document.querySelectorAll<HTMLButtonElement>('.select-popover [role="option"]')].find((item) => item.dataset.value === value);
  assert.ok(option, 'Missing option: ' + value);
  await act(async () => { option.click(); });
}
async function selectModel(id: string) {
  await openModelList();
  const option = [...document.querySelectorAll<HTMLButtonElement>('.reasoning-popover [role="option"]')].find((item) => item.dataset.modelId === id)!;
  assert.ok(option);
  await act(async () => { option.click(); });
}
const slider = () => document.querySelector<HTMLElement>('.reasoning-popover [role="slider"][aria-label="思考强度"]')!;
const effortTrigger = () => container.querySelector<HTMLButtonElement>('.reasoning-trigger')!;
async function openEffort() {
  if (effortTrigger().getAttribute('aria-expanded') !== 'true') await act(async () => { effortTrigger().click(); });
}
async function slide(key: string) {
  await act(async () => { slider().dispatchEvent(new dom.window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true })); });
}
async function openModelList() {
  await openEffort();
  if (!document.querySelector('.reasoning-model-view')) await act(async () => { document.querySelector<HTMLButtonElement>('.reasoning-model-link')!.click(); });
}
async function toggleModel(id: string) {
  const input = container.querySelector<HTMLInputElement>('[aria-label="启用 ' + id + '"]')!;
  assert.ok(input); assert.equal(input.disabled, false);
  await act(async () => { input.click(); });
}
async function setDefault(id: string) {
  const input = container.querySelector<HTMLInputElement>('[aria-label="默认模型 ' + id + '"]')!;
  assert.ok(input); assert.equal(input.disabled, false);
  await act(async () => { input.click(); });
}
async function blur(selector: string) {
  await act(async () => { container.querySelector(selector)!.dispatchEvent(new dom.window.FocusEvent('focusout', { bubbles: true })); });
}
async function submit() { await act(async () => { container.querySelector('.provider-form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); }); }
async function add() {
  await mount(<Settings onModelsChanged={async () => {}} onBack={() => {}} />); await click('添加模型服务');
  await type('#provider-name', '我的服务'); await type('#provider-url', 'https://example.invalid/v1'); await type('#provider-key', 'form-only-fixture-key');
}

try {
  await test('blur detects protocol, fills searchable models, and enables multiple models', async () => {
    await reset(); await add(); await blur('#provider-key');
    assert.equal(container.querySelector<HTMLButtonElement>('#provider-protocol')!.dataset.value, 'anthropic');
    assert.ok(container.textContent?.includes('已识别：Anthropic'));
    assert.equal(container.querySelector('datalist'), null);
    assert.equal(container.querySelector<HTMLInputElement>('[aria-label="默认模型 sonnet"]')!.checked, true);
    assert.deepEqual([...container.querySelectorAll('.provider-model-row')].map((item) => item.getAttribute('data-model-id')), ['sonnet', 'haiku']);
    assert.ok(container.querySelector('[data-model-id="sonnet"]')?.textContent?.includes('Sonnet'));
    await toggleModel('haiku');
    await submit();
    assert.equal(providers[0].protocol, 'anthropic'); assert.equal(providers[0].protocol_source, 'auto'); assert.deepEqual(providers[0].models, ['sonnet', 'haiku']);
    assert.ok(container.querySelector('.provider-heading .chip')?.textContent?.includes('Anthropic · 2 个模型'));
    assert.equal(container.innerHTML.includes('form-only-fixture-key'), false);
    assert.equal(seen.some((r) => r.path.includes('/preferences')), false);
  });
  await test('dual-protocol detection prefers OpenAI and mentions the alternative in the title', async () => {
    await reset(); detectionOverride = { protocol: 'openai', models: [{ id: 'agnes-3.0-flash' }], fetched_at: fetchedAt, alternatives: ['anthropic'] };
    await add();
    await type('#provider-url', 'https://example.invalid/v1');
    await type('#provider-key', 'secret-key');
    await blur('#provider-key');
    const select = container.querySelector<HTMLButtonElement>('#provider-protocol')!;
    assert.equal(select.dataset.value, 'openai');
    assert.equal(select.title, '该服务也兼容 Anthropic；可手动更改');
  });

  await test('manual protocol override only fetches that protocol and survives save', async () => {
    await reset(); await add(); await click('识别');
    await choose('#provider-protocol', 'gemini'); await click('识别');
    assert.equal(seen.filter((r) => r.path === '/v1/providers/detect').at(-1)?.body?.protocol, 'gemini');
    assert.equal(container.querySelector<HTMLButtonElement>('#provider-protocol')!.dataset.value, 'gemini');
    await submit(); assert.equal(providers[0].protocol_source, 'manual'); assert.equal(providers[0].protocol, 'gemini');
  });
  await test('failed catalog fetch still allows a manual model and save', async () => {
    await reset(); await add(); failDetection = true; await click('识别');
    assert.ok(container.textContent?.includes('可手填模型名并保存'));
    await type('#provider-model-search', 'manual-model'); await click('添加并勾选'); await submit();
    assert.equal(providers[0].model, 'manual-model'); assert.deepEqual(providers[0].models, ['manual-model']);
  });
  await test('editing reuses saved credentials and failed refresh keeps cached models', async () => {
    await reset(); providers = [{ id: 'saved', name: 'Saved', base_url: 'https://example.invalid/v1', model: 'sonnet', has_api_key: true, protocol: 'anthropic', protocol_source: 'manual', models: ['sonnet'], catalog: detection.models }];
    await mount(<Settings onModelsChanged={async () => {}} onBack={() => {}} />); await click('编辑'); await click('识别');
    const body = seen.find((r) => r.path === '/v1/providers/detect')?.body;
    assert.equal(body?.provider_id, 'saved'); assert.equal(body?.api_key, undefined); assert.equal(body?.protocol, 'anthropic');
    await submit(); assert.equal(seen.find((r) => r.method === 'PUT')?.body?.api_key, undefined);
    await click('刷新模型列表'); assert.ok(container.textContent?.includes('已刷新模型列表'));
    failDetection = true; await click('刷新模型列表'); assert.ok(container.querySelector('.provider-card [role="alert"]'));
    await click('编辑'); assert.equal(container.querySelectorAll('.provider-model-row').length, 2);
  });
  await test('re-selecting the current protocol does not block late automatic discovery', async () => {
    await reset(); await add(); holdDetection = true; await blur('#provider-key');
    assert.ok(deferred); await choose('#provider-protocol', 'openai');
    await act(async () => { deferred!(new Response(JSON.stringify(detection))); });
    assert.equal(container.querySelector<HTMLButtonElement>('#provider-protocol')!.dataset.value, 'anthropic');
    assert.equal(container.querySelectorAll('.provider-model-row').length, 2);
  });
  await test('an edited provider draft survives switching sections and stays locked during save', async () => {
    await reset();
    providers = [{ id: 'saved', name: 'Saved', base_url: 'https://example.invalid/v1', model: 'chat', has_api_key: true }];
    await mount(<Settings onModelsChanged={async () => {}} onBack={() => {}} />);
    await click('编辑');
    await type('#provider-name', 'Draft');
    await click('服务连接');
    await click('模型服务');
    assert.equal(container.querySelector<HTMLInputElement>('#provider-name')!.value, 'Draft');

    const baseFetch = globalThis.fetch;
    let releaseSave!: () => void;
    const gate = new Promise<void>(resolve => { releaseSave = resolve; });
    globalThis.fetch = async (input, init) => {
      if (input === '/v1/providers' && init?.method === 'PUT') await gate;
      return baseFetch(input, init);
    };
    try {
      await submit();
      assert.ok(container.querySelector('#provider-name')!.matches(':disabled'));
      for (const label of ['添加模型服务', '编辑', '删除']) {
        assert.equal([...container.querySelectorAll('button')].find(b => b.textContent === label)?.disabled, true);
      }
      await click('服务连接');
      await act(async () => releaseSave());
      await click('模型服务');
      assert.equal(container.querySelector('#provider-name'), null);
      assert.equal(container.querySelector('.provider-heading strong')!.textContent, 'Draft');
    } finally { releaseSave(); globalThis.fetch = baseFetch; }
  });
  await test('key requirements follow the saved origin and the presence of a stored key', async () => {
    for (const keyed of [true, false]) {
      await reset();
      providers = [{ id: 'local', name: 'Local', base_url: 'https://example.invalid', model: 'chat', has_api_key: keyed }];
      await mount(<Settings onModelsChanged={async () => {}} onBack={() => {}} />);
      await click('编辑');
      const key = container.querySelector<HTMLInputElement>('#provider-key')!;
      await type('#provider-url', 'https://EXAMPLE.invalid:443/models');
      assert.equal(key.required, false);
      await type('#provider-url', 'https://example.invalid:8443/models');
      assert.equal(key.required, keyed);
      assert.equal(container.querySelector<HTMLButtonElement>('[title="识别协议并读取模型目录"]')!.disabled, keyed);
    }
  });
  await test('single list filters names and IDs, adds manual IDs, and protects the selected default', async () => {
    await reset(); await add(); await click('识别');
    const defaultCheckbox = () => container.querySelector<HTMLInputElement>('[aria-label="启用 sonnet"]')!;
    assert.equal(defaultCheckbox().checked, true); assert.equal(defaultCheckbox().disabled, true);
    assert.equal(container.querySelector<HTMLInputElement>('[aria-label="默认模型 haiku"]')!.disabled, true);
    await type('#provider-model-search', 'HAI');
    assert.deepEqual([...container.querySelectorAll('.provider-model-row')].map((row) => row.getAttribute('data-model-id')), ['haiku']);
    await toggleModel('haiku'); await setDefault('haiku');
    await type('#provider-model-search', ''); await toggleModel('sonnet');
    assert.equal(defaultCheckbox().checked, false);
    await type('#provider-model-search', 'private-new-id'); await click('添加并勾选');
    assert.equal(container.querySelector<HTMLInputElement>('[aria-label="启用 private-new-id"]')!.checked, true);
    await setDefault('private-new-id'); await toggleModel('haiku');
    const manual = container.querySelector<HTMLInputElement>('[aria-label="启用 private-new-id"]')!;
    assert.equal(manual.disabled, true); await act(async () => { manual.click(); }); assert.equal(manual.checked, true);
    await submit();
    assert.equal(providers[0].model, 'private-new-id'); assert.deepEqual(providers[0].models, ['private-new-id']);
  });
  await test('other models start collapsed and selected or default other models stay visible', async () => {
    await reset(); detectionOverride = { protocol: 'openai', fetched_at: fetchedAt, models: [
      { id: 'stepaudio-2.5-tts', category: 'other' },
      { id: 'step-5-preview', display_name: 'Step 5 Preview', category: 'chat' },
      { id: 'stepaudio-2.5-asr', category: 'other' }, { id: 'stepaudio-2.5-chat', category: 'other' },
      { id: 'step-router-v1' }, { id: 'stepaudio-2.5-realtime' },
    ] };
    await add(); await click('识别');
    assert.equal(container.querySelector<HTMLInputElement>('[aria-label="默认模型 step-5-preview"]')!.checked, true);
    const details = container.querySelector<HTMLDetailsElement>('.provider-other-models')!;
    assert.equal(details.open, false); assert.equal(details.querySelectorAll('.provider-model-row').length, 5);
    assert.equal(container.querySelector('[data-model-id="step-5-preview"]')!.closest('details'), null);
    await act(async () => { details.open = true; }); await toggleModel('stepaudio-2.5-tts');
    const tts = container.querySelector('[data-model-id="stepaudio-2.5-tts"]')!;
    assert.equal(tts.closest('details'), null); await setDefault('stepaudio-2.5-tts');
    await act(async () => { container.querySelector<HTMLDetailsElement>('details')!.open = false; });
    assert.equal(container.querySelector('[data-model-id="stepaudio-2.5-tts"]')!.closest('details'), null);
    await submit(); assert.equal(providers[0].model, 'stepaudio-2.5-tts'); assert.ok(providers[0].models?.includes('stepaudio-2.5-tts'));
    await click('编辑');
    assert.equal(container.querySelector('[data-model-id="stepaudio-2.5-tts"]')!.closest('details'), null);
    assert.equal(container.querySelector<HTMLInputElement>('[aria-label="启用 stepaudio-2.5-tts"]')!.disabled, true);
  });
  await test('manual IDs enrich from models.dev and support inline manual spec overrides', async () => {
    await reset(); await add();
    await type('#provider-model-search', 'step-5');
    await click('添加并勾选');
    await act(async () => { await new Promise((resolve) => setTimeout(resolve, 20)); });
    const row = container.querySelector('[data-model-id="step-5"]')!;
    assert.ok(row.textContent?.includes('1M 上下文'));
    assert.ok(row.textContent?.includes('64K 输出'));
    assert.ok(row.textContent?.includes('图片'));
    assert.ok(row.textContent?.includes('视频'));
    assert.ok(row.textContent?.includes('models.dev'));
    // Open inline spec editor and customize context window + disable video
    await act(async () => { container.querySelector<HTMLButtonElement>('[aria-label="配置 step-5 规格"]')!.click(); });
    const editor = container.querySelector('.model-spec-editor')!;
    assert.ok(editor);
    const ctxInput = editor.querySelector<HTMLInputElement>('input[type="number"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')!.set!.call(ctxInput, '256000');
      ctxInput.dispatchEvent(new Event('input', { bubbles: true }));
    });
    const videoBtn = [...editor.querySelectorAll<HTMLButtonElement>('.spec-toggle')].find((b) => b.textContent === '视频')!;
    await act(async () => { videoBtn.click(); });
    assert.ok(row.textContent?.includes('256K 上下文'));
    assert.ok(row.textContent?.includes('手动配置'));
    await submit();
    assert.equal(providers[0].catalog?.find((m) => m.id === 'step-5')?.context_window, 256000);
    assert.equal(providers[0].catalog?.find((m) => m.id === 'step-5')?.spec_source, 'manual');
    assert.ok(container.querySelector('.provider-enabled-models')?.textContent?.includes('256K 上下文'));
  });
  await test('manual IDs can be saved without a successful catalog or reasoning choice', async () => {
    await reset(); await add(); await submit(); assert.equal(providers.length, 0);
    assert.ok(container.querySelector('[role="alert"]')?.textContent?.includes('默认'));
    await type('#provider-model-search', 'unlisted-router'); await click('添加并勾选');
    assert.equal(container.querySelector('[data-model-id="unlisted-router"]')!.closest('details'), null);
    await submit(); assert.equal(providers[0].model, 'unlisted-router');
  });
  await test('toggle reasoning has only off and on and displays stored effort as on', async () => {
    await reset(); modelOverrides = { reasoning_type: 'toggle', thinking: 'supported' }; prefs.reasoning_effort = 'high';
    localStorage.setItem('cloud-harness.web-session', 'session'); await mount(<App />); await openEffort();
    assert.equal(slider().getAttribute('aria-valuetext'), '开');
    assert.deepEqual([...slider().querySelectorAll('.reasoning-notch')].map((option) => option.getAttribute('data-effort')), ['off', 'default']);
    await slide('Home'); assert.equal(prefs.reasoning_effort, 'off'); assert.equal(slider().getAttribute('aria-valuetext'), '关');
    await slide('End'); assert.equal(prefs.reasoning_effort, 'default');
  });
  await test('effort reasoning exposes exact model levels including minimal, xhigh and max without inventing high', async () => {
    const cases: { values: string[]; expectedStops: string[]; expectedEnd: string }[] = [
      { values: ['low', 'high'], expectedStops: ['default', 'low', 'high'], expectedEnd: 'high' },
      { values: ['low', 'medium', 'high', 'xhigh', 'max'], expectedStops: ['default', 'low', 'medium', 'high', 'xhigh', 'max'], expectedEnd: 'max' },
      { values: ['minimal', 'max', 'none'], expectedStops: ['default', 'off', 'minimal', 'max'], expectedEnd: 'max' },
      { values: ['off', 'minimal'], expectedStops: ['default', 'off', 'minimal'], expectedEnd: 'minimal' },
    ];
    for (const tc of cases) {
      await reset(); modelOverrides = { reasoning_type: 'effort', reasoning_values: tc.values, thinking: 'supported' };
      localStorage.setItem('cloud-harness.web-session', 'session'); await mount(<App />); await openEffort();
      assert.deepEqual([...slider().querySelectorAll('.reasoning-notch')].map((option) => option.getAttribute('data-effort')), tc.expectedStops);
      await slide('End'); assert.equal(prefs.reasoning_effort, tc.expectedEnd);
    }
  });
  await test('a late discovery cannot replace a manually added default', async () => {
    await reset(); await add(); holdDetection = true; await blur('#provider-key'); assert.ok(deferred);
    await type('#provider-model-search', 'manual-first'); await click('添加并勾选');
    await act(async () => { deferred!(new Response(JSON.stringify(detection))); });
    assert.equal(container.querySelector<HTMLInputElement>('[aria-label="默认模型 manual-first"]')!.checked, true);
    assert.equal(container.querySelector('[data-model-id="sonnet"]'), null);
    await submit(); assert.equal(providers[0].model, 'manual-first');
  });
  await test('a legacy missing effort is displayed as the service default', async () => {
    await reset(); modelOverrides = { reasoning_type: 'effort', reasoning_values: ['low', 'high'], thinking: 'supported' };
    prefs.reasoning_effort = 'medium'; localStorage.setItem('cloud-harness.web-session', 'session'); await mount(<App />); await openEffort();
    assert.equal(slider().getAttribute('aria-valuetext'), '默认');
    assert.equal(seen.some((r) => r.method === 'PUT'), false);
  });
  await test('composer slider saves next-turn preferences and custom model list groups by service', async () => {
    await reset(); localStorage.setItem('cloud-harness.web-session', 'session'); await mount(<App />); await openEffort();
    assert.equal(container.querySelector('header [aria-label="思考强度"], header [aria-label="会话模型"], header .header-model'), null);
    assert.equal(container.querySelector('select[aria-label="会话模型"], input[type="range"], datalist'), null);
    assert.equal(slider().title, '下一轮生效'); assert.equal(slider().getAttribute('aria-valuetext'), '默认');
    assert.deepEqual([...slider().querySelectorAll('.reasoning-notch')].map((option) => option.getAttribute('data-effort')), ['default', 'off', 'low', 'medium', 'high']);
    assert.equal(slider().textContent?.includes('思考：'), false);
    await slide('Home'); assert.equal(seen.some((r) => r.method === 'PUT'), false);
    await slide('End');
    assert.equal(prefs.reasoning_effort, 'high'); assert.equal(seen.find((r) => r.method === 'PUT')?.body?.reasoning_effort, 'high');
    assert.equal(slider().getAttribute('aria-valuetext'), '高');
    await openModelList();
    assert.deepEqual([...document.querySelectorAll('.reasoning-popover .model-group-label')].map((group) => group.textContent), ['默认服务', '服务']);
    assert.deepEqual([...document.querySelectorAll('.reasoning-popover [role="option"]')].map((option) => option.getAttribute('data-model-id')), ['default', 'custom:provider/sonnet']);
    assert.equal(document.querySelector<HTMLButtonElement>('.reasoning-popover [role="option"][aria-selected="true"]')!.textContent?.trim(), 'Agnes');
    await act(async () => { document.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true })); });
    assert.equal(document.querySelector('[role="listbox"]'), null);
    assert.equal(document.activeElement, effortTrigger());
    await openModelList();
    await act(async () => { container.dispatchEvent(new dom.window.Event('pointerdown', { bubbles: true })); });
    assert.equal(document.querySelector('[role="listbox"]'), null);
  });
  await test('unsupported reasoning disables the entire slider while unknown models may choose', async () => {
    await reset(); thinking = 'unsupported'; localStorage.setItem('cloud-harness.web-session', 'session');
    const listModels = api.listModels;
    api.listModels = async () => (await listModels()).map((model) => model.id === 'custom:provider/sonnet' ? { ...model, thinking: 'unknown' } : model);
    try { await mount(<App />); await openEffort(); } finally { api.listModels = listModels; }
    assert.equal(slider().getAttribute('aria-disabled'), 'true'); assert.equal(slider().getAttribute('aria-valuetext'), '不支持');
    await slide('End'); assert.equal(seen.some((r) => r.method === 'PUT'), false);
    await selectModel('custom:provider/sonnet');
    assert.equal(slider().getAttribute('aria-disabled'), 'false'); assert.equal(slider().getAttribute('aria-valuetext'), '默认');
    await slide('ArrowRight'); await slide('ArrowRight');
    assert.equal(prefs.reasoning_effort, 'low'); assert.equal(slider().getAttribute('aria-valuetext'), '低');
  });
  await test('legacy custom selection remains available in the composer', async () => {
    await reset(); prefs.model_id = 'custom:provider'; localStorage.setItem('cloud-harness.web-session', 'session'); await mount(<App />);
    assert.equal(effortTrigger().dataset.modelId, 'custom:provider/sonnet');
    assert.equal(container.textContent?.includes('当前模型不可用'), false);
  });
  await test('a service named default still has its own model group', async () => {
    await reset(); customProviderID = 'default'; await mount(<App />); await openModelList();
    assert.deepEqual([...document.querySelectorAll('.reasoning-popover .model-group-label')].map((group) => group.textContent), ['默认服务', '服务']);
  });
  await test('MCP form creates and edits a remote service, keeps failed drafts and confirms deletion', async () => {
    await reset();
    const originalFetch = globalThis.fetch;
    let saved: { name: string; url: string; oauth?: { client_id: string; issuer: string; redirect_uri: string } } | undefined;
    let failSave = true;
    globalThis.fetch = async (input, init) => {
      const method = init?.method || 'GET';
      if (input === '/v1/mcp/servers' && method === 'GET') {
        return Response.json(saved ? [{ name: saved.name, transport: 'streamable_http', state: 'disconnected', readonly: false, auth: saved.oauth ? 'oauth' : 'none' }] : []);
      }
      if (input === '/v1/mcp/servers/demo' && method === 'GET') return Response.json(saved);
      if ((input === '/v1/mcp/servers' && method === 'POST') || (input === '/v1/mcp/servers/demo' && method === 'PUT')) {
        if (failSave) return Response.json({ error: '配置未保存' }, { status: 409 });
        saved = JSON.parse(String(init?.body));
        return new Response(null, { status: 204 });
      }
      if (input === '/v1/mcp/servers/demo' && method === 'DELETE') {
        saved = undefined; return new Response(null, { status: 204 });
      }
      return originalFetch(input, init);
    };
    try {
      await mount(<MCPSettings />);
      await click('添加 MCP 服务'); await choose('#mcp-connection', 'stdio');
      assert.match(container.textContent!, /由运维批准本地命令/);
      assert.equal(container.querySelector('.mcp-form input[name="command"]'), null);
      await choose('#mcp-connection', 'http');
      await type('.mcp-form [name="name"]', 'demo'); await type('.mcp-form [name="url"]', 'https://demo.invalid/mcp');
      await click('保存配置'); assert.match(container.textContent!, /配置未保存/);
      assert.equal(container.querySelector<HTMLInputElement>('.mcp-form [name="name"]')!.value, 'demo');
      failSave = false; await click('保存配置'); assert.match(container.textContent!, /已断开/);
      await click('编辑配置'); assert.ok(container.querySelector<HTMLInputElement>('.mcp-form [name="name"]')!.disabled);
      await choose('#mcp-auth', 'oauth');
      assert.equal(container.querySelector<HTMLInputElement>('.mcp-form input[readonly]')?.value, window.location.origin + '/v1/mcp/oauth/callback');
      await type('.mcp-form [name="issuer"]', 'https://id.invalid'); await type('.mcp-form [name="client_id"]', 'public');
      await click('保存配置'); assert.equal(saved?.oauth?.client_id, 'public');
      assert.equal(saved?.oauth?.redirect_uri, window.location.origin + '/v1/mcp/oauth/callback');
      await click('删除'); await click('取消'); assert.ok(saved);
      await click('删除'); await click('确认删除'); assert.equal(saved, undefined);
      assert.match(container.textContent!, /暂无 MCP 服务/);
    } finally { globalThis.fetch = originalFetch; }
  });
  await test('editing readonly preserves the registered MCP OAuth callback across form origins', async () => {
    await reset();
    const oauth = { issuer: 'https://id.invalid', client_id: 'public', redirect_uri: 'http://127.0.0.1:19420/v1/mcp/oauth/callback', scopes: ['read'] };
    const initial: MCPForm = { name: 'demo', url: 'https://demo.invalid/mcp', readonly: false, oauth };
    const saved: MCPForm[] = [];
    await mount(<MCPConnectorForm initial={initial} editing operator={false} busy={false} onSave={form => saved.push(form)} onCancel={() => {}} />);
    const callback = () => container.querySelector<HTMLInputElement>('.mcp-form input[readonly]')?.value;
    assert.equal(callback(), oauth.redirect_uri);
    await act(async () => container.querySelector<HTMLInputElement>('.mcp-form input[type="checkbox"]')!.click());
    await click('保存配置');
    assert.deepEqual(saved.at(-1), { ...initial, readonly: true });
    await choose('#mcp-auth', 'none');
    assert.equal(callback(), undefined);
    await click('保存配置');
    assert.equal(saved.at(-1)?.oauth, undefined);
    await choose('#mcp-auth', 'oauth');
    assert.equal(callback(), oauth.redirect_uri);
    await click('使用当前 Web 地址');
    const current = window.location.origin + '/v1/mcp/oauth/callback';
    assert.equal(callback(), current);
    await click('保存配置');
    assert.equal(saved.at(-1)?.oauth?.redirect_uri, current);
    await click('使用已登记的地址');
    assert.equal(callback(), oauth.redirect_uri);
  });
  await test('non-loopback HTTP can keep a registered callback but cannot select an invalid one', async () => {
    await reset();
    const originalURL = window.location.href;
    const oauth = { issuer: 'https://id.invalid', client_id: 'public', redirect_uri: 'https://old.invalid/v1/mcp/oauth/callback' };
    const saved: MCPForm[] = [];
    try {
      dom.reconfigure({ url: 'http://remote.invalid/ui/' });
      const render = (initial: MCPForm, editing: boolean) => mount(<MCPConnectorForm initial={initial} editing={editing} operator={false} busy={false} onSave={form => saved.push(form)} onCancel={() => {}} />);
      await render({ name: 'demo', url: 'https://demo.invalid/mcp', readonly: false, oauth }, true);
      assert.ok(!container.textContent?.includes('使用当前 Web 地址'));
      await type('.mcp-form [name="client_id"]', 'updated');
      await click('保存配置');
      assert.deepEqual(saved.at(-1)?.oauth, { ...oauth, client_id: 'updated', scopes: [] });
      await reset();
      await render({ name: '', readonly: false }, false);
      await act(async () => container.querySelector<HTMLButtonElement>('#mcp-auth')!.click());
      assert.equal(document.querySelector<HTMLButtonElement>('.select-option[data-value="oauth"]')?.getAttribute('aria-disabled'), 'true');
    } finally { dom.reconfigure({ url: originalURL }); }
  });
  await test('MCP settings refresh status, search the inventory and disconnect a server', async () => {
    await reset();
    const fetchSettings = globalThis.fetch;
    const tools = Array.from({ length: 80 }, (_, i) => 'mcp.fixture.tool_' + i);
    let connected = true;
    globalThis.fetch = async (input, init) => {
      if (input === '/v1/mcp/servers') return Response.json([{ name: 'fixture', auth: 'oauth', transport: 'streamable_http',
        readonly: true, tools: connected ? tools : [], state: connected ? 'running' : 'disconnected' }]);
      if (input === '/v1/mcp/servers/fixture/disconnect' || input === '/v1/mcp/servers/fixture/connect') {
        assert.equal(init?.method, 'POST');
        connected = input.endsWith('/connect');
        return new Response(null, { status: 204 });
      }
      return fetchSettings(input, init);
    };
    try {
      await mount(<MCPSettings />);
      assert.equal(container.querySelectorAll('.mcp-inventory li').length, 50);
      await click('显示更多');
      assert.equal(container.querySelectorAll('.mcp-inventory li').length, 80);
      await type('[aria-label="搜索 MCP 工具"]', 'absent');
      assert.match(container.querySelector('details [role="status"]')!.textContent!, /没有匹配的工具/);
      await type('[aria-label="搜索 MCP 工具"]', 'tool_79');
      assert.equal(container.querySelector('.mcp-inventory')?.textContent, tools[79]);
      await click('断开');
      assert.match(container.querySelector('.mcp-settings')!.textContent!, /已断开/);
      assert.equal(container.querySelector('.mcp-inventory'), null);
      await click('连接');
      assert.match(container.querySelector('.mcp-settings')!.textContent!, /已连接/);
      assert.equal(container.querySelector('.mcp-inventory')?.textContent, tools[79]);
    } finally {
      globalThis.fetch = fetchSettings;
    }
  });
} finally {
  if (root) await act(async () => { root!.unmount(); }); dom.window.close();
}
