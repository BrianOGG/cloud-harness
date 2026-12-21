import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode, useState } from 'react';
import type { Root } from 'react-dom/client';

const dom = new JSDOM('<!doctype html><div id="root"></div><button id="outside">外部</button>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'Event', 'MouseEvent', 'FormData']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
Object.assign(globalThis, { CSS: { escape: (id: string) => id.replace(/[^\w-]/g, '\\$&') } });
dom.window.HTMLDialogElement.prototype.showModal = function () { this.open = true; };
dom.window.HTMLDialogElement.prototype.close = function () { this.open = false; };
const { createRoot } = await import('react-dom/client');
const { WorkspacePicker } = await import('../src/WorkspacePicker');
const { workspaceDisplay } = await import('../src/workspacePaths');
const { default: App } = await import('../src/App');

const container = document.getElementById('root')!;
const workspace = '/srv/workspace';
const home = '/srv/home';
const projects = '/srv/home/projects';
const alpha = '/srv/home/projects/alpha';
const beta = '/srv/home/projects/beta';
const missing = '/srv/home/projects/missing';

function entry(name: string, path: string, overrides: Record<string, unknown> = {}) {
  return { name, path, hidden: name.startsWith('.'), git: false, symlink: false, selectable: true, ...overrides };
}
function crumb(path: string) {
  return { name: path.split('/').filter(Boolean).at(-1) || '/', path };
}
function listing(path: string, parent: string | undefined, entries: ReturnType<typeof entry>[], selectable = true) {
  const root = path === workspace || path.startsWith(workspace + '/') ? workspace : home;
  const rootLength = root.split('/').filter(Boolean).length;
  const descendants = path.split('/').filter(Boolean).slice(rootLength);
  const crumbs = [crumb(root)];
  let current = root;
  for (const part of descendants) {
    current += '/' + part;
    crumbs.push(crumb(current));
  }
  return { path, parent, crumbs, entries, truncated: false, selectable };
}
const listings = new Map<string, ReturnType<typeof listing>>([
  [alpha, listing(alpha, projects, [])],
  [beta, listing(beta, projects, [])],
  [projects, listing(projects, home, [
    entry('alpha', alpha),
    entry('beta', beta, { git: true }),
    entry('alias', '/srv/home/projects/target', { symlink: true }),
    entry('.secret', '/srv/home/projects/.secret'),
    entry('.blocked', '/srv/home/projects/.blocked', { selectable: false }),
  ])],
  [home, listing(home, undefined, [entry('projects', projects)], false)],
  [workspace, listing(workspace, undefined, [])],
]);
function rootsResponse(recent = [
  { path: alpha, last_used_at: '2026-11-30T12:00:00Z', exists: true },
  { path: missing, last_used_at: '2026-11-30T11:00:00Z', exists: false },
  { path: beta, last_used_at: '2026-11-30T10:00:00Z', exists: true },
]) {
  return {
    roots: [{ path: workspace, label: 'workspace' }, { path: home, label: 'home' }],
    default: workspace,
    recent,
  };
}
let rootsData = rootsResponse();
const dirFailures = new Map<string, { status: number; message: string }>();
const dirRequests: (string | undefined)[] = [];

globalThis.fetch = async (input) => {
  const url = new URL(String(input), 'http://fixture.invalid');
  if (url.pathname === '/v1/workspace-roots') return Response.json(rootsData);
  if (url.pathname === '/v1/workspace-dirs') {
    const path = url.searchParams.get('path') ?? undefined;
    dirRequests.push(path);
    const failure = dirFailures.get(path ?? workspace);
    if (failure) return Response.json({ error: { message: failure.message } }, { status: failure.status });
    const found = listings.get(path ?? workspace);
    if (!found) return Response.json({ error: { message: '工作区目录不存在或不是目录' } }, { status: 404 });
    return Response.json(found);
  }
  throw new Error('Unexpected request: ' + url.pathname);
};

let root: Root | undefined;
let changes: string[] = [];
function Fixture({ initial = '', perRun = false }: { initial?: string; perRun?: boolean }) {
  const [value, setValue] = useState(initial);
  return <WorkspacePicker value={value} perRun={perRun} onChange={(path) => { changes.push(path); setValue(path); }} />;
}
async function flush(ms = 0) {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, ms)); });
}
async function mountPicker(props: Parameters<typeof Fixture>[0] = {}) {
  if (root) await act(async () => root!.unmount());
  changes = [];
  root = createRoot(container);
  await act(async () => { root!.render(<StrictMode><Fixture {...props} /></StrictMode>); });
  await flush();
}
async function click(element: Element) {
  await act(async () => { (element as HTMLElement).click(); });
  await flush();
}
async function key(value: string, target: Element | Document = document.activeElement ?? document) {
  const event = new dom.window.KeyboardEvent('keydown', { key: value, bubbles: true, cancelable: true });
  await act(async () => { target.dispatchEvent(event); });
  await flush();
  return event.defaultPrevented;
}
async function setInput(element: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = element instanceof dom.window.HTMLTextAreaElement ? dom.window.HTMLTextAreaElement.prototype : dom.window.HTMLInputElement.prototype;
  await act(async () => {
    Object.getOwnPropertyDescriptor(proto, 'value')!.set!.call(element, value);
    element.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await flush();
}
const chip = () => container.querySelector<HTMLButtonElement>('.workspace-chip')!;
const popover = () => document.querySelector<HTMLElement>('.workspace-popover');
const menuItems = () => [...document.querySelectorAll<HTMLButtonElement>('.workspace-popover [role^="menuitem"]')];
const menuItemFor = (path: string) => menuItems().find((item) => item.title === path);
const dialog = () => document.querySelector<HTMLDialogElement>('dialog.workspace-browser');
const rows = () => [...document.querySelectorAll<HTMLButtonElement>('.workspace-row')];
const row = (name: string) => rows().find((item) => item.querySelector('.workspace-row-name')?.textContent === name);
const pathInput = () => document.querySelector<HTMLInputElement>('.workspace-path-form input')!;
const footerSelect = () => document.querySelector<HTMLButtonElement>('.workspace-browser-actions button:last-child')!;
const buttonWithText = (text: string) => [...document.querySelectorAll<HTMLButtonElement>('button')].find((item) => item.textContent === text);

try {
  await test('chip default selection prefers the first existing recent directory and falls back to default', async () => {
    dirFailures.clear();
    rootsData = rootsResponse();
    await mountPicker();
    assert.deepEqual(changes, [alpha]);
    assert.equal(chip().textContent?.includes('alpha'), true);
    assert.equal(chip().title, alpha);
    assert.equal(chip().getAttribute('aria-label'), `工作区：${alpha}`);

    rootsData = rootsResponse([{ path: missing, last_used_at: '2026-11-30T11:00:00Z', exists: false }]);
    await mountPicker();
    assert.deepEqual(changes, [workspace]);
    assert.equal(chip().title, workspace);

    const ambiguous = workspaceDisplay('/srv/one/app', ['/srv/one/app', '/srv/two/app']);
    assert.equal(ambiguous.name, 'one/app');
    assert.equal(workspaceDisplay('/srv/one/project', ['/srv/one/project', '/srv/two/app']).name, 'project');
  });

  await test('popover lists recent, missing, default, and browse entries with keyboard selection and Escape focus return', async () => {
    rootsData = rootsResponse();
    await mountPicker();
    await click(chip());
    assert.ok(popover());
    assert.doesNotMatch(popover()!.textContent!, /最近使用|默认工作区|隔离工作树/);
    assert.ok(menuItemFor(alpha));
    assert.ok(menuItemFor(beta));
    assert.ok(menuItemFor(workspace));
    const absent = menuItemFor(missing)!;
    assert.equal(absent.disabled, true);
    assert.match(absent.textContent!, /已不存在/);
    assert.ok(menuItems().some((item) => item.textContent === '选择文件夹…'));
    assert.equal(document.activeElement, menuItemFor(alpha));

    await key('ArrowDown');
    assert.equal(document.activeElement, menuItemFor(beta));
    await key('Enter');
    assert.equal(changes.at(-1), beta);
    assert.equal(popover(), null);
    assert.equal(document.activeElement, chip());

    await click(chip());
    assert.ok(popover());
    assert.equal(await key('Escape'), true);
    assert.equal(popover(), null);
    assert.equal(document.activeElement, chip());
  });

  await test('browse dialog navigates crumbs, rows, parent and paths, filters hidden entries, and disables non-selectable targets', async () => {
    rootsData = rootsResponse();
    dirFailures.clear();
    dirRequests.length = 0;
    await mountPicker();
    await click(chip());
    await click(menuItems().find((item) => item.textContent === '选择文件夹…')!);
    assert.ok(dialog());
    await flush();
    assert.equal(pathInput().value, alpha);
    assert.deepEqual([...document.querySelectorAll('.workspace-crumbs button')].map((item) => item.textContent), ['home', 'projects', 'alpha']);

    await click([...document.querySelectorAll<HTMLButtonElement>('.workspace-crumbs button')].find((item) => item.textContent === 'projects')!);
    assert.equal(pathInput().value, projects);
    assert.ok(row('alpha'));
    await key('Enter', row('alpha')!);
    assert.equal(pathInput().value, alpha);
    await click(buttonWithText('上一级')!);
    assert.equal(pathInput().value, projects);

    assert.equal(row('.secret'), undefined);
    await click(document.querySelector<HTMLButtonElement>('.workspace-switch')!);
    assert.ok(row('.secret'));
    assert.ok(row('beta')!.textContent?.includes('Git'));
    assert.ok(row('alias')!.textContent?.includes('链接'));
    await setInput(document.querySelector<HTMLInputElement>('.workspace-filter input')!, 'b');
    assert.ok(row('beta'));
    assert.equal(row('alpha'), undefined);
    await setInput(document.querySelector<HTMLInputElement>('.workspace-filter input')!, '');
    assert.ok(row('alpha'));

    await click([...document.querySelectorAll<HTMLButtonElement>('.workspace-roots button')].find((item) => item.textContent === 'home')!);
    assert.equal(pathInput().value, home);
    assert.equal(footerSelect().disabled, true);
    assert.match(document.querySelector('.workspace-select-reason')!.textContent!, /此目录不能作为工作区/);

    for (const [path, status, pattern] of [
      ['/missing', 404, /目录不存在或不是目录/],
      ['/outside', 403, /目录不在允许范围内/],
      ['relative', 400, /路径无效/],
    ] as const) {
      dirFailures.set(path, { status, message: status === 404 ? '工作区目录不存在或不是目录' : status === 403 ? '工作区目录不在允许范围内' : '工作区路径无效' });
      await setInput(pathInput(), path);
      await act(async () => { document.querySelector<HTMLFormElement>('.workspace-path-form')!.requestSubmit(); });
      await flush();
      assert.match(document.querySelector('.workspace-inline-error')!.textContent!, pattern);
      assert.equal(pathInput().getAttribute('aria-invalid'), 'true');
    }

    await setInput(pathInput(), projects);
    await act(async () => { document.querySelector<HTMLFormElement>('.workspace-path-form')!.requestSubmit(); });
    await flush();
    assert.equal(document.querySelector('.workspace-inline-error'), null);
    await click(row('.blocked')!);
    assert.equal(row('.blocked')!.getAttribute('aria-selected'), 'true');
    assert.equal(footerSelect().disabled, true);
    assert.match(document.querySelector('.workspace-select-reason')!.textContent!, /此目录不能作为工作区/);
    await click(row('beta')!);
    assert.equal(footerSelect().disabled, false);
    await click(footerSelect());
    assert.equal(changes.at(-1), beta);
    assert.equal(dialog(), null);
    assert.equal(document.activeElement, chip());
    assert.ok(dirRequests.includes(alpha));
  });

  await test('filtered and hidden selections never revive; only validated paths allow creation', async () => {
    await mountPicker({ initial: projects });
    await click(chip());
    await click(buttonWithText('选择文件夹…')!);
    await click(row('alpha')!);
    assert.match(footerSelect().textContent!, /alpha/);
    const filter = document.querySelector<HTMLInputElement>('.workspace-filter input')!;
    await setInput(filter, 'b');
    assert.equal(footerSelect().title, projects);
    await setInput(filter, '');
    assert.equal(row('alpha')!.getAttribute('aria-selected'), 'false');
    const hidden = document.querySelector<HTMLButtonElement>('.workspace-switch')!;
    await click(hidden);
    await click(row('.secret')!);
    await click(hidden);
    assert.equal(footerSelect().title, projects);
    const create = document.querySelector<HTMLButtonElement>('[aria-label="新建文件夹"]')!;
    await click(create);
    assert.ok(document.querySelector('.workspace-create'));
    await setInput(pathInput(), missing);
    assert.equal(document.querySelector('.workspace-create'), null);
    assert.ok(create.disabled);
    await click(footerSelect());
    assert.ok(create.disabled);
    await click(document.querySelector<HTMLButtonElement>('[aria-label="进入 beta"]')!);
    assert.equal(pathInput().value, beta);
    assert.equal(create.disabled, false);
  });

  await test('confirm validates the typed path instead of accepting a previous folder or row', async () => {
    dirFailures.clear();
    await mountPicker({ initial: projects });
    await click(chip());
    await click(buttonWithText('选择文件夹…')!);
    await click(row('alpha')!);
    await setInput(pathInput(), missing);
    await click(footerSelect());
    assert.ok(dialog());
    assert.deepEqual(changes, []);
    assert.match(document.querySelector('.workspace-inline-error')!.textContent!, /不存在/);
    await setInput(pathInput(), home);
    await click(footerSelect());
    assert.equal(footerSelect().disabled, true);
    assert.deepEqual(changes, []);
    await setInput(pathInput(), beta);
    await click(footerSelect());
    assert.deepEqual(changes, [beta]);
    assert.equal(dialog(), null);
  });

  await test('editing the path supersedes pending navigation and confirmation', async () => {
    await mountPicker({ initial: projects });
    await click(chip());
    await click(buttonWithText('选择文件夹…')!);
    const original = globalThis.fetch;
    let finish!: (response: Response) => void;
    globalThis.fetch = () => new Promise<Response>(resolve => { finish = resolve; });
    try {
      await setInput(pathInput(), alpha);
      await click(footerSelect());
      await setInput(pathInput(), beta);
      await act(async () => finish(Response.json(listings.get(alpha))));
      await flush();
      assert.equal(pathInput().value, beta);
      assert.deepEqual(changes, []);
    } finally {
      globalThis.fetch = original;
    }
    await click(footerSelect());
    assert.deepEqual(changes, [beta]);
  });

  await test('per-run mode disables the picker and shows a read-only note', async () => {
    rootsData = rootsResponse();
    await mountPicker({ perRun: true });
    assert.equal(chip().disabled, true);
    assert.match(container.textContent!, /每次运行独立工作树/);
  });
} finally {
  if (root) await act(async () => root!.unmount());
  root = undefined;
}

type RecordedRequest = { path: string; method: string; body: string };
async function mountApp({ existingMissing = false, createStatus = 201 }: { existingMissing?: boolean; createStatus?: number } = {}) {
  if (root) await act(async () => root!.unmount());
  localStorage.clear();
  window.history.replaceState(null, '', '/ui/');
  const requests: RecordedRequest[] = [];
  const now = '2026-11-30T12:00:00Z';
  const missingSession = { id: 'ses_gone', workspace: missing, workspace_exists: false, created_at: now, updated_at: now, run_count: 0 };
  if (existingMissing) localStorage.setItem('cloud-harness.web-session', missingSession.id);
  globalThis.fetch = async (input, init) => {
    const url = new URL(String(input), 'http://fixture.invalid');
    const method = init?.method ?? 'GET';
    const body = String(init?.body ?? '');
    requests.push({ path: url.pathname + url.search, method, body });
    const error = (status: number, message: string) => Response.json({ error: { message } }, { status });
    if (url.pathname === '/healthz') return Response.json({ status: 'ok', provider: 'fixture' });
    if (url.pathname === '/v1/models') return Response.json([{ id: 'default', name: '默认模型', model: 'fixture', provider: 'fixture' }]);
    if (url.pathname === '/v1/skills') return Response.json([]);
    if (url.pathname === '/v1/workspace-roots') return Response.json(rootsData);
    if (url.pathname === '/v1/sessions') {
      if (method === 'POST') {
        if (createStatus !== 201) return error(createStatus, createStatus === 404 ? '工作区目录不存在或不是目录' : '工作区请求失败');
        return Response.json({ id: 'ses_new' }, { status: 201 });
      }
      return Response.json(existingMissing ? [missingSession] : []);
    }
    if (url.pathname.endsWith('/preferences')) return Response.json({ model_id: 'default', approval_mode: 'ask' });
    if (url.pathname.endsWith('/worktree')) return Response.json({ mode: 'shared', active: false });
    if (url.pathname.endsWith('/runs')) {
      if (method === 'POST') {
        if (existingMissing) return error(409, `工作区目录不存在：${missing}`);
        return Response.json({ id: 'run_new', session_id: existingMissing ? missingSession.id : 'ses_new', status: 'COMPLETED', final_answer: '完成', version: 1, budget: {} }, { status: 201 });
      }
      return Response.json([]);
    }
    if (url.pathname.includes('/messages')) return Response.json({ messages: [], next_cursor: '' });
    if (url.pathname === '/v1/approvals') return Response.json([]);
    throw new Error('Unexpected app request: ' + url.pathname);
  };
  root = createRoot(container);
  await act(async () => { root!.render(<StrictMode><App /></StrictMode>); });
  await flush(10);
  return { requests };
}
async function typeDraft(text: string) {
  await setInput(document.querySelector<HTMLTextAreaElement>('.composer textarea')!, text);
}
async function sendDraft() {
  await click(document.querySelector<HTMLButtonElement>('.composer [aria-label="发送"]')!);
  await flush(20);
}

await test('new conversation sends the selected workspace, keeps drafts after creation errors, and omits the old worktree selector', async () => {
  rootsData = rootsResponse();
  const { requests } = await mountApp();
  await flush();
  assert.equal(chip().title, alpha);
  const trayText = document.querySelector('.tray-top')!.textContent || '';
  assert.doesNotMatch(trayText, /当前工作区|隔离工作树/);
  assert.equal(document.querySelector('.tray-top select, .tray-top datalist'), null);
  await typeDraft('检查这个目录');
  await sendDraft();
  const creation = requests.find((request) => request.path === '/v1/sessions' && request.method === 'POST');
  assert.ok(creation);
  assert.deepEqual(JSON.parse(creation!.body), { workspace: alpha });
  assert.equal(requests.some((request) => request.path.includes('workspace_mode=isolated')), false);
  await act(async () => root!.unmount());
  root = undefined;

  await mountApp({ createStatus: 404 });
  await flush();
  await typeDraft('不要丢失这条草稿');
  await sendDraft();
  const flash = document.querySelector('.flash')!;
  assert.match(flash.textContent!, /新建对话失败：工作区目录不存在或不是目录/);
  assert.equal(document.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '不要丢失这条草稿');
  await act(async () => root!.unmount());
  root = undefined;
});

await test('isolation starts from the default Git root without sending a conflicting workspace', async () => {
  rootsData = rootsResponse();
  const { requests } = await mountApp();
  await click(chip());
  await click(menuItemFor(workspace)!);
  const isolation = document.querySelector<HTMLButtonElement>('button[aria-label="新建隔离工作树"]')!;
  assert.equal(isolation.getAttribute('aria-pressed'), 'false');
  await click(isolation);
  assert.equal(isolation.getAttribute('aria-pressed'), 'true');
  assert.match(chip().textContent!, /隔离工作树/);
  assert.equal(chip().title, workspace);
  await typeDraft('隔离任务');
  await sendDraft();
  const creation = requests.find(request => request.method === 'POST' && request.path.startsWith('/v1/sessions'));
  assert.equal(creation?.path, '/v1/sessions?workspace_mode=isolated');
  assert.equal(creation.body, '');
  await act(async () => root!.unmount());
  root = undefined;
});

await test('missing session directories render a warning and the 409 guidance while preserving the draft', async () => {
  await mountApp({ existingMissing: true });
  await flush();
  const directory = document.querySelector('.session-directory')!;
  assert.match(directory.textContent!, /工作区目录不存在/);
  assert.equal(directory.getAttribute('title'), missing);
  assert.ok(document.querySelector('[aria-label^="复制工作区路径"]'));
  await typeDraft('这条消息应该保留');
  await sendDraft();
  const flash = document.querySelector('.flash')!;
  assert.match(flash.textContent!, /工作区目录不存在：\/srv\/home\/projects\/missing/);
  assert.match(flash.textContent!, /请新建对话并选择其他文件夹/);
  assert.equal(document.querySelector<HTMLTextAreaElement>('.composer textarea')!.value, '这条消息应该保留');
  await act(async () => root!.unmount());
  root = undefined;
  dom.window.close();
});
