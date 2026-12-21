import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';
import type { Root } from 'react-dom/client';
import type { Budget, BudgetExtension, RunView } from '../src/api';
import type { TranscriptTurn } from '../src/transcript';
import type { TurnActions } from '../src/Chat';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'HTMLButtonElement', 'HTMLInputElement', 'Event', 'MouseEvent', 'KeyboardEvent']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (s: string) => s.replace(/[^\w-]/g, '\\$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLDialogElement.prototype.showModal = function () { this.open = true; };
dom.window.HTMLDialogElement.prototype.close = function () { this.open = false; };
dom.window.HTMLElement.prototype.scrollIntoView = function () {};
const { createRoot } = await import('react-dom/client');
const { Turn } = await import('../src/Chat');
const { RunBudget } = await import('../src/RunBudget');
const { RunInspector } = await import('../src/RunInspector');
const { api } = await import('../src/api');
const originalGetTrace = api.getTrace;
api.getTrace = async (id) => ({ session_id: 'ses_duration', run: { id, status: 'WAITING', steps: [] } });

const container = document.getElementById('root')!;
let root: Root | undefined;
const baseBudget: Budget = {
  max_model_calls: 20,
  used_model_calls: 1,
  max_tool_calls: 20,
  used_tool_calls: 0,
  max_script_calls: 10,
  used_script_calls: 0,
  max_child_runs: 10,
  used_child_runs: 0,
  max_tokens: 1000,
  used_input_tokens: 800,
  used_output_tokens: 250,
};
const baseRun: RunView = {
  id: 'run_duration',
  session_id: 'ses_duration',
  turn_id: 'turn_duration',
  status: 'WAITING',
  wait_reason: 'BUDGET',
  wait_kind: 'duration',
  limit_kind: 'duration',
  budget: { ...baseBudget, max_duration_sec: 300 },
  version: 1,
};

interface RecordedActions {
  actions: TurnActions;
  budgetCalls: { runId: string; extension: BudgetExtension }[];
  responseCalls: { runId: string; body: Parameters<TurnActions['respond']>[1] }[];
}

function recordedActions(): RecordedActions {
  const budgetCalls: RecordedActions['budgetCalls'] = [];
  const responseCalls: RecordedActions['responseCalls'] = [];
  return {
    budgetCalls,
    responseCalls,
    actions: {
      addBudget: (runId, extension) => { budgetCalls.push({ runId, extension }); },
      respond: (runId, body) => { responseCalls.push({ runId, body }); },
      cancel() {},
      inspect() {},
      focusAnswer() {},
      loadEvents() {},
    },
  };
}

function turnFor(run: RunView): TranscriptTurn {
  return {
    id: `run:${run.id}`,
    root: run,
    runs: [run],
    messages: [],
    conversation: [],
    process: [],
    replyMessages: [],
    intermediateReplies: [],
    toolCalls: 0,
    approvals: 0,
  };
}

async function renderNode(node: React.ReactElement) {
  if (root) await act(async () => { root!.unmount(); root = undefined; });
  root = createRoot(container);
  await act(async () => { root!.render(node); });
}

async function renderRun(run: RunView, acting = false, recorded = recordedActions()) {
  await renderNode(<Turn turn={turnFor(run)} events={{}} live={{}} acting={acting ? { [run.id]: true } : {}} actions={recorded.actions} />);
  return recorded;
}

function durationInput(): HTMLInputElement {
  const input = container.querySelector<HTMLInputElement>('input[name="extra_duration_seconds"]');
  assert.ok(input, 'duration input is rendered');
  return input;
}

async function typeDuration(value: string) {
  const input = durationInput();
  await act(async () => {
    Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, 'value')!.set!.call(input, value);
    input.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
  });
}

async function submitDuration() {
  const form = container.querySelector('form');
  assert.ok(form, 'duration form is rendered');
  await act(async () => { form.dispatchEvent(new dom.window.Event('submit', { bubbles: true, cancelable: true })); });
}

