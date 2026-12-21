import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';
import type { Root } from 'react-dom/client';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'HTMLButtonElement', 'Event', 'MouseEvent', 'KeyboardEvent']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (s: string) => s.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLDialogElement.prototype.showModal = function () { this.open = true; };
dom.window.HTMLDialogElement.prototype.close = function () { this.open = false; };
dom.window.HTMLElement.prototype.scrollIntoView = function () {};

const { createRoot } = await import('react-dom/client');
const { default: App } = await import('../src/App');
const { ToastProvider } = await import('../src/components/ui/toast');
const { useToast } = await import('../src/components/ui/toastContext');
const { Badge } = await import('../src/components/ui/badge');
const { Skeleton } = await import('../src/components/ui/skeleton');
const { Separator } = await import('../src/components/ui/separator');
const { GoalCard } = await import('../src/GoalCard');

const container = document.getElementById('root')!;
let root: Root | undefined;

const now = '2026-12-03T04:00:00Z';
let mockSessions: { id: string; title: string; created_at: string; updated_at: string; archived_at?: string; run_count: number; latest_run_status: string; bot?: boolean }[] = [
  { id: 'ses_demo', title: 'SSE 重连与校验', created_at: now, updated_at: now, run_count: 1, latest_run_status: 'COMPLETED' },
];
let mockRunsBySession: Record<string, unknown[]> = {};
let mockMessagesBySession: Record<string, unknown[]> = {};
let mockRewindPreview: Record<string, unknown> = {};
let rewindRequests: { path: string; body: { run_id: string; mode: string } }[] = [];
let createRunRequests: { path: string; body: { message: string } }[] = [];
globalThis.fetch = async (input, init) => {
  const path = String(input);
  const method = init?.method || 'GET';
  const ok = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
  if (path === '/healthz') return ok({ status: 'ok', provider: 'fixture' });
  if (path === '/v1/models') return ok([{ id: 'default', name: 'Default', model: 'base', provider: 'fixture' }]);
  if (path === '/v1/workspace-roots') return ok({ roots: [{ path: '/srv/ws', label: 'ws' }], default: '/srv/ws', recent: [] });
  if (path === '/v1/sessions') return ok(mockSessions);
  if (path.includes('/rewind?') && method === 'GET') {
    const runId = new URL(path, 'http://fixture.invalid').searchParams.get('run_id') || '';
    return ok(mockRewindPreview[runId] || { run_id: runId, prompt: 'retry me', truncated_turns: 1, truncated_runs: 1, is_latest_turn: true, has_code_changes: false });
  }
  if (path.endsWith('/rewind') && method === 'POST') {
    const id = decodeURIComponent(path.split('/')[3]);
    const body = JSON.parse(String(init?.body || '{}')) as { run_id: string; mode: string };
    rewindRequests.push({ path, body });
    const preview = (mockRewindPreview[body.run_id] || {}) as { prompt?: string; has_code_changes?: boolean; changed_files?: unknown[] };
    mockRunsBySession[id] = [];
    mockMessagesBySession[id] = [];
    return ok({
      session_id: id,
      run_id: body.run_id,
      prompt: preview.prompt || 'retry me',
      mode: body.mode,
      deleted_runs: 1,
      deleted_turns: 1,
      restored_files: body.mode === 'all' && preview.has_code_changes ? (preview.changed_files?.length || 1) : 0,
    });
  }
  if (path.startsWith('/v1/sessions/') && method === 'PATCH') {
    const id = decodeURIComponent(path.split('/')[3]);
    const body = JSON.parse(String(init?.body || '{}')) as { archived?: boolean };
    mockSessions = mockSessions.map((s) => (s.id === id ? { ...s, archived_at: body.archived ? now : undefined } : s));
    return ok({ id, archived: Boolean(body.archived), ...(body.archived ? { archived_at: now } : {}) });
  }
  if (path.startsWith('/v1/sessions/') && method === 'DELETE') {
    const id = decodeURIComponent(path.split('/')[3]);
    mockSessions = mockSessions.filter((s) => s.id !== id);
    return new Response(null, { status: 204 });
  }
  if (path === '/v1/stats') return ok({ sessions: 1, runs: 1, events: 4, active_runs: 0, failed_runs: 0, model_calls: 1, usage: { input_tokens: 100, output_tokens: 50, cached_tokens: 0 }, budget: { model_used: 1, model_max: 20, tool_used: 0, tool_max: 50 }, policy: { allow: 2, ask: 0, deny: 0 }, hooks: { total: 0, warnings: 0, blocked: 0 }, recent_errors: [] });
  if (path.startsWith('/v1/usage')) {
    const url = new URL(path, 'http://fixture.invalid');
    const model = url.searchParams.get('model') || '';
    const days = Number(url.searchParams.get('days') || '365');
    const allDaily = [
      { date: '2026-12-01', total_tokens: 12000, input_tokens: 10000, output_tokens: 2000, cached_tokens: 5000, reasoning_tokens: 400, cache_reported_input_tokens: 10000, model_calls: 4, latency_ms: 25000, estimated_cost_usd: 0.04, top_model: 'gpt-5' },
      { date: '2026-12-03', total_tokens: 52620, input_tokens: 46264, output_tokens: 6356, cached_tokens: 23296, reasoning_tokens: 5785, cache_reported_input_tokens: 46264, model_calls: 6, latency_ms: 69572, estimated_cost_usd: null, top_model: 'step-5' },
    ];
    const daily = model === 'gpt-5' ? [allDaily[0]] : model === 'step-5' ? [allDaily[1]] : allDaily;
    const totalTokens = daily.reduce((sum, item) => sum + item.total_tokens, 0);
    const inputTokens = daily.reduce((sum, item) => sum + item.input_tokens, 0);
    const outputTokens = daily.reduce((sum, item) => sum + item.output_tokens, 0);
    const cachedTokens = daily.reduce((sum, item) => sum + item.cached_tokens, 0);
    const calls = daily.reduce((sum, item) => sum + item.model_calls, 0);
    const latency = daily.reduce((sum, item) => sum + item.latency_ms, 0);
    return ok({
      days,
      start_date: days === 30 ? '2026-11-04' : '2025-12-04',
      end_date: '2026-12-03',
      tz_offset_minutes: 480,
      selected_model: model || undefined,
      available_models: ['step-5', 'gpt-5'],
      summary: {
        total_tokens: totalTokens,
        input_tokens: inputTokens,
        output_tokens: outputTokens,
        cached_tokens: cachedTokens,
        cache_creation_tokens: 0,
        reasoning_tokens: 6185,
        cache_reported_input_tokens: inputTokens,
        cache_hit_rate: inputTokens > 0 ? cachedTokens / inputTokens : null,
        model_calls: calls,
        active_days: daily.length,
        current_streak: 1,
        longest_streak: 2,
        peak_day: daily[daily.length - 1]?.date,
        peak_day_tokens: daily[daily.length - 1]?.total_tokens || 0,
        avg_output_tok_per_sec: latency > 0 ? outputTokens / (latency / 1000) : null,
        total_latency_ms: latency,
        estimated_cost_usd: model === 'gpt-5' ? 0.04 : null,
      },
      daily,
      by_model: [
        { model: 'step-5', provider: 'openai', total_tokens: 52620, input_tokens: 46264, output_tokens: 6356, cached_tokens: 23296, reasoning_tokens: 5785, cache_reported_input_tokens: 46264, cache_hit_rate: 23296 / 46264, model_calls: 6, latency_ms: 69572, avg_output_tok_per_sec: 6356 / 69.572, estimated_cost_usd: null, share: 52620 / 64620 },
        { model: 'gpt-5', provider: 'openai', total_tokens: 12000, input_tokens: 10000, output_tokens: 2000, cached_tokens: 5000, reasoning_tokens: 400, cache_reported_input_tokens: 10000, cache_hit_rate: 0.5, model_calls: 4, latency_ms: 25000, avg_output_tok_per_sec: 80, estimated_cost_usd: 0.04, share: 12000 / 64620 },
      ],
    });
  }
  if (path === '/v1/doctor') return ok([{ name: 'overall', status: 'ok', detail: '全部检查通过' }]);
  if (path.endsWith('/preferences')) return ok({ model_id: 'default', approval_mode: 'ask' });
  if (path.includes('/messages')) {
    const id = decodeURIComponent(path.split('/')[3]);
    const messages = mockMessagesBySession[id] || [];
    if (path.includes('sync=')) return ok({ messages, sync: `${messages.length}.0`, more: false, reset: true });
    return ok({ messages, next_cursor: '' });
  }
  if (path.includes('/runs') && method === 'POST') {
    const id = decodeURIComponent(path.split('/')[3]);
    const body = JSON.parse(String(init?.body || '{}')) as { message: string };
    createRunRequests.push({ path, body });
const mockBudget = { max_model_calls: 20, used_model_calls: 1, max_tool_calls: 50, used_tool_calls: 0, max_input_tokens: 100000, used_input_tokens: 100, max_output_tokens: 16000, used_output_tokens: 50 };
    const created = {
      id: `run_new_${createRunRequests.length}`,
      session_id: id,
      turn_id: `trn_new_${createRunRequests.length}`,
      status: 'COMPLETED',
      version: 1,
      budget: mockBudget,
      final_answer: 'regenerated answer',
      created_at: now,
      updated_at: now,
    };
    mockRunsBySession[id] = [...(mockRunsBySession[id] || []), created];
    return ok(created);
  }
  if (path.endsWith('/runs')) {
    const id = decodeURIComponent(path.split('/')[3]);
    return ok(mockRunsBySession[id] || []);
  }
  if (path.endsWith('/changes')) return ok({ files: [], unavailable_reason: 'none' });
  if (path.endsWith('/goal')) return new Response(JSON.stringify({ error: 'not found' }), { status: 404 });
  if (path.endsWith('/goal/runs')) return ok([]);
  return ok([]);
};

