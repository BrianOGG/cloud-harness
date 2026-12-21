import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';
import type { Root } from 'react-dom/client';
import type { SessionView } from '../src/api';

// Mount the real App so the regression covers effect ordering and every
// session-scoped request, not just a helper function.
const dom = new JSDOM('<!doctype html><div id="root"></div>', {
  url: 'http://fixture.invalid/ui/',
  pretendToBeVisual: true,
});
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'Event', 'MouseEvent']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
Object.assign(globalThis, { CSS: { escape: (id: string) => id.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLElement.prototype.scrollIntoView = () => {};

const { createRoot } = await import('react-dom/client');
const { default: App } = await import('../src/App');

const now = '2026-12-05T12:00:00Z';
const validSession: SessionView = {
  id: 'ses_valid',
  title: 'Existing session',
  created_at: now,
  updated_at: now,
  run_count: 0,
};
const container = document.getElementById('root')!;
let root: Root | undefined;
let sessionRows: SessionView[] = [];
let sessionListStatus = 200;
let holdSessions: Promise<void> | undefined;
let releaseSessions: (() => void) | undefined;
let requests: { path: string; method: string; index: number; status: number }[] = [];
const consoleCalls: string[] = [];
const originalConsoleError = console.error;
const originalConsoleWarn = console.warn;
console.error = (...args: unknown[]) => { consoleCalls.push(args.map(String).join(' ')); };
console.warn = (...args: unknown[]) => { consoleCalls.push(args.map(String).join(' ')); };

function response(value: unknown, status = 200) {
  return new Response(JSON.stringify(value), { status, headers: { 'Content-Type': 'application/json' } });
}

globalThis.fetch = async (input, init) => {
  const path = String(input);
  const method = init?.method || 'GET';
  const request = { path, method, index: requests.length, status: 0 };
  requests.push(request);
  let status = 200;
  let body: unknown;

  if (path === '/v1/sessions') {
    await holdSessions;
    status = sessionListStatus;
    body = status === 200 ? sessionRows : { error: { message: 'session list unavailable' } };
  } else if (path === '/healthz') body = { status: 'ok', provider: 'fixture' };
  else if (path === '/v1/bot') body = { id: 'local', name: '本机', enabled: false, peers: [], main_id: '', auto_fetch_mb: 0 };
  else if (path === '/v1/models') body = [{ id: 'default', name: 'Default', model: 'fixture', provider: 'fixture' }];
  else if (path === '/v1/approvals' || path === '/v1/providers') body = [];
  else if (path === '/v1/settings/model-roles') body = {
    version: 1,
    executor: { model_id: '', fallback_model_id: '' },
    fast: { model_id: '', fallback_model_id: '' },
    planner: { model_id: '', fallback_model_id: '' },
  };
  else if (path === '/v1/workspace-roots') body = { roots: [], default: '', recent: [] };
  else if (path.startsWith('/v1/skills') || path === '/v1/skill-definitions' || path === '/v1/mcp/servers' || path === '/v1/mcp/management') body = [];
  else if (path.startsWith('/v1/sessions/does-not-exist/')) {
    status = 404;
    body = { error: { message: 'session not found' } };
  } else if (path.startsWith('/v1/sessions/ses_valid/preferences')) body = { model_id: 'default', approval_mode: 'ask' };
  else if (path.startsWith('/v1/sessions/ses_valid/messages')) body = { messages: [], next_cursor: '' };
  else if (path.startsWith('/v1/sessions/ses_valid/runs')) body = [];
  else if (path.startsWith('/v1/sessions/ses_valid/goal')) body = null;
  else if (path.startsWith('/v1/sessions/ses_valid/worktree')) body = { mode: 'shared', active: false };
  else {
    status = 404;
    body = { error: { message: 'unexpected fixture request: ' + path } };
  }

  request.status = status;
  return response(body, status);
};

async function flush() {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 20)); });
}

async function mount() {
  root = createRoot(container);
  await act(async () => { root!.render(<App />); });
  await flush();
}

async function unmount() {
  if (root) await act(async () => { root!.unmount(); root = undefined; });
}

async function reset(url: string) {
  await unmount();
  localStorage.clear();
  window.history.replaceState(null, '', url);
  sessionRows = [];
  sessionListStatus = 200;
  holdSessions = undefined;
  releaseSessions = undefined;
  requests = [];
  consoleCalls.length = 0;
}

