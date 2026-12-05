import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import React, { act } from 'react';
import type { Root } from 'react-dom/client';
import type { SessionMessage } from '../src/api';
import { findUserTextSecrets, getUserTextSegments, maskUserText } from '../src/secretFormats';
import { installRadixTestGlobals } from './radix-test-shims';

const API_KEY = 'sk-proj-1234567890abcdefghijklmnop';
const JWT = 'eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJmaXh0dXJlIn0.c2lnbmF0dXJlMTIzNDU2Nzg';
const PRIVATE_KEY = ['-----BEGIN RSA PRIVATE KEY-----', 'MIIEowIBAAKBAQEfixture', '-----END RSA PRIVATE KEY-----'].join('\n');

function secrets(text: string) {
  return getUserTextSegments(text).filter(segment => segment.type === 'secret');
}

await test('recognizes common API key formats without including surrounding text', () => {
  const fixtures = [
    API_KEY,
    'sk_live_1234567890abcdefghij',
    'ghp_1234567890abcdefghijklmnopqrst',
    'github_pat_1234567890abcdefghij_ABCDEF',
    'xoxb-1234567890-abcdefghij',
    'AIza1234567890abcdefghijklmnopqrstuvwxyz',
    'AKIA1234567890ABCDEF',
    'glpat-1234567890abcdefghij',
    'npm_1234567890abcdefghijkl',
  ];
  for (const value of fixtures) {
    const found = secrets('use ' + value + ' please');
    assert.equal(found.length, 1, value);
    assert.equal(found[0].text, value);
    assert.equal(found[0].kind, 'api-key');
  }
  assert.deepEqual(secrets('task-short and prefix' + API_KEY + 'suffix'), [], 'known key boundaries avoid partial matches');
});

await test('plain display masking protects titles, menu labels, and attributes', () => {
  const input = 'title ' + API_KEY + ' https://user:password@example.com/path'
  const masked = maskUserText(input)
  assert.equal(masked.includes(API_KEY), false)
  assert.equal(masked.includes('password'), false)
  assert.equal(masked.includes('••••••••'), true)
  assert.equal(maskUserText('ordinary title'), 'ordinary title')
})

await test('masks assignment values, quoted passwords, and authorization schemes', () => {
  const fixtures: Array<[string, string, string]> = [
    ['API_KEY=' + API_KEY, API_KEY, 'api-key'],
    ['export ACCESS_TOKEN=abcdef123456', 'abcdef123456', 'token'],
    ['{"client_secret":"shhhhhh"}', 'shhhhhh', 'api-key'],
    ["password: 'a'", 'a', 'password'],
    ['passwd=hunter2', 'hunter2', 'password'],
    ['Authorization: Bearer abcdef123456', 'abcdef123456', 'token'],
    ['authorization: Basic dXNlcjpwYXNz', 'dXNlcjpwYXNz', 'token'],
    ['refresh_token => "refresh-123456"', 'refresh-123456', 'token'],
  ];
  for (const [text, value, kind] of fixtures) {
    const found = secrets(text);
    assert.equal(found.length, 1, text);
    assert.equal(found[0].text, value, text);
    assert.equal(found[0].kind, kind, text);
    assert.equal(getUserTextSegments(text).map(segment => segment.text).join(''), text);
  }
});

await test('masks complete JWT and private key blocks, including unterminated keys', () => {
  assert.deepEqual(secrets('token ' + JWT + ' end').map(secret => [secret.text, secret.kind]), [[JWT, 'jwt']]);
  for (const value of [
    PRIVATE_KEY,
    ['-----BEGIN OPENSSH PRIVATE KEY-----', 'fixture', '-----END OPENSSH PRIVATE KEY-----'].join('\n'),
    ['-----BEGIN EC PRIVATE KEY-----', 'unfinished-fixture'].join('\n'),
  ]) {
    const found = secrets(value.endsWith('-----') ? 'before\n' + value + '\nafter' : 'before\n' + value);
    assert.equal(found.length, 1);
    assert.equal(found[0].text, value);
    assert.equal(found[0].kind, 'private-key');
  }
});