async function flush(ms = 20) {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, ms)); });
}
async function mount(element: React.ReactElement) {
  if (root) await act(async () => root!.unmount());
  root = createRoot(container);
  await act(async () => root!.render(<StrictMode>{element}</StrictMode>));
  await flush(30);
}

try {
  await test('Focus Canvas UI primitives (Toast, Badge, Skeleton, Separator) render and announce feedback', async () => {
    function Demo() {
      const toast = useToast();
      return (
        <div>
          <Badge variant="ok">健康</Badge>
          <Skeleton className="h-4 w-24" />
          <Separator />
          <button type="button" onClick={() => toast.show('操作已生效')}>触发反馈</button>
        </div>
      );
    }
    await mount(<ToastProvider><Demo /></ToastProvider>);
    assert.equal(container.querySelector('[data-slot="badge"]')?.textContent, '健康');
    assert.ok(container.querySelector('[data-slot="skeleton"]'));
    assert.ok(container.querySelector('[data-slot="separator"]'));
    await act(async () => { container.querySelector('button')!.click(); });
    const toastNode = container.querySelector('[data-slot="toast"]');
    assert.equal(toastNode?.textContent, '操作已生效');
    assert.equal(toastNode?.getAttribute('data-open'), 'true');
  });

  await test('GoalCard toggles cleanly between expanded card and compact Dynamic Island pill', async () => {
    const goal = {
      id: 'g1', session_id: 'ses_demo', objective: '发布前全量检查', success_criteria: '测试全绿',
      status: 'active' as const, max_turns: 20, max_seconds: 7200, max_tokens: 2000000,
      turns_used: 8, seconds_used: 900, tokens_used: 400000, blocker_streak: 0,
      last_blocker: '', last_run_id: '', last_verdict: '', pause_reason: '',
      version: 1, created_at: now, updated_at: now,
    };
    await mount(<ToastProvider><GoalCard goal={goal} runs={[]} onRefresh={() => {}} onOpenRun={() => {}} onNewGoal={() => {}} /></ToastProvider>);
    const card = container.querySelector('.goal-card')!;
    assert.equal(card.getAttribute('data-collapsed'), null);
    await act(async () => { container.querySelector<HTMLButtonElement>('.goal-card-title')!.click(); });
    assert.equal(card.getAttribute('data-collapsed'), 'true');
    assert.match(card.textContent || '', /8\/20/);
  });

  await test('App Focus Canvas shell supports Cmd+K Command Palette, unified Settings, composer work mode, and chat-only browser entry', async () => {
    localStorage.clear();
    window.history.replaceState(null, '', '/ui/');
    await mount(<ToastProvider><App /></ToastProvider>);
    assert.equal(container.querySelector('.rail'), null, 'no redundant far-left rail');
    assert.equal(container.querySelector('.side-shortcuts'), null, 'observability/extensions consolidated into Settings; tasks removed');
    assert.equal(container.querySelector('.composer-bar .work-mode-chip'), null, 'ordinary mode does not duplicate the new chat icon');
    assert.ok(container.querySelector('.topbar [aria-label="内置浏览器"]'), 'right preview sidebar toggle visible in chat view');
    assert.equal(container.querySelector('.topbar-cmd'), null, 'topbar omits redundant Cmd+K button');

    // Open Command Palette via Cmd+K
    await act(async () => {
      window.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true, cancelable: true }));
    });
    await flush(30);
    const search = document.querySelector<HTMLInputElement>('input[aria-label="搜索命令"]');
    assert.ok(search, 'command palette search opens on Cmd+K');
    assert.ok(document.querySelector('[role="listbox"]')?.textContent?.includes('SSE 重连与校验'));

    // Filter to Observability and execute with Enter -> opens unified Settings on 观测
    await act(async () => {
      Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, 'value')!.set!.call(search!, 'Doctor');
      search!.dispatchEvent(new Event('input', { bubbles: true }));
    });
    await flush(20);
    const options = document.querySelectorAll('[role="option"]');
    assert.equal(options.length, 1);
    await act(async () => {
      search!.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }));
    });
    await flush(40);
    assert.equal(window.location.hash, '#observability');
    assert.equal(document.querySelector('input[aria-label="搜索命令"]'), null);
    assert.ok(container.querySelector('nav[aria-label="设置类别"] [aria-current="page"]')?.textContent?.includes('观测'));
    assert.equal(container.querySelector('.topbar [aria-label="内置浏览器"]'), null, 'browser entry hidden outside chat view');
  });

  await test('assistant command palette omits unavailable workbench actions', async () => {
    localStorage.clear();
    window.history.replaceState(null, '', '/ui/?session=ses_assistant');
    mockSessions.push({ ...mockSessions[0], id: 'ses_assistant', bot: true });
    try {
      await mount(<ToastProvider><App /></ToastProvider>);
      await flush();
      assert.ok(container.querySelector('.topbar [aria-label="查看工作台"]'));
      await act(async () => {
        window.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true }));
      });
      const commands = document.querySelector('[role="listbox"]')?.textContent;
      assert.ok(commands?.includes('新建对话'));
      assert.doesNotMatch(commands, /工作区文件|工作区终端|右侧边栏/);
    } finally {
      mockSessions.pop();
    }
  });

  await test('a phone-sized touch screen with a desktop user agent only exposes files', async () => {
    localStorage.clear();
    window.history.replaceState(null, '', '/ui/?session=ses_demo');
    const original = window.matchMedia;
    window.matchMedia = query => ({ ...original(query), matches: query === '(pointer: coarse)' });
    Object.defineProperties(window.screen, {
      width: { configurable: true, value: 740 },
      height: { configurable: true, value: 320 },
    });
    try {
      await mount(<ToastProvider><App /></ToastProvider>);
      await flush(60);
      assert.ok(container.querySelector('.topbar [aria-label="工作区文件"]'));
      assert.equal(container.querySelector('.topbar [aria-label="内置浏览器"]'), null);
    } finally {
      window.matchMedia = original;
      Reflect.deleteProperty(window.screen, 'width');
      Reflect.deleteProperty(window.screen, 'height');
    }
  });

  await test('phone workspaces expose files without browser or terminal controls', async () => {
    localStorage.clear();
    window.history.replaceState(null, '', '/ui/?session=ses_demo');
    const original = window.navigator.userAgent;
    Object.defineProperty(window.navigator, 'userAgent', { configurable: true, value: 'Mozilla/5.0 (iPhone)' });
    try {
      await mount(<ToastProvider><App /></ToastProvider>);
      await flush(60);
      assert.equal(container.querySelector('.topbar [aria-label="内置浏览器"]'), null);
      const files = container.querySelector<HTMLButtonElement>('.topbar [aria-label="工作区文件"]');
      assert.ok(files);
      const historyLength = window.history.length;
      await act(async () => { files.click(); });
      assert.equal(window.history.length, historyLength + 1);
      const panel = () => container.querySelector('dialog[open][aria-label="工作区文件"]');
      assert.ok(panel());
      assert.equal(container.querySelector('[aria-label="预览模式"]'), null);
      await act(async () => { window.history.back(); });
      await flush();
      assert.equal(panel(), null);
      assert.equal(window.location.search, '?session=ses_demo');
      assert.equal(document.activeElement, files);
      await act(async () => { window.history.forward(); });
      await flush();
      assert.ok(panel());
      await act(async () => { panel()!.dispatchEvent(new Event('cancel', { cancelable: true })); });
      await flush();
      assert.equal(panel(), null);
      assert.equal(window.location.search, '?session=ses_demo');
      await act(async () => {
        window.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true }));
      });
      const commands = document.querySelector('[role="listbox"]')?.textContent;
      assert.ok(commands?.includes('工作区文件'));
      assert.doesNotMatch(commands, /工作区终端|右侧边栏/);
    } finally {
      Object.defineProperty(window.navigator, 'userAgent', { configurable: true, value: original });
    }
  });

  await test('sidebar supports archiving, unarchiving, and confirmed permanent deletion of sessions', async () => {
    mockSessions = [
      { id: 'ses_demo', title: 'SSE 重连与校验', created_at: now, updated_at: now, run_count: 1, latest_run_status: 'COMPLETED' },
      { id: 'ses_other', title: '模型配置排查', created_at: now, updated_at: now, run_count: 1, latest_run_status: 'COMPLETED' },
    ];
    localStorage.clear();
    window.history.replaceState(null, '', '/ui/');
    await mount(<ToastProvider><App /></ToastProvider>);

    // Archive ses_demo -> moves into collapsed 已归档 section
    async function sessionAction(title: string, action: string) {
      await act(async () => { container.querySelector<HTMLButtonElement>(`[aria-label="更多操作 ${title}"]`)!.click(); });
      await act(async () => { [...document.querySelectorAll<HTMLButtonElement>('.session-menu button')].find(button => button.textContent === action)!.click(); });
    }
    assert.equal(container.querySelector('.archived-section'), null);
    await sessionAction('SSE 重连与校验', '归档');
    await flush(30);
    assert.equal(container.querySelector('.archived-count')?.textContent, '1');
    assert.equal(container.querySelector('[data-session-id="ses_demo"]'), null, 'archived session hidden until expanded');

    // Expand 已归档 and unarchive ses_demo
    await act(async () => {
      container.querySelector<HTMLButtonElement>('.archived-toggle')!.click();
    });
    await flush(20);
    assert.ok(container.querySelector('[data-session-id="ses_demo"]'));
    await sessionAction('SSE 重连与校验', '取消归档');
    await flush(30);
    assert.equal(container.querySelector('.archived-section'), null, 'archived section disappears when empty');
    assert.ok(container.querySelector('[data-session-id="ses_demo"]'));

    // Delete ses_other via AlertDialog confirmation
    await sessionAction('模型配置排查', '删除对话');
    await flush(30);
    assert.ok(document.querySelector('[role="alertdialog"]')?.textContent?.includes('模型配置排查'));
    await act(async () => {
      document.querySelector<HTMLButtonElement>('.alert-danger-btn')!.click();
    });
    await flush(30);
    assert.equal(document.querySelector('[role="alertdialog"]'), null);
    assert.equal(container.querySelector('[data-session-id="ses_other"]'), null);
    assert.ok(container.querySelector('[data-session-id="ses_demo"]'));
  });

  await test('Codex-style retry uses 1-click fast path without code changes and rewind modal restores code & composer prompt', async () => {
    rewindRequests = [];
    createRunRequests = [];
    mockSessions = [
      { id: 'ses_demo', title: '回滚重试测试', created_at: now, updated_at: now, run_count: 1, latest_run_status: 'COMPLETED' },
    ];
    const runBudget = {
      max_model_calls: 20, used_model_calls: 1, max_tool_calls: 50, used_tool_calls: 0,
      max_input_tokens: 100000, used_input_tokens: 46264, max_output_tokens: 16000, used_output_tokens: 6356,
      used_cached_input_tokens: 23296, used_reasoning_tokens: 5785, used_model_latency_ms: 69572, cache_reported: true,
    };
    mockRunsBySession = {
      ses_demo: [{
        id: 'run_1', session_id: 'ses_demo', turn_id: 'trn_1', status: 'COMPLETED', version: 2,
        budget: runBudget, final_answer: '第一版答复', created_at: now, updated_at: now,
      }],
    };
    mockMessagesBySession = {
      ses_demo: [
        { id: 'msg_u1', session_id: 'ses_demo', run_id: 'run_1', turn_id: 'trn_1', role: 'user', kind: 'input', status: 'recorded', content: '重构路由中间件', event: '', created_at: now },
        { id: 'msg_a1', session_id: 'ses_demo', run_id: 'run_1', turn_id: 'trn_1', role: 'assistant', kind: 'response', status: 'recorded', content: '第一版答复', event: '', created_at: now },
      ],
    };
    mockRewindPreview = {
      run_1: {
        run_id: 'run_1', turn_id: 'trn_1', prompt: '重构路由中间件',
        truncated_turns: 1, truncated_runs: 1, is_latest_turn: true, has_code_changes: false,
      },
    };
    localStorage.clear();
    window.history.replaceState(null, '', '/ui/?session=ses_demo');
    await mount(<ToastProvider><App /></ToastProvider>);
    await flush(50);

    // 0) Verify reply-footer output tokens, speed, and cache hit rate render beside actions
    const metrics = container.querySelector('.turn-metrics');
    assert.ok(metrics, 'turn reply metrics strip renders beside actions');
    assert.ok(metrics!.textContent?.includes('输出 6,356'), `missing output tokens: ${metrics!.textContent}`);
    assert.ok(metrics!.textContent?.includes('91.4 tok/s'), `missing speed: ${metrics!.textContent}`);
    assert.ok(metrics!.textContent?.includes('缓存 50.4%'), `missing cache rate: ${metrics!.textContent}`);
    assert.ok(metrics!.getAttribute('title')?.includes('含推理 5,785'), 'tooltip includes reasoning breakdown');

    // 1) 1-click retry fast path when latest turn has no code changes
    const retryBtn = container.querySelector<HTMLButtonElement>('[aria-label="重试本轮"]');
    assert.ok(retryBtn, 'retry button renders in assistant reply actions');
    await act(async () => { retryBtn!.click(); });
    await flush(60);
    assert.equal(document.querySelector('[role="alertdialog"]'), null, 'fast-path retry skips modal');
    assert.equal(rewindRequests.length, 1);
    assert.deepEqual(rewindRequests[0].body, { run_id: 'run_1', mode: 'chat' });
    assert.equal(createRunRequests.length, 1);
    assert.equal(createRunRequests[0].body.message, '重构路由中间件');

    // 2) Rewind dialog with code changes restores prompt into composer textarea
    mockRunsBySession = {
      ses_demo: [{
        id: 'run_2', session_id: 'ses_demo', turn_id: 'trn_2', status: 'COMPLETED', version: 2,
        budget: runBudget, final_answer: '已修改 app.ts', created_at: now, updated_at: now,
      }],
    };
    mockMessagesBySession = {
      ses_demo: [
        { id: 'msg_u2', session_id: 'ses_demo', run_id: 'run_2', turn_id: 'trn_2', role: 'user', kind: 'input', status: 'recorded', content: '把 app.ts 改为流式响应', event: '', created_at: now },
        { id: 'msg_a2', session_id: 'ses_demo', run_id: 'run_2', turn_id: 'trn_2', role: 'assistant', kind: 'response', status: 'recorded', content: '已修改 app.ts', event: '', created_at: now },
      ],
    };
    mockRewindPreview = {
      run_2: {
        run_id: 'run_2', turn_id: 'trn_2', prompt: '把 app.ts 改为流式响应',
        truncated_turns: 1, truncated_runs: 1, is_latest_turn: true, has_code_changes: true,
        changed_files: [{ path: 'src/app.ts', status: 'modified' }], changed_files_total: 1,
      },
    };
    await mount(<ToastProvider><App /></ToastProvider>);
    await flush(50);

    const rewindBtn = container.querySelector<HTMLButtonElement>('[aria-label="回滚到此轮"]');
    assert.ok(rewindBtn, 'rewind button renders beside user bubble');
    await act(async () => { rewindBtn!.click(); });
    await flush(40);
    const dialog = document.querySelector('[role="alertdialog"]');
    assert.ok(dialog, 'rewind modal opens');
    assert.ok(dialog!.textContent?.includes('回滚对话与代码变更'));
    assert.ok(dialog!.textContent?.includes('src/app.ts'));
    const modes = dialog!.querySelectorAll<HTMLButtonElement>('.rewind-mode-card');
    await act(async () => { modes[1].click(); });
    assert.equal(dialog!.querySelector('.rewind-files'), null, 'chat-only mode does not preview file operations');
    await act(async () => { modes[0].click(); });
    assert.ok(dialog!.querySelector('.rewind-files')?.textContent?.includes('src/app.ts'));
    await act(async () => {
      document.querySelector<HTMLButtonElement>('.alert-danger-btn')!.click();
    });
    await flush(60);
    assert.equal(document.querySelector('[role="alertdialog"]'), null, 'rewind modal closes after confirm');
    assert.equal(rewindRequests.length, 2);
    assert.deepEqual(rewindRequests[1].body, { run_id: 'run_2', mode: 'all' });
    const textarea = container.querySelector<HTMLTextAreaElement>('textarea');
    assert.equal(textarea?.value, '把 app.ts 改为流式响应', 'original prompt restored into composer');
  });

  await test('Settings Model Usage panel renders Codex/Magpie heatmap, metrics, and interactive model filter', async () => {
    localStorage.clear();
    window.history.replaceState(null, '', '/ui/#usage');
    await mount(<ToastProvider><App /></ToastProvider>);
    await flush(60);

    assert.ok(container.querySelector('.usage-heatmap-matrix'), 'heatmap matrix renders under #usage');
    const cells = container.querySelectorAll('button.usage-cell');
    assert.equal(cells.length, 365, '365-day window renders 365 interactive calendar cells');
    assert.ok(container.textContent?.includes('64.6K'), 'total tokens KPI formatted');
    assert.ok(container.textContent?.includes('50.3%'), 'cache hit rate formatted');
    assert.ok(container.textContent?.includes('step-5') && container.textContent?.includes('gpt-5'), 'model breakdown rows render');

    // Click gpt-5 row to filter heatmap & KPIs
    const gptRow = [...container.querySelectorAll<HTMLButtonElement>('.usage-model-row')].find((b) => b.textContent?.includes('gpt-5'))!;
    await act(async () => { gptRow.click(); });
    await flush(50);
    assert.ok(container.querySelector('.usage-filter-chip')?.textContent?.includes('gpt-5'), 'active model filter chip shown');
    assert.ok(container.textContent?.includes('12.0K'), 'KPI updates to filtered model tokens');
    assert.ok(container.textContent?.includes('80.0 tok/s'), 'filtered speed updates');
  });
} finally {
  if (root) await act(async () => root!.unmount());
  dom.window.close();
}
