import assert from 'node:assert/strict';
import { api, parseEventStream } from '../src/api';
import type { HarnessEvent } from '../src/api';
import { dayGroup } from '../src/format';
import { buildWork, deltaText, mergeEvents, messageResponseId, prepareLiveReconnect, responseMessageId, updateLiveReply } from '../src/timeline';

// The event log of a run that waits for approval, runs two tools, delegates a child, and answers.
const log = parseEventStream([
  ['1', 'run.created', '{"session_id":"ses_1"}'],
  ['2', 'model.completed', '{"action":"EXECUTE","input_tokens":32,"output_tokens":12,"latency_ms":2}'],
  ['4', 'tool.batch', '{"calls":[{"name":"write_file","provider_call_id":"a","status":"WAITING_APPROVAL"},{"name":"list_files","provider_call_id":"b","status":"PENDING"}],"status":"waiting_approval"}'],
  ['5', 'run.WAITING', '{"status":"WAITING","wait_reason":"APPROVAL"}'],
  ['7', 'invocation.RUNNING', '{"provider_call_id":"a","status":"RUNNING","tool":"write_file"}'],
  ['8', 'invocation.SUCCEEDED', '{"provider_call_id":"a","status":"SUCCEEDED","tool":"write_file"}'],
  ['11', 'invocation.SUCCEEDED', '{"provider_call_id":"b","status":"SUCCEEDED","tool":"list_files"}'],
  ['12', 'model.completed', '{"action":"EXECUTE","input_tokens":40,"output_tokens":10,"latency_ms":3}'],
  ['14', 'invocation.RUNNING', '{"provider_call_id":"a","status":"RUNNING","tool":"delegate_task"}'],
  ['16', 'child.started', '{"agent":"explorer","child_run_id":"run_child"}'],
  ['18', 'child.finished', '{"agent":"explorer","child_run_id":"run_child","status":"COMPLETED"}'],
  ['20', 'tool.batch', '{"calls":[{"name":"delegate_task","provider_call_id":"a","status":"SUCCEEDED"}],"status":"complete"}'],
  ['21', 'model.completed', '{"action":"ANSWER","input_tokens":50,"output_tokens":20,"latency_ms":5}'],
  ['22', 'run.completed', '{"status":"COMPLETED"}'],
].map(([id, type, data]) => `id: ${id}\nevent: ${type}\ndata: ${data}\n\n`).join(''));

const work = buildWork(log);
assert.deepEqual(
  work.items.map((item) => (item.kind === 'tool' ? `${item.name}:${item.status}` : item.kind === 'model' ? item.action : item.kind === 'child' ? `child:${item.status}` : item.label)),
  ['EXECUTE', 'write_file:SUCCEEDED', 'list_files:SUCCEEDED', 'EXECUTE', 'delegate_task:SUCCEEDED', 'child:COMPLETED', 'ANSWER'],
);
assert.deepEqual([work.modelCalls, work.toolCalls, work.inputTokens, work.outputTokens, work.latencyMs], [3, 3, 122, 42, 10]);

// Events seen so far while the run waits: the pending calls are listed with their wait states.
assert.deepEqual(
  buildWork(log.slice(0, 4)).items.map((item) => (item.kind === 'tool' ? item.status : item.kind)),
  ['model', 'WAITING_APPROVAL', 'PENDING'],
);
// A denial runs nothing: the batch event after it carries the outcome of both calls.
const denied = { seq: 6, type: 'tool.batch', data: '{"calls":[{"name":"write_file","provider_call_id":"a","status":"DENIED"},{"name":"list_files","provider_call_id":"b","status":"SKIPPED"}],"status":"complete"}' };
assert.deepEqual(
  buildWork([...log.slice(0, 4), denied]).items.map((item) => (item.kind === 'tool' ? item.status : item.kind)),
  ['model', 'DENIED', 'SKIPPED'],
);
assert.deepEqual(buildWork([{ seq: 1, type: 'model.completed', data: 'not json' }]).items, [
  { kind: 'model', seq: 1, action: '', inputTokens: 0, outputTokens: 0, latencyMs: 0 },
]);

assert.equal(deltaText('{"text":"你好"}'), '你好');
assert.equal(deltaText('{"delta":"x"}'), 'x');
assert.equal(deltaText('oops'), '');

const merged = mergeEvents(log.slice(0, 3), [log[1], log[4], log[3], { seq: 0, type: 'stream.delta', data: '{}' }]);
assert.deepEqual(merged.map((event) => event.seq), [1, 2, 4, 5, 7]);
const same = log.slice(0, 2);
assert.equal(mergeEvents(same, [log[0]]), same);

const now = new Date(2026, 10, 22, 15, 0, 0);
assert.equal(dayGroup(new Date(2026, 10, 22, 0, 5).toISOString(), now), '今天');
assert.equal(dayGroup(new Date(2026, 10, 21, 23, 55).toISOString(), now), '昨天');
assert.equal(dayGroup(new Date(2026, 10, 17, 9, 0).toISOString(), now), '近 7 天');
assert.equal(dayGroup(new Date(2026, 9, 1).toISOString(), now), '更早');
assert.equal(dayGroup(undefined, now), '更早');

