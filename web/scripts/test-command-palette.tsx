import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, useState } from 'react';


const dom = new JSDOM('<!doctype html><div id="root"></div><button id="outside">外部</button>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { Select } = await import('../src/components/ui/select');
const { CommandDialog } = await import('../src/components/ui/command');
await test('command search ignores IME confirmation and lets a focused option activate itself', async () => {
  const selected: string[] = [];
  const root = createRoot(document.getElementById('root')!);
  try {
    const items = ['first', 'second'].map(id => ({ id, label: id, group: '操作', onSelect: () => selected.push(id) }));
    await act(async () => root.render(<CommandDialog open onOpenChange={() => {}} items={items} />));
    const search = document.querySelector<HTMLInputElement>('[role="combobox"]')!;
    const options = document.querySelectorAll<HTMLButtonElement>('[role="option"]');
    const key = (target: HTMLElement, key: string, composing = false, keyCode = 0) => {
      const event = new window.KeyboardEvent('keydown', { key, isComposing: composing, keyCode, bubbles: true, cancelable: true });
      target.dispatchEvent(event);
      return event;
    };
    await act(async () => { key(search, 'Enter', true); key(search, 'ArrowDown', true); key(search, 'Enter', false, 229); });
    assert.deepEqual(selected, []);
    assert.equal(search.getAttribute('aria-activedescendant'), options[0].id);
    await act(async () => { key(search, 'ArrowDown'); });
    assert.equal(search.getAttribute('aria-activedescendant'), options[1].id);
    await act(async () => { key(search, 'Enter'); });
    assert.deepEqual(selected, ['second']);

    await act(async () => options[0].focus());
    assert.equal(document.activeElement, options[0]);
    // JSDOM has no native button Enter default action; verify our dialog does
    // not intercept it, then fire the native resulting click explicitly.
    await act(async () => assert.equal(key(options[0], 'Enter').defaultPrevented, false));
    assert.deepEqual(selected, ['second']);
    await act(async () => options[0].click());
    assert.deepEqual(selected, ['second', 'first']);
  } finally {
    await act(async () => root.unmount());
    dom.window.close();
  }
});
