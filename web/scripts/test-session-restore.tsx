import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';
import type { Root } from 'react-dom/client';
import type { RunView } from '../src/api';

// Mount the actual App and effects, without a browser or the acceptance DB.
const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/' });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'Event', 'MouseEvent']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
Object.assign(globalThis, { CSS: { escape: (id: string) => id.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLElement.prototype.scrollIntoView = () => {};
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const { default: App } = await import('../src/App');
const { api } = await import('../src/api');
const { runChanges } = await import('../src/runChangesApi');

const key = 'cloud-harness.web-session';
const id = 'ses_saved';
const session = { id, created_at: '2026-11-26T01:00:00Z', updated_at: '2026-11-26T01:00:00Z', run_count: 0 };
const message = { id: 'msg_saved', session_id: id, run_id: 'run_saved', turn_id: 'turn_saved', role: 'assistant', kind: 'response', status: 'recorded', content: '重新挂载后自动加载的历史', event: '', created_at: session.created_at };
const container = document.getElementById('root')!;
let root: Root | undefined;
const seen: string[] = [];
let runsStatus = 200;
let messagesStatus = 200;
let runError = 'record not found';
let releaseSessions: (() => void) | undefined;
let holdSessions: Promise<void> | undefined;

globalThis.fetch = async (input) => {
  const path = String(input);
  seen.push(path);
  let status = 200;
  let body: unknown;
  if (path === '/healthz') body = { status: 'ok', provider: 'fixture' };
  else if (path === '/v1/approvals' || path === '/v1/providers') body = [];
  else if (path === '/v1/settings/model-roles') body = { version: 1, executor: { model_id: '', fallback_model_id: '' }, fast: { model_id: '', fallback_model_id: '' }, planner: { model_id: '', fallback_model_id: '' } };
  else if (path === '/v1/models') body = [{ id: 'default', name: '默认模型', model: 'fixture', provider: 'fixture' }];
  else if (path.endsWith('/preferences')) body = { model_id: 'default', approval_mode: 'ask' };
  else if (path === '/v1/sessions') { await holdSessions; body = [session]; }
  else if (path.endsWith('/runs')) { status = runsStatus; body = status === 200 ? [{ id: 'run_saved', session_id: id, turn_id: 'turn_saved', status: 'COMPLETED', final_answer: message.content, version: 1, budget: { used_tool_calls: 0 } }] : { error: { message: runError } }; }
  else if (path.includes('/messages')) { status = messagesStatus; body = status === 200 ? { messages: [message], next_cursor: '' } : { error: { message: 'record not found' } }; }
  else throw new Error('Unexpected request: ' + path);
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
};

async function mount() {
  root = createRoot(container);
  await act(async () => { root!.render(<StrictMode><App /></StrictMode>); });
}
async function unmount() {
  if (root) await act(async () => { root!.unmount(); root = undefined; });
}
async function reset() {
  await unmount();
  localStorage.clear();
  window.history.replaceState(null, '', '/ui/');
  seen.length = 0;
  runsStatus = messagesStatus = 200;
  runError = 'record not found';
  holdSessions = undefined;
  releaseSessions = undefined;
}

async function click(selector: string) {
  const button = container.querySelector<HTMLButtonElement>(selector);
  assert.ok(button && !button.disabled, selector);
  await act(async () => { button.click(); });
}

async function enter(selector: string, value: string) {
  const node = container.querySelector<HTMLInputElement | HTMLTextAreaElement>(selector)!;
  const proto = node.tagName === 'TEXTAREA' ? window.HTMLTextAreaElement.prototype : window.HTMLInputElement.prototype;
  await act(async () => {
    Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(node, value);
    node.dispatchEvent(new Event('input', { bubbles: true }));
  });
}

try {
  await test('cross-origin assistant entry verifies the local ID and never creates a new topic from the URL', async t => {
    const { botApi } = await import('../src/botApi');
    const topic = { ...session, bot: true };
    const config = { id: 'expected', name: '日常', enabled: true, main_id: '', peers: [], auto_fetch_mb: 0 };
    t.mock.method(api, 'listSessions', async () => [topic]);
    t.mock.method(botApi, 'config', async () => config);
    t.mock.method(botApi, 'feed', async () => []);
    const create = t.mock.method(botApi, 'createTopic', async () => topic);
    for (const target of ['unexpected', 'expected']) {
      await reset();
      window.history.replaceState(null, '', '/ui/#bot=' + target);
      localStorage.setItem(key, 'dev');
      await mount();
      assert.equal(container.querySelector('[aria-label="助手对话"]') !== null, target === 'expected');
      assert.equal(localStorage.getItem(key), 'dev');
      assert.equal(create.mock.callCount(), 0);
      await unmount();
    }
  });

  await test('assistant isolates topics, opens the oldest, keeps task replies separate, and restores the development draft', async t => {
    await reset();
    const { botApi } = await import('../src/botApi');
    const other = { ...session, id: 'recent', title: '最新助手话题', bot: true, created_at: '2026-12-02T01:00:00Z' };
    const first = { ...session, bot: true, title: '日常聊天' };
    const dev = { ...session, id: 'dev', title: '开发工作' };
    t.mock.method(api, 'listSessions', async () => [other, dev, first]);
    t.mock.method(botApi, 'config', async () => ({ id: 'local', name: '工作机', enabled: true, main_id: '', peers: [], auto_fetch_mb: 5 }));
    const feed = t.mock.method(botApi, 'feed', async () => [
      { id: 'task-card', created_at: session.created_at, text: '打包项目', task: { id: 't', host_id: 'local', project: 'repo', host: '本机', status: 'RUNNING' } },
      { id: 'completion', created_at: other.created_at, text: '打包完成', reply_to: 't' },
    ]);
    const action = t.mock.method(botApi, 'task', async () => new Response(null, { status: 204 }));
    localStorage.setItem(key, dev.id);
    await mount();
    assert.equal(container.querySelectorAll('[data-session-id]').length, 1);
    await enter('textarea', '开发草稿');
    await click('button[title="工作机"]');
    assert.equal(window.location.search, '?session=' + first.id);
    assert.equal(localStorage.getItem(key), dev.id);
    assert.ok(container.querySelector('[aria-label="助手对话"]'));
    assert.equal(container.querySelector('.work-toggle'), null);
    assert.equal(container.querySelector('.reasoning-trigger'), null);
    assert.match(container.querySelector('blockquote')!.textContent!, /打包项目/);
    assert.equal(container.querySelector('textarea')?.value, '');
    await act(async () => [...container.querySelectorAll('button')].find(el => el.textContent === '补充要求')!.click());
    await enter('[aria-label="补充任务要求"]', '也要 arm64');
    await act(async () => [...container.querySelectorAll('button')].find(el => el.textContent === '发送补充')!.click());
    assert.deepEqual(action.mock.calls[0].arguments[1], { action: 'append', text: '也要 arm64' });
    assert.ok(feed.mock.callCount() >= 2);
    await click('[aria-label="查看工作台"]');
    assert.ok(container.querySelector('.work-toggle'));
    await click('[aria-label="返回助手"]');
    assert.equal(container.querySelector('.topic-row[aria-current="page"]')?.textContent, first.title);
    assert.equal(container.querySelector('.workspace-group'), null);
    await act(async () => [...container.querySelectorAll('button')].find(el => el.textContent === '返回开发工作台')!.click());
    assert.ok(container.querySelector('[data-session-id="dev"][aria-current="page"]'));
    assert.equal(container.querySelector('textarea')?.value, '开发草稿');
    await unmount();
  });

  await test('restored completed history renders the durable final reply exactly once', async () => {
    await reset();
    localStorage.setItem(key, id);
    await mount();
    const count = () => (container.textContent || '').split(message.content).length - 1;
    assert.equal(container.querySelectorAll('.turn-final').length, 1);
    assert.equal(count(), 1);
    await click('.work-toggle');
    assert.equal(count(), 1, 'expanding the restored process must not duplicate the final reply');
    assert.equal(container.querySelector('.turn-process [data-message-id="msg_saved"]'), null);
    await unmount();
  });

  await test('sessions distinguish first load, failure, retry, stored title search and selected route', async t => {
    await reset();
    const list = t.mock.method(api, 'listSessions', () => new Promise(() => {}));
    await mount();
    assert.match(container.querySelector('.sidebar-empty')!.textContent!, /正在加载/);
    await unmount();
    list.mock.mockImplementation(async () => { throw new Error('network unavailable'); });
    await mount();
    assert.match(container.querySelector('.sidebar [role=alert]')!.textContent!, /network unavailable/);
    list.mock.mockImplementation(async () => [{ ...session, title: '服务器保存的首句' }]);
    await click('.sidebar-empty button');
    await enter('input[type=search]', '保存的首句');
    await click('[data-session-id]');
    assert.equal(window.location.search, '?session=' + id);
    assert.equal(container.querySelector('[data-session-id]')?.getAttribute('aria-current'), 'page');
    await click('.new-chat');
    assert.equal(window.location.search, '');
    await act(async () => {
      const popped = new Promise(resolve => window.addEventListener('popstate', resolve, { once: true }));
      window.history.back();
      await popped;
    });
    assert.equal(container.querySelector('[data-session-id]')?.getAttribute('aria-current'), 'page');
    assert.match(container.querySelector('h1')!.textContent!, /服务器保存的首句/);
  });

  await test('a recovered credential opens the notified question and posts only to that run', async t => {
    await reset();
    window.history.replaceState(null, '', '/ui/?run=question_a');
    const question = {
      id: 'question_a', session_id: id, turn_id: 'turn_a', status: 'WAITING', wait_reason: 'USER',
      question: '第一条问题', budget: { used_tool_calls: 0 }, version: 1, created_at: session.created_at, updated_at: session.updated_at,
    } as RunView;
    const later = { ...question, id: 'question_b', turn_id: 'turn_b', question: '第二条问题' };
    t.mock.method(api, 'getRun', async (runId: string) => {
      if (!(await import('../src/credentials')).clientToken()) throw new Error('401');
      return runId === question.id ? question : later;
    });
    t.mock.method(api, 'listRuns', async () => [question, later]);
    t.mock.method(api, 'streamEvents', async (_id: string, _seq: number, _cb: unknown, signal: AbortSignal) => {
      if (!signal.aborted) await new Promise<void>(resolve => signal.addEventListener('abort', () => resolve(), { once: true }));
    });
    const respond = t.mock.method(api, 'respond', async (runId: string) => {
      const target = runId === later.id ? later : question;
      if (target === question) target.status = 'COMPLETED';
      return { ...target, version: 2 };
    });
    await mount();
    assert.match(container.querySelector('.flash')!.textContent!, /401/);
    await click('.sidebar [aria-label="设置"]');
    const connectionTab = [...container.querySelectorAll<HTMLButtonElement>('nav[aria-label="设置类别"] button')].find(el => el.textContent?.includes('服务连接'))!;
    await act(async () => { connectionTab.click(); });
    await enter('#host-token', 'fixture');
    await act(async () => {
      container.querySelector('.host-credential-form')!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
    });
    assert.equal(window.location.hash, '');
    assert.equal(localStorage.getItem(key), id);
    assert.equal(container.querySelector('textarea')?.placeholder, '回答问题…');
    Object.assign(dom.window.HTMLDialogElement.prototype, {
      show() { this.open = true; }, close() { this.open = false; },
    });
    await click('.current-run[data-run-id="question_b"] .question-hint button');
    await enter('textarea', '给第二条问题的回答');
    await click('.turn[data-run-id="question_b"] [aria-label="运行详情"]');
    await act(async () => {
      const popped = new Promise(resolve => window.addEventListener('popstate', resolve, { once: true }));
      container.querySelector<HTMLButtonElement>('[aria-label="关闭运行详情"]')!.click();
      await popped;
    });
    await click('.composer button[aria-label="发送"]');
    assert.deepEqual(respond.mock.calls[0].arguments, [later.id, { answer: '给第二条问题的回答' }]);
    await enter('textarea', '给第一条问题的回答');
    await click('.composer button[aria-label="发送"]');
    assert.deepEqual(respond.mock.calls[1].arguments, [question.id, { answer: '给第一条问题的回答' }]);
    // The remaining question belongs to another run. Even after the target
    // finishes and only B is waiting, this notification must not answer B.
    assert.notEqual(container.querySelector('textarea')?.placeholder, '回答问题…');
    await unmount();
  });

  await test('review submits a versioned revision to the original session without consuming its composer draft', async t => {
    await reset();
    localStorage.setItem(key, id);
    Object.assign(dom.window.HTMLDialogElement.prototype, {
      show() { this.open = true; }, close() { this.open = false; },
    });
    const original = { id: 'run_saved', session_id: id, turn_id: 'turn_saved', status: 'COMPLETED', version: 1, final_answer: '完成', budget: {} } as RunView;
    const revised = { ...original, id: 'run_revised', turn_id: 'turn_revised' };
    t.mock.method(api, 'listRuns', async () => [original]);
    t.mock.method(runChanges, 'list', async () => ({ incomplete: false, terminal: true, batches: [
      { number: 1, before: 's1', after: 's2', files: [{ path: 'menu.ts', status: 'M' }] },
    ] }));
    t.mock.method(runChanges, 'diff', async () => ({ truncated: false, diff: '@@ -2 +2 @@\n-before\n+after\n' }));
    const create = t.mock.method(api, 'createRun', async () => revised);
    t.mock.method(api, 'getPreferences', async () => ({ model_id: 'default', approval_mode: 'ask', work_mode: 'normal' as const }));
    await mount();
    await enter('.composer textarea', '继续我的草稿');
    await click('[aria-label="运行详情"]');
    const changesTab = [...container.querySelectorAll<HTMLButtonElement>('.inspector [role="tab"]')].find(el => el.textContent?.includes('代码变更'))!;
    await act(async () => { changesTab.click(); });
    assert.equal(container.querySelector('.changes-file')?.getAttribute('aria-expanded'), 'true');
    const comment = [...container.querySelectorAll<HTMLButtonElement>('.changes-detail button')].find(b => b.textContent === '添加行评')!;
    await act(async () => comment.click());
    await enter('.line-review textarea', '恢复方向键处理');
    await click('.line-review button[type=submit]');
    assert.equal(create.mock.calls.length, 1);
    const [sessionId, prompt, settings] = create.mock.calls[0].arguments;
    assert.equal(sessionId, id);
    assert.match(String(prompt), /menu\.ts（原文件第 2 行）/);
    assert.match(String(prompt), /恢复方向键处理/);
    assert.equal((settings as { approval_mode: string }).approval_mode, 'ask');
    assert.equal(Object.hasOwn(settings as object, 'work_mode'), false);
    const traceTab = [...container.querySelectorAll<HTMLButtonElement>('.inspector [role="tab"]')].find(el => el.textContent?.includes('运行轨迹'))!;
    await act(async () => { traceTab.click(); });
    assert.equal(container.querySelector('.inspector-run-id')?.getAttribute('title'), revised.id);
    assert.equal(container.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '继续我的草稿');
    await unmount();
  });

  await test('desktop commands invoke the same session, settings and sidebar navigation', async () => {
    await reset();
    localStorage.setItem(key, id);
    await mount();
    const command = async (detail: string) => act(async () => {
      window.dispatchEvent(new dom.window.CustomEvent('workspace-command', { detail }));
    });
    await command('settings');
    assert.equal(window.location.hash, '#settings');
    await command('new-chat');
    assert.equal(window.location.hash, '');
    assert.equal(window.location.search, '');
    assert.equal(localStorage.getItem(key), null);
    await command('sidebar');
    assert.ok(container.querySelector('[aria-label="展开侧栏"]'));
  });

  await test('failed preference load can be retried in the selected conversation', async t => {
    await reset();
    localStorage.setItem(key, id);
    const load = t.mock.method(api, 'getPreferences', async () => { throw new Error('temporarily unavailable'); });
    await mount();
    assert.equal(container.querySelector<HTMLButtonElement>('[aria-label="审批模式"]')!.disabled, true);
    load.mock.mockImplementation(async () => ({ model_id: 'default', approval_mode: 'ask' }));
    await click('.flash .ghost-button');
    assert.equal(container.querySelector<HTMLButtonElement>('[aria-label="审批模式"]')!.disabled, false);
    assert.equal(container.querySelector('.flash'), null);
  });

  await test('system appearance follows changes and sends the explicit intent to the native shell', async t => {
    await reset();
    let dark = false;
    const changes = new dom.window.EventTarget();
    t.mock.method(window, 'matchMedia', (query: string) => ({
      get matches() { return dark && query.includes('color-scheme'); },
      addEventListener: changes.addEventListener.bind(changes), removeEventListener: changes.removeEventListener.bind(changes),
    }));
    const choices: string[] = [];
    Object.defineProperty(window, 'webkit', { configurable: true, value: { messageHandlers: { workspaceTheme: { postMessage: (value: string) => choices.push(value) } } } });
    await mount();
    assert.equal(localStorage.getItem('cloud-harness.web-theme'), 'system');
    await act(async () => { dark = true; changes.dispatchEvent(new Event('change')); });
    assert.equal(document.documentElement.dataset.theme, 'dark');
    await act(async () => container.querySelector<HTMLButtonElement>('.theme-toggle')!.click());
    await act(async () => document.querySelector<HTMLButtonElement>('.select-option[data-value="light"]')!.click());
    assert.equal(document.documentElement.dataset.theme, 'light');
    assert.equal(choices.at(-1), 'light');
    await unmount();
    Reflect.deleteProperty(window, 'webkit');
  });

  await test('mobile sidebar uses a modal, handles cancel and restores opener focus', async t => {
    await reset();
    t.mock.method(window, 'matchMedia', (query: string) => ({ matches: query.includes('860px'), addEventListener() {}, removeEventListener() {} }));
    Object.assign(dom.window.HTMLDialogElement.prototype, {
      showModal() { this.open = true; }, close() { this.open = false; },
    });
    await mount();
    await click('[aria-label="展开侧栏"]');
    const drawer = container.querySelector<HTMLDialogElement>('dialog.sidebar')!;
    assert.equal(drawer.open, true);
    assert.equal(document.activeElement, drawer.querySelector('[type=search]'));
    await act(async () => { drawer.dispatchEvent(new Event('cancel', { cancelable: true })); });
    assert.equal(drawer.open, false);
    assert.equal(document.activeElement, container.querySelector('[aria-label="展开侧栏"]'));
    await unmount();
  });
  await test('App saves the selected session during the click, before a refresh can outrun effects', async () => {
    await reset();
    await mount();
    await act(async () => {
      flushSync(() => {
        container.querySelector<HTMLButtonElement>('[data-session-id="ses_saved"]')!.click();
        assert.equal(localStorage.getItem(key), id, 'selection must be durable before passive effects run');
      });
    });
    await unmount();
    seen.length = 0;
    holdSessions = new Promise<void>((resolve) => { releaseSessions = resolve; });
    await mount();
    assert.ok(container.textContent?.includes(message.content), 'history loads before the sidebar list completes');
    assert.ok(seen.includes('/v1/sessions/ses_saved/runs'));
    assert.ok(seen.some((path) => path.startsWith('/v1/sessions/ses_saved/messages')));
    assert.equal(container.querySelector('.welcome'), null);
    await act(async () => { releaseSessions!(); });
    assert.ok(container.querySelector('[data-session-id="ses_saved"]')?.classList.contains('current'));
    assert.ok(container.textContent?.includes(message.content));
    await unmount();
  });

  await test('App retains a restored session on a non-404 failure containing not found or 404', async () => {
    await reset();
    localStorage.setItem(key, id);
    runsStatus = 503;
    runError = 'upstream metadata not found (ref 404)';
    await mount();
    assert.equal(localStorage.getItem(key), id);
    assert.ok(container.querySelector('[data-session-id="ses_saved"]')?.classList.contains('current'));
    assert.equal(container.querySelector('.turn-final'), null, 'a failed run lookup cannot certify a response as final');
    await act(async () => { container.querySelector<HTMLButtonElement>('.work-toggle')!.click(); });
    assert.ok(container.textContent?.includes(message.content), 'retained transcript remains available in the process audit');
    assert.ok(container.querySelector('[role="alert"]')?.textContent?.includes(runError));
    await unmount();
  });

  for (const route of ['runs', 'messages']) {
    await test('App cleanly forgets a removed saved session when ' + route + ' returns 404', async () => {
      await reset();
      localStorage.setItem(key, id);
      if (route === 'runs') runsStatus = 404;
      else messagesStatus = 404;
      await mount();
      assert.equal(localStorage.getItem(key), null);
      assert.ok(container.querySelector('.welcome'));
      assert.equal(container.querySelector('[role="alert"]'), null);
      assert.equal(container.querySelector('.history-message'), null);
      assert.equal(container.querySelector('.session-item.current'), null);
      await unmount();
    });
  }
} finally {
  releaseSessions?.();
  await unmount();
  dom.window.close();
}