// streamEvents hands over each block as it arrives, including deltas split across chunks.
Object.defineProperty(globalThis, 'localStorage', { value: { getItem: () => null }, configurable: true });
const chunks = ['id: 3\nevent: run.resumed\ndata: {}\n\nevent: stream.delta\nda', 'ta: {"text":"he"}\n\n: ping\n\n', 'event: stream.delta\ndata: {"text":"llo"}\n\nid: 4\nevent: run.completed\ndata: {}\n\n'];
let request: { url: string; headers: Headers } | undefined;
Object.defineProperty(globalThis, 'fetch', {
  value: async (url: string, options?: RequestInit) => {
    request = { url, headers: new Headers(options?.headers) };
    const encoder = new TextEncoder();
    return new Response(new ReadableStream({
      start(controller) {
        for (const chunk of chunks) controller.enqueue(encoder.encode(chunk));
        controller.close();
      },
    }), { status: 200 });
  },
  configurable: true,
});
const seen: HarnessEvent[] = [];
await api.streamEvents('run_live', 2, (event) => seen.push(event), new AbortController().signal);
assert.equal(request?.url, '/v1/runs/run_live/events');
assert.equal(request?.headers.get('Last-Event-ID'), '2');
assert.equal(request?.headers.has('Authorization'), false);
assert.deepEqual(seen.map((event) => `${event.seq}:${event.type}`), ['3:run.resumed', '0:stream.delta', '0:stream.delta', '4:run.completed']);
assert.equal(seen.filter((event) => event.seq === 0).map((event) => deltaText(event.data)).join(''), 'hello');

// Live reply segments: deltas append in place, completion keeps the segment on
// screen for durable-message reconciliation, and only uncommitted text resets.
const delta = (text: string): HarnessEvent => ({ seq: 0, type: 'stream.delta', data: JSON.stringify({ text }) });
const completed = (action: string, responseId: string): HarnessEvent => ({ seq: 2, type: 'model.completed', data: JSON.stringify({ action, response_id: responseId }) });
let reply = updateLiveReply(undefined, delta('Hel'));
reply = updateLiveReply(reply, delta('lo'));
assert.deepEqual(reply?.segments.map((segment) => [segment.key, segment.text, segment.state]), [['live-0', 'Hello', 'streaming']]);

reply = updateLiveReply(reply, completed('EXECUTE', 'rsp_first'));
assert.deepEqual(reply?.segments.map((segment) => [segment.text, segment.state, segment.responseId, segment.action]), [
  ['Hello', 'awaiting-commit', 'rsp_first', 'EXECUTE'],
]);
reply = updateLiveReply(reply, delta('下一 response'));
assert.deepEqual(reply?.segments.map((segment) => [segment.key, segment.state]), [['live-0', 'awaiting-commit'], ['live-1', 'streaming']], 'the next delta starts a new segment after a non-ANSWER completion');

reply = updateLiveReply(reply, { seq: 0, type: 'stream.reset', data: 'null' });
assert.deepEqual(reply?.segments.map((segment) => segment.text), ['Hello'], 'reset removes only the uncommitted streaming segment');
reply = updateLiveReply(reply, delta('最终'));
reply = updateLiveReply(reply, completed('ANSWER', 'rsp_final'));
assert.deepEqual(reply?.segments.at(-1), { key: 'live-2', text: '最终', state: 'awaiting-commit', responseId: 'rsp_final', action: 'ANSWER' }, 'ANSWER completion is final-capable and remains visible');
const beforeTerminal = reply;
reply = updateLiveReply(reply, { seq: 3, type: 'run.completed', data: '{}' });
assert.equal(reply, beforeTerminal, 'terminal completion never blanks an awaiting segment');

reply = updateLiveReply(reply, delta('不会被保存'));
reply = updateLiveReply(reply, { seq: 4, type: 'run.failed', data: '{}' });
assert.deepEqual(reply?.segments.map((segment) => segment.text), ['Hello', '最终'], 'provider failure removes only the uncommitted segment');

assert.equal(responseMessageId('rsp_123'), 'msg_response_rsp_123');
assert.equal(messageResponseId('msg_response_rsp_123'), 'rsp_123');
assert.equal(messageResponseId('msg_answer_run_1'), '');

let reconnect = updateLiveReply(undefined, delta('Hello'));
reconnect = updateLiveReply(reconnect, delta(' world'));
reconnect = prepareLiveReconnect(reconnect);
reconnect = updateLiveReply(reconnect, delta('Hello world!'));
assert.deepEqual(reconnect?.segments, [{ key: 'live-0', text: 'Hello world!', state: 'streaming', restart: undefined }], 'a reconnect replaces the replayed response-so-far without changing segment identity');

console.log('work timeline, event merge, session groups, and live event stream: ok');
