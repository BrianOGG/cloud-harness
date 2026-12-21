import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { fetchWithToken, type RunView, type SessionMessage, type SessionView } from '../src/api';
import { botApi, hostOrigin, type BotConfig, type FeedMessage } from '../src/botApi';
import { oldestTopic, botTimeline } from '../src/botTimeline';
import { hostChoices, navigateHost } from '../src/useHosts';
import { HTTP_TOKEN_KEY, clientToken, restoreClientToken } from '../src/credentials';

const dom = new JSDOM('', { url: 'https://dev.example/ui/?session=private#settings' });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, localStorage: dom.window.localStorage });

await test('host picker only navigates to a clean origin, without session data, tokens or a referrer', t => {
  assert.equal(hostOrigin('https://other.example/ui/'), 'https://other.example');
  assert.equal(hostOrigin('http://127.0.0.1:3000'), 'http://127.0.0.1:3000');
  for (const input of ['javascript:alert(1)', '//host', 'https://host?token=test', 'https://a:b@host/', 'https://host/#bad', 'http://host', 'https://host/path']) {
    assert.equal(hostOrigin(input), '');
  }
  const target = { name: 'other', url: 'https://other.example', id: 'id /?#' };
  const hosts = hostChoices({ id: 'self', peers: [target] } as BotConfig, [target, { ...target, id: 'bad', url: 'javascript:test' }], window.location.origin);
  assert.equal(hosts.length, 2);
  const visits: string[] = [];
  t.mock.method(dom.window.HTMLAnchorElement.prototype, 'click', function (this: HTMLAnchorElement) {
    assert.match(this.rel, /noreferrer/);
    visits.push(this.href);
  });
  navigateHost(target);
  navigateHost(target, true);
  navigateHost(target, false, 'main');
  assert.deepEqual(visits, [
    'https://other.example/ui/',
    'https://other.example/ui/#bot=id%20%2F%3F%23',
    'https://other.example/ui/#work=id+%2F%3F%23&main=main',
  ]);
});

await test('legacy bearer migrates out of Web Storage, API requests refuse redirects, remote device mutations are blocked', async t => {
  localStorage.setItem(HTTP_TOKEN_KEY, 'sample-client');
  await restoreClientToken();
  assert.equal(clientToken(), 'sample-client');
  assert.equal(localStorage.getItem(HTTP_TOKEN_KEY), null);
  const network = t.mock.method(globalThis, 'fetch', async () => new Response(null, { status: 204 }));
  await assert.rejects(botApi.revoke('one'));
  await assert.rejects(botApi.createDevice('one', 'approve'));
  assert.throws(() => fetchWithToken('//other.example/v1/private'));
  assert.throws(() => fetchWithToken('https://other.example'));
  assert.equal(network.mock.callCount(), 0);
  const task = { id: 'task 1/?', host_id: 'other' };
  await botApi.task(task, { action: 'approve', approval_id: 'ask1', token: 'sample-approval' });
  await botApi.task(task, { action: 'deny', approval_id: 'ask1', token: 'sample-approval' });
  await botApi.task({ ...task, host_id: 'local' }, { action: 'approve', approval_id: 'ask1', token: '' });
  await botApi.task(task, { action: 'cancel' });
  await botApi.task(task, { action: 'answer', text: '回复' });
  await botApi.task(task, { action: 'append', text: '补充' });
  await botApi.fetchFile('item /?#');
  for (const [index, call] of network.mock.calls.entries()) {
    const [path, init] = call.arguments;
    assert.equal(path, index === 6 ? '/v1/bot/files/item%20%2F%3F%23' : '/v1/bot/tasks/task%201%2F%3F');
    assert.equal(init?.method, 'POST');
    assert.equal(init?.redirect, 'error');
    assert.equal(init?.mode, 'same-origin');
    assert.equal(new Headers(init?.headers).get('Authorization'), 'Bearer sample-client');
    assert.equal(new Headers(init?.headers).get('X-Approval-Token'), index < 2 ? 'sample-approval' : null);
    assert.doesNotMatch(String(init?.body), /sample-approval/);
    if (!index) assert.deepEqual(JSON.parse(String(init?.body)), { action: 'approve', approval_id: 'ask1' });
  }
});

await test('active oldest topic and bot timeline isolate developer chats, preserve finals and merge updated feed by identity and time', () => {
  const stamp = (n: number) => '2026-01-01T00:00:00.00000000' + n + 'Z';
  const row = (id: string, n: number) => ({ id, created_at: stamp(n), bot: true } as SessionView);
  const oldest = { ...row('oldest', 1), created_at: '2025-11-01T01:00:00Z' };
  assert.equal(oldestTopic([row('recent', 7), oldest, { ...oldest, bot: false }, { ...oldest, archived_at: stamp(8) }]), oldest);
  assert.equal(oldestTopic([row('recent', 7), row('first', 1)])?.id, 'first');
  const root = { id: 'r', status: 'COMPLETED', final_answer: '最终', budget: { used_tool_calls: 1 } } as RunView;
  const msg = (id: string, n: number, content: string) => ({ id, run_id: 'r', role: 'assistant', kind: 'response', content, created_at: stamp(n) } as SessionMessage);
  const feed = (id: string, n: number, text: string) => ({ id, run_id: 'r', created_at: stamp(n), text } as FeedMessage);
  const items = botTimeline([{ ...msg('input', 1, '问题'), role: 'user', kind: 'input' }, msg('partial', 2, '中间过程'), msg('final', 4, '最终')], [root],
    [feed('result', 7, '最终'), feed('task', 3, '初始'), feed('task', 3, '更新')]);
  assert.deepEqual(items.map(item => item.id), ['input', 'feed:task', 'answer:r', 'feed:result']);
  assert.equal(items[1].feed?.text, '更新');
  assert.equal(items[2].answer, '最终');
});

await test('local device issuance uses scope, revocation uses id, and one-time credentials stay out of storage', async t => {
  dom.reconfigure({ url: 'http://127.0.0.1:8080/ui/' });
  const one = { id: 'd/a', scope: 'dispatch', name: '测试主机' } as const;
  const network = t.mock.method(globalThis, 'fetch', async (path: string, init: RequestInit) => {
    assert.equal(init.cache, 'no-store');
    if (init.method === 'DELETE') {
      assert.equal(path, '/v1/devices/d%2Fa');
      return new Response(null, { status: 204 });
    }
    assert.equal(path, '/v1/devices');
    if (init.method === 'POST') {
      assert.deepEqual(JSON.parse(String(init.body)), { name: one.name, scope: one.scope });
      return Response.json({ ...one, token: 'one-time' });
    }
    return Response.json([one]);
  });
  assert.equal((await botApi.createDevice(one.name, one.scope)).token, 'one-time');
  assert.deepEqual(await botApi.devices(new AbortController().signal), [one]);
  await botApi.revoke(one.id);
  assert.equal(network.mock.callCount(), 3);
  assert.doesNotMatch(JSON.stringify(localStorage), /one-time/);
});
