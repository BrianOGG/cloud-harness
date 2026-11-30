import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';

const dom = new JSDOM('<div id="root"></div>', { url: 'http://127.0.0.1:8080/ui/' });
installRadixTestGlobals(dom);
for (const key of ['window', 'document', 'HTMLElement', 'Event'] as const) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
// jsdom does not implement dialog top-layer operations.
Object.assign(dom.window.HTMLDialogElement.prototype, {
  showModal(this: HTMLDialogElement) { this.open = true; },
  close(this: HTMLDialogElement) { this.open = false; },
});
const { createRoot } = await import('react-dom/client');
const { BrowserEntry } = await import('../src/BrowserEntry');
const root = createRoot(document.getElementById('root')!);
const frame = () => document.querySelector('iframe');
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
}

try {
  await test('opening focuses the address without contacting a site, credentials and non-HTTP URLs are rejected', async () => {
    await act(async () => root.render(<StrictMode><BrowserEntry /></StrictMode>));
    await click('内置浏览器');
    assert.equal(document.activeElement, document.querySelector('input'));
    assert.equal(frame(), null);
    for (const value of ['javascript:alert(1)', 'file:///etc/hosts', 'about:blank', '//fixture.test', 'http://me:secret@localhost']) {
      await enter(value);
      assert.ok(document.querySelector('[role="alert"]'));
      assert.equal(frame(), null);
      assert.equal(document.querySelector('a'), null);
    }
    await click('关闭预览');
  });
  await test('local preview keeps origin opaque, drops referrer and preserves an external fallback after iframe load', async () => {
    await click('内置浏览器');
    await enter('localhost:4310/start?tab=1');
    assert.equal(frame()?.src, 'http://localhost:4310/start?tab=1');
    assert.equal(frame()?.getAttribute('sandbox'), 'allow-scripts allow-forms');
    assert.equal(frame()?.getAttribute('referrerpolicy'), 'no-referrer');
    assert.ok(frame()?.hasAttribute('credentialless'));
    assert.equal(document.querySelector('bdi')?.textContent, 'http://localhost:4310');
    const link = document.querySelector('a')!;
    assert.equal(link.href, frame()?.src);
    assert.equal(link.target, '_blank');
    assert.equal(link.rel, 'noopener noreferrer');
    await act(async () => { frame()!.dispatchEvent(new Event('load')); });
    assert.match(document.querySelector('[role=status]')!.textContent!, /X-Frame-Options 或 CSP/);
    assert.doesNotMatch(document.querySelector('[role=status]')!.textContent!, /正在|成功/);
    await click('关闭预览');
  });
  await test('submitted address history truncates on a new branch and reload recreates the sandbox', async () => {
    await click('内置浏览器');
    await enter('localhost:4310/start?tab=1');
    await enter('https://fixture.invalid/page');
    await click('上一个预览地址');
    assert.equal(frame()?.src, 'http://localhost:4310/start?tab=1');
    await click('下一个预览地址');
    assert.equal(frame()?.src, 'https://fixture.invalid/page');
    const old = frame();
    await click('重新加载预览');
    assert.notEqual(frame(), old);
    await click('上一个预览地址');
    await enter('http://[::1]:3141/');
    assert.ok(document.querySelector<HTMLButtonElement>('[aria-label="下一个预览地址"]')!.disabled);
    await act(async () => { document.querySelector('dialog')!.dispatchEvent(new Event('cancel', { cancelable: true })); });
    assert.equal(frame(), null);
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
