/* oxlint-disable react/only-export-components */
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JSDOM } from 'jsdom';
import { installRadixTestGlobals } from './radix-test-shims';
import React, { act, StrictMode, useState } from 'react';
import type { Root } from 'react-dom/client';
import {
  SHORTCUT_COMMANDS,
  SHORTCUT_REFERENCE_BINDING,
  ShortcutCommandRegistry,
  ShortcutRecorder,
  detectShortcutPlatform,
  eventToShortcut,
  findShortcutConflicts,
  findShortcutMatches,
  formatShortcut,
  matchesShortcut,
  parseShortcut,
  resolveEffectiveShortcuts,
  shortcutCommandRegistry,
  type ShortcutCommand,
  type ShortcutOverrides,
} from '../src/shortcuts';

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true });
installRadixTestGlobals(dom);
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, CSS: { escape: (value: string) => value.replace(/[^\w-]/g, '$&') } });
Object.assign(window, { matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }) });
const { createRoot } = await import('react-dom/client');
const { ShortcutReference } = await import('../src/ShortcutReference');
const container = document.getElementById('root')!;
let root: Root | undefined;
let openChanges: boolean[] = [];

const fixtureCommands: readonly ShortcutCommand[] = [
  {
    id: 'alpha',
    label: 'Alpha command',
    description: 'Launch the alpha workflow',
    group: 'Actions',
    keywords: 'rocket',
    bindings: ['mod+k'],
  },
  {
    id: 'beta',
    label: 'Beta terminal',
    description: 'Open the workspace terminal',
    group: 'Workspace',
    keywords: 'shell',
    bindings: [{ key: 'mod+t', context: 'terminal' }],
  },
  {
    id: 'gamma',
    label: 'Gamma command',
    description: 'A command with no effective binding',
    group: 'Actions',
    bindings: ['mod+g'],
  },
];

function Harness({
  commands = fixtureCommands,
  overrides,
  platform = 'mac',
}: {
  commands?: readonly ShortcutCommand[];
  overrides?: ShortcutOverrides;
  platform?: 'mac' | 'windows' | 'linux';
}) {
  const [open, setOpen] = useState(true);
  return <>
    <button type="button" onClick={() => setOpen(true)}>打开参考</button>
    <ShortcutReference
      open={open}
      onOpenChange={next => { openChanges.push(next); setOpen(next); }}
      commands={commands}
      overrides={overrides}
      platform={platform}
    />
  </>;
}

async function mount(element: React.ReactNode) {
  if (root) await act(async () => root!.unmount());
  openChanges = [];
  root = createRoot(container);
  await act(async () => root!.render(<StrictMode>{element}</StrictMode>));
}

const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
const row = (id: string) => dialog()?.querySelector<HTMLElement>('[data-command-id="' + id + '"]');
const searchInput = () => dialog()?.querySelector<HTMLInputElement>('input[aria-label="搜索快捷键"]');

async function flushFocus() {
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)); });
}

async function typeSearch(value: string) {
  const input = searchInput();
  assert.ok(input, 'search input exists');
  await act(async () => {
    Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, 'value')!.set!.call(input, value);
    input.dispatchEvent(new dom.window.Event('input', { bubbles: true }));
  });
}

async function clickButton(text: string) {
  const button = [...document.querySelectorAll<HTMLButtonElement>('button')].find(candidate => candidate.textContent === text || candidate.getAttribute('aria-label') === text);
  assert.ok(button, 'button exists: ' + text);
  await act(async () => button.click());
}

await test('platform detection handles macOS, Windows, Linux, and Apple mobile keyboards', () => {
  assert.equal(detectShortcutPlatform({ platform: 'MacIntel' }), 'mac');
  assert.equal(detectShortcutPlatform({ userAgent: 'Mozilla/5.0 (iPhone)' }), 'mac');
  assert.equal(detectShortcutPlatform({ platform: 'Win32' }), 'windows');
  assert.equal(detectShortcutPlatform({ platform: 'Linux x86_64' }), 'linux');
  assert.equal(detectShortcutPlatform({}), 'linux');
});

