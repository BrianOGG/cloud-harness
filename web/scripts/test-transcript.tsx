import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';
import type { Root } from 'react-dom/client';
import type { HarnessEvent, RunView, SessionMessage } from '../src/api';
import { processReplySegments, projectTranscript, turnSummary } from '../src/transcript';
import { updateLiveReply } from '../src/timeline';
import type { LiveReply } from '../src/timeline';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/' });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'localStorage', 'HTMLElement', 'Event', 'MouseEvent']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key as keyof typeof dom.window] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (value: string) => value } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
dom.window.HTMLElement.prototype.scrollIntoView = () => {};
const { createRoot } = await import('react-dom/client');
const { SessionHistory } = await import('../src/SessionHistory');
const { default: App } = await import('../src/App');
const { api } = await import('../src/api');
const container = document.getElementById('root')!;
let root: Root | undefined;
const now = '2026-11-26T20:00:00.000000000Z';
const base: RunView = { id: 'run_root', session_id: 'ses_fixture', turn_id: 'turn_root', status: 'COMPLETED', final_answer: '权威根运行最终答复', approval_mode: 'workspace-write', workspace: '/fixture', budget: { max_model_calls: 20, used_model_calls: 3, max_tool_calls: 20, used_tool_calls: 2, max_script_calls: 10, used_script_calls: 0, max_child_runs: 4, used_child_runs: 0 }, version: 1 };
function fact(id: string, kind: SessionMessage['kind'], content: string, fields: Partial<SessionMessage> = {}): SessionMessage {
  return { id, session_id: base.session_id, run_id: base.id, turn_id: base.turn_id!, kind, role: kind === 'input' || kind === 'answer' ? 'user' : kind === 'question' || kind === 'response' ? 'assistant' : 'system', status: 'recorded', event: '', content, created_at: now.slice(0, 20) + String(sequence++).padStart(9, '0') + 'Z', ...fields };
}
let sequence = 0;
const input = fact('input', 'input', '请诊断系统');
const intermediate = fact('intermediate', 'response', '还在检查，请稍候');
const request = fact('msg_approval_apr_one_requested', 'approval_requested', 'uname -a');
const decision = fact('msg_approval_apr_one_decision', 'approval_decision', 'approve');
const finalRecord = fact('stored_final', 'response', base.final_answer!);
const audit = [input, intermediate, request, decision, finalRecord];
const child: RunView = { ...base, id: 'run_child', parent_id: base.id, turn_id: 'turn_child', final_answer: '子运行内部答复' };
const childRecord = fact('child_response', 'response', child.final_answer!, { run_id: child.id, turn_id: child.turn_id! });
const pending: RunView = { ...base, status: 'WAITING', wait_reason: 'APPROVAL', final_answer: '', pending_invocation: { invocation_id: 'inv_current', tool: 'run_command', arguments: { command: 'cat /proc/meminfo', cwd: 'system' }, resources: ['/fixture/system', 'cat /proc/meminfo'] } };
const decisions: string[] = [];
const opened: string[] = [];
const traced: string[] = [];
const inspected: string[] = [];
const cancelled: string[] = [];
const actions = { respond(id: string, body: { decision?: string }) { decisions.push(id + ':' + body.decision); }, addBudget() {}, cancel(id: string) { cancelled.push(id); }, inspect(id: string) { inspected.push(id); }, focusAnswer() {}, loadEvents(run: RunView) { opened.push(run.id); } };
const log: HarnessEvent[] = [
  { seq: 1, type: 'policy.decided', data: '{"tool":"run_command","effect":"ask","source":"default","rule":"default"}' },
  { seq: 2, type: 'invocation.SUCCEEDED', data: '{"status":"SUCCEEDED","tool":"run_command","provider_call_id":"diagnostic"}' },
];
const streamDelta = (text: string): HarnessEvent => ({ seq: 0, type: 'stream.delta', data: JSON.stringify({ text }) });
const modelCompleted = (seq: number, action: string, responseId: string): HarnessEvent => ({ seq, type: 'model.completed', data: JSON.stringify({ action, response_id: responseId }) });
function liveFixture(runId: string, events: HarnessEvent[]): Record<string, LiveReply> {
  let state: LiveReply | undefined;
  for (const event of events) state = updateLiveReply(state, event);
  return state ? { [runId]: state } : {};
}
function streamingFixture(runId: string, text: string): Record<string, LiveReply> {
  return liveFixture(runId, [streamDelta(text)]);
}
// Same fields as the read-only trace contract; persistent invocation events
// deliberately carry only status metadata, not command arguments or results.
api.getTrace = async (id) => {
  traced.push(id);
  return { session_id: base.session_id, run: { id, status: 'COMPLETED', steps: [{ id: 'step', action: 'EXECUTE', batches: [{ id: 'batch', status: 'COMPLETED', action: 'EXECUTE', calls: [{ id: 'inv_current', name: 'run_command', status: 'SUCCEEDED', ordinal: 0, arguments: { command: 'uname -a' }, result: { ok: true, data: { stdout: 'Linux fixture' } } }] }] }] } };
};
function history(runs: RunView[], messages = audit, extra: Record<string, unknown> = {}) {
  return <SessionHistory messages={messages} runs={runs} events={{ [base.id]: log }} live={{}} acting={{}} actions={actions} loading={false} error="" onRefresh={() => {}} onInspect={() => {}} {...extra} />;
}
async function render(element: React.ReactNode) {
  if (!root) root = createRoot(container);
  await act(async () => { root!.render(<StrictMode>{element}</StrictMode>); });
}
async function reset() {
  if (root) await act(async () => { root!.unmount(); root = undefined; });
  decisions.length = opened.length = traced.length = inspected.length = cancelled.length = 0;
  localStorage.clear();
}
async function click(selector: string) {
  const button = container.querySelector<HTMLButtonElement>(selector)!;
  assert.ok(button, 'missing ' + selector);
  await act(async () => { button.click(); });
}
function occurrences(text: string): number {
  return (container.textContent || '').split(text).length - 1;
}

