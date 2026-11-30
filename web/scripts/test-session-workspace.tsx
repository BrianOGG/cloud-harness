import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';
import { api } from '../src/api';

const dom = new JSDOM('<div id="root"></div>', { url: 'http://fixture.invalid/ui/' });
installRadixTestGlobals(dom);
Object.assign(globalThis, { window: dom.window, document: dom.window.document, localStorage: dom.window.localStorage, IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { SessionWorkspace, WorkspaceChoice } = await import('../src/SessionWorkspace');

await test('choose an isolated conversation and review, retain, and confirm its disposal', async () => {
  const container = document.getElementById('root')!;
  const root = createRoot(container);
  const path = '/v1/sessions/ses_1/worktree';
  const saved = { mode: 'isolated', base_sha: 'a'.repeat(40), branch: 'cloud-harness/ses_1', worktree_path: '/work/ses_1', state: 'ready', test_result: '上次测试通过', active: false };
  const actions: string[] = [];
  let blocked = false;
  const onBlocked = (id: string, value: boolean) => { assert.equal(id, 'ses_1'); blocked = value; };
  globalThis.fetch = async (url, init) => {
    if (url === '/v1/sessions?workspace_mode=isolated') {
      assert.equal(init?.method, 'POST');
      return Response.json({ id: 'ses_1' });
    }
    if (url === path + '/diff') return Response.json({ diff: '+change', truncated: false });
    assert.equal(url, path);
    if (init?.method === 'POST') {
      const body = JSON.parse(String(init.body));
      actions.push(body.action);
      assert.equal(body.confirm, body.action !== 'retain');
      saved.state = body.action === 'discard' ? 'discarded' : 'retained';
    }
    return Response.json(saved);
  };
  const button = (text: string) => {
    const result = [...container.querySelectorAll('button')].find(el => el.textContent === text);
    assert.ok(result, text);
    return result;
  };
  try {
    let created = '';
    await act(async () => root.render(<WorkspaceChoice mode="shared" disabled={false} onChange={async mode => { created = (await api.createSession(mode)).id; }} />));
    const choice = container.querySelector<HTMLButtonElement>('.select-trigger')!;
    assert.equal(choice.dataset.value, 'shared');
    await act(async () => choice.click());
    await act(async () => document.querySelector<HTMLButtonElement>('.select-option[data-value="isolated"]')!.click());
    assert.equal(created, 'ses_1');
    const render = async (busy: boolean) => act(async () => root.render(<SessionWorkspace sessionId={created} busy={busy} onBlocked={onBlocked} />));
    await render(true);
    assert.equal(button('丢弃').disabled, true);
    await render(false);
    assert.match(container.textContent!, /aaaaaaaaaaaa/);
    assert.match(container.textContent!, /上次测试通过/);
    await act(async () => button('审阅差异').click());
    assert.equal(container.querySelector('pre')?.textContent, '+change');
    await act(async () => button('保留').click());
    assert.match(container.querySelector('summary')!.textContent!, /已保留/);
    await act(async () => button('丢弃').click());
    await act(async () => button('取消').click());
    assert.deepEqual(actions, ['retain']);
    await act(async () => button('丢弃').click());
    await act(async () => button('确认丢弃').click());
    assert.deepEqual(actions, ['retain', 'discard']);
    assert.equal(blocked, true);
    assert.match(container.textContent!, /已丢弃/);
  } finally {
    await act(async () => root.unmount());
    dom.window.close();
  }
});