await test('shortcut parsing resolves mod and validates modifier-only or malformed chords', () => {
  assert.deepEqual(parseShortcut('Mod+K', 'mac'), { key: 'k', ctrl: false, meta: true, alt: false, shift: false, canonical: 'meta+k' });
  assert.equal(parseShortcut('mod+k', 'windows')?.canonical, 'ctrl+k');
  assert.equal(parseShortcut('control+option+shift+Left', 'mac')?.canonical, 'ctrl+alt+shift+arrowleft');
  assert.equal(parseShortcut('space', 'linux')?.canonical, 'space');
  assert.equal(parseShortcut('ctrl', 'mac'), null);
  assert.equal(parseShortcut('mod+', 'mac'), null);
  assert.equal(parseShortcut('hyper+k', 'mac'), null);
  assert.deepEqual(formatShortcut('mod+shift+k', 'mac'), ['⌘', '⇧', 'K']);
  assert.deepEqual(formatShortcut('mod+shift+k', 'windows'), ['Ctrl', 'Shift', 'K']);
});

await test('event conversion ignores IME and pure modifiers and matches chords exactly', () => {
  assert.equal(eventToShortcut({ key: 'Control', ctrlKey: true }, 'mac'), null);
  assert.equal(eventToShortcut({ key: 'k', metaKey: true, isComposing: true }, 'mac'), null);
  assert.equal(eventToShortcut({ key: 'K', metaKey: true }, 'mac'), 'meta+k');
  assert.equal(matchesShortcut({ key: 'k', metaKey: true }, 'mod+k', 'mac'), true);
  assert.equal(matchesShortcut({ key: 'k', metaKey: true, shiftKey: true }, 'mod+k', 'mac'), false);
  assert.equal(matchesShortcut({ key: 'k', ctrlKey: true }, 'mod+k', 'windows'), true);
});

await test('registry rejects duplicate ids and executes registered actions', () => {
  assert.throws(() => new ShortcutCommandRegistry([fixtureCommands[0], fixtureCommands[0]]), /Duplicate shortcut command id/);
  assert.throws(() => new ShortcutCommandRegistry([{ id: '', label: 'Empty', group: 'Global' }]), /non-empty/);
  let calls = 0;
  const registry = new ShortcutCommandRegistry([{ id: 'run', label: 'Run', group: 'Global', action: () => { calls += 1; } }]);
  assert.equal(registry.execute('run'), true);
  assert.equal(calls, 1);
  assert.equal(registry.execute('missing'), false);
});

await test('effective bindings apply platform filters, replacements, disables, and invalid-input tolerance', () => {
  const commands: readonly ShortcutCommand[] = [
    { id: 'palette', label: 'Palette', group: 'Global', bindings: ['mod+k', { key: 'mod+enter', context: 'composer' }] },
    { id: 'mac-only', label: 'Mac only', group: 'Global', bindings: [{ key: 'mod+shift+p', platform: 'mac' }] },
    { id: 'disabled', label: 'Disabled', group: 'Global', bindings: ['mod+d'] },
  ];
  const mac = resolveEffectiveShortcuts(commands, {
    platform: 'mac',
    overrides: { palette: ['mod+j'], disabled: [], unknown: ['mod+x'] },
  });
  assert.equal(mac.length, 3, 'unknown override ids do not create commands');
  assert.deepEqual(mac[0].bindings, [{ commandId: 'palette', key: 'meta+j', context: 'global', source: 'override' }]);
  assert.deepEqual(mac[0].defaultBindings.map(binding => binding.key), ['meta+k', 'meta+enter']);
  assert.equal(mac[0].overridden, true);
  assert.deepEqual(mac[1].bindings.map(binding => binding.key), ['meta+shift+p']);
  assert.deepEqual(mac[2].bindings, []);
  assert.equal(mac[2].overridden, true);

  const windows = resolveEffectiveShortcuts(commands, { platform: 'windows' });
  assert.deepEqual(windows[0].bindings.map(binding => binding.key), ['ctrl+k', 'ctrl+enter']);
  assert.deepEqual(windows[1].bindings, [], 'platform-specific defaults are omitted on other platforms');

  const invalid = resolveEffectiveShortcuts(commands, { platform: 'mac', overrides: { palette: ['ctrl'] } });
  assert.deepEqual(invalid[0].bindings, [], 'invalid stored bindings are ignored instead of breaking the catalog');
  assert.equal(invalid[0].overridden, true);
});