function budgetButton(): HTMLButtonElement {
  const button = [...container.querySelectorAll<HTMLButtonElement>('button')].find((item) => item.textContent?.startsWith('增加'));
  assert.ok(button, 'budget action is rendered');
  return button;
}

try {
  await test('Token help stays in the narrow modal and disappears when expanded', async () => {
    const matchMedia = window.matchMedia;
    window.matchMedia = query => ({ ...matchMedia(query), matches: true });
    try {
      await renderNode(<RunInspector trigger={{ current: null }} onClose={() => {}}>
        <button aria-label="关闭运行详情" />
        <RunBudget budget={baseBudget} />
      </RunInspector>);
      const toggle = container.querySelector<HTMLButtonElement>('[aria-label="Token 明细"]')!;
      await act(async () => toggle.focus());
      assert.match(container.querySelector('.inspector [role="tooltip"]')?.textContent ?? '', /输入.*输出/);
      await act(async () => toggle.click());
      assert.equal(document.querySelector('[role="tooltip"]'), null);
      assert.equal(document.activeElement, toggle);
    } finally {
      window.matchMedia = matchMedia;
    }
  });

  await test('duration waits render the seconds input for wait_kind and optional limit_kind contracts', async () => {
    for (const markers of [
      { wait_kind: 'duration', limit_kind: 'duration' },
      { wait_kind: 'duration', limit_kind: undefined },
      { wait_kind: undefined, limit_kind: 'duration' },
    ]) {
      await renderRun({ ...baseRun, ...markers });
      const input = durationInput();
      const label = [...container.querySelectorAll('label')].find((item) => item.textContent === '增加运行时长（秒）');
      assert.ok(label);
      assert.equal(label.htmlFor, input.id);
      assert.equal(input.type, 'number');
      assert.equal(input.min, '1');
      assert.equal(input.step, '1');
      assert.match(container.textContent!, /运行时长已达上限/);
      assert.match(container.textContent!, /当前上限为 300 秒/);
      assert.equal(container.querySelector('[aria-label="等待补充预算"]'), null);
    }
  });

  await test('duration submission reuses addBudget with only extra_duration_seconds', async () => {
    const recorded = await renderRun(baseRun);
    await typeDuration('90');
    const button = budgetButton();
    assert.equal(button.textContent, '增加运行时长并继续');
    assert.equal(button.type, 'submit');
    await submitDuration();
    assert.deepEqual(recorded.budgetCalls, [{ runId: baseRun.id, extension: { extra_duration_seconds: 90 } }]);
    assert.deepEqual(recorded.responseCalls, []);
  });

  await test('duration input rejects empty, non-positive, fractional, and unsafe values inline', async () => {
    const recorded = await renderRun(baseRun);
    for (const value of ['', '0', '-5', '1.5', '9007199254740992']) {
      await typeDuration(value);
      await submitDuration();
      const input = durationInput();
      const alert = container.querySelector<HTMLElement>('[role="alert"]');
      assert.ok(alert);
      assert.equal(alert.textContent, '请输入大于 0 的整数秒数');
      assert.equal(input.getAttribute('aria-invalid'), 'true');
      assert.equal(input.getAttribute('aria-describedby'), alert.id);
      assert.equal(recorded.budgetCalls.length, 0);
    }
    await typeDuration('42');
    assert.equal(container.querySelector('[role="alert"]'), null);
    assert.equal(durationInput().getAttribute('aria-invalid'), 'false');
    await submitDuration();
    assert.deepEqual(recorded.budgetCalls, [{ runId: baseRun.id, extension: { extra_duration_seconds: 42 } }]);
  });

  await test('duration controls disable during submission and do not send a duplicate request', async () => {
    const recorded = await renderRun(baseRun, true);
    assert.equal(durationInput().disabled, true);
    const button = container.querySelector<HTMLButtonElement>('button[type="submit"]');
    assert.ok(button);
    assert.equal(button.disabled, true);
    assert.equal(button.textContent, '提交中…');
    await typeDuration('30');
    await submitDuration();
    assert.deepEqual(recorded.budgetCalls, []);
  });

  await test('ordinary token, model, cost, and combined budget waits keep their existing actions', async () => {
    const cases: { name: string; waitKind?: string; budget: Budget; label: string; extension: BudgetExtension }[] = [
      {
        name: 'token', waitKind: 'BUDGET', budget: baseBudget,
        label: '增加 550 个 token', extension: { extra_tokens: 550 },
      },
      {
        name: 'model', budget: { ...baseBudget, max_tokens: 0, max_model_calls: 2, used_model_calls: 2 },
        label: '增加 10 次模型调用', extension: { extra_model_calls: 10 },
      },
      {
        name: 'cost', waitKind: 'BUDGET', budget: { ...baseBudget, max_tokens: 0, max_cost_usd: 1, used_cost_usd: 1.25 },
        label: '增加 $0.75 费用上限', extension: { extra_cost_usd: 0.75 },
      },
      {
        name: 'combined', waitKind: 'BUDGET',
        budget: { ...baseBudget, max_model_calls: 2, used_model_calls: 2, max_cost_usd: 1, used_cost_usd: 1.25 },
        label: '增加 10 次模型调用、550 个 token、$0.75 费用上限',
        extension: { extra_tokens: 550, extra_cost_usd: 0.75, extra_model_calls: 10 },
      },
    ];
    for (const item of cases) {
      const recorded = await renderRun({ ...baseRun, wait_kind: item.waitKind, limit_kind: undefined, budget: item.budget });
      assert.equal(container.querySelector('input[name="extra_duration_seconds"]'), null, item.name);
      assert.equal(container.querySelector('[aria-label="等待补充运行时长"]'), null, item.name);
      const button = budgetButton();
      assert.equal(button.textContent, item.label, item.name);
      await act(async () => { button.click(); });
      assert.deepEqual(recorded.budgetCalls, [{ runId: baseRun.id, extension: item.extension }], item.name);
      assert.deepEqual(recorded.responseCalls, [], item.name);
    }
  });

  await test('RunBudget shows a positive duration limit and omits unknown cost without a spending limit', async () => {
    const labels = () => [...container.querySelectorAll('.budget-stat-top')].map((item) => item.textContent?.trim());
    await renderNode(<RunBudget budget={baseBudget} />);
    const legacyLabels = labels();
    assert.equal(legacyLabels.includes('运行时长'), false);
    assert.deepEqual(legacyLabels, ['模型调用', '工具调用', 'Token']);

    await renderNode(<RunBudget budget={{ ...baseBudget, max_duration_sec: 0 }} />);
    assert.deepEqual(labels(), legacyLabels);

    await renderNode(<RunBudget budget={{ ...baseBudget, max_duration_sec: 1800 }} />);
    assert.deepEqual(labels(), ['运行时长', ...legacyLabels]);
    const duration = container.querySelector<HTMLElement>('.budget-stat[title="运行时长上限；0 表示不限"]');
    assert.ok(duration);
    assert.equal(duration.querySelector('.budget-value')?.textContent, '1,800 秒');
    assert.equal(duration.querySelector('.budget-track'), null);
    const toggle = container.querySelector<HTMLButtonElement>('[aria-label="Token 明细"]')!;
    assert.equal(toggle.closest('[title]'), null);
    assert.match(toggle.getAttribute('aria-description')!, /输入.*输出/);
    const details = document.getElementById(toggle.getAttribute('aria-controls')!)!;
    assert.equal(details.hidden, true);
    await act(async () => toggle.click());
    assert.equal(details.hidden, false);
    assert.match(details.textContent!, /输入 .*输出/);
  });
} finally {
  if (root) await act(async () => { root!.unmount(); root = undefined; });
  api.getTrace = originalGetTrace;
  dom.window.close();
}