await test('masks only the password portion of URLs', () => {
  const fixtures = [
    'postgres://alice:s3cr3t@db.example.test:5432/app?sslmode=require',
    'https://user:p%40ssword@example.test/path?next=/home',
    'redis://:fixture-password@cache.example.test/0',
    'password=https://alice:url-password@example.test/path',
  ];
  for (const text of fixtures) {
    const found = secrets(text);
    assert.equal(found.length, 1, text);
    assert.equal(found[0].kind, 'url-password');
    assert.equal(getUserTextSegments(text).map(segment => segment.text).join(''), text);
    assert.ok(text.includes(found[0].text));
  }
  assert.equal(secrets(fixtures[0])[0].text, 's3cr3t');
  assert.equal(secrets(fixtures[1])[0].text, 'p%40ssword');
  assert.deepEqual(secrets('https://alice@example.test/path'), []);
});

await test('keeps duplicate values independently addressable and losslessly segmented', () => {
  const text = 'first ' + API_KEY + '\nsecond ' + API_KEY + '\n' + JWT;
  const found = secrets(text);
  assert.deepEqual(found.map(secret => secret.text), [API_KEY, API_KEY, JWT]);
  assert.deepEqual(found.map(secret => secret.kind), ['api-key', 'api-key', 'jwt']);
  assert.equal(getUserTextSegments(text).map(segment => segment.text).join(''), text);
  for (let index = 1; index < found.length; index++) assert.ok(found[index - 1].end <= found[index].start);
});

await test('does not mask placeholders or ordinary prose', () => {
  for (const text of [
    'Please rotate the API key tomorrow.',
    'token = REDACTED',
    'api_key: your_api_key',
    'password: true',
    'The token bucket is empty.',
    'https://example.test/docs?token=count',
  ]) assert.deepEqual(secrets(text), [], text);
  assert.deepEqual(getUserTextSegments(''), []);
  assert.deepEqual(findUserTextSecrets(''), []);
});

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { MessageList } = await import('../src/MessageList');
const { SecretText, UserText } = await import('../src/SecretText');
const container = document.getElementById('root')!;
let root: Root | undefined;
const copied: string[] = [];
let clipboardFails = false;
Object.defineProperty(navigator, 'clipboard', {
  configurable: true,
  value: { writeText: async (value: string) => {
    if (clipboardFails) throw new Error('clipboard denied');
    copied.push(value);
  } },
});

async function render(element: React.ReactNode) {
  if (root) await act(async () => root!.unmount());
  root = createRoot(container);
  await act(async () => root!.render(element));
}

async function click(selector: string) {
  const node = container.querySelector<HTMLElement>(selector);
  assert.ok(node, selector);
  await act(async () => node!.click());
}

