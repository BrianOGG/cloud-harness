import assert from 'node:assert/strict'
import { test } from 'node:test'
import { JSDOM } from 'jsdom'
import React, { act } from 'react'
import type { Root } from 'react-dom/client'
import { installRadixTestGlobals } from './radix-test-shims'

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true })
installRadixTestGlobals(dom)
for (const key of ['window', 'document', 'HTMLElement', 'Event'] as const) Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key] })
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })
const { createRoot } = await import('react-dom/client')
const { Markdown } = await import('../src/Markdown')
const { WorkspaceLinkContext } = await import('../src/workspaceLinkContext')
const container = document.getElementById('root')!
const tick = String.fromCharCode(96)
let root: Root | undefined
async function mount(text: string, opened: string[] = [], fileExists?: (path: string) => Promise<boolean>) {
  if (root) await act(async () => root!.unmount())
  root = createRoot(container)
  await act(async () => root!.render(<WorkspaceLinkContext.Provider value={{ workspace: '/workspace', fileExists, openFile: path => opened.push(path), downloadFile() {}, openUrl() {} }}><Markdown text={text} /></WorkspaceLinkContext.Provider>))
}
try {
  await test('missing paths remain text and only table breaks are interpreted', async () => {
    await mount('denied.txt and created.txt\n\n| A | B |\n|---|---|\n| first<br />second | <i>literal</i> |', [], async path => path === 'created.txt')
    assert.deepEqual([...container.querySelectorAll('.reply-file-open')].map(node => node.textContent), ['created.txt'])
    assert.match(container.textContent!, /denied.txt/)
    assert.ok(container.querySelector('td br'))
    assert.equal(container.querySelector('td i'), null)
  })
  await test('bare prose and inline-code paths become clickable workspace chips', async () => {
    const opened: string[] = []
    await mount('Created panda-bike-svg/index.html and ' + tick + 'go.mod' + tick + '.', opened)
    const chips = [...container.querySelectorAll<HTMLElement>('.reply-file-chip')]
    assert.deepEqual(chips.map(chip => chip.getAttribute('data-context-file-id')), ['panda-bike-svg/index.html', 'go.mod'])
    await act(async () => chips[0].querySelector<HTMLButtonElement>('.reply-file-open')!.click())
    assert.deepEqual(opened, ['panda-bike-svg/index.html'])
  })
  await test('existing links, fenced code, and web URLs are not double-linkified', async () => {
    const fence = tick.repeat(3)
    await mount('[docs/plan.md](docs/plan.md)\n\n' + fence + 'text\ninside/code.ts\n' + fence + '\n\nhttps://example.com/docs')
    assert.equal(container.querySelectorAll('.reply-file-chip').length, 1)
    assert.match(container.textContent || '', /inside\/code.ts/)
    assert.equal(container.querySelectorAll('a[href="https://example.com/docs"]').length, 1)
  })
  await test('ordinary version numbers and prose remain plain text', async () => {
    await mount('Version 1.2.3 and e.g. this sentence.')
    assert.equal(container.querySelectorAll('.reply-file-chip').length, 0)
  })
} finally { if (root) await act(async () => root!.unmount()); dom.window.close() }
