import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act } from 'react';

const dom = new JSDOM('<div id="root"></div>', { url: 'http://fixture.invalid/ui/' });
installRadixTestGlobals(dom);
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { ProcessCall } = await import('../src/Chat');
const { HTTP_TOKEN_KEY } = await import('../src/api');
const root = createRoot(document.getElementById('root')!);
const artifact = { id: 'timg_fixture', sha256: 'aa', media_type: 'image/png', width: 1, height: 1, size_bytes: 68 };
const call = { id: 'inv_fixture', name: 'browser_screenshot', status: 'SUCCEEDED', arguments: {}, result: { ok: true, data: { ok: true, url: 'https://example.com/', title: 'fixture', image_persisted: true, image_artifacts: [artifact] } } };
async function render(element: React.ReactNode) {
  await act(async () => root.render(element));
}
async function flush() {
  await act(async () => new Promise(resolve => setTimeout(resolve, 0)));
}
async function click(selector: string) {
  const node = document.querySelector<HTMLElement>(selector);
  assert.ok(node, selector);
  await act(async () => node.click());
}

try {
  await test('browser_screenshot artifact renders, expands, closes, uses bearer fetch, and revokes the blob URL', async () => {
    localStorage.setItem(HTTP_TOKEN_KEY, 'fixture-token');
    const created: string[] = [];
    const revoked: string[] = [];
    const authorization: string[] = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        authorization.push(String(new Headers(init?.headers).get('Authorization')));
        assert.equal(String(input), '/v1/runs/run_fixture/tool-images/timg_fixture');
        return new Response(new Blob(['png']), { status: 200, headers: { 'Content-Type': 'image/png' } });
      },
    });
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: () => { const url = 'blob:fixture-' + (created.length + 1); created.push(url); return url; } });
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: (url: string) => revoked.push(url) });
    await render(<ProcessCall runId="run_fixture" call={call} />);
    assert.equal(document.querySelector('.tool-image'), null, 'collapsed detail does not fetch or flood the transcript');
    await click('.process-call summary');
    await flush();
    const img = document.querySelector<HTMLImageElement>('.tool-image-thumb img');
    assert.ok(img, 'thumbnail img');
    assert.match(img.src, /^blob:fixture-/);
    assert.ok(authorization.includes('Bearer fixture-token'));
    const preTexts = Array.from(document.querySelectorAll('.process-call pre')).map((node) => node.textContent || '');
    assert.ok(preTexts.some((text) => text.includes('image_artifacts')), 'metadata JSON remains visible without bytes');
    await click('.tool-image-thumb');
    assert.ok(document.querySelector('.tool-image-full'), 'expanded image');
    assert.equal(document.querySelector<HTMLElement>('[role="dialog"]')?.getAttribute('aria-modal'), 'true');
    await click('[aria-label="关闭截图"]');
    assert.equal(document.querySelector('.tool-image-full'), null);
    const visible = img.src;
    await act(async () => root.render(<div />));
    assert.ok(revoked.includes(visible), `blob was not revoked: ${JSON.stringify({ created, revoked })}`);
  });

  await test('calls without image artifacts render unchanged', async () => {
    await render(<ProcessCall key="plain" runId="run_fixture" call={{ ...call, id: 'plain', name: 'read_file', result: { ok: true, data: { text: 'fixture' } } }} />);
    await click('.process-call summary');
    assert.equal(document.querySelector('.tool-image'), null);
    assert.equal(document.querySelector('summary')?.textContent?.includes('read_file'), true);
    assert.ok(Array.from(document.querySelectorAll('.process-call pre')).some((node) => /fixture/.test(node.textContent || '')));
  });

  await test('missing artifact degrades to an inline error', async () => {
    Object.defineProperty(globalThis, 'fetch', { configurable: true, value: async () => new Response('missing', { status: 404, statusText: 'Not Found' }) });
    await render(<ProcessCall key="missing" runId="run_fixture" call={call} />);
    await click('.process-call summary');
    await flush();
    assert.match(document.querySelector('[role="alert"]')!.textContent!, /截图不可用/);
    assert.equal(document.querySelector('.tool-image-thumb'), null);
  });
} finally {
  await act(async () => root.unmount());
  dom.window.close();
}