try {
  await test('masked credentials never appear in DOM text or attributes until revealed', async () => {
    await render(<UserText text={'key ' + API_KEY + '\nurl postgres://alice:p%40ssword@db.test/app'} />);
    assert.equal(container.querySelectorAll('[data-secret-kind]').length, 2);
    assert.equal(container.innerHTML.includes(API_KEY), false);
    assert.equal(container.innerHTML.includes('p%40ssword'), false);
    assert.equal(container.textContent?.includes('••••••••'), true);
    assert.equal(container.querySelector('[data-secret-kind="api-key"]')?.getAttribute('aria-pressed'), 'false');
    assert.equal(container.querySelector('[data-secret-kind="url-password"]')?.getAttribute('aria-pressed'), 'false');
  });

  await test('each value reveals and hides independently, including duplicate values', async () => {
    await render(<UserText text={API_KEY + ' then ' + API_KEY} />);
    const buttons = () => [...container.querySelectorAll<HTMLButtonElement>('[data-secret-kind="api-key"]')];
    assert.equal(buttons().length, 2);
    await click('[data-secret-kind="api-key"]');
    assert.equal(container.textContent?.includes(API_KEY), true);
    assert.equal(buttons()[1].getAttribute('aria-pressed'), 'false');
    assert.equal(buttons()[1].textContent?.includes(API_KEY), false);
    await click('[data-secret-kind="api-key"]:nth-of-type(2)');
    assert.equal(buttons()[1].getAttribute('aria-pressed'), 'true');
    await click('[data-secret-kind="api-key"]');
    assert.equal(buttons()[0].getAttribute('aria-pressed'), 'false');
    assert.equal(buttons()[1].getAttribute('aria-pressed'), 'true');
  });

  await test('changing the text resets reveal state for credentials at the same index', async () => {
    await render(<SecretText text={API_KEY} />);
    await click('[data-secret-kind]');
    assert.equal(container.textContent?.includes(API_KEY), true);
    const replacement = 'ghp_1234567890abcdefghijklmnopqrst';
    await act(async () => root!.render(<SecretText text={replacement} />));
    assert.equal(container.textContent?.includes(replacement), false);
    assert.equal(container.querySelector('[data-secret-kind]')?.getAttribute('aria-pressed'), 'false');
  });

  await test('copy uses the exact original payload even while every credential is masked', async () => {
    const original = 'line one\nAPI_KEY=' + API_KEY + '\n' + JWT + '\n';
    copied.length = 0;
    await render(<UserText text={original}><time dateTime="2026-12-05T00:00:00Z">time</time></UserText>);
    assert.equal(container.textContent?.includes(API_KEY), false);
    await click('[aria-label="复制原始消息（含凭据）"]');
    assert.deepEqual(copied, [original]);
    assert.equal(container.querySelector('[role="status"]')?.textContent, '已复制原文');
    assert.ok(container.querySelector('time[datetime="2026-12-05T00:00:00Z"]'));
  });

  await test('clipboard failures show accessible feedback without exposing secrets', async () => {
    clipboardFails = true;
    await render(<UserText text={API_KEY} />);
    await click('[aria-label="复制原始消息（含凭据）"]');
    assert.equal(container.querySelector('[role="status"]')?.textContent, '复制失败，请显示后手动复制');
    assert.equal(container.innerHTML.includes(API_KEY), false);
    clipboardFails = false;
  });

  await test('MessageList masks sent user text without mutating model/history payload', async () => {
    const content = 'Use ' + API_KEY + ' and ' + JWT;
    const message: SessionMessage = Object.freeze({
      id: 'msg-fixture', session_id: 'session-fixture', run_id: 'run-fixture', turn_id: 'turn-fixture',
      role: 'user', kind: 'input', status: 'recorded', content, event: 'input',
      created_at: '2026-12-05T00:00:00Z',
    });
    const messages = Object.freeze([message]);
    const before = JSON.stringify(messages);
    let rewound = 0;
    await render(<MessageList messages={messages} rewindMessageId={message.id} onRewind={() => rewound++} />);
    assert.equal(container.querySelectorAll('[data-secret-kind]').length, 2);
    assert.equal(container.innerHTML.includes(API_KEY), false);
    assert.equal(container.innerHTML.includes(JWT), false);
    assert.equal(message.content, content);
    assert.equal(JSON.stringify(messages), before);
    assert.ok(container.querySelector('time')?.getAttribute('datetime'));
    await click('[aria-label="回滚到此轮"]');
    assert.equal(rewound, 1);
    assert.equal(JSON.stringify(messages), before);
  });

  await test('plain and empty user text retains existing rendering', async () => {
    await render(<UserText text="ordinary message" />);
    assert.equal(container.querySelector('.user-bubble')?.textContent, 'ordinary message');
    assert.equal(container.querySelector('[aria-label="复制原始消息（含凭据）"]'), null);
    await render(<UserText text="" />);
    assert.equal(container.querySelector('.user-bubble')?.textContent, '（空消息）');
  });
} finally {
  if (root) await act(async () => root!.unmount());
  dom.window.close();
}
