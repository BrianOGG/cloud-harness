import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import type { HarnessEvent, RunView } from '../src/api';
import type { TurnActions } from '../src/Chat';
import type { TurnProps } from '../src/turnProps';
import type { TranscriptTurn } from '../src/transcript';
import type { LiveReply } from '../src/timeline';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/' });
for (const key of ['window', 'document', 'localStorage'] as const) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key] });
}

const { api } = await import('../src/api');
const { sameTurnProps } = await import('../src/turnProps');
const { Markdown } = await import('../src/Markdown');
const { startVisiblePolling } = await import('../src/polling');

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}

function visibility(value: DocumentVisibilityState): void {
  Object.defineProperty(document, 'visibilityState', { configurable: true, value });
  document.dispatchEvent(new dom.window.Event('visibilitychange'));
}

await test('turn memo comparison ignores other runs but observes its own render inputs', () => {
  const run = { id: 'run_a', session_id: 'ses_perf', status: 'COMPLETED', budget: { used_tool_calls: 0 }, version: 1 } as RunView;
  const turn: TranscriptTurn = {
    id: 'run:run_a', root: run, runs: [run], messages: [], conversation: [], process: [],
    replyMessages: [], intermediateReplies: [], toolCalls: 0, approvals: 0,
  };
  const actions: TurnActions = { respond() {}, addBudget() {}, cancel() {}, inspect() {}, focusAnswer() {}, loadEvents() {} };
  const event: HarnessEvent = { seq: 1, type: 'model.completed', data: '{}' };
  const live: LiveReply = { segments: [{ key: 'live-0', text: 'hello', state: 'streaming' }], nextKey: 1 };
  const base: TurnProps = { turn, actions, events: { run_a: [event] }, live: {}, acting: { run_a: false } };

  assert.equal(sameTurnProps(base, {
    ...base,
    events: { ...base.events, run_b: [event] },
    live: { run_b: live },
    acting: { run_a: false, run_b: true },
  }), true, 'unrelated run updates must not rerender this turn');
  assert.equal(sameTurnProps(base, { ...base, live: { run_a: live } }), false);
  assert.equal(sameTurnProps(base, { ...base, events: { run_a: [...base.events.run_a] } }), false);
  assert.equal(sameTurnProps(base, { ...base, acting: { run_a: true } }), false);
  assert.equal(sameTurnProps(base, { ...base, canRetry: true }), false);
  assert.equal(sameTurnProps(base, { ...base, turn: { ...turn } }), false);
});

await test('Markdown keeps parser configuration stable and exports a memo boundary', () => {
  const source = readFileSync(new URL('../src/Markdown.tsx', import.meta.url), 'utf8');
  assert.ok(source.includes('const REMARK_PLUGINS = [remarkGfm, remarkWorkspaceLinks];'));
  assert.match(source, /const MARKDOWN_COMPONENTS =/);
  assert.match(source, /const REPLY_MARKDOWN_COMPONENTS =/);
  assert.equal((Markdown as unknown as { $$typeof?: symbol }).$$typeof, Symbol.for('react.memo'));
});