try {
  await test('inspector groups active and partial rule sources without exposing rule bodies', async () => {
    const { RuleSources } = await import('../src/RuleSources');
    const file = { path: '/workspace/web/AGENTS.md', source: 'web/AGENTS.md', bytes: 71 };
    await render(<RuleSources events={[
      { seq: 1, type: 'rules.truncated', data: JSON.stringify({ files: [file] }) },
      { seq: 2, type: 'rules.loaded', data: JSON.stringify({ files: [{ ...file, bytes: 32 }] }) },
      { seq: 3, type: 'rules.skipped', data: JSON.stringify({ path: '/workspace/lib/AGENTS.md', error: 'cannot read' }) },
    ]} />);
    assert.match(container.querySelector('summary')!.textContent!, /项目规则 · 2/);
    assert.match(container.querySelector('li')!.textContent!, /web\/AGENTS.md32 B · 已达长度上限/);
    assert.match(container.textContent!, /cannot read/);
    await reset();
  });

  await test('replies have one copy entry for text, a single block or mixed Markdown', async () => {
    await reset();
    const clipboard: string[] = [];
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: {
      writeText: async (text: string) => { clipboard.push(text); },
    } });
    const copy = '.turn-final .copy-action > button';
    async function show(answer: string) {
      await render(history([{ ...base, final_answer: answer }], [input]));
      assert.equal(container.querySelectorAll('.turn-final .markdown button').length, 0);
      assert.equal(container.querySelectorAll('.turn-final .copy-action > button').length, 1);
      await click(copy);
    }
    try {
      const linked = '[说明](docs/README.md#usage) [本机](/v1/runs) [同源](http://fixture.invalid/ui/) [帮助](https://example.com/help) [邮件](mailto:hello@example.com)';
      await render(history([{ ...base, final_answer: linked }], [input]));
      const reply = container.querySelector('.turn-final')!;
      assert.deepEqual([...reply.querySelectorAll('a')].map(link => [link.href, link.target]), [
        ['https://example.com/help', '_blank'], ['mailto:hello@example.com', '_blank'],
      ]);
      assert.equal(reply.querySelectorAll('[data-copy-path]').length, 3);
      assert.equal(reply.querySelectorAll('.markdown button').length, 0);
      assert.equal(reply.querySelectorAll('.copy-action > button').length, 1);
      await click(copy);
      await click('.turn-final .copy-options button:nth-child(2)');
      assert.deepEqual(clipboard.splice(0), ['docs/README.md#usage']);
      assert.equal(window.location.pathname, '/ui/');
      await show('**粗体**');
      assert.deepEqual(clipboard, ['**粗体**']);
      await show('~~~js\nconst value = 1;\n~~~');
      assert.equal(clipboard.at(-1), 'const value = 1;');
      const mixed = '命令\n\n~~~sh\npwd\n~~~\n\n    echo done';
      await show(mixed);
      const options = () => Array.from(container.querySelectorAll<HTMLButtonElement>('.turn-final .copy-options button'));
      assert.deepEqual(options().map(button => button.textContent), ['完整回复', '代码 1 · sh', '代码 2']);
      // Safari blurs a clicked button without necessarily focusing the next one.
      await act(async () => container.querySelector<HTMLButtonElement>(copy)!.blur());
      assert.equal(options().length, 3);
      await act(async () => options()[2].click());
      assert.equal(clipboard.at(-1), 'echo done');
      assert.equal(options().length, 0);
      await click(copy);
      await act(async () => options()[0].click());
      assert.equal(clipboard.at(-1), mixed);
      const literalHtml = '<div>可见文本</div>\n\n~~~sh\npwd\n~~~';
      await show(literalHtml);
      assert.deepEqual(options().map(button => button.textContent), ['完整回复', '代码 1 · sh']);
      await act(async () => options()[0].click());
      assert.equal(clipboard.at(-1), literalHtml);
    } finally {
      Reflect.deleteProperty(navigator, 'clipboard');
    }
  });

  await test('projection joins distinct child turn IDs, preserves audit order and uses only completed root final_answer', () => {
    const snapshot = JSON.stringify([audit, childRecord, base, child]);
    const turns = projectTranscript([...audit, childRecord], [child, base]);
    assert.equal(turns.length, 1);
    assert.equal(turns[0].root?.id, base.id);
    assert.equal(turns[0].finalAnswer, base.final_answer);
    assert.deepEqual(turns[0].messages.map((row) => row.id), [...audit, childRecord].map((row) => row.id));
    assert.equal(turns[0].approvals, 1, 'decision does not count as another approval');
    assert.equal(JSON.stringify([audit, childRecord, base, child]), snapshot);
    for (const status of ['FAILED', 'CANCELLED', 'RUNNING', 'WAITING']) assert.equal(projectTranscript(audit, [{ ...base, status }])[0].finalAnswer, undefined);
    assert.equal(projectTranscript([childRecord], [child])[0].finalAnswer, undefined, 'missing parent never promotes child');
    assert.equal(projectTranscript(audit, [{ ...base, final_answer: '' }])[0].finalAnswer, undefined);
    const noFinal = projectTranscript(audit, [{ ...base, final_answer: '' }])[0];
    assert.match(turnSummary(noFinal), /无最终答复/);
  });

  await test('projection correlates the final response by response_id and keeps intermediate replies out of audit facts', () => {
    const intermediateSegment = fact('msg_response_rsp_intermediate', 'response', '中间说明');
    const finalSegment = fact('msg_response_rsp_answer', 'response', base.final_answer!);
    const events = { [base.id]: [modelCompleted(8, 'ANSWER', 'rsp_answer')] };
    const [turn] = projectTranscript([input, intermediateSegment, finalSegment], [base], events);
    assert.equal(turn.finalResponseId, finalSegment.id);
    assert.deepEqual(turn.intermediateReplies.map((message) => message.id), [intermediateSegment.id]);
    assert.deepEqual(turn.replyMessages.map((message) => message.id), [intermediateSegment.id, finalSegment.id]);
    assert.equal(turn.process.some((message) => message.kind === 'response'), false);
    const fallback = fact('msg_answer_' + base.id, 'response', base.final_answer!);
    const [finishTurn] = projectTranscript([input, intermediateSegment, finalSegment, fallback], [base], events);
    assert.equal(finishTurn.finalResponseId, fallback.id, 'finish_turn fallback is canonical even when an ANSWER response stored visible text');
    assert.deepEqual(finishTurn.intermediateReplies.map((message) => message.id), [intermediateSegment.id, finalSegment.id]);
    assert.deepEqual(processReplySegments(finishTurn, undefined).map(segment => segment.messageId), [intermediateSegment.id]);
  });

  await test('approved plans show their implementation instead of another approval action', async () => {
    const plan = { ...base, plan_mode: true };
    const implementation = { ...base, id: 'run_implementation', turn_id: 'turn_implementation', plan_source_run_id: plan.id };
    await reset();
    await render(history([plan, implementation], [input]));
    assert.match(container.textContent || '', /计划已批准/);
    assert.doesNotMatch(container.textContent || '', /计划待评审|批准并实施/);
    await click('.plan-review-head .link-button');
    assert.deepEqual(inspected, [implementation.id]);
    const retry = { ...implementation, id: 'retry', turn_id: 'retry_turn', status: 'FAILED' };
    await render(history([plan, implementation, retry], [input]));
    await click('.plan-review-head .link-button');
    assert.deepEqual(inspected, [implementation.id, retry.id]);
    await render(history([plan], [input]));
    assert.match(container.textContent || '', /计划待评审/);
  });

  await test('completed default body has input, authoritative final and one expandable process, no approval wall or child final', async () => {
    await reset(); await render(history([base, child], [...audit, childRecord]));
    assert.equal(container.querySelectorAll('.turn').length, 1);
    assert.equal(container.querySelectorAll('.work-toggle').length, 1);
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    assert.equal(container.querySelector('.turn-final')?.textContent?.includes(base.final_answer!), true);
    assert.equal(container.querySelectorAll('.history-fact, .turn-process, .wait-card, .past-runs').length, 0);
    assert.equal(container.textContent?.includes(intermediate.content), false);
    assert.equal(occurrences(base.final_answer!), 1, 'restored history renders the final reply once');
    assert.equal(container.textContent?.includes(child.final_answer!), false);
    assert.equal(container.querySelector('.work-toggle')?.textContent, '已工作 1s');
    assert.equal(container.querySelector('.work-summary')?.getAttribute('title'), '工作已完成 · 2 次工具调用');
    assert.equal(opened.length, 0, 'a collapsed finished turn must not load events');
    assert.equal(traced.length, 0, 'a collapsed finished turn must not load traces');
    await click('.work-toggle');
    assert.deepEqual([...container.querySelectorAll('.turn-process [data-message-id]')].map((node) => node.getAttribute('data-message-id')), [intermediate, request, decision, childRecord].map((row) => row.id));
    assert.equal(container.querySelector('.turn-process [data-message-id="stored_final"]'), null, 'the durable final copy is represented by the canonical reply, not duplicated in process');
    assert.equal(occurrences(base.final_answer!), 1, 'expanding the process does not duplicate the final reply');
    assert.equal(occurrences(intermediate.content), 1, 'the restored intermediate reply is in the process exactly once');
    assert.match(container.textContent!, /policy.decided/);
    assert.match(container.textContent!, /Linux fixture/);
    assert.ok(opened.includes(child.id) && opened.includes(base.id));
    assert.ok(traced.includes(child.id) && traced.includes(base.id));
    await render(history([{ ...base, version: 2 }, child], [...audit, childRecord]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true', 'refresh must retain manual expansion');
  });

  await test('running turn streams reply segments outside the process block and collapse never hides them', async () => {
    await reset();
    const running: RunView = { ...base, status: 'RUNNING', final_answer: '' };
    await render(history([running], [input, intermediate], { events: {}, live: streamingFixture(base.id, '第一段直播草稿') }));
    const turn = container.querySelector('.turn');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('.work.open'));
    assert.ok(container.querySelector('.turn-process'));
    const lane = container.querySelector('.reply-lane')!;
    assert.equal(lane.getAttribute('aria-live'), 'polite');
    assert.ok(lane.textContent?.includes(intermediate.content), 'committed intermediate text is expanded during the run');
    assert.ok(lane.textContent?.includes('第一段直播草稿'));
    assert.equal(container.querySelector('.reply-lane .reply-segment.streaming')?.closest('.turn-process'), null);
    assert.equal(container.querySelector('.turn-process')?.textContent?.includes(intermediate.content), false, 'reply prose is not owned by the process audit while running');
    assert.equal(container.querySelector('.turn-process')?.textContent?.includes('第一段直播草稿'), false);
    assert.equal(container.querySelector('.reply-lane .sr-only')?.textContent, '正在回复');
    assert.doesNotMatch(container.textContent!, /实时草稿（非最终答复）/);
    assert.equal(container.querySelector('.turn-final'), null);
    assert.ok(opened.includes(base.id), 'automatic expansion must load events');
    assert.ok(traced.includes(base.id), 'automatic expansion must load tool traces');
    assert.match(container.querySelector('.turn-process')!.textContent!, /Linux fixture/);
    const eventLoads = opened.length;
    const traceLoads = traced.length;
    assert.ok(eventLoads > 0);
    assert.ok(traceLoads > 0);
    await render(history([{ ...running }], [input, intermediate], { events: {}, live: streamingFixture(base.id, '同一版本的新草稿') }));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('.reply-lane .reply-segment.streaming')?.textContent?.includes('同一版本的新草稿'));
    assert.equal(opened.length, eventLoads, 'polling/live refreshes must not reload unchanged event logs');
    assert.equal(traced.length, traceLoads, 'polling/live refreshes must not reload unchanged traces');
    const next = fact('next_response', 'response', '目录已检查，正在生成页面');
    await render(history([{ ...running, version: 2 }], [input, intermediate, next], { live: streamingFixture(base.id, '更新后的直播草稿') }));
    assert.equal(container.querySelector('.turn'), turn, 'message/event updates must retain turn identity');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.deepEqual([...container.querySelectorAll('.reply-lane .reply-segment')].map((node) => node.textContent), [intermediate.content, next.content, '更新后的直播草稿']);
    assert.equal(container.querySelector('.turn-process')?.textContent?.includes(next.content), false);
    assert.equal(container.textContent?.includes('第一段直播草稿'), false);
    assert.match(container.querySelector('.turn-process .work-list')!.textContent!, /run_command/);
    assert.ok(opened.length > eventLoads, 'a newer version refreshes the process events');
    assert.ok(traced.length > traceLoads, 'a newer version refreshes the process traces');
    const beforeReopen = opened.length;
    const tracesBeforeReopen = traced.length;
    await click('.work-toggle');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    assert.equal(container.querySelector('.turn-process'), null);
    assert.ok(container.querySelector('.reply-lane')?.textContent?.includes('更新后的直播草稿'), 'manual process collapse does not hide the reply');
    assert.ok(container.querySelector('.reply-lane')?.textContent?.includes(next.content), 'manual process collapse does not hide committed intermediate text');
    await click('.work-toggle');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(opened.length > beforeReopen, 'closing clears the version cache so reopening reloads events');
    assert.ok(traced.length > tracesBeforeReopen, 'reopening refreshes the process traces');
  });

  await test('text-tool-text completion reconciles in place, collapses intermediates and leaves one final copy', async () => {
    await reset();
    const first = fact('msg_response_rsp_one', 'response', '先检查文件。');
    const finalText = '最终答复。';
    const finalRecord = fact('msg_response_rsp_final', 'response', finalText);
    const executeDone = modelCompleted(3, 'EXECUTE', 'rsp_one');
    const answerDone = modelCompleted(5, 'ANSWER', 'rsp_final');
    const eventState = { [base.id]: [executeDone, answerDone] };
    const running: RunView = { ...base, status: 'RUNNING', final_answer: '' };
    const streamingWire = [streamDelta(first.content), executeDone, streamDelta(finalText)];
    await render(history([running], [input], { events: eventState, live: liveFixture(base.id, streamingWire) }));
    assert.deepEqual([...container.querySelectorAll('.reply-lane .reply-segment')].map((node) => node.textContent), [first.content, finalText]);
    assert.equal(container.querySelector('[data-segment-id="live-0"]')?.closest('.turn-process'), null, 'intermediate text is expanded outside the process disclosure while running');
    const streamingNode = container.querySelector('[data-segment-id="live-1"]')!;
    assert.ok(streamingNode.classList.contains('streaming'));

    const awaitingLive = liveFixture(base.id, [...streamingWire, answerDone]);
    await render(history([running], [input], { events: eventState, live: awaitingLive }));
    assert.equal(container.querySelector('[data-segment-id="live-1"]'), streamingNode, 'model.completed keeps the same reply element');
    assert.ok(container.querySelector('[data-segment-id="live-1"]')?.textContent?.includes(finalText), 'awaiting-commit text is never blanked');
    assert.equal(container.querySelector('[data-segment-id="live-1"]')?.classList.contains('streaming'), false);

    await render(history([running], [input, first], { events: eventState, live: awaitingLive }));
    assert.equal(container.querySelector('[data-segment-id="live-0"]')?.textContent, first.content, 'the durable response replaces the ephemeral segment under the same key');
    assert.equal(occurrences(first.content), 1, 'response_id correlation prevents an ephemeral/durable duplicate');

    const completedRun: RunView = { ...base, status: 'COMPLETED', version: 2, final_answer: finalText };
    await render(history([completedRun], [input, first], { events: eventState, live: awaitingLive }));
    assert.equal(container.querySelector('.turn-final'), streamingNode, 'the final reply continues in the same DOM node after the terminal run');
    assert.equal(container.querySelector('.turn-final')?.textContent?.includes(finalText), true);
    assert.equal(occurrences(finalText), 1, 'terminal canonicalization does not append another final bubble');
    assert.equal(container.textContent?.includes(first.content), false, 'the intermediate segment collapses with the process summary');
    assert.equal(container.querySelector('.reply-lane')?.textContent?.includes(first.content), false);

    await render(history([{ ...completedRun, version: 3 }], [input, first, finalRecord], { events: eventState, live: awaitingLive }));
    assert.equal(container.querySelector('.turn-final'), streamingNode, 'message sync does not remount the final reply');
    assert.equal(occurrences(finalText), 1, 'the synced durable final is represented in place exactly once');
    await click('.work-toggle');
    assert.equal(container.querySelectorAll('.turn-process .process-reply-segment[data-message-id="msg_response_rsp_one"]').length, 1);
    assert.ok(container.querySelector('.turn-process .process-reply-segment')?.textContent?.includes(first.content));
    assert.equal(container.querySelector('.reply-lane')?.textContent?.includes(first.content), false);
    assert.equal(container.querySelector('.turn-process [data-message-id="msg_response_rsp_final"]'), null, 'the final response is not duplicated inside the process');
    assert.equal(occurrences(finalText), 1);
  });

  await test('finish_turn fallback uses the canonical answer once and treats visible response text as intermediate', async () => {
    await reset();
    const visiblePrefix = fact('msg_response_rsp_finish', 'response', '整理完毕，正在提交最终结果。');
    const canonical = '来自 finish_turn 参数的权威答复。';
    const fallback = fact('msg_answer_' + base.id, 'response', canonical);
    const answerDone = modelCompleted(4, 'ANSWER', 'rsp_finish');
    const completedRun: RunView = { ...base, final_answer: canonical };
    await render(history([completedRun], [input], { events: { [base.id]: [answerDone] } }));
    const canonicalNode = container.querySelector('.turn-final');
    await render(history([completedRun], [input, visiblePrefix, fallback], { events: { [base.id]: [answerDone] } }));
    assert.equal(container.querySelector('.turn-final'), canonicalNode, 'fallback message sync does not remount the canonical finish_turn reply');
    assert.equal(container.querySelector('.turn-final')?.textContent?.includes(canonical), true);
    assert.equal(occurrences(canonical), 1);
    assert.equal(container.textContent?.includes(visiblePrefix.content), false);
    await click('.work-toggle');
    assert.ok(container.querySelector('.turn-process .process-reply-segment[data-message-id="msg_response_rsp_finish"]')?.textContent?.includes(visiblePrefix.content));
    assert.equal(container.querySelector('.turn-process [data-message-id="msg_answer_' + base.id + '"]'), null, 'the fallback answer is represented only by the canonical final reply');
    assert.equal(occurrences(canonical), 1);
    assert.equal(occurrences(visiblePrefix.content), 1);
  });

  await test('reset and failure remove only uncommitted streaming text while committed segments survive in process', async () => {
    await reset();
    const committedText = '这段已经完成并保存。';
    const executeDone = modelCompleted(3, 'EXECUTE', 'rsp_committed');
    const wire = [
      streamDelta(committedText),
      executeDone,
      streamDelta('这段 provider 失败后不会保存。'),
      { seq: 0, type: 'stream.reset', data: 'null' } as HarnessEvent,
    ];
    const live = liveFixture(base.id, wire);
    const running: RunView = { ...base, status: 'RUNNING', final_answer: '' };
    await render(history([running], [input], { events: { [base.id]: [executeDone] }, live }));
    assert.ok(container.querySelector('.reply-lane')?.textContent?.includes(committedText));
    assert.equal(container.textContent?.includes('这段 provider 失败后不会保存。'), false);

    const failed: RunView = { ...base, status: 'FAILED', version: 2, final_answer: '', error: { message: 'fixture provider failed' } };
    await render(history([failed], [input], { events: { [base.id]: [executeDone] }, live }));
    assert.equal(container.querySelector('.reply-lane')?.textContent?.includes(committedText), false, 'terminal failure collapses committed intermediate text into process');
    await click('.work-toggle');
    assert.ok(container.querySelector('.turn-process .process-reply-segment')?.textContent?.includes(committedText), 'committed but unsynced text survives failure in the process summary');
    assert.equal(container.textContent?.includes('这段 provider 失败后不会保存。'), false);
  });

  await test('reasoning fixture fields never enter the reply lane', async () => {
    await reset();
    const hidden = { seq: 0, type: 'stream.delta', data: JSON.stringify({ reasoning_content: '隐藏推理', thinking: '隐藏 thinking' }) } as HarnessEvent;
    const visible = { seq: 0, type: 'stream.delta', data: JSON.stringify({ text: '只渲染可见答复。', reasoning_content: '隐藏推理', thinking: '隐藏 thinking' }) } as HarnessEvent;
    const running: RunView = { ...base, status: 'RUNNING', final_answer: '' };
    await render(history([running], [input], { live: liveFixture(base.id, [hidden, visible]) }));
    assert.ok(container.querySelector('.reply-lane')?.textContent?.includes('只渲染可见答复。'));
    assert.equal(container.textContent?.includes('隐藏推理'), false);
    assert.equal(container.textContent?.includes('隐藏 thinking'), false);
  });

  for (const sourceStatus of ['RUNNING', 'WAITING']) {
    for (const status of ['COMPLETED', 'FAILED', 'CANCELLED']) {
      await test(`${sourceStatus} automatically collapses on ${status} and preserves the outer outcome`, async () => {
        await reset();
        const running: RunView = sourceStatus === 'WAITING' ? pending : { ...base, status: sourceStatus, final_answer: '' };
        await render(history([running], [input, intermediate]));
        const turn = container.querySelector('.turn');
        assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
        assert.ok(container.textContent?.includes(intermediate.content));
        const finished: RunView = { ...base, status, version: 2, ...(status === 'FAILED' ? { error: { message: 'fixture provider failed' } } : {}) };
        await render(history([finished]));
        assert.equal(container.querySelector('.turn'), turn);
        assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
        assert.equal(container.querySelectorAll('.turn-process, .live-draft, .history-fact, .wait-card').length, 0);
        assert.equal(container.textContent?.includes(intermediate.content), false);
        if (status === 'COMPLETED') assert.ok(container.querySelector('.turn-final')?.textContent?.includes(base.final_answer!));
        else {
          assert.equal(container.querySelector('.turn-final'), null);
          if (status === 'FAILED') {
            const error = container.querySelector('.run-error')!;
            assert.match(error.textContent!, /fixture provider failed/);
            assert.equal(error.closest('.work'), null);
          } else {
            const summary = container.querySelector('.work-summary')!;
            assert.match(summary.textContent!, /运行已取消/);
            assert.equal(summary.closest('.turn-process'), null);
          }
        }
      });
    }
  }

  await test('every waiting reason and other nonterminal statuses open the process automatically', async () => {
    for (const reason of ['APPROVAL', 'USER', 'BUDGET', 'RECONCILIATION', 'CHILD']) {
      await reset();
      const waiting: RunView = {
        ...pending,
        wait_reason: reason,
        question: reason === 'USER' ? '当前新问题' : undefined,
        pending_invocation: reason === 'APPROVAL' ? pending.pending_invocation : undefined,
        unknown_invocations: reason === 'RECONCILIATION' ? [{ invocation_id: 'inv_unknown', tool: 'write_file', arguments: { path: 'target.txt' } }] : undefined,
      };
      await render(history([waiting], [input]));
      assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true', reason);
      assert.ok(container.querySelector('.work.open'), reason);
      assert.ok(container.querySelector('.turn-process'), reason);
      assert.ok(opened.includes(base.id), reason);
      assert.ok(traced.includes(base.id), reason);
    }
    for (const status of ['PENDING', 'PAUSED']) {
      await reset();
      await render(history([{ ...base, status, final_answer: '' }], [input]));
      assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true', status);
      assert.ok(container.querySelector('.turn-process'), status);
      assert.ok(opened.includes(base.id), status);
      assert.ok(traced.includes(base.id), status);
    }
  });

  await test('manual collapse survives live and version updates while running, then finishing collapses; a fresh active mount opens', async () => {
    await reset();
    const running: RunView = { ...base, status: 'RUNNING', final_answer: '' };
    await render(history([running], [input, intermediate], { live: streamingFixture(base.id, '初始草稿') }));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    await click('.work-toggle');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    await render(history([{ ...running }], [input, intermediate], { live: streamingFixture(base.id, '同版本更新') }));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    await render(history([{ ...running, version: 2 }], [input, intermediate], { live: streamingFixture(base.id, '收起后的更新') }));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    assert.equal(container.querySelector('.turn-process'), null);
    assert.ok(container.querySelector('.reply-lane .reply-segment.streaming')?.textContent?.includes('收起后的更新'), 'the reply remains visible while the process is collapsed');
    assert.equal(container.querySelector('.reply-lane .reply-segment.streaming')?.closest('.turn-process'), null);
    await click('.work-toggle');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    await render(history([{ ...running, version: 3 }], [input, intermediate], { live: streamingFixture(base.id, '重新展开后的更新') }));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('.reply-lane .reply-segment.streaming')?.textContent?.includes('重新展开后的更新'));
    assert.equal(container.querySelector('.turn-process')?.textContent?.includes('重新展开后的更新'), false);
    await render(history([{ ...base, version: 4 }]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    assert.ok(container.querySelector('.turn-final'));
    await reset();
    await render(history([running], [input, intermediate]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true', 'a fresh active mount resets manual collapse');
  });

  await test('finished turns preserve manual expansion only while mounted and remount collapsed', async () => {
    await reset();
    await render(history([base]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    await click('.work-toggle');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    await render(history([{ ...base, version: 2 }]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true', 'manual expansion after finish survives refresh');
    await click('.work-toggle');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    await render(history([{ ...base, version: 3 }]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false', 'a manual close after finish also survives refresh');
    await reset();
    await render(history([base]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false', 'finished turns remount collapsed');
  });

  await test('a terminal root stays open until every child is terminal, including other nonterminal states', async () => {
    for (const status of ['RUNNING', 'WAITING', 'PENDING']) {
      await reset();
      const activeChild: RunView = { ...child, status, wait_reason: status === 'WAITING' ? 'CHILD' : '', final_answer: '' };
      await render(history([base, activeChild], [...audit, childRecord], { live: streamingFixture(child.id, '子任务实时草稿') }));
      const turn = container.querySelector('.turn');
      assert.equal(container.querySelectorAll('.turn').length, 1);
      assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true', status);
      assert.equal(container.querySelector('.turn-final .markdown')?.textContent, base.final_answer);
      assert.ok(opened.includes(base.id) && opened.includes(child.id), status);
      if (status === 'RUNNING') assert.equal(container.textContent?.includes('子任务实时草稿'), false, 'child-run streaming text stays out of the root reply and process lane');
      await render(history([{ ...base, version: 2 }, { ...child, version: 2 }], [...audit, childRecord]));
      assert.equal(container.querySelector('.turn'), turn);
      assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false', status);
      assert.equal(container.textContent?.includes(child.final_answer!), false);
    }
  });

  await test('running turn has one compact row, focusable timestamp and icon actions; only changed active modes get an indicator', async () => {
    await reset();
    const running = { ...base, status: 'RUNNING', final_answer: '' };
    await render(history([running], [input], { approvalMode: 'workspace-write' }));
    assert.equal(container.querySelector('.work-toggle')?.textContent, '正在运行 · 2 次工具调用');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('.work.open'));
    assert.ok(container.querySelector('.turn-process'));
    assert.ok(opened.includes(base.id));
    assert.ok(traced.includes(base.id));
    assert.equal(container.querySelectorAll('.work-status-row').length, 1);
    assert.equal(container.querySelector('.current-run'), null);
    assert.equal(container.querySelector('.mode-difference'), null);
    assert.equal(container.querySelector('.history-user .history-meta'), null);
    assert.equal(container.querySelector('.history-user .history-actions'), null);
    const time = container.querySelector<HTMLTimeElement>('.user-message-time')!;
    assert.equal(time.tabIndex, 0);
    const local = new Intl.DateTimeFormat('zh-CN', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
    assert.equal(time.title, local.format(new Date(input.created_at)) + '（' + local.resolvedOptions().timeZone + '）');
    time.focus(); assert.equal(document.activeElement, time);
    assert.equal(time.dateTime, input.created_at);
    assert.doesNotMatch(container.textContent!, /最终答复尚未生成|实际生效|运行快照|run_root|0 次审批/);
    const buttons = [...container.querySelectorAll<HTMLButtonElement>('.work-status-row .turn-actions button')];
    assert.deepEqual(buttons.map((button) => button.getAttribute('aria-label')), ['运行详情', '取消运行']);
    for (const button of buttons) {
      assert.equal(button.textContent, ''); assert.equal(button.tabIndex, 0);
      button.focus(); assert.equal(document.activeElement, button);
    }
    await click('.turn-actions [aria-label="运行详情"]');
    await click('.turn-actions [aria-label="取消运行"]');
    assert.deepEqual(inspected, [base.id]); assert.deepEqual(cancelled, [base.id]);
    await render(history([running], [input], { approvalMode: 'safe', acting: { [base.id]: true } }));
    const indicator = container.querySelector<HTMLElement>('.mode-difference')!;
    assert.match(indicator.title, /本轮使用「工作区自动」，下一轮为「读取自动」/);
    indicator.focus(); assert.equal(document.activeElement, indicator);
    assert.equal(container.querySelector<HTMLButtonElement>('[aria-label="取消运行"]')!.disabled, true);
    await render(history([{ ...running, approval_mode: undefined }], [input], { approvalMode: 'safe' }));
    assert.equal(container.querySelector('.mode-difference'), null, 'missing modes must not be inferred');
    await render(history([base], audit, { approvalMode: 'safe' }));
    assert.equal(container.querySelector('.mode-difference'), null, 'completed turns need no next-turn hint');
  });

  await test('approval summary hides matching cwd and keeps raw arguments collapsed; file tools identify the primary path', async () => {
    await reset();
    for (const cwd of [undefined, '.', '/fixture/', 'sub/..', '/fixture/sub/..']) {
      const args = { command: 'pwd', ...(cwd === undefined ? {} : { cwd }) };
      await render(history([{ ...pending, pending_invocation: { tool: 'run_command', arguments: args } }]));
      assert.equal(container.querySelector('.wait-cwd'), null, String(cwd));
      assert.equal(container.querySelector('.wait-operation')?.textContent, 'pwd');
      assert.equal(container.querySelector<HTMLDetailsElement>('.wait-details')?.open, false);
    }
    await render(history([{ ...pending, approval_mode: 'full-auto', pending_invocation: { tool: 'write_file', arguments: { path: '.agents/rules.md', content: 'fixture content' }, warnings: ['修改行为文件将影响后续运行。'] } }]));
    assert.equal(container.querySelector('.wait-operation')?.textContent, 'write_file · .agents/rules.md');
    assert.equal(container.querySelector('.wait-text')?.textContent, '此调用需要你确认。');
    assert.equal(container.querySelector('.wait-warning')?.getAttribute('role'), 'alert');
    assert.ok(container.querySelector('.wait-warning')?.textContent?.includes('后续运行'));
    assert.equal(container.querySelector('.wait-details > summary')?.textContent, '详情');
    assert.doesNotMatch(container.querySelector('.wait-card')!.textContent!, /应自动放行|本轮工作区|资源范围|工作目录参数/);
  });

  await test('only authoritative current invocation creates outer keyboard-operable wait actions; acting disables both', async () => {
    await reset(); await render(history([pending]));
    const card = container.querySelector('.wait-card')!;
    assert.ok(card && !card.closest('.work'));
    assert.ok(card.textContent?.includes('cat /proc/meminfo'));
    assert.equal(card.querySelector('.wait-cwd')?.textContent, '工作目录 /fixture/system');
    assert.equal(card.querySelector('.wait-operation')?.textContent, 'cat /proc/meminfo');
    assert.equal(card.querySelector('.wait-text')?.textContent, '此调用需要你确认。');
    assert.equal(card.querySelector<HTMLDetailsElement>('.wait-details')?.open, false);
    assert.deepEqual(JSON.parse(card.querySelector('.wait-args')!.textContent!), pending.pending_invocation!.arguments);
    assert.equal(card.querySelector('.wait-context'), null);
    assert.equal(container.querySelector('.work-toggle')?.textContent, '等待批准 · 2 次工具调用 · 1 项待批准');
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    const facts = [...container.querySelectorAll('.history-fact')];
    assert.equal(facts.length, 2);
    assert.ok(facts.every((node) => node.closest('.turn-process')), 'approval history belongs only inside the process');
    const buttons = [...card.querySelectorAll<HTMLButtonElement>('button')];
    assert.equal(buttons.length, 2);
    for (const button of buttons) { assert.equal(button.type, 'button'); assert.equal(button.tabIndex, 0); button.focus(); assert.equal(document.activeElement, button); }
    await click('.wait-actions .primary'); await click('.wait-actions .button');
    assert.deepEqual(decisions, [base.id + ':approve', base.id + ':deny']);
    await render(history([pending], audit, { acting: { [base.id]: true } }));
    assert.ok([...container.querySelectorAll<HTMLButtonElement>('.wait-actions button')].every((button) => button.disabled));
    await render(history([{ ...pending, status: 'RUNNING', wait_reason: '' }]));
    assert.equal(container.querySelector('.wait-card'), null, 'stale requests are audit only, not pending');
  });

  await test('approval resolution returns to same collapsed turn; new refresh/remount uses identical projection', async () => {
    await reset(); await render(history([pending], audit.slice(0, 3)));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    const turn = container.querySelector('.turn');
    await render(history([base]));
    assert.equal(container.querySelector('.turn'), turn, 'same invocation updates its existing turn');
    assert.equal(container.querySelectorAll('.history-fact, .wait-card').length, 0);
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    const before = container.textContent;
    await reset(); await render(history([base], [...audit]));
    assert.equal(container.textContent, before);
    await click('.work-toggle');
    assert.match(container.textContent!, /已批准/);
    assert.equal(container.querySelectorAll('.turn-process [data-kind="approval_requested"]').length, 1);
    assert.equal(container.querySelectorAll('.turn-process [data-kind="approval_decision"]').length, 1);
  });

  await test('automatic expansion follows live updates, collapses after denial and allows manual audit reopening', async () => {
    await reset();
    const running = { ...pending, status: 'RUNNING', wait_reason: '' };
    await render(history([running], audit.slice(0, 3), { live: streamingFixture(base.id, '尚未提交的流式草稿') }));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('.reply-lane .reply-segment.streaming')?.textContent?.includes('尚未提交的流式草稿'));
    await render(history([{ ...running, version: 2 }], audit.slice(0, 3), { live: streamingFixture(base.id, '更新中的草稿') }));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('.reply-lane .reply-segment.streaming')?.textContent?.includes('更新中的草稿'));
    const denied = { ...decision, content: 'deny' };
    await render(history([base], [input, request, denied, finalRecord]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    assert.equal(container.querySelector('.wait-card'), null);
    assert.equal(container.querySelector('.turn-process'), null);
    assert.ok(container.querySelector('.turn-final'));
    await click('.work-toggle');
    assert.equal(container.querySelectorAll('[data-kind="approval_decision"]').length, 1);
    assert.ok(container.querySelector('.turn-process')?.textContent?.includes('已拒绝'));
    await render(history([{ ...base, version: 3 }], [input, request, denied, finalRecord]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true', 'manual expansion after finish survives refresh');
    await click('.work-toggle');
    assert.equal(container.querySelector('.history-fact'), null);
  });

  await test('human questions/answers, child pending, budget pause and reconciliation remain outside process', async () => {
    await reset();
    const question = fact('question', 'question', '选哪个区域？', { run_id: child.id, turn_id: child.turn_id! });
    const answer = fact('answer', 'answer', '上海', { run_id: child.id, turn_id: child.turn_id! });
    const childPending = { ...pending, id: child.id, parent_id: base.id, turn_id: child.turn_id };
    await render(history([{ ...base, status: 'WAITING', wait_reason: 'CHILD' }, childPending], [...audit, question, answer]));
    assert.equal(container.querySelectorAll('.turn').length, 1);
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('[data-kind="question"]') && container.querySelector('[data-kind="answer"]'));
    assert.equal(container.querySelector('[data-kind="question"]')?.closest('.work'), null);
    assert.equal(container.querySelector('[data-kind="answer"]')?.closest('.work'), null);
    assert.ok(container.querySelector('.wait-card'));
    assert.equal(container.querySelector('.wait-card')?.closest('.work'), null);
    await render(history([{ ...pending, wait_reason: 'BUDGET' }]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('[aria-label="等待补充预算"]'));
    assert.equal(container.querySelector('[aria-label="等待补充预算"]')?.closest('.work'), null);
    await render(history([{ ...pending, wait_reason: 'RECONCILIATION', unknown_invocations: [
      { invocation_id: 'inv_unknown', tool: 'write_file', arguments: { path: 'target.txt' } },
    ] }]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('[aria-label="等待确认工具结果"]'));
    assert.equal(container.querySelector('[aria-label="等待确认工具结果"]')?.closest('.work'), null);
    assert.match(container.querySelector('.wait-card')!.textContent!, /write_file · target.txt/);
    assert.match(container.querySelector('.wait-card')!.textContent!, /inv_unknown/);
    assert.equal(container.querySelector<HTMLButtonElement>('.wait-actions .primary')!.disabled, false);
    await render(history([{ ...pending, wait_reason: 'USER', question: '当前新问题' }], [input]));
    assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
    assert.ok(container.querySelector('.current-question')?.textContent?.includes('当前新问题'));
    assert.equal(container.querySelector('.current-question')?.closest('.work'), null);
  });

  await test('legacy reconciliation retries context and enables one decision for all unknown calls in the last batch', async () => {
    await reset();
    const original = api.getTrace;
    try {
      api.getTrace = async () => { throw new Error('trace unavailable'); };
      await render(history([{ ...base, status: 'WAITING', wait_reason: 'RECONCILIATION' }]));
      assert.match(container.querySelector('.wait-card [role="alert"]')!.textContent!, /trace unavailable/);
      assert.ok(container.querySelector<HTMLButtonElement>('.wait-actions .primary')!.disabled);
      const trace = await original(base.id);
      const batch = trace.run.steps[0].batches[0];
      const call = batch.calls[0];
      batch.calls.push(...['unknown-1', 'unknown-2'].map(id => ({ ...call, id, status: 'UNKNOWN' })));
      api.getTrace = async () => trace;
      await click('.wait-card [role="alert"] button');
      const card = container.querySelector('.wait-card')!;
      assert.match(card.textContent!, /unknown-1/);
      assert.match(card.textContent!, /unknown-2/);
      assert.doesNotMatch(card.textContent!, /inv_current/);
      assert.match(card.textContent!, /所有调用/);
      await click('.wait-actions .primary');
      assert.deepEqual(decisions, [base.id + ':reconcile_success']);
    } finally { api.getTrace = original; }
  });

  await test('no answer fallback from intermediate text, orphan response or child; failures stay honest', async () => {
    await reset();
    await render(history([{ ...base, status: 'FAILED', error: { message: 'fixture provider unavailable' } }], audit));
    assert.equal(container.querySelector('.turn-final'), null);
    assert.match(container.querySelector('[role="alert"]')!.textContent!, /fixture provider unavailable/);
    assert.equal(container.textContent?.match(/运行失败/g)?.length, 1);
    assert.equal(container.querySelector('.error-card'), null);
    assert.equal(container.querySelector('.work-toggle')?.textContent, '运行失败 · 2 次工具调用');
    await render(history([{ ...base, status: 'CANCELLED' }], audit));
    assert.equal(container.querySelector('.turn-final'), null);
    assert.match(container.textContent!, /已取消/);
    await render(history([], [fact('orphan', 'response', '这不是可确认的最终答复', { run_id: null, turn_id: null })]));
    assert.equal(container.querySelector('.turn-final'), null);
    assert.equal(container.textContent?.includes('这不是可确认的最终答复'), false);
    await click('.work-toggle');
    assert.ok(container.textContent?.includes('这不是可确认的最终答复'));
  });

  await test('run inspector retries partial reads, resumes at the cursor and returns focus on Escape or browser Back', async () => {
    await reset();
    const original = { ...api };
    const matchMedia = window.matchMedia;
    const fetch = globalThis.fetch;
    const media = new dom.window.EventTarget() as MediaQueryList;
    Object.assign(media, { matches: true });
    window.matchMedia = query => query.includes('1279') ? media : matchMedia(query);
    let modal = false;
    Object.assign(dom.window.HTMLDialogElement.prototype, {
      showModal() { this.open = true; modal = true; },
      show() { this.open = true; modal = false; },
      close() { this.open = false; },
    });
    const cursors: number[] = [];
    let failTrace = true;
    api.streamEvents = async (_id, after, receive) => {
      cursors.push(after);
      if (!after) { receive(log[0]); throw new Error('fixture disconnect'); }
      receive(log[1]);
    };
    api.getTrace = async id => {
      if (failTrace) throw new Error('fixture trace unavailable');
      return original.getTrace(id);
    };
    api.listRuns = async () => [base];
    api.listMessages = async () => ({ messages: audit, next_cursor: '' });
    api.listSessions = async () => [];
    globalThis.fetch = async input => {
      const path = String(input);
      if (path === '/v1/settings/model-roles') return Response.json({ version: 1, executor: { model_id: '', fallback_model_id: '' }, fast: { model_id: '', fallback_model_id: '' }, planner: { model_id: '', fallback_model_id: '' } });
      return Response.json(String(input).endsWith('/changes') ? { terminal: true, incomplete: false, batches: [] } : []);
    };
    localStorage.setItem('cloud-harness.web-session', base.session_id);
    const trigger = 'button[aria-label="运行详情"]';
    async function back(action: () => void) {
      await act(async () => {
        const done = new Promise(resolve => window.addEventListener('popstate', resolve, { once: true }));
        action();
        await done;
      });
      assert.equal(container.querySelector('.inspector'), null);
      assert.equal(document.activeElement, container.querySelector(trigger));
    }
    try {
      await render(<App />);
      await click(trigger);
      const close = container.querySelector<HTMLButtonElement>('[aria-label="关闭运行详情"]')!;
      assert.equal(document.activeElement, close);
      assert.equal(modal, true);
      assert.match(container.querySelector('.inspector [role="alert"]')!.textContent!, /fixture trace unavailable/);
      failTrace = false;
      await click('.inspector .audit-notice button');
      assert.match(container.querySelector('.trace')!.textContent!, /执行 uname -a/);
      await click('.inspector [value="events"]');
      assert.match(container.querySelector('.inspector [role="alert"]')!.textContent!, /已读取 1 条/);
      assert.equal(container.querySelectorAll('.events li').length, 1);
      await click('.inspector .audit-notice button');
      assert.deepEqual(cursors, [0, 1]);
      assert.equal(container.querySelectorAll('.events li').length, 2);
      assert.equal(container.querySelector('.inspector .audit-notice'), null);
      Object.assign(media, { matches: false });
      await act(async () => { media.dispatchEvent(new Event('change')); });
      assert.equal(modal, false);
      const sidebar = container.querySelector<HTMLElement>('#workspace-sidebar')!;
      const previouslyHidden = sidebar.hasAttribute('inert');
      await act(async () => window.dispatchEvent(new dom.window.CustomEvent('workspace-command', { detail: 'sidebar' })));
      assert.equal(sidebar.hasAttribute('inert'), !previouslyHidden, 'a modeless inspector permits native commands');
      await act(async () => window.dispatchEvent(new dom.window.CustomEvent('workspace-command', { detail: 'sidebar' })));
      await back(() => close.dispatchEvent(new dom.window.KeyboardEvent('keydown', { bubbles: true, key: 'Escape' })));
      await click(trigger);
      await back(() => window.history.back());
      api.getDoctor = async () => [{ name: 'failed_runs', status: 'fail', detail: 'fixture', run_id: base.id }];
      api.getRun = async () => base;
      api.getStats = async () => ({
        sessions: 1, runs: 1, active_runs: 0, failed_runs: 1, events: 2, model_calls: 1,
        usage: { input_tokens: 10, output_tokens: 2, cached_tokens: 0, cache_hit_rate: 0, cost: null },
        budget: { model_used: 1, model_max: 10, tool_used: 1, tool_max: 10 }, policy: { allow: 1, ask: 0, deny: 0 },
        hooks: { total: 0, warnings: 0, blocked: 0 }, recent_errors: [],
      });
      await act(async () => { container.querySelector<HTMLButtonElement>('.sidebar [aria-label="设置"]')!.click(); });
      await act(async () => { Array.from(container.querySelectorAll<HTMLButtonElement>('nav[aria-label="设置类别"] button')).find(b => b.textContent?.includes('观测'))!.click(); });
      assert.match(container.querySelector('.stat-grid')!.textContent!, /费用未知未报告缓存命中率/);
      const doctorLink = container.querySelector<HTMLButtonElement>('.doctor-row button')!;
      await act(async () => doctorLink.click());
      assert.ok(container.querySelector('.inspector[open]'));
      await act(async () => {
        const done = new Promise(resolve => window.addEventListener('popstate', resolve, { once: true }));
        container.querySelector<HTMLButtonElement>('[aria-label="关闭运行详情"]')!.click();
        await done;
      });
      assert.equal(document.activeElement, doctorLink);
    } finally {
      await reset();
      window.history.replaceState(null, '', '/ui/');
      Object.assign(api, original);
      globalThis.fetch = fetch;
      window.matchMedia = matchMedia;
    }
  });

  await test('App failed approval preserves pending, prevents duplicate submit, separates next-turn preference and survives restore', async () => {
    await reset();
    let current = { ...pending };
    let rows = audit.slice(0, 3);
    let prefs = { approval_mode: 'safe', model_id: 'default' };
    let submits = 0;
    let release: (() => void) | undefined;
    let held: Promise<void> | undefined;
    let fail = true;
    const originalFetch = globalThis.fetch;
    const originalStream = api.streamEvents;
    api.streamEvents = async (_id, _after, _cb, signal) => { if (!signal.aborted) await new Promise<void>((resolve) => signal.addEventListener('abort', () => resolve(), { once: true })); };
    globalThis.fetch = async (input, init) => {
      const path = String(input);
      let body: unknown;
      let status = 200;
      if (path === '/healthz') body = { provider: 'fixture' };
      else if (path === '/v1/models') body = [{ id: 'default', name: 'Default', model: 'fixture', provider: 'fixture' }];
      else if (path === '/v1/sessions') body = [{ id: base.session_id, created_at: now, updated_at: now, run_count: 1 }];
      else if (path.endsWith('/preferences')) {
        if (init?.method === 'PUT') prefs = JSON.parse(String(init.body));
        body = prefs;
      } else if (path.includes('/messages')) body = { messages: rows, next_cursor: '' };
      else if (path.endsWith('/runs')) body = [current];
      else if (path === '/v1/runs/' + base.id) body = current;
      else if (path.endsWith('/responses?wait=0')) {
        submits++;
        await held;
        if (fail) { status = 503; body = { error: { message: 'fixture submit failed' } }; }
        else { current = { ...base, version: current.version + 1 }; rows = audit; body = current; }
      } else throw new Error('Unexpected fixture route ' + path);
      return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
    };
    try {
      localStorage.setItem('cloud-harness.web-session', base.session_id);
      await render(<App />);
      assert.match(container.querySelector('.mode-difference')!.getAttribute('title')!, /本轮使用「工作区自动」/);
      assert.equal(container.querySelector('.run-snapshot'), null);
      assert.ok(container.querySelector('.approval-takeover'), 'pending approval takes over the composer');
      assert.equal(container.querySelector('.composer [aria-label="审批模式"]'), null);
      assert.equal(submits, 0, 'rendering the takeover must not approve the current command');
      assert.match(container.querySelector('.mode-difference')!.getAttribute('title')!, /本轮使用「工作区自动」/);
      assert.equal(container.querySelector('.run-snapshot'), null);
      assert.equal(container.querySelector('.wait-actions'), null, 'the transcript card defers to the takeover');
      held = new Promise<void>((resolve) => { release = resolve; });
      await act(async () => { const button = container.querySelector<HTMLButtonElement>('.approval-takeover .composer-controls-right .primary')!; button.click(); button.click(); });
      assert.equal(submits, 1);
      assert.ok([...container.querySelectorAll<HTMLButtonElement>('.approval-takeover .composer-controls-right button')].every((button) => button.disabled));
      await act(async () => { release!(); });
      assert.match(container.querySelector('.flash[role="alert"]')!.textContent!, /fixture submit failed/);
      assert.ok(container.querySelector('.wait-card'));
      assert.equal(container.querySelector('.turn-final'), null);
      fail = false; held = undefined;
      await click('.approval-takeover .composer-controls-right .primary');
      assert.equal(submits, 2);
      assert.equal(container.querySelectorAll('.wait-card, .history-fact, .past-runs').length, 0);
      assert.equal(container.querySelectorAll('.turn-final').length, 1);
      await click('.composer [aria-label="审批模式"]');
      await act(async () => { container.querySelectorAll<HTMLButtonElement>('.mode-option')[0].click(); });
      assert.equal(submits, 2, 'next-turn preference changes do not resubmit the approved command');
      await act(async () => { window.dispatchEvent(new dom.window.Event('focus')); await new Promise((resolve) => setTimeout(resolve, 10)); });
      assert.equal(container.querySelectorAll('.turn-final').length, 1);
      await click('.work-toggle');
      await act(async () => { window.dispatchEvent(new dom.window.Event('focus')); await new Promise((resolve) => setTimeout(resolve, 10)); });
      assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'true');
      await act(async () => { root!.unmount(); root = undefined; });
      await render(<App />);
      assert.equal(container.querySelectorAll('.turn-final').length, 1);
      assert.equal(container.querySelectorAll('.history-fact, .wait-card').length, 0);
      assert.equal(container.querySelector('.work-toggle')?.getAttribute('aria-expanded'), 'false');
    } finally {
      release?.();
      await reset();
      globalThis.fetch = originalFetch;
      api.streamEvents = originalStream;
    }
  });
} finally { await reset(); dom.window.close(); }
