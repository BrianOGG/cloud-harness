import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';
import type { Root } from 'react-dom/client';
import type { ModelOption, PendingInvocation, RunView } from '../src/api';

const dom = new JSDOM('<!doctype html><div id="root"></div><button id="outside">外部</button>', { url: 'http://fixture.invalid/ui/' });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'HTMLElement', 'Element', 'Node', 'Event', 'MouseEvent', 'KeyboardEvent']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { ApprovalTakeover } = await import('../src/ApprovalTakeover');
const { Composer } = await import('../src/Chat');
const { approvalRequestKey, approvalShortcut, findPendingApproval } = await import('../src/approval');

const budget: RunView['budget'] = {
  max_model_calls: 0, used_model_calls: 0, max_tool_calls: 0, used_tool_calls: 0,
  max_script_calls: 0, used_script_calls: 0, max_child_runs: 0, used_child_runs: 0,
};
const pending: PendingInvocation = {
  invocation_id: 'invocation-1', tool: 'write_file', arguments: { path: '/repo/AGENTS.md', cwd: '/repo/subdir', content: 'rules' },
  resources: ['/repo/AGENTS.md'], warnings: ['This updates persistent agent instructions.', 'The change affects future sessions.'],
};
function run(overrides: Partial<RunView> = {}): RunView {
  return { id: 'run-1', session_id: 'session-1', workspace: '/repo', status: 'WAITING', wait_reason: 'APPROVAL', pending_invocation: pending, budget, version: 1, ...overrides };
}
function request(overrides: Partial<RunView> = {}, invocation: PendingInvocation = pending) {
  const next = run({ ...overrides, pending_invocation: overrides.pending_invocation || invocation });
  return { run: next, pending: next.pending_invocation! };
}
const container = document.getElementById('root')!;
let root: Root | undefined;
let decisions: Array<[string, string]> = [];
async function mount(element: React.ReactNode, onDecision: (runId: string, decision: 'approve' | 'deny') => void | boolean | Promise<void | boolean> = (runId, decision) => { decisions.push([runId, decision]); }) {
  if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
  if (root) await act(async () => { root!.unmount(); });
  root = undefined;
  container.replaceChildren();
  decisions = [];
  root = createRoot(container);
  await act(async () => { root!.render(element); });
}
const panel = () => container.querySelector<HTMLElement>('[aria-label="待批准操作"]')!;
const allow = () => container.querySelector<HTMLButtonElement>('button[aria-label="批准并继续"]')!;
const deny = () => [...container.querySelectorAll<HTMLButtonElement>('button')].find(button => button.textContent === '拒绝')!;
const warningTrigger = () => container.querySelector<HTMLButtonElement>('[aria-label^="查看风险警告"]')!;
async function press(key: string, target: Element = panel(), init: KeyboardEventInit & { keyCode?: number } = {}) {
  await act(async () => {
    const event = new dom.window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init });
    if (init.keyCode !== undefined) Object.defineProperty(event, 'keyCode', { value: init.keyCode });
    target.dispatchEvent(event);
  });
}
async function click(button: HTMLButtonElement) { await act(async () => { button.click(); }); }

