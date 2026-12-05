/* oxlint-disable react/only-export-components */
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode, useState } from 'react';
import type { Root } from 'react-dom/client';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { SegmentedControl } = await import('../src/components/ui/segmented-control');
const container = document.getElementById('root')!;
let root: Root | undefined;

type Mode = 'agent' | 'port' | 'files';
const options: readonly { value: Mode; label: string }[] = [
  { value: 'agent', label: '浏览器' },
  { value: 'port', label: '端口' },
  { value: 'files', label: '文件' },
];
let changes: Mode[] = [];

function Fixture() {
  const [value, setValue] = useState<Mode>('agent');
  return <SegmentedControl label="预览模式" value={value} options={options} onChange={next => {
    changes.push(next);
    setValue(next);
  }} />;
}

async function mount() {
  if (root) await act(async () => root!.unmount());
  changes = [];
  root = createRoot(container);
  await act(async () => root!.render(<StrictMode><Fixture /></StrictMode>));
}

const radios = () => [...container.querySelectorAll<HTMLButtonElement>('[role="radio"]')];
const checkedIndex = () => radios().findIndex(radio => radio.getAttribute('aria-checked') === 'true');

function press(key: string, init: KeyboardEventInit = {}) {
  const event = new dom.window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init });
  const keyup = new dom.window.KeyboardEvent('keyup', { key, bubbles: true, ...init });
  act(() => {
    (document.activeElement as Element).dispatchEvent(event);
    (document.activeElement as Element).dispatchEvent(keyup);
  });
  return event;
}

async function flushDeferredFocus() {
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)); });
}

function declaration(css: string, selector: string) {
  const bodies: string[] = [];
  for (const match of css.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (match[1].split(',').some(candidate => candidate.trim() === selector)) bodies.push(match[2]);
  }
  assert.ok(bodies.length > 0, selector + ' rule exists');
  return bodies.join('\n');
}

try {
  await test('preview-mode arrow keys move focus and select in the same keydown', async () => {
    await mount();
    const group = container.querySelector('[role="radiogroup"]')!;
    assert.equal(group.getAttribute('aria-label'), '预览模式');
    assert.equal(group.getAttribute('aria-orientation'), 'horizontal');
    assert.equal(radios().length, options.length);
    assert.equal(checkedIndex(), 0);

    act(() => radios()[0].focus());
    assert.deepEqual(changes, [], 'focusing the checked radio does not change selection');

    const steps: { key: string; index: number; value: Mode }[] = [
      { key: 'ArrowRight', index: 1, value: 'port' },
      { key: 'ArrowDown', index: 2, value: 'files' },
      { key: 'ArrowRight', index: 0, value: 'agent' },
      { key: 'ArrowLeft', index: 2, value: 'files' },
      { key: 'ArrowUp', index: 1, value: 'port' },
    ];
    for (const step of steps) {
      const event = press(step.key);
      assert.equal(event.defaultPrevented, true, step.key + ' is consumed');
      assert.ok(document.activeElement === radios()[step.index], step.key + ' moves focus synchronously');
      assert.equal(checkedIndex(), step.index, step.key + ' checks the newly focused radio synchronously');
      assert.equal(radios()[step.index].tabIndex, 0, step.key + ' updates the roving tab stop');
      assert.equal(changes.at(-1), step.value, step.key + ' emits the new value once');
    }
    assert.deepEqual(changes, steps.map(step => step.value));

    await flushDeferredFocus();
    assert.deepEqual(changes, steps.map(step => step.value), 'deferred Radix focus does not select a stale radio');
    assert.ok(document.activeElement === radios()[1]);

    press('End');
    assert.ok(document.activeElement === radios()[2]);
    assert.equal(checkedIndex(), 2);
    press('Home');
    assert.ok(document.activeElement === radios()[0]);
    assert.equal(checkedIndex(), 0);

    const beforeModifier = document.activeElement;
    const modified = press('ArrowRight', { metaKey: true });
    assert.equal(modified.defaultPrevented, false);
    assert.ok(document.activeElement === beforeModifier);
    assert.equal(changes.at(-1), 'agent', 'modified arrows do not change selection');

    act(() => { radios()[2].focus(); radios()[2].click(); });
    assert.ok(document.activeElement === radios()[2]);
    assert.equal(checkedIndex(), 2);
    assert.equal(changes.at(-1), 'files', 'pointer selection still works');
  });

  await test('touch devices get 44px primary icon targets while desktop controls stay compact', () => {
    const appCss = readFileSync(new URL('../src/App.css', import.meta.url), 'utf8');
    const codexCss = readFileSync(new URL('../src/codex.css', import.meta.url), 'utf8');
    assert.match(declaration(appCss, '.icon-button'), /width:\s*31px/);
    assert.match(declaration(appCss, '.icon-button'), /height:\s*31px/);
    assert.match(declaration(appCss, '.composer-icon-btn'), /width:\s*30px/);
    assert.match(declaration(appCss, '.composer-icon-btn'), /height:\s*30px/);
    assert.match(declaration(codexCss, '.send'), /width:\s*31px/);
    assert.match(declaration(codexCss, '.send'), /height:\s*31px/);

    const mobile = appCss.match(/@media\s*\(hover: none\),\s*\(pointer: coarse\)\s*\{([\s\S]*?)\n\}/);
    assert.ok(mobile, 'touch-target overrides are limited to touch/coarse-pointer devices');
    const rule = mobile[1].match(/([^{}]+)\{([^}]*)\}/);
    assert.ok(rule, 'touch-target rule exists');
    const selectors = rule[1].split(',').map(selector => selector.trim());
    for (const selector of [
      '.topbar .icon-btn',
      '.topbar .icon-button',
      '.sidebar .icon-btn',
      '.side-foot .icon-button',
      '.composer-bar .composer-icon-btn',
      '.composer-bar .send',
      '.browser-preview-body .icon-button',
      '.browser-preview-body .browser-port-scan-btn',
    ]) assert.ok(selectors.includes(selector), selector + ' receives the mobile touch target');
    assert.match(rule[2], /min-width:\s*44px/);
    assert.match(rule[2], /min-height:\s*44px/);
  });
} finally {
  if (root) await act(async () => root!.unmount());
  dom.window.close();
}