await test('heavy panels are lazy import boundaries', () => {
  const app = readFileSync(new URL('../src/App.tsx', import.meta.url), 'utf8');
  const browser = readFileSync(new URL('../src/BrowserEntry.tsx', import.meta.url), 'utf8');
  assert.match(app, /lazy\(\(\) => import\('\.\/Settings'\)/);
  assert.match(app, /lazy\(\(\) => import\('\.\/RunChanges'\)/);
  assert.match(browser, /lazy\(\(\) => import\('\.\/WorkspaceFilesPanel'\)/);
  assert.match(browser, /lazy\(\(\) => import\('\.\/WorkspaceTerminalPanel'\)/);
});

await test('visible polling has no hidden timer and catches up once on return', async t => {
  const descriptor = Object.getOwnPropertyDescriptor(document, 'visibilityState');
  t.mock.timers.enable({ apis: ['setInterval'] });
  let calls = 0;
  try {
    visibility('hidden');
    const stop = startVisiblePolling(() => { calls += 1; }, 100, { immediate: true });
    try {
      t.mock.timers.tick(500);
      assert.equal(calls, 0, 'hidden pages must not run immediate or timed polls');
      visibility('visible');
      assert.equal(calls, 1, 'returning to the page catches up once');
      await Promise.resolve();
      t.mock.timers.tick(100);
      await Promise.resolve();
      t.mock.timers.tick(100);
      await Promise.resolve();
      assert.equal(calls, 3);
      visibility('hidden');
      t.mock.timers.tick(500);
      assert.equal(calls, 3, 'hiding clears the active interval');
      visibility('visible');
      assert.equal(calls, 4);
    } finally {
      stop();
    }
    t.mock.timers.tick(500);
    assert.equal(calls, 4, 'cleanup removes the listener and timer');
  } finally {
    if (descriptor) Object.defineProperty(document, 'visibilityState', descriptor);
    else delete (document as unknown as { visibilityState?: DocumentVisibilityState }).visibilityState;
  }
});

await test('visible polling honors an initial delay before starting its cadence', async t => {
  const descriptor = Object.getOwnPropertyDescriptor(document, 'visibilityState');
  t.mock.timers.enable({ apis: ['setTimeout', 'setInterval'] });
  let calls = 0;
  try {
    visibility('visible');
    const stop = startVisiblePolling(() => { calls += 1; }, 100, { immediate: true, initialDelayMs: 50 });
    try {
      t.mock.timers.tick(49);
      assert.equal(calls, 0);
      t.mock.timers.tick(1);
      assert.equal(calls, 1);
      await Promise.resolve();
      await Promise.resolve();
      t.mock.timers.tick(100);
      assert.equal(calls, 2);
    } finally {
      stop();
    }
  } finally {
    if (descriptor) Object.defineProperty(document, 'visibilityState', descriptor);
    else delete (document as unknown as { visibilityState?: DocumentVisibilityState }).visibilityState;
  }
});

await test('non-repeating visibility checks never start an inactive poll timer', async t => {
  const descriptor = Object.getOwnPropertyDescriptor(document, 'visibilityState');
  t.mock.timers.enable({ apis: ['setInterval'] });
  let calls = 0;
  try {
    visibility('visible');
    const stop = startVisiblePolling(() => { calls += 1; }, 100, { immediate: true, repeat: false });
    try {
      await Promise.resolve();
      t.mock.timers.tick(500);
      assert.equal(calls, 1);
      visibility('hidden');
      visibility('visible');
      assert.equal(calls, 2, 'a foreground return still refreshes an inactive capability check');
      t.mock.timers.tick(500);
      assert.equal(calls, 2);
    } finally {
      stop();
    }
  } finally {
    if (descriptor) Object.defineProperty(document, 'visibilityState', descriptor);
    else delete (document as unknown as { visibilityState?: DocumentVisibilityState }).visibilityState;
  }
});

await test('visible polling serializes slow async callbacks', async t => {
  const descriptor = Object.getOwnPropertyDescriptor(document, 'visibilityState');
  t.mock.timers.enable({ apis: ['setInterval'] });
  let active = 0;
  let maxActive = 0;
  let calls = 0;
  const releases: Array<() => void> = [];
  try {
    visibility('visible');
    const stop = startVisiblePolling(async () => {
      calls += 1;
      active += 1;
      maxActive = Math.max(maxActive, active);
      await new Promise<void>(resolve => releases.push(resolve));
      active -= 1;
    }, 100, { immediate: true });
    try {
      t.mock.timers.tick(500);
      assert.equal(calls, 1);
      assert.equal(maxActive, 1);
      releases.shift()!();
      await Promise.resolve();
      await Promise.resolve();
      t.mock.timers.tick(100);
      assert.equal(calls, 2);
      releases.shift()!();
      await Promise.resolve();
    } finally {
      stop();
    }
  } finally {
    if (descriptor) Object.defineProperty(document, 'visibilityState', descriptor);
    else delete (document as unknown as { visibilityState?: DocumentVisibilityState }).visibilityState;
  }
});

await test('preview port discovery caches results, deduplicates flights, and supports fresh scans', async t => {
  let now = 1_000_000;
  t.mock.method(Date, 'now', () => now);
  const requests: string[] = [];
  let activePort = 0;
  t.mock.method(globalThis, 'fetch', async (input: RequestInfo | URL) => {
    const url = String(input);
    requests.push(url);
    if (url.includes('/v1/preview/target')) {
      activePort = 8000;
      return json({ enabled: true, active_port: activePort, active_path: '/', listening_ports: [] });
    }
    if (url.includes('/v1/preview/ports')) {
      return json({ enabled: true, active_port: activePort, active_path: '/', listening_ports: [] });
    }
    throw new Error('Unexpected request: ' + url);
  });

  const first = await api.previewPorts('ses_cache');
  assert.equal(first.active_port, 0);
  await api.previewPorts('ses_cache');
  assert.equal(requests.length, 1, 'repeat discovery within the TTL is served locally');

  now += 10_001;
  await api.previewPorts('ses_cache');
  assert.equal(requests.length, 2, 'expired discovery refreshes');

  await api.previewPorts('ses_cache', undefined, { fresh: true });
  assert.equal(requests.length, 3, 'manual scan bypasses the cache');

  const selected = await api.previewSetTarget(8000, '/', 'ses_cache');
  assert.equal(selected.active_port, 8000);
  const cachedSelection = await api.previewPorts('ses_cache');
  assert.equal(cachedSelection.active_port, 8000);
  assert.equal(requests.length, 4, 'target changes seed the cache with authoritative state');

  let release!: (response: Response) => void;
  let flights = 0;
  t.mock.method(globalThis, 'fetch', async () => {
    flights += 1;
    return new Promise<Response>(resolve => { release = resolve; });
  });
  const one = api.previewPorts('ses_inflight');
  const two = api.previewPorts('ses_inflight');
  assert.equal(flights, 1, 'concurrent discovery calls share one request');
  release(json({ enabled: true, active_port: 5173, active_path: '/', listening_ports: [] }));
  assert.deepEqual(await Promise.all([one, two]), [
    { enabled: true, active_port: 5173, active_path: '/', listening_ports: [] },
    { enabled: true, active_port: 5173, active_path: '/', listening_ports: [] },
  ]);

  const controller = new AbortController();
  const aborted = api.previewPorts('ses_abort', controller.signal);
  controller.abort();
  await assert.rejects(aborted, /abort/i);
  release(json({ enabled: true, active_port: 0, active_path: '/', listening_ports: [] }));
  await Promise.resolve();
  await Promise.resolve();
});

dom.window.close();