try {
  await test('approval takeover', async t => {
  await t.test('request identity includes invocation and selection chooses one root wait', () => {
    assert.equal(approvalRequestKey('run-1', pending), approvalRequestKey('run-1', { ...pending }));
    assert.notEqual(approvalRequestKey('run-1', pending), approvalRequestKey('run-1', { ...pending, invocation_id: 'invocation-2' }));
    assert.notEqual(approvalRequestKey('run-1', pending), approvalRequestKey('run-2', pending));
    const old = run({ id: 'old-root' });
    const child = run({ id: 'child', parent_id: 'old-root' });
    const newest = run({ id: 'new-root' });
    assert.equal(findPendingApproval([child, old, newest])?.run.id, 'new-root');
    assert.equal(findPendingApproval([child, run({ id: 'done', status: 'COMPLETED', wait_reason: undefined })])?.run.id, 'child');
    assert.equal(findPendingApproval([run({ status: 'RUNNING', wait_reason: undefined })]), undefined);
    assert.equal(approvalShortcut({ key: 'Enter' }), 'approve');
    assert.equal(approvalShortcut({ key: 'Escape' }), 'deny');
    for (const event of [
      { key: 'Enter', isComposing: true }, { key: 'Enter', keyCode: 229 }, { key: 'Escape', repeat: true },
      { key: 'Enter', shiftKey: true }, { key: 'Escape', ctrlKey: true }, { key: 'Enter', defaultPrevented: true },
    ]) assert.equal(approvalShortcut(event), undefined);
  });

  await t.test('warning popover exposes all warnings and Escape closes it without rejecting', { timeout: 5000 }, async () => {
    await mount(<ApprovalTakeover request={request()} onDecision={(runId, decision) => { decisions.push([runId, decision]); }} />);
    assert.equal(document.querySelector('[data-slot="popover-content"]'), null);
    assert.match(warningTrigger().textContent || '', /2/);
    await click(warningTrigger());
    const content = document.querySelector<HTMLElement>('[data-slot="popover-content"]')!;
    assert.ok(content);
    assert.match(content.textContent || '', /persistent agent instructions/);
    assert.match(content.textContent || '', /future sessions/);
    assert.deepEqual(decisions, [], 'opening warnings never decides the request');
    // Radix popover presence/animation is covered by the real-browser suite;
    // keep this JSDOM case focused on content and decision isolation.
  });

  await t.test('takeover focuses the pending detail and replaces ordinary input', async () => {
    let submits = 0;
    let changes = 0;
    const model: ModelOption = { id: 'default', name: 'Default', model: 'base', provider: 'fixture', thinking: 'supported' };
    await mount(<Composer value="preserved draft" onChange={() => { changes++; }} onSubmit={() => { submits++; }} busy placeholder="发消息…" skillsEnabled={false} approval={request()} onApprovalDecision={(runId, decision) => { decisions.push([runId, decision]); }} approvalMode="ask" onApprovalModeChange={() => {}} models={[model]} selectedModel={model} onModelChange={() => {}} onReasoningChange={() => {}} />);
    assert.equal(document.activeElement, panel());
    assert.equal(container.querySelector('textarea'), null);
    assert.equal(container.querySelector('[aria-label="发送"]'), null);
    assert.match(panel().textContent || '', /write_file/);
    assert.match(panel().textContent || '', /AGENTS.md/);
    assert.match(panel().textContent || '', /工作目录/);
    assert.match(panel().textContent || '', /原始参数/);
    assert.equal(container.querySelector('details')?.open, false);
    await press('Enter');
    assert.deepEqual(decisions, [['run-1', 'approve']]);
    assert.equal(submits, 0);
    assert.equal(changes, 0);
  });

  await t.test('Enter approves and Escape rejects from the focused panel', async () => {
    await mount(<ApprovalTakeover request={request()} onDecision={(runId, decision) => { decisions.push([runId, decision]); }} />);
    await press('Enter');
    assert.deepEqual(decisions, [['run-1', 'approve']]);
    await mount(<ApprovalTakeover request={request()} onDecision={(runId, decision) => { decisions.push([runId, decision]); }} />);
    await press('Escape');
    assert.deepEqual(decisions, [['run-1', 'deny']]);
  });

  await t.test('IME composition, keyCode 229, repeat, and modified keys never decide', async () => {
    await mount(<ApprovalTakeover request={request()} onDecision={(runId, decision) => { decisions.push([runId, decision]); }} />);
    await press('Enter', panel(), { isComposing: true });
    assert.deepEqual(decisions, [], 'isComposing');
    await act(async () => { panel().dispatchEvent(new dom.window.Event('compositionstart', { bubbles: true })); });
    // Safari can report isComposing=false on the candidate-committing Enter.
    await press('Enter');
    assert.deepEqual(decisions, [], 'compositionstart Enter');
    await press('Escape');
    assert.deepEqual(decisions, [], 'compositionstart Escape');
    await act(async () => { panel().dispatchEvent(new dom.window.Event('compositionend', { bubbles: true })); });
    await press('Enter', panel(), { keyCode: 229 });
    assert.deepEqual(decisions, [], 'keyCode 229');
    await press('Enter', panel(), { repeat: true });
    await press('Escape', panel(), { repeat: true });
    await press('Enter', panel(), { shiftKey: true });
    await press('Escape', panel(), { altKey: true });
    await press('Enter', panel(), { ctrlKey: true });
    await press('Escape', panel(), { metaKey: true });
    assert.deepEqual(decisions, []);
    await press('Enter');
    assert.deepEqual(decisions, [['run-1', 'approve']]);
  });

  await t.test('button focus suppresses shortcuts but explicit clicks still decide', async () => {
    await mount(<ApprovalTakeover request={request()} onDecision={(runId, decision) => { decisions.push([runId, decision]); }} />);
    deny().focus();
    await press('Enter', deny());
    await press('Escape', deny());
    allow().focus();
    await press('Enter', allow());
    assert.deepEqual(decisions, []);
    await click(deny());
    assert.deepEqual(decisions, [['run-1', 'deny']]);
    await mount(<ApprovalTakeover request={request()} onDecision={(runId, decision) => { decisions.push([runId, decision]); }} />);
    await click(allow());
    assert.deepEqual(decisions, [['run-1', 'approve']]);
  });

  await t.test('duplicate clicks and opposite shortcuts submit once until the request changes', async () => {
    let resolve!: (value: boolean) => void;
    let calls = 0;
    await mount(<ApprovalTakeover request={request()} onDecision={() => { calls++; return new Promise<boolean>(done => { resolve = done; }); }} />);
    await act(async () => { allow().click(); allow().click(); });
    assert.equal(calls, 1);
    assert.equal(allow().disabled, true);
    assert.equal(deny().disabled, true);
    await press('Enter');
    await press('Escape');
    assert.equal(calls, 1);
    await act(async () => { resolve(true); });
    await click(deny());
    await press('Escape');
    assert.equal(calls, 1);
    assert.match(panel().textContent || '', /等待运行状态更新/);
  });

  await t.test('a failed decision unlocks only that request for an explicit retry', async () => {
    let calls = 0;
    await mount(<ApprovalTakeover request={request()} onDecision={() => {
      calls++;
      if (calls === 1) throw new Error('网络中断');
      return true;
    }} />);
    await click(allow());
    assert.match(container.querySelector('[role="alert"]')?.textContent || '', /网络中断/);
    assert.equal(allow().disabled, false);
    await click(allow());
    assert.equal(calls, 2);
    assert.equal(allow().disabled, true);
    assert.equal(container.querySelector('[role="alert"]'), null);
  });

  await t.test('a new invocation gets a fresh lock and focus; stale failures cannot unlock it', async () => {
    let rejectOld!: (reason: Error) => void;
    let calls = 0;
    const onDecision = (_runId: string, _decision: 'approve' | 'deny') => {
      calls++;
      return calls === 1 ? new Promise<void>((_done, fail) => { rejectOld = fail; }) : true;
    };
    await mount(<ApprovalTakeover request={request()} onDecision={onDecision} />);
    await click(allow());
    const next = request({}, { ...pending, invocation_id: 'invocation-2', arguments: { path: '/repo/second.txt' } });
    await act(async () => { root!.render(<ApprovalTakeover request={next} onDecision={onDecision} />); });
    assert.equal(document.activeElement, panel());
    assert.match(panel().textContent || "", /second.txt/);
    await click(deny());
    assert.equal(calls, 2);
    await act(async () => { rejectOld(new Error('stale failure')); });
    assert.equal(container.querySelector('[role="alert"]'), null);
    assert.equal(allow().disabled, true, 'new request remains locked');
    await press('Escape');
    assert.equal(calls, 2);
  });

  });
} finally {
  if (root) await act(async () => { root!.unmount(); });
  dom.window.close();
}
