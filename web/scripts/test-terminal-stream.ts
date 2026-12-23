import assert from 'node:assert/strict';
import { test } from 'node:test';
import { terminalApi } from '../src/terminalApi';
import { TerminalEmulator } from '../src/terminalEmulator';

await test('PTY stream distinguishes premature EOF from a reported process exit and explicit abort', async t => {
  const snap = (running: boolean) => `event: terminal.snapshot\ndata: {"running":${running},"data":""}\n\n`;
  const exit = 'event: terminal.exit\ndata: {"exit_code":7}\n\n';
  let response = snap(true);
  t.mock.method(globalThis, 'fetch', async () => new Response(response));
  const events: Array<string | number> = [];
  const handlers = {
    onSnapshot: (_: Uint8Array, running: boolean) => events.push(running ? 'running' : 'exited'),
    onOutput: () => {},
    onExit: (code: number) => events.push(code),
    onError: (message: string) => events.push(message),
  };
  await terminalApi.stream('fixture', new AbortController().signal, handlers);
  assert.equal(events.shift(), 'running');
  assert.match(String(events.shift()), /输出连接已断开/);
  response = snap(true) + exit;
  await terminalApi.stream('fixture', new AbortController().signal, handlers);
  assert.deepEqual(events.splice(0), ['running', 7]);
  response = snap(false);
  await terminalApi.stream('fixture', new AbortController().signal, handlers);
  assert.deepEqual(events.splice(0), ['exited']);
  const abort = new AbortController();
  abort.abort();
  await terminalApi.stream('fixture', abort.signal, handlers);
  assert.deepEqual(events, []);
});

await test('shorter viewport keeps recent lines and puts displaced rows in scrollback', () => {
  const term = new TerminalEmulator(20, 10);
  const expected = Array.from({ length: 10 }, (_, i) => 'line ' + i);
  term.write(expected.join('\r\n'));
  const lines = () => term.snapshot().lines.map(line => line.spans.map(span => span.text).join('').trimEnd());
  term.resize(20, 5);
  assert.equal(term.snapshot().cursorRow, 4);
  assert.deepEqual(lines(), expected);
  term.resize(20, 10);
  assert.deepEqual(lines(), expected);
});

await test('combining marks arriving in separate chunks do not consume a terminal column', () => {
  const term = new TerminalEmulator(20, 5);
  const bytes = (value: string) => new TextEncoder().encode(value);
  term.writeBytes(bytes('中e'));
  term.writeBytes(bytes('\u0301'));
  assert.equal(term.snapshot().cursorCol, 3);
  assert.match(term.snapshot().lines[0].spans[0].text, /^中e\u0301/);
});