async function click(node: Element | null | undefined) {
  assert.ok(node, 'expected clickable element');
  await act(async () => { (node as HTMLElement).click(); });
  await flush();
}

try {
  await test('an invalid session deep link validates once, avoids dependent 404s, and offers new chat', async () => {
    await reset('/ui/?session=does-not-exist');
    localStorage.setItem('cloud-harness.web-session', validSession.id);
    sessionRows = [validSession];
    await mount();

    const notice = container.querySelector('[data-session-link-state="missing"]');
    assert.ok(notice, 'missing session has a controlled notice');
    assert.equal(notice.getAttribute('role'), 'alert');
    assert.match(notice.textContent!, /对话不存在或已被删除/);
    assert.equal(requests.filter((request) => request.path === '/v1/sessions').length, 1, 'session list is the single validation request');
    assert.equal(requests.filter((request) => request.path.startsWith('/v1/sessions/does-not-exist/')).length, 0, 'no session-scoped request is sent for a missing id');
    assert.equal(requests.filter((request) => request.status === 404).length, 0, 'the invalid link produces no 404 responses');
    assert.deepEqual(consoleCalls, [], 'the invalid link produces no console warnings or errors');

    const newChat = [...notice.querySelectorAll('button')].find((button) => button.textContent?.includes('新建对话'));
    await click(newChat);
    assert.equal(window.location.search, '', 'new chat clears the invalid deep link');
    assert.ok(container.querySelector('.welcome'), 'new chat is a usable fallback');
    assert.equal(requests.filter((request) => request.path.startsWith('/v1/sessions/does-not-exist/')).length, 0);
  });

  await test('a valid session deep link waits for validation before any dependent request', async () => {
    await reset('/ui/?session=ses_valid');
    sessionRows = [validSession];
    let release!: () => void;
    holdSessions = new Promise<void>((resolve) => { release = resolve; });
    releaseSessions = release;
    await mount();

    assert.ok(container.querySelector('[data-session-link-state="loading"]'), 'deep link shows a controlled loading state');
    assert.equal(requests.filter((request) => request.path.startsWith('/v1/sessions/ses_valid/')).length, 0, 'dependent effects stay closed while validation is pending');

    releaseSessions!();
    holdSessions = undefined;
    await flush();

    assert.equal(container.querySelector('[data-session-link-state]'), null, 'validated session leaves the link-status state');
    assert.equal(requests.filter((request) => request.path === '/v1/sessions').length, 1, 'the initial list response validates without a second lookup');
    const validationIndex = requests.find((request) => request.path === '/v1/sessions')!.index;
    const dependent = requests.filter((request) => request.path.startsWith('/v1/sessions/ses_valid/'));
    assert.ok(dependent.length >= 4, 'validated session loads its dependent resources');
    assert.ok(dependent.every((request) => request.index > validationIndex), 'every dependent request follows validation');
    for (const suffix of ['/preferences', '/messages', '/runs', '/goal', '/worktree']) {
      assert.ok(dependent.some((request) => request.path.startsWith('/v1/sessions/ses_valid' + suffix)), 'missing dependent request for ' + suffix);
    }
    assert.equal(requests.filter((request) => request.status === 404).length, 0);
    assert.deepEqual(consoleCalls, []);
  });

  await test('a session-list failure is controlled and does not fan out', async () => {
    await reset('/ui/?session=does-not-exist');
    sessionListStatus = 503;
    await mount();

    const notice = container.querySelector('[data-session-link-state="error"]');
    assert.ok(notice, 'validation failure has a controlled notice');
    assert.equal(notice.getAttribute('role'), 'alert');
    assert.match(notice.textContent!, /无法验证对话/);
    assert.equal(requests.filter((request) => request.path === '/v1/sessions').length, 1);
    assert.equal(requests.filter((request) => request.path.startsWith('/v1/sessions/does-not-exist/')).length, 0);
    assert.equal(requests.filter((request) => request.status === 404).length, 0);
    assert.deepEqual(consoleCalls, []);
  });
} finally {
  await unmount();
  console.error = originalConsoleError;
  console.warn = originalConsoleWarn;
}
