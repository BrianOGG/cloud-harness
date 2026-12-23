import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode } from 'react';

const dom = new JSDOM('<div id="root"></div>', { url: 'http://127.0.0.1:8080/ui/' });
installRadixTestGlobals(dom);
Object.assign(dom.window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
for (const key of ['window', 'document', 'HTMLElement', 'Event'] as const) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key] });
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, localStorage: dom.window.localStorage, sessionStorage: dom.window.sessionStorage });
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
Object.defineProperty(dom.window.HTMLImageElement.prototype, 'getBoundingClientRect', {
  configurable: true,
  value(this: HTMLImageElement) {
    const width = parseFloat(this.style.width) || 0;
    const height = parseFloat(this.style.height) || 0;
    return { left: 100, top: 40, width, height, right: 100 + width, bottom: 40 + height, x: 100, y: 40, toJSON: () => ({}) };
  },
});
Object.defineProperty(dom.window, 'devicePixelRatio', { configurable: true, value: 2 });
const previewStyles = dom.window.document.createElement('style');
previewStyles.textContent = readFileSync(new URL('../src/BrowserPreview.css', import.meta.url), 'utf8');
dom.window.document.head.append(previewStyles);
const { createRoot } = await import('react-dom/client');
const { BrowserEntry, BrowserPanel } = await import('../src/BrowserEntry');
const { extractLocalPortTarget, parsePortTarget } = await import('../src/browserInput');
const { Markdown } = await import('../src/Markdown');
const { WorkspaceLinkContext, resolveWorkspaceFileHref } = await import('../src/workspaceLinkContext');
const { TerminalEmulator, encodeTerminalKey } = await import('../src/terminalEmulator');
const root = createRoot(document.getElementById('root')!);
const frame = () => document.querySelector('iframe');
const image = () => document.querySelector<HTMLImageElement>('.browser-frame img');
async function click(label: string) {
  const button = document.querySelector<HTMLButtonElement>(`button[aria-label="${label}"]`)!;
  assert.ok(button && !button.disabled, label);
  await act(async () => button.click());
}
async function clickText(text: string) {
  const button = [...document.querySelectorAll<HTMLButtonElement>('button')].find(candidate => candidate.textContent === text);
  assert.ok(button && !button.disabled, text);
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
  await test('dock panes retain the flex height needed by file and terminal previews', () => {
    assert.match(previewStyles.textContent || '', /\.browser-dock-pane\s*\{[^}]*flex:\s*1/)
    assert.match(previewStyles.textContent || '', /\.browser-dock-pane\s*\{[^}]*min-height:\s*0/)
  })

  await test('empty state does not start the frame stream or pretend localhost is a page', async () => {
    const requested: string[] = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL) => {
        const url = String(input);
        requested.push(url);
        if (url.endsWith('/browser')) return json({ enabled: true, available: true, active: false, ready: false, control: { owner: 'agent' } });
        return json({ error: 'unexpected' }, 404);
      },
    });
    await act(async () => root.render(<StrictMode><BrowserEntry sessionId="ses_browser_empty_fixture" /></StrictMode>));
    await click('内置浏览器');
    await act(async () => new Promise(resolve => setTimeout(resolve, 5)));
    assert.equal(document.activeElement, document.querySelector('input'));
    assert.equal(frame(), null);
    assert.equal((document.querySelector('input') as HTMLInputElement).placeholder, '输入网址，例如 https://example.com');
    assert.match(document.querySelector('.browser-preview-empty-state')?.textContent || '', /浏览器尚未打开页面/);
    assert.equal(document.querySelector('.browser-control'), null);
    assert.equal(requested.some(url => url.endsWith('/browser/frames')), false);
    assert.equal(frame(), null);
    for (const value of ['javascript:alert(1)', 'file:///etc/hosts', 'about:blank', '//fixture.test', 'http://me:secret@localhost']) {
      await enter(value);
      assert.ok(document.querySelector('[role="alert"]'));
      assert.equal(frame(), null);
    }
    await click('关闭预览');
  });

  await test('another window holds browser control: preview only, no release or navigation', async () => {
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith('/browser')) return json({ enabled: true, available: true, active: true, ready: true, url: 'https://fixture.test/live', control: { owner: 'user' } });
        if (url.endsWith('/browser/frames')) return frames();
        return json({ error: 'unexpected' }, 404);
      },
    });
    await click('内置浏览器');
    await act(async () => new Promise(resolve => setTimeout(resolve, 5)));
    assert.match(document.querySelector('.browser-control')?.textContent || '', /其他窗口正在控制/);
    assert.equal(document.querySelector('.browser-control button'), null);
    assert.equal(document.querySelector<HTMLInputElement>('[aria-label="网址"]')!.readOnly, true);
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="重新加载预览"]')!.disabled, true);
    await click('关闭预览');
  });

  await test('server frames render in an image and user navigation posts to the session runtime', async () => {
    const posts: string[] = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/browser')) return json({ enabled: true, available: true, active: true, ready: true, url: 'https://fixture.test/live', title: 'live', control: { owner: 'agent' } });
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

  await test('reopening a live page restores persisted history controls from status', async () => {
    window.sessionStorage.clear();
    let currentURL = 'https://fixture.test/live';
    const posts: string[] = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/browser')) return json({ enabled: true, available: true, active: true, ready: true, url: currentURL, title: 'live', control: { owner: 'agent' } });
        if (url.endsWith('/browser/frames')) return frames();
        if (url.endsWith('/browser/navigate')) {
          currentURL = JSON.parse(String(init?.body)).url;
          posts.push(currentURL);
          return json({ ok: true, url: currentURL, title: 'fixture' });
        }
        return json({ error: 'unexpected' }, 404);
      },
    });

    await act(async () => root.render(<StrictMode><BrowserEntry sessionId="ses_reopen_fixture" /></StrictMode>));
    await click('内置浏览器');
    await act(async () => new Promise(resolve => setTimeout(resolve, 5)));

    assert.equal((document.querySelector('input') as HTMLInputElement).value, 'https://fixture.test/live');
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="上一个预览地址"]')!.disabled, true);
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="下一个预览地址"]')!.disabled, true);
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="重新加载预览"]')!.disabled, false, 'live status enables reload before local history exists');
    await click('重新加载预览');
    assert.equal(posts.at(-1), 'https://fixture.test/live');

    await enter('localhost:4310/one');
    await enter('https://fixture.invalid/two');
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="上一个预览地址"]')!.disabled, false);
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="下一个预览地址"]')!.disabled, true);

    await click('关闭预览');
    await click('内置浏览器');
    await act(async () => new Promise(resolve => setTimeout(resolve, 5)));
    assert.equal((document.querySelector('input') as HTMLInputElement).value, 'https://fixture.invalid/two');
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="上一个预览地址"]')!.disabled, false, 'previous history survives panel reopen');
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="下一个预览地址"]')!.disabled, true);
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="重新加载预览"]')!.disabled, false);

    await click('上一个预览地址');
    assert.equal((document.querySelector('input') as HTMLInputElement).value, 'http://localhost:4310/one');
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="下一个预览地址"]')!.disabled, false);
    await click('重新加载预览');
    assert.equal(posts.at(-1), 'http://localhost:4310/one');

    await click('关闭预览');
    await act(async () => root.render(null));
    await act(async () => root.render(<StrictMode><BrowserEntry sessionId="ses_reopen_fixture" /></StrictMode>));
    await click('内置浏览器');
    await act(async () => new Promise(resolve => setTimeout(resolve, 5)));
    assert.equal((document.querySelector('input') as HTMLInputElement).value, 'http://localhost:4310/one');
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="上一个预览地址"]')!.disabled, false, 'history survives a full UI remount');
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="下一个预览地址"]')!.disabled, false);
    assert.equal(document.querySelector<HTMLButtonElement>('[aria-label="重新加载预览"]')!.disabled, false);
    await click('关闭预览');
  });

  await test('in-page links join history once and failed navigation preserves forward history', async () => {
    let currentURL = 'http://127.0.0.1:4310/a';
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/browser')) return json({ enabled: true, available: true, active: true, ready: true, url: currentURL, control: { owner: 'agent' } });
        if (url.endsWith('/browser/frames')) return frames();
        if (url.endsWith('/browser/navigate')) {
          const target = JSON.parse(String(init?.body)).url;
          if (target.endsWith('/offline')) return json({ error: { message: '无法连接' } }, 502);
          currentURL = target;
          return json({ ok: true, url: currentURL });
        }
        return json({}, 404);
      },
    });
    await act(async () => root.render(<BrowserEntry sessionId="ses_link_history" />));
    await click('内置浏览器');
    currentURL = 'http://127.0.0.1:4310/b';
    for (let i = 0; i < 2; i++) {
      await act(async () => { document.dispatchEvent(new Event('visibilitychange')); });
    }
    assert.equal(document.querySelector('input')!.value, currentURL);
    for (const port of [0, 99999]) {
      await enter(`http://127.0.0.1:${port}/`);
      assert.match(document.querySelector('.browser-preview-error')?.textContent || '', /1–65535/);
      assert.equal(currentURL, 'http://127.0.0.1:4310/b');
    }
    await click('上一个预览地址');
    assert.equal(currentURL, 'http://127.0.0.1:4310/a');
    await enter('http://127.0.0.1:4310/offline');
    assert.ok(document.querySelector<HTMLButtonElement>('[aria-label="上一个预览地址"]')!.disabled);
    await click('下一个预览地址');
    assert.equal(currentURL, 'http://127.0.0.1:4310/b');
    await click('关闭预览');
  });

  await test('persisted browser history prevents port auto-switch while status reconnects', async () => {
    window.sessionStorage.clear()
    window.sessionStorage.setItem('cloud-harness:browser-history:ses_reopen_port_fixture', JSON.stringify({ entries: ['https://fixture.test/live'], index: 0 }))
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url.includes('/v1/preview/ports')) return json({ enabled: true, public_url: 'https://preview.example.ts.net:8448', active_port: 0, active_path: '/', listening_ports: [] })
        if (url.endsWith('/browser')) {
          await new Promise(resolve => setTimeout(resolve, 30))
          return json({ enabled: true, available: true, active: true, ready: true, url: 'https://fixture.test/live', title: 'live', control: { owner: 'agent' } })
        }
        if (url.endsWith('/browser/frames')) return frames()
        return json({ error: 'unexpected' }, 404)
      },
    })
    await act(async () => root.render(<StrictMode><BrowserPanel docked sessionId="ses_reopen_port_fixture" onClose={() => undefined} /></StrictMode>))
    await act(async () => new Promise(resolve => setTimeout(resolve, 60)))
    const tabs = [...document.querySelectorAll<HTMLButtonElement>('[role="radio"]')].map(node => ({ text: node.textContent, checked: node.getAttribute('aria-checked') }))
    assert.equal(tabs.find(tab => tab.text === '浏览器')?.checked, 'true', JSON.stringify(tabs))
    assert.equal((document.querySelector('input') as HTMLInputElement).value, 'https://fixture.test/live')
    await click('关闭预览')
  })

  await test('compact preview keeps a desktop capture readable with zoom and pan', async () => {
    frameBoxWidth = 390;
    frameBoxHeight = 600;
    let owner = 'agent';
    const inputBodies: any[] = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/browser')) return json({ enabled: true, available: true, active: true, ready: true, url: 'https://fixture.test/live', title: 'live', control: { owner } });
        if (url.endsWith('/browser/frames')) return frames();
        if (url.endsWith('/browser/control/acquire')) {
          owner = 'user';
          return json({ owner, control_token: 'mobile-token', expires_at: new Date(Date.now() + 12000).toISOString() });
        }
        if (url.endsWith('/browser/control/release')) {
          owner = 'agent';
          return json({ owner });
        }
        if (url.endsWith('/browser/input')) {
          inputBodies.push(JSON.parse(String(init?.body)));
          return json({ accepted: JSON.parse(String(init?.body)).events.length });
        }
        return json({ error: 'unexpected' }, 404);
      },
    });

    try {
      await act(async () => root.render(<StrictMode><BrowserEntry sessionId="ses_mobile_fixture" /></StrictMode>));
      await click('内置浏览器');
      await act(async () => new Promise(resolve => setTimeout(resolve, 5)));

      assert.equal(image()?.style.width, '1280px', '390px frame defaults to readable 1x instead of 30% fit');
      assert.equal(image()?.style.height, '800px');
      assert.equal(image()?.style.maxWidth, 'none');
      assert.equal(image()?.style.maxHeight, 'none');
      assert.equal(image()?.dataset.frameScale, '1');
      const frameBox = document.querySelector<HTMLDivElement>('.browser-frame')!;
      assert.equal(frameBox.style.overflow, 'auto');
      assert.equal(frameBox.style.touchAction, 'auto');
      assert.equal(frameBox.dataset.zoomMode, 'compact');
      assert.equal(frameBox.dataset.panMode, 'true');
      assert.ok(document.querySelector('[aria-label="交互浏览器页面"]'), 'pan mode can be exited for remote interaction');

      await clickText('接管控制');
      await act(async () => new Promise(resolve => setTimeout(resolve, 5)));
      assert.equal(frameBox.dataset.controlling, undefined, 'pan mode suppresses remote pointer input even while holding control');
      assert.match(document.querySelector('.browser-control-help')?.textContent || '', /平移模式/);
      const tap = () => {
        frameBox.dispatchEvent(new window.MouseEvent('pointerdown', { bubbles: true, cancelable: true, clientX: 420, clientY: 240, button: 0, buttons: 1, detail: 1 }));
        frameBox.dispatchEvent(new window.MouseEvent('pointerup', { bubbles: true, cancelable: true, clientX: 420, clientY: 240, button: 0, buttons: 0, detail: 1 }));
      };
      await act(async () => tap());
      await act(async () => new Promise(resolve => setTimeout(resolve, 10)));
      assert.equal(inputBodies.length, 0, 'pan gestures do not click the remote page');

      await click('放大浏览器画面');
      assert.equal(image()?.style.width, '1600px');
      assert.equal(image()?.style.height, '1000px');
      assert.equal(document.querySelector('[aria-label="重置浏览器缩放"]')?.textContent, '125%');
      await click('缩小浏览器画面');
      assert.equal(image()?.style.width, '1280px');

      await click('适应浏览器画面');
      assert.equal(image()?.style.width, '390px');
      assert.equal(image()?.style.height, '243.75px');
      assert.equal(document.querySelector('[aria-label="交互浏览器页面"]'), null, 'fit mode does not need panning');
      await click('重置浏览器缩放');
      assert.equal(image()?.style.width, '1280px');

      await click('交互浏览器页面');
      assert.equal(frameBox.dataset.panMode, undefined);
      assert.equal(frameBox.dataset.controlling, 'true');
      assert.ok(document.querySelector('[aria-label="平移浏览器画面"]'));
      await act(async () => tap());
      await act(async () => new Promise(resolve => setTimeout(resolve, 10)));
      assert.equal(inputBodies.length, 1, 'interaction mode restores remote pointer input');
      await click('平移浏览器画面');
      assert.equal(frameBox.dataset.panMode, 'true');

      frameBoxWidth = 900;
      frameBoxHeight = 560;
      await act(async () => { window.dispatchEvent(new Event('resize')); });
      assert.equal(image()?.style.width, '640px', 'desktop resize returns to crisp fit sizing');
      assert.equal(image()?.style.height, '400px');
      assert.equal(frameBox.dataset.zoomMode, 'fit');
      assert.equal(document.querySelector('[aria-label="浏览器画面缩放"]'), null);
    } finally {
      frameBoxWidth = 900;
      frameBoxHeight = 560;
      await act(async () => { window.dispatchEvent(new Event('resize')); });
      const close = document.querySelector<HTMLButtonElement>('[aria-label="关闭预览"]');
      if (close) await act(async () => close.click());
    }
  });

  await test('take control sends mapped mouse input and hand back restores agent state', async () => {
    frameBoxWidth = 900;
    frameBoxHeight = 560;
    await act(async () => { window.dispatchEvent(new Event('resize')); });
    let owner = 'agent';
    const inputBodies: any[] = [];
    const releases: string[] = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/browser')) return json({ enabled: true, available: true, active: true, ready: true, url: 'https://fixture.test/live', title: 'live', control: { owner } });
        if (url.endsWith('/browser/frames')) return frames();
        if (url.endsWith('/browser/control/acquire')) {
          owner = 'user';
          return json({ owner, control_token: 'lease-token', expires_at: new Date(Date.now() + 12000).toISOString() });
        }
        if (url.endsWith('/browser/control/heartbeat')) return json({ owner, expires_at: new Date(Date.now() + 12000).toISOString() });
        if (url.endsWith('/browser/control/release')) {
          releases.push(JSON.parse(String(init?.body)).control_token);
          owner = 'agent';
          return json({ owner });
        }
        if (url.endsWith('/browser/input')) {
          inputBodies.push(JSON.parse(String(init?.body)));
          return json({ accepted: JSON.parse(String(init?.body)).events.length });
        }
        if (url.endsWith('/browser/navigate')) return json({ ok: true, url: 'https://fixture.test/live', title: 'live' });
        return json({ error: 'unexpected' }, 404);
      },
    });
    await click('内置浏览器');
    await act(async () => new Promise(resolve => setTimeout(resolve, 5)));
    assert.match(document.querySelector('.browser-control')?.textContent || '', /Agent 正在控制/);
    assert.ok(image());

    await clickText('接管控制');
    await act(async () => new Promise(resolve => setTimeout(resolve, 5)));
    assert.match(document.querySelector('.browser-control')?.textContent || '', /你正在控制/);
    assert.ok(document.querySelector('.browser-input-capture'));

    const target = document.querySelector('.browser-frame')!;
    const down = new window.MouseEvent('pointerdown', { bubbles: true, cancelable: true, clientX: 420, clientY: 240, button: 0, buttons: 1, detail: 1 });
    const up = new window.MouseEvent('pointerup', { bubbles: true, cancelable: true, clientX: 420, clientY: 240, button: 0, buttons: 0, detail: 1 });
    await act(async () => {
      target.dispatchEvent(down);
      target.dispatchEvent(up);
    });
    await act(async () => new Promise(resolve => setTimeout(resolve, 10)));
    assert.equal(inputBodies.length, 1);
    assert.equal(inputBodies[0].control_token, 'lease-token');
    assert.deepEqual(inputBodies[0].events.map((event: any) => event.type), ['mouse_down', 'mouse_up']);
    assert.equal(inputBodies[0].events[0].x, 640);
    assert.equal(inputBodies[0].events[0].y, 400);
    assert.equal(inputBodies[0].events[0].button, 'left');

    await act(async () => {
      target.dispatchEvent(new window.MouseEvent('pointerdown', { bubbles: true, cancelable: true, clientX: 10, clientY: 10, button: 0, buttons: 1, detail: 1 }));
    });
    await act(async () => new Promise(resolve => setTimeout(resolve, 10)));
    assert.equal(inputBodies.length, 1, 'letterbox hit reached the input endpoint');

    await clickText('交还给 Agent');
    await act(async () => new Promise(resolve => setTimeout(resolve, 5)));
    assert.deepEqual(releases, ['lease-token']);
    assert.match(document.querySelector('.browser-control')?.textContent || '', /Agent 正在控制/);
    await click('关闭预览');
  });

  await test('address history drives the same runtime and truncates on a new branch', async () => {
    let currentURL = 'https://fixture.test/live';
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.endsWith('/browser')) return json({ enabled: true, available: true, active: true, ready: true, url: currentURL, title: 'live', control: { owner: 'agent' } });
        if (url.endsWith('/browser/frames')) return frames();
        if (url.endsWith('/browser/navigate')) {
          currentURL = JSON.parse(String(init?.body)).url;
          return json({ ok: true, url: currentURL, title: 'fixture' });
        }
        return json({ error: 'unexpected' }, 404);
      },
    });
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
    Object.defineProperty(window, 'webkit', { configurable: true, value: { messageHandlers: { workspaceBrowser: { postMessage: (body: unknown) => messages.push(body) } } } });
    await click('内置浏览器');
    assert.deepEqual(messages, ['open']);
    assert.equal(document.querySelector('dialog, iframe'), null);
    Object.defineProperty(window, 'webkit', { configurable: true, value: undefined });
  });

  await test('parsePortTarget accepts bare ports, port paths, and localhost URLs only', () => {
    assert.deepEqual(parsePortTarget('8000'), { port: 8000, path: '/' });
    assert.deepEqual(parsePortTarget(':5173'), { port: 5173, path: '/' });
    assert.deepEqual(parsePortTarget('8000/index.html?v=2#hero'), { port: 8000, path: '/index.html?v=2#hero' });
    assert.deepEqual(parsePortTarget('localhost:3000/app'), { port: 3000, path: '/app' });
    assert.deepEqual(parsePortTarget('http://127.0.0.1:4173/demo'), { port: 4173, path: '/demo' });
    assert.deepEqual(parsePortTarget('http://[::1]:5173/'), { port: 5173, path: '/' });
    assert.equal(parsePortTarget('https://example.com:8000/'), undefined);
    assert.equal(parsePortTarget('99999'), undefined);
    assert.deepEqual(extractLocalPortTarget('http://localhost:8000/index.html'), { port: 8000, path: '/index.html' });
  });

  await test('docked BrowserPanel supports native port preview discovery, iframe mount, disconnect, and agent bridge', async () => {
    let activePort = 0;
    let activePath = '/';
    const targetCalls: Array<{ port: number; path: string }> = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.includes('/v1/preview/ports')) {
          return json({
            enabled: true,
            public_url: 'https://preview.example.ts.net:8448',
            preview_url: activePort > 0 ? `https://preview.example.ts.net:8448${activePath}` : '',
            active_port: activePort,
            active_path: activePath,
            listening_ports: [
              { port: 8000, process: 'python3', address: '0.0.0.0:8000' },
              { port: 5173, process: 'node', address: '127.0.0.1:5173' },
            ],
          });
        }
        if (url.endsWith('/v1/preview/target')) {
          const body = JSON.parse(String(init?.body)) as { port: number; path?: string };
          targetCalls.push({ port: body.port, path: body.path || '/' });
          activePort = body.port;
          activePath = body.port > 0 ? (body.path || '/') : '/';
          return json({
            enabled: true,
            public_url: 'https://preview.example.ts.net:8448',
            preview_url: activePort > 0 ? `https://preview.example.ts.net:8448${activePath}` : '',
            active_port: activePort,
            active_path: activePath,
            listening_ports: [
              { port: 8000, process: 'python3', address: '0.0.0.0:8000' },
              { port: 5173, process: 'node', address: '127.0.0.1:5173' },
            ],
          });
        }
        if (url.endsWith('/browser')) {
          return json({ enabled: true, available: true, active: false, ready: false, control: { owner: 'agent' } });
        }
        return json({ error: 'unexpected' }, 404);
      },
    });
    let closed = false;
    await act(async () => root.render(<StrictMode>
      <BrowserPanel docked sessionId="ses_port_fixture" width={540} onClose={() => { closed = true; }} />
    </StrictMode>));
    await act(async () => new Promise(resolve => setTimeout(resolve, 15)));

    assert.ok(document.querySelector('dialog.browser-dock[open]'), 'expected open dock');
    assert.equal(document.querySelector('dialog.browser-preview'), null);
    assert.equal(frame(), null, 'no iframe before port selected');
    const portPill = [...document.querySelectorAll<HTMLButtonElement>('.browser-port-pill')].find(el => el.textContent?.includes(':8000'));
    assert.ok(portPill, 'expected discovered :8000 pill');
    await act(async () => portPill!.click());
    await act(async () => new Promise(resolve => setTimeout(resolve, 15)));

    assert.deepEqual(targetCalls, [{ port: 8000, path: '/' }]);
    assert.equal(frame()?.getAttribute('src'), 'https://preview.example.ts.net:8448/');
    const externalLink = document.querySelector<HTMLAnchorElement>('.browser-preview-source a');
    assert.equal(externalLink?.href, 'https://preview.example.ts.net:8448/');

    // Disconnect cleanly returns to empty state.
    const disconnectBtn = [...document.querySelectorAll<HTMLButtonElement>('.browser-source-btn')].find(el => el.textContent?.includes('断开'));
    assert.ok(disconnectBtn, 'expected disconnect button');
    await act(async () => disconnectBtn!.click());
    await act(async () => new Promise(resolve => setTimeout(resolve, 15)));
    assert.deepEqual(targetCalls.at(-1), { port: 0, path: '/' });
    assert.equal(frame(), null);

    await click('关闭预览');
    assert.equal(closed, true);
  });

  await test('resolveWorkspaceFileHref and Markdown links trigger preview and download actions', async () => {
    assert.equal(resolveWorkspaceFileHref('index.html', '/home/u/ws'), 'index.html');
    assert.equal(resolveWorkspaceFileHref('./dist/report.html#top', '/home/u/ws'), 'dist/report.html');
    assert.equal(resolveWorkspaceFileHref('file:///workspace/out/page.html', '/home/u/ws'), 'out/page.html');
    assert.equal(resolveWorkspaceFileHref('file:///home/u/ws/sub/a.svg', '/home/u/ws'), 'sub/a.svg');
    assert.equal(resolveWorkspaceFileHref('../secret.txt', '/home/u/ws'), undefined);
    assert.equal(resolveWorkspaceFileHref('/v1/runs', '/home/u/ws'), undefined);
    assert.equal(resolveWorkspaceFileHref('https://example.com', '/home/u/ws'), undefined);

    const openedFiles: string[] = [];
    const downloadedFiles: string[] = [];
    const openedUrls: string[] = [];
    await act(async () => root.render(<StrictMode>
      <WorkspaceLinkContext.Provider value={{
        workspace: '/home/u/ws',
        openFile: p => openedFiles.push(p),
        downloadFile: p => downloadedFiles.push(p),
        openUrl: u => openedUrls.push(u),
      }}>
        <Markdown text="查看 [index.html](index.html) 或访问 http://localhost:8000/index.html 与 [官网](https://example.com/docs)" />
      </WorkspaceLinkContext.Provider>
    </StrictMode>));

    const openFileBtn = document.querySelector<HTMLButtonElement>('.reply-file-open')!;
    const dlFileBtn = document.querySelector<HTMLButtonElement>('.reply-file-dl')!;
    const localUrlLink = document.querySelector<HTMLAnchorElement>('a.reply-local-url')!;
    const extPreviewBtn = document.querySelector<HTMLButtonElement>('button[aria-label="在内置浏览器中打开"]')!;
    assert.ok(openFileBtn && dlFileBtn && localUrlLink && extPreviewBtn);

    await act(async () => openFileBtn.click());
    await act(async () => dlFileBtn.click());
    await act(async () => localUrlLink.click());
    await act(async () => extPreviewBtn.click());

    assert.deepEqual(openedFiles, ['index.html']);
    assert.deepEqual(downloadedFiles, ['index.html']);
    assert.deepEqual(openedUrls, ['http://localhost:8000/index.html', 'https://example.com/docs']);
  });

  await test('docked BrowserPanel files tab browses workspace, previews HTML live, toggles source, and creates folder', async () => {
    const createdDirs: string[] = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.includes('/v1/preview/ports')) {
          return json({ enabled: true, public_url: 'https://preview.example.ts.net:8448', active_port: 0, active_path: '/', listening_ports: [] });
        }
        if (url.includes('/v1/workspace-files/tree')) {
          return json({
            workspace: '/home/u/ws',
            path: '',
            has_parent: false,
            entries: [
              { name: 'docs', path: 'docs', is_dir: true, size: 0, mod_time: '2026-12-04T00:00:00Z', kind: 'dir' },
              { name: 'index.html', path: 'index.html', is_dir: false, size: 128, mod_time: '2026-12-04T00:00:00Z', mime_type: 'text/html', kind: 'html' },
            ],
          });
        }
        if (url.includes('/v1/workspace-files/content')) {
          return json({
            workspace: '/home/u/ws',
            path: 'index.html',
            name: 'index.html',
            size: 128,
            mod_time: '2026-12-04T00:00:00Z',
            mime_type: 'text/html; charset=utf-8',
            kind: 'html',
            content: '<svg viewBox="0 0 1200 600"><rect width="1200" height="600" fill="green"/></svg>',
            preview_url: 'https://preview.example.ts.net:8448/__ch_workspace/tok123/index.html',
          });
        }
        if (url.endsWith('/v1/workspace-files/mkdir')) {
          createdDirs.push(JSON.parse(String(init?.body)).path);
          return json({ name: 'assets', path: 'assets', is_dir: true, size: 0, mod_time: '2026-12-04T00:00:00Z', kind: 'dir' });
        }
        if (url.endsWith('/browser')) {
          return json({ enabled: true, available: true, active: false, ready: false, control: { owner: 'agent' } });
        }
        return json({ error: 'unexpected' }, 404);
      },
    });

    await act(async () => root.render(<StrictMode>
      <BrowserPanel docked sessionId="ses_files_fixture" intent={{ id: 1, tab: 'files' }} onClose={() => undefined} />
    </StrictMode>));
    await act(async () => new Promise(resolve => setTimeout(resolve, 20)));

    assert.ok(document.querySelector('.ws-files-shell'), 'expected files panel');
    const htmlRow = [...document.querySelectorAll<HTMLButtonElement>('.ws-file-main')].find(el => el.textContent?.includes('index.html'));
    assert.ok(htmlRow, 'expected index.html row');

    // Create folder first.
    await click('新建文件夹');
    const dirInput = document.querySelector<HTMLInputElement>('input[aria-label="新文件夹名称"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value')!.set!.call(dirInput, 'assets');
      dirInput.dispatchEvent(new Event('input', { bubbles: true }));
    });
    await act(async () => { dirInput.form!.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true })); });
    await act(async () => new Promise(resolve => setTimeout(resolve, 10)));
    assert.deepEqual(createdDirs, ['assets']);

    // Open index.html -> isolated iframe preview -> toggle to source view.
    await act(async () => htmlRow!.click());
    await act(async () => new Promise(resolve => setTimeout(resolve, 20)));
    assert.equal(frame()?.getAttribute('src'), 'https://preview.example.ts.net:8448/__ch_workspace/tok123/index.html')
    assert.equal(document.querySelector<HTMLElement>('.ws-html-preview-frame')?.style.getPropertyValue('--preview-ratio'), '2');
    const preview = frame();
    await click('放大文件预览');
    assert.equal(document.querySelector<HTMLElement>('.ws-html-preview-frame')?.style.getPropertyValue('--preview-zoom'), '1.25');
    assert.equal(frame(), preview, 'zoom should preserve the loaded page');
    await click('重置文件缩放');

    const sourceRadio = [...document.querySelectorAll<HTMLButtonElement>('[role="radio"]')].find(el => el.textContent === '源码');
    assert.ok(sourceRadio, 'expected source toggle');
    await act(async () => sourceRadio!.click());
    await act(async () => new Promise(resolve => setTimeout(resolve, 10)));
    assert.equal(frame(), null);
    assert.match(document.querySelector('.ws-code-pre')?.textContent || '', /<svg viewBox="0 0 1200 600">/)
    assert.equal(document.querySelectorAll('.ws-code-line').length, 1)
    assert.equal(document.querySelector('.ws-code-line-number')?.textContent, '1')
    await click('放大文件预览')
    assert.equal(document.querySelector('[aria-label="重置文件缩放"]')?.textContent, '125%')
    await click('重置文件缩放')
    assert.equal(document.querySelector('[aria-label="重置文件缩放"]')?.textContent, '100%');
  });

  await test('dock handles each link once and ignores stale file responses', async () => {
    const calls: string[] = [];
    let finishFirst!: (response: Response) => void;
    const first = new Promise<Response>(resolve => { finishFirst = resolve; });
    globalThis.fetch = async input => {
      const url = new URL(String(input), document.baseURI);
      if (url.pathname === '/v1/preview/ports') return json({ enabled: true, active_port: 0, listening_ports: [] });
      if (url.pathname === '/v1/workspace-files/tree') return json({ entries: [] });
      if (url.pathname === '/v1/workspace-files/content') {
        const path = url.searchParams.get('path');
        if (path === 'first.txt') return first;
        return json({ path, name: path, content: 'second file', kind: 'text', size: 11 });
      }
      if (url.pathname.endsWith('/browser/navigate')) {
        calls.push('navigate');
        return json({ url: 'https://example.org/' });
      }
      if (url.pathname === '/v1/preview/target') {
        calls.push('port');
        return json({ enabled: true, active_port: 3000, active_path: '/', listening_ports: [] });
      }
      return json({ active: false, available: true });
    };
    const render = (intent: import('../src/BrowserEntry').DockIntent) => act(async () => {
      root.render(<StrictMode>
        <BrowserPanel key="links" docked sessionId="links" intent={intent} onClose={() => undefined} />
      </StrictMode>);
    });
    await render({ id: 1, tab: 'files', filePath: 'first.txt' });
    await render({ id: 2, tab: 'files', filePath: 'second.txt' });
    await act(async () => finishFirst(json({ path: 'first.txt', name: 'first.txt', content: 'stale', kind: 'text' })));
    assert.match(document.querySelector('.ws-code-pre')?.textContent || '', /second file/);
    for (let i = 0; i < 2; i++) await render({ id: 3, tab: 'agent', browserUrl: 'https://example.org/' });
    for (let i = 0; i < 2; i++) await render({ id: 4, tab: 'port', portTarget: { port: 3000, path: '/' } });
    assert.deepEqual(calls, ['navigate', 'port']);
  });

  await test('TerminalEmulator parses ANSI colors, cursor ops, alt screen, and encodes control keys', () => {
    const emu = new TerminalEmulator(40, 10);
    emu.write('\x1b]0;dev-shell\x07\x1b[1;32mhello\x1b[0m world\r\nfoo\b\bbar');
    const snap = emu.snapshot();
    assert.equal(snap.title, 'dev-shell');
    assert.equal(snap.lines[0].spans[0].text, 'hello');
    assert.equal(snap.lines[0].spans[0].style.bold, true);
    assert.equal(snap.lines[0].spans[0].style.fg, 'ansi-2');
    assert.equal(snap.lines[1].spans.map(s => s.text).join('').trim(), 'fbar');

    // Alternate screen preserves main buffer on exit.
    emu.write('\x1b[?1049hALT SCREEN\x1b[?1049l');
    assert.equal(emu.snapshot().lines[0].spans[0].text, 'hello');

    assert.equal(encodeTerminalKey({ key: 'c', ctrlKey: true, altKey: false, metaKey: false, shiftKey: false }), '\x03');
    assert.equal(encodeTerminalKey({ key: 'ArrowUp', ctrlKey: false, altKey: false, metaKey: false, shiftKey: false }), '\x1b[A');
    assert.equal(encodeTerminalKey({ key: 'ArrowUp', ctrlKey: false, altKey: false, metaKey: false, shiftKey: false }, { appCursor: true }), '\x1bOA');
    assert.equal(encodeTerminalKey({ key: 'Enter', ctrlKey: false, altKey: false, metaKey: false, shiftKey: false }), '\r');
  });

  await test('docked BrowserPanel terminal tab attaches, streams output, and sends input', async () => {
    const sentInputs: string[] = [];
    Object.defineProperty(globalThis, 'fetch', {
      configurable: true,
      value: async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        if (url.includes('/v1/preview/ports')) {
          return json({ enabled: true, public_url: 'https://preview.example.ts.net:8448', active_port: 0, active_path: '/', listening_ports: [] });
        }
        if (url.endsWith('/v1/terminal/sessions')) {
          return json({ id: 'term_1', workspace: '/home/u/ws', shell: 'bash', cols: 80, rows: 24, running: true, exit_code: 0 });
        }
        if (url.endsWith('/v1/terminal/sessions/term_1/stream')) {
          const b64 = Buffer.from('ubuntu@ws:~$ echo hi\r\nhi\r\n').toString('base64');
          const sse = `event: terminal.snapshot\ndata: {"data":"${b64}","running":true,"exit_code":0}\n\n`;
          return new Response(new ReadableStream({
            start(controller) { controller.enqueue(new TextEncoder().encode(sse)); },
          }), { status: 200, headers: { 'Content-Type': 'text/event-stream' } });
        }
        if (url.endsWith('/v1/terminal/sessions/term_1/input')) {
          sentInputs.push(JSON.parse(String(init?.body)).data);
          return new Response(null, { status: 204 });
        }
        if (url.endsWith('/v1/terminal/sessions/term_1/resize')) {
          return json({ id: 'term_1', workspace: '/home/u/ws', shell: 'bash', cols: 80, rows: 24, running: true, exit_code: 0 });
        }
        if (url.endsWith('/browser')) {
          return json({ enabled: true, available: true, active: false, ready: false, control: { owner: 'agent' } });
        }
        return json({ error: 'unexpected' }, 404);
      },
    });

    await act(async () => root.render(<StrictMode>
      <BrowserPanel docked sessionId="ses_terminal_fixture" intent={{ id: 2, tab: 'terminal' }} onClose={() => undefined} />
    </StrictMode>));
    await act(async () => new Promise(resolve => setTimeout(resolve, 30)));

    assert.ok(document.querySelector('.ws-term-shell'), 'expected terminal panel');
    assert.match(document.querySelector('.ws-term-screen')?.textContent || '', /ubuntu@ws:~\$ echo hi/);

    const ctrlCBtn = [...document.querySelectorAll<HTMLButtonElement>('.ws-term-actions button')].find(el => el.textContent?.includes('Ctrl+C'));
    assert.ok(ctrlCBtn, 'expected Ctrl+C button');
    await act(async () => ctrlCBtn!.click());
    await act(async () => new Promise(resolve => setTimeout(resolve, 15)));
    assert.deepEqual(sentInputs, ['\x03']);
  });
  await test('terminal EOF offers to reconnect the same PTY without creating or restarting it', async t => {
    const { WorkspaceTerminalPanel } = await import('../src/WorkspaceTerminalPanel');
    let ensures = 0;
    let streams = 0;
    t.mock.method(globalThis, 'fetch', async (input: RequestInfo | URL) => {
      const path = String(input);
      if (path.startsWith('/v1/terminal/sessions?') || path === '/v1/terminal/sessions') {
        ensures++;
        return json({ id: 'same-pty', workspace: '/work', shell: 'sh', cols: 80, rows: 24, running: true, exit_code: 0 });
      }
      if (path.endsWith('/same-pty/stream')) {
        const open = ++streams === 2;
        const bytes = Buffer.from(open ? 'new output' : 'previous output').toString('base64');
        const frame = 'event: terminal.snapshot\ndata: ' + JSON.stringify({ running: true, data: bytes }) + '\n\n';
        return new Response(new ReadableStream({
          start(controller) {
            controller.enqueue(new TextEncoder().encode(frame));
            if (!open) controller.close();
          },
        }));
      }
      throw new Error('unexpected ' + path);
    });
    await act(async () => root.render(<WorkspaceTerminalPanel sessionId="terminal-reconnect-fixture" />));
    assert.match(document.querySelector('.ws-term-shell [role="alert"]')?.textContent || '', /输出连接已断开/);
    assert.match(document.querySelector('.ws-term-screen')?.textContent || '', /previous output/);
    assert.equal(document.querySelector<HTMLTextAreaElement>('.ws-term-input')?.readOnly, true);
    await clickText('重新连接输出');
    assert.equal(ensures, 1);
    assert.equal(streams, 2);
    assert.equal(document.querySelector('.ws-term-shell [role="alert"]'), null);
    assert.match(document.querySelector('.ws-term-screen')?.textContent || '', /new output/);
    assert.equal(document.querySelector<HTMLTextAreaElement>('.ws-term-input')?.readOnly, false);
  });

  await test('partial workspace upload refreshes the tree and reports what succeeded', async t => {
    const { WorkspaceFilesPanel } = await import('../src/WorkspaceFilesPanel');
    const { workspaceFileApi } = await import('../src/workspaceFileApi');
    const { ToastContext } = await import('../src/components/ui/toastContext');
    const items: Array<{ name: string; path: string; kind: 'text'; size: number }> = [];
    const notices: string[] = [];
    const tree = t.mock.method(workspaceFileApi, 'listTree', async () => ({ entries: [...items], path: '' }));
    t.mock.method(workspaceFileApi, 'uploadFile', async ({ file }: { file: File }) => {
      if (file.name === 'second.txt') throw new Error('模拟第二份失败');
      const entry = { name: file.name, path: file.name, kind: 'text' as const, size: file.size };
      items.push(entry);
      return entry;
    });
    await act(async () => root.render(<ToastContext.Provider value={{ show: message => { notices.push(message); return 'toast'; }, dismiss: () => {} }}>
      <WorkspaceFilesPanel sessionId="upload-fixture" />
    </ToastContext.Provider>));
    const upload = document.querySelector<HTMLInputElement>('input[type="file"]')!;
    const files = ['first.txt', 'second.txt', 'third.txt'].map(name => new dom.window.File(['fixture'], name));
    Object.defineProperty(upload, 'files', { value: files });
    await act(async () => upload.dispatchEvent(new Event('change', { bubbles: true })));
    assert.equal(tree.mock.callCount(), 2);
    assert.match(document.querySelector('.ws-file-panel')?.textContent || document.body.textContent || '', /first.txt/);
    assert.match(notices.join(' '), /已上传 1 个 · second.txt 失败 · 未上传 1 个/);
    assert.deepEqual(items.map(file => file.name), ['first.txt']);
  });
} finally {
  await act(async () => root.unmount());
  dom.window.close();
}
