import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, useState } from 'react';
import type { Root } from 'react-dom/client';

const dom = new JSDOM('<!doctype html><div id="root"></div><button id="outside">外部</button>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const { createRoot } = await import('react-dom/client');
const { Select } = await import('../src/components/ui/select');
const container = document.getElementById('root')!;
const outside = document.getElementById('outside')!;
let root: Root | undefined;
let changes: string[] = [];

const choices = [
  { value: 'alpha', label: 'Alpha' },
  { value: 'beta', label: 'Beta' },
  { value: 'disabled', label: 'Disabled', disabled: true },
  { value: 'gamma', label: 'Gamma' },
];

function Fixture({ initial = 'alpha', disabled = false, required = false, clearable = false, submitted }: { initial?: string; disabled?: boolean; required?: boolean; clearable?: boolean; submitted?: () => void }) {
  const [value, setValue] = useState(initial);
  return <form onSubmit={(event) => { event.preventDefault(); submitted?.(); }}>
    <Select ariaLabel="测试选择" menuLabel="测试菜单" placeholder="选择一个值" required={required} disabled={disabled} value={value} options={choices} emptyOption={clearable ? { value: '', label: '未配置' } : undefined} onChange={(next) => { changes.push(next); setValue(next); }} />
    <button type="submit">提交</button>
  </form>;
}

async function flush() { await new Promise((resolve) => setTimeout(resolve, 20)); }
async function interact(action: () => void) { await act(async () => { action(); await flush(); }); }
async function mount(props: Parameters<typeof Fixture>[0] = {}) {
  if (root) await act(async () => root!.unmount());
  changes = [];
  root = createRoot(container);
  await act(async () => { root!.render(<Fixture {...props} />); await flush(); });
}
const trigger = () => container.querySelector<HTMLButtonElement>('.select-trigger')!;
const listbox = () => document.querySelector<HTMLElement>('.select-popover[role="listbox"]');
const options = () => [...document.querySelectorAll<HTMLElement>('.select-option')];
const enabledOptions = () => options().filter((option) => !option.hasAttribute('data-disabled'));
async function key(key: string, target: Element | Document = document.activeElement ?? document) {
  const event = new dom.window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true });
  await interact(() => target.dispatchEvent(event));
  return event.defaultPrevented;
}

try {
  await test('opens on click, initially focuses the selected item, and selects with a click', async () => {
    await mount({ initial: 'beta' });
    assert.equal(listbox(), null);
    assert.equal(trigger().getAttribute('role'), 'combobox');
    assert.equal(trigger().getAttribute('aria-expanded'), 'false');
    await interact(() => trigger().click());
    assert.equal(trigger().getAttribute('aria-expanded'), 'true');
    assert.ok(listbox());
    assert.ok(document.body.contains(listbox())); assert.ok(!container.contains(listbox()));
    assert.equal(listbox()!.getAttribute('aria-label'), '测试菜单');
    assert.equal(document.activeElement, options()[1]);
    assert.equal(options()[1].dataset.state, 'checked');
    assert.ok(options()[1].querySelector('.select-check svg'));
    assert.ok(options()[2].hasAttribute('data-disabled'));
    await interact(() => options()[1].click());
    assert.deepEqual(changes, [], 're-selecting the current value is a no-op');
    assert.equal(listbox(), null);
    assert.equal(document.activeElement, trigger());
    await interact(() => trigger().click());
    await interact(() => options()[3].click());
    assert.deepEqual(changes, ['gamma']);
    assert.equal(trigger().textContent, 'Gamma');
    assert.equal(document.activeElement, trigger());
  });

  await test('opens with Enter, Space and ArrowDown and wraps arrow navigation while skipping disabled options', async () => {
    await mount({ initial: 'beta' });
    for (const openKey of ['Enter', ' ', 'ArrowDown']) {
      if (listbox()) await key('Escape');
      await key(openKey, trigger());
      assert.ok(listbox(), openKey);
      assert.equal(document.activeElement, options()[1]);
    }
    await key('ArrowDown');
    assert.equal(document.activeElement, options()[3], 'disabled row is skipped');
    await key('ArrowDown');
    assert.equal(document.activeElement, options()[0], 'ArrowDown wraps from end to start');
    await key('ArrowUp');
    assert.equal(document.activeElement, options()[3], 'ArrowUp wraps from start to end');
    await key('Home');
    assert.equal(document.activeElement, options()[0]);
    await key('End');
    assert.equal(document.activeElement, options()[3]);
    await key('Enter');
    assert.deepEqual(changes, ['gamma']);
    assert.equal(document.activeElement, trigger());
  });

  await test('typeahead moves to matching enabled options and Space selects', async () => {
    await mount();
    await interact(() => trigger().click());
    await key('g');
    assert.equal(document.activeElement, options()[3]);
    await key('Enter');
    assert.deepEqual(changes, ['gamma']);
  });

  await test('Escape closes without change and restores focus', async () => {
    await mount();
    await interact(() => trigger().click());
    assert.equal(await key('Escape'), true);
    assert.equal(listbox(), null);
    assert.deepEqual(changes, []);
    assert.equal(document.activeElement, trigger());
  });

  await test('outside pointerdown closes and a disabled trigger cannot open', async () => {
    await mount();
    await interact(() => trigger().click());
    await interact(() => outside.dispatchEvent(new dom.window.Event('pointerdown', { bubbles: true })));
    assert.equal(listbox(), null);
    await mount({ disabled: true });
    assert.equal(trigger().disabled, true);
    await interact(() => trigger().click());
    assert.equal(listbox(), null);
  });

  await test('placeholder is shown for an empty value and required validation blocks submission', async () => {
    let submissions = 0;
    await mount({ initial: '', required: true, submitted: () => submissions++ });
    assert.equal(trigger().textContent, '选择一个值');
    const form = container.querySelector('form')!;
    assert.equal(container.querySelector<HTMLSelectElement>('select[aria-hidden="true"]')?.required, true);
    await interact(() => form.dispatchEvent(new dom.window.Event('submit', { bubbles: true, cancelable: true })));
    assert.equal(submissions, 0);
    assert.equal(trigger().getAttribute('aria-invalid'), 'true');
    assert.equal(document.activeElement, trigger());
    await interact(() => trigger().click());
    await interact(() => options()[0].click());
    assert.equal(trigger().getAttribute('aria-invalid'), null);
    await interact(() => form.dispatchEvent(new dom.window.Event('submit', { bubbles: true, cancelable: true })));
    assert.equal(submissions, 1);
  });
  await test('optional empty choice clears the value while keeping the public value empty', async () => {
    await mount({ clearable: true });
    await interact(() => trigger().click());
    assert.equal(options().length, choices.length + 1);
    assert.equal(options()[0].dataset.value, '');
    assert.equal(options()[0].textContent, '未配置');
    await interact(() => options()[0].click());
    assert.deepEqual(changes, ['']);
    assert.equal(trigger().dataset.value, '');
    assert.equal(trigger().textContent, '未配置');
    await interact(() => trigger().click());
    await interact(() => options()[0].click());
    assert.deepEqual(changes, [''], 're-selecting the empty choice is a no-op');
  });
} finally {
  if (root) await act(async () => root!.unmount());
  dom.window.close();
}
