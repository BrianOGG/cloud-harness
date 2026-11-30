import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';

const dom = new JSDOM('<div id="root"></div>', { url: 'http://127.0.0.1:8080/ui/' });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'HTMLElement', 'Event'] as const) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, localStorage: dom.window.localStorage });
Object.assign(dom.window.HTMLDialogElement.prototype, {
  showModal(this: HTMLDialogElement) { this.open = true; },
  close(this: HTMLDialogElement) { this.open = false; },
});
let frameBoxWidth = 900;
let frameBoxHeight = 560;
Object.defineProperties(dom.window.HTMLElement.prototype, {
  clientWidth: { configurable: true, get(this: HTMLElement) { return this.classList.contains('browser-frame') ? frameBoxWidth : 0; } },
  clientHeight: { configurable: true, get(this: HTMLElement) { return this.classList.contains('browser-frame') ? frameBoxHeight : 0; } },
});
Object.defineProperty(dom.window, 'devicePixelRatio', { configurable: true, value: 2 });
const previewStyles = dom.window.document.createElement('style');
previewStyles.textContent = readFileSync(new URL('../src/BrowserPreview.css', import.meta.url), 'utf8');
dom.window.document.head.append(previewStyles);
const { createRoot } = await import('react-dom/client');
const { BrowserEntry } = await import('../src/BrowserEntry');
const root = createRoot(document.getElementById('root')!);
const frame = () => document.querySelector('iframe');
const image = () => document.querySelector<HTMLImageElement>('.browser-frame img');
async function click(label: string) {
  const button = document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
  assert.ok(button && !button.disabled, label);
  await act(async () => button.click());
}
async function enter(address: string) {
  const input = document.querySelector('input')!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')!.set!.call(input, address);
    input.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await act(async () => { input.form!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); });
  await act(async () => new Promise(resolve => setTimeout(resolve, 0)));
}
function json(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } });
}
function frames() {
  const event = 'event: browser.frame\ndata: {"data":"/9j/4AAQSkZJRg==","media_type":"image/jpeg","viewport_width":1280,"viewport_height":800,"image_width":1280,"image_height":800}\n\n';
  let sent = false;
  return new Response(new ReadableStream({
    start(controller) {
      if (!sent) {
        sent = true;
        controller.enqueue(new TextEncoder().encode(event));
      }
    },
  }), { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
}

try {
  await test('opening does not create an iframe and illegal addresses are still rejected', async () => {
    await act(async () => root.render(<StrictMode><BrowserEntry sessionId="ses_fixture" /></StrictMode>));
    await click('内置浏览器');
    assert.equal(document.activeElement, document.querySelector('input'));
    assert.equal(frame(), null);
    for (const value of ['javascript:alert(1)', 'file:///etc/hosts', 'about:blank', '//fixture.test', 'http://me:secret@localhost']) {
      await enter(value);
      assert.ok(document.querySelector('[role="alert"]'));
      assert.equal(frame(), null);
    }
    await click('关闭预览');
  });

  await test('server frames render in an image and user navigation posts to the session runtime', async () => {
    const posts: string[] = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/browser')) return json({ enabled: true, available: true, active: false, ready: false });
        if (url.endsWith('/browser/frames')) return frames();
        if (url.endsWith('/browser/navigate')) {
          posts.push(JSON.parse(String(init?.body)).url);
          return json({ ok: true, url: posts.at(-1), title: 'fixture' });
        }
        return json({ error: 'unexpected' }, 404);
      },
    });
    await click('内置浏览器');
    await act(async () => new Promise(resolve => setTimeout(resolve, 5)));
    assert.equal(frame(), null);
    assert.match(image()?.src || '', /^data:image\/jpeg;base64,/);
    assert.equal(image()?.dataset.viewportWidth, '1280');
    assert.equal(image()?.dataset.viewportHeight, '800');
    assert.equal(image()?.dataset.imageWidth, '1280');
    assert.equal(image()?.dataset.imageHeight, '800');
    assert.equal(image()?.style.width, '640px');
    assert.equal(image()?.style.height, '400px');
    assert.equal(window.getComputedStyle(image()!).objectFit, 'contain');
    frameBoxWidth = 500;
    frameBoxHeight = 300;
    await act(async () => { window.dispatchEvent(new Event('resize')); });
    assert.equal(image()?.style.width, '480px');
    assert.equal(image()?.style.height, '300px');
    await enter('localhost:4310/start?tab=1');
    assert.deepEqual(posts, ['http://localhost:4310/start?tab=1']);
    assert.equal(document.querySelector('bdi')?.textContent, 'http://localhost:4310');
    const link = document.querySelector('a')!;
    assert.equal(link.href, 'http://localhost:4310/start?tab=1');
    assert.equal(link.target, '_blank');
    assert.equal(link.rel, 'noopener noreferrer');
    await click('关闭预览');
  });

  await test('address history drives the same runtime and truncates on a new branch', async () => {
    await click('内置浏览器');
    await enter('localhost:4310/one');
    await enter('https://fixture.invalid/two');
    await click('上一个预览地址');
    assert.equal((document.querySelector('input') as HTMLInputElement).value, 'http://localhost:4310/one');
    await click('下一个预览地址');
    assert.equal((document.querySelector('input') as HTMLInputElement).value, 'https://fixture.invalid/two');
    await click('上一个预览地址');
    await enter('http://[::1]:3141/');
    assert.ok(document.querySelector<HTMLButtonElement>('[aria-label="下一个预览地址"]')!.disabled);
    await act(async () => { document.querySelector('dialog')!.dispatchEvent(new Event('cancel', { cancelable: true })); });
    assert.equal(document.querySelector('dialog'), null);
    assert.equal(document.activeElement?.getAttribute('aria-label'), '内置浏览器');
  });

  await test('desktop launch sends only the open command and never embeds a preview in the workspace web view', async () => {
    const messages: unknown[] = [];
    Object.defineProperty(window, 'webkit', { value: { messageHandlers: { workspaceBrowser: { postMessage: (body: unknown) => messages.push(body) } } } });
    await click('内置浏览器');
    assert.deepEqual(messages, ['open']);
    assert.equal(document.querySelector('dialog, iframe'), null);
  });
} finally {
  await act(async () => root.unmount());
  dom.window.close();
}