await test('conflict detection requires the same context and exact modifier set', () => {
  const commands: readonly ShortcutCommand[] = [
    { id: 'a', label: 'A', group: 'Global', bindings: ['mod+k', 'mod+k'] },
    { id: 'b', label: 'B', group: 'Global', bindings: ['mod+k'] },
    { id: 'c', label: 'C', group: 'Composer', bindings: [{ key: 'mod+k', context: 'composer' }] },
    { id: 'd', label: 'D', group: 'Global', bindings: ['mod+shift+k'] },
  ];
  const entries = resolveEffectiveShortcuts(commands, { platform: 'mac' });
  const conflicts = findShortcutConflicts(entries.flatMap(entry => entry.bindings));
  assert.deepEqual(conflicts, [{ context: 'global', key: 'meta+k', commandIds: ['a', 'b'] }]);
  assert.equal(entries[0].conflicts.length, 1);
  assert.equal(entries[1].conflicts.length, 1);
  assert.equal(entries[2].conflicts.length, 0);
  assert.equal(entries[3].conflicts.length, 0);
});

await test('event matching returns all matches and can restrict the active context', () => {
  const commands: readonly ShortcutCommand[] = [
    { id: 'global', label: 'Global', group: 'Global', bindings: ['mod+k'] },
    { id: 'composer', label: 'Composer', group: 'Composer', bindings: [{ key: 'mod+k', context: 'composer' }] },
  ];
  const event = { key: 'k', metaKey: true };
  assert.deepEqual(findShortcutMatches(commands, event, { platform: 'mac' }).map(match => match.command.id), ['global', 'composer']);
  assert.deepEqual(findShortcutMatches(commands, event, { platform: 'mac', context: 'composer' }).map(match => match.command.id), ['composer']);
  assert.deepEqual(findShortcutMatches(commands, { key: 'k', metaKey: true, shiftKey: true }, { platform: 'mac' }), []);
});

await test('recorder captures one chord, ignores incomplete chords, and supports cancel', () => {
  const recorder = new ShortcutRecorder();
  assert.equal(recorder.record({ key: 'k', metaKey: true }, 'mac'), null, ' recorder is inactive until started');
  recorder.start();
  assert.equal(recorder.record({ key: 'Shift', shiftKey: true }, 'mac'), null);
  assert.equal(recorder.active, true);
  assert.equal(recorder.record({ key: 'k', metaKey: true }, 'mac'), 'meta+k');
  assert.equal(recorder.active, false);
  assert.equal(recorder.shortcut, 'meta+k');
  assert.equal(recorder.record({ key: 'j', metaKey: true }, 'mac'), null);
  recorder.start();
  recorder.cancel();
  assert.equal(recorder.active, false);
  assert.equal(recorder.shortcut, null);
});

await test('built-in catalog has unique registry ids, the reference binding, and no default conflicts', () => {
  const ids = SHORTCUT_COMMANDS.map(command => command.id);
  assert.equal(new Set(ids).size, ids.length);
  assert.equal(shortcutCommandRegistry.get('shortcut-reference')?.bindings?.[0], SHORTCUT_REFERENCE_BINDING);
  const entries = shortcutCommandRegistry.resolve({ platform: 'mac' });
  assert.deepEqual(entries.find(entry => entry.command.id === 'shortcut-reference')?.bindings.map(binding => binding.key), ['meta+/']);
  assert.equal(entries.some(entry => entry.conflicts.length > 0), false);
  assert.equal(entries.find(entry => entry.command.id === 'new-chat')?.bindings.length, 0);
});

await test('reference dialog focuses search and renders effective, contextual, and unbound bindings', async () => {
  await mount(<Harness overrides={{ alpha: ['mod+j'], gamma: [] }} platform="mac" />);
  await flushFocus();
  assert.equal(dialog()?.getAttribute('aria-label'), '快捷键参考');
  assert.match(dialog()?.textContent ?? '', /快捷键参考/);
  assert.equal(document.activeElement, searchInput(), 'search receives focus when opened');
  assert.match(row('alpha')?.textContent ?? '', /Alpha command/);
  assert.deepEqual([...row('alpha')!.querySelectorAll<HTMLElement>('kbd')].map(key => key.dataset.shortcutKey), ['⌘', 'J']);
  assert.match(row('alpha')?.textContent ?? '', /自定义/);
  assert.match(row('beta')?.textContent ?? '', /终端/);
  assert.deepEqual([...row('beta')!.querySelectorAll<HTMLElement>('kbd')].map(key => key.dataset.shortcutKey), ['⌘', 'T']);
  assert.match(row('gamma')?.textContent ?? '', /未绑定/);
  assert.match(dialog()?.textContent ?? '', /macOS · 3 个命令 · 2 个生效绑定/);
});

await test('reference search matches labels, keywords, and platform key names and recovers from empty results', async () => {
  await mount(<Harness platform="windows" />);
  await flushFocus();
  await typeSearch('rocket');
  assert.deepEqual([...dialog()!.querySelectorAll<HTMLElement>('[data-command-id]')].map(item => item.dataset.commandId), ['alpha']);
  await clickButton('清空搜索');
  await typeSearch('ctrl+t');
  assert.deepEqual([...dialog()!.querySelectorAll<HTMLElement>('[data-command-id]')].map(item => item.dataset.commandId), ['beta']);
  await typeSearch('no-such-shortcut');
  assert.match(dialog()?.textContent ?? '', /没有匹配的快捷键/);
  assert.equal(dialog()?.querySelectorAll('[data-command-id]').length, 0);
  await clickButton('清空搜索');
  assert.equal(dialog()?.querySelectorAll('[data-command-id]').length, fixtureCommands.length);
  assert.equal(searchInput()?.value, '');
});

await test('reference dialog exposes conflicts with the other command name', async () => {
  const commands: readonly ShortcutCommand[] = [
    { id: 'first', label: 'First command', group: 'Actions', bindings: ['mod+j'] },
    { id: 'second', label: 'Second command', group: 'Actions', bindings: ['mod+j'] },
  ];
  await mount(<Harness commands={commands} platform="windows" />);
  await flushFocus();
  for (const id of ['first', 'second']) {
    assert.match(row(id)?.textContent ?? '', /冲突/);
    const badge = row(id)?.querySelector<HTMLElement>('[aria-label^="快捷键冲突"]');
    assert.ok(badge);
    assert.match(badge.getAttribute('aria-label') ?? '', id === 'first' ? /Second command/ : /First command/);
  }
});

await test('Escape closes the controlled dialog and reopening clears the prior search', async () => {
  await mount(<Harness platform="mac" />);
  await flushFocus();
  await typeSearch('rocket');
  assert.equal(dialog()?.querySelectorAll('[data-command-id]').length, 1);
  await act(async () => {
    document.dispatchEvent(new dom.window.KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true }));
  });
  assert.equal(dialog(), null);
  assert.equal(openChanges.at(-1), false);
  await clickButton('打开参考');
  await flushFocus();
  assert.ok(dialog());
  assert.equal(searchInput()?.value, '');
  assert.equal(dialog()?.querySelectorAll('[data-command-id]').length, fixtureCommands.length);
});

if (root) await act(async () => root!.unmount());
dom.window.close();
