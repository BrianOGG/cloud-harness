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
const { ToolCallCard } = await import('../src/ToolCallCard')
const { WorkspaceLinkContext } = await import('../src/workspaceLinkContext')
const container = document.getElementById('root')!
let root: Root | undefined
async function mount(call: React.ComponentProps<typeof ToolCallCard>['call'], openFile = () => {}, openUrl = () => {}, inspect?: () => void) {
  if (root) await act(async () => root!.unmount())
  root = createRoot(container)
  await act(async () => root!.render(<WorkspaceLinkContext.Provider value={{ openFile, openUrl, downloadFile() {} }}><ToolCallCard call={call} onInspect={inspect} /></WorkspaceLinkContext.Provider>))
}
try {
  await test('file tools show path, masked output, and open action', async () => {
    const opened: string[] = []
    await mount({ id: 'inv_read', name: 'read_file', status: 'SUCCEEDED', arguments: { path: 'docs/plan.md' }, result: { ok: true, data: { content: 'token=sk-proj-1234567890abcdefghijklmnop' } } }, path => opened.push(path))
    assert.match(container.textContent || '', /读取文件/)
    assert.match(container.textContent || '', /docs\/plan.md/)
    assert.equal(container.innerHTML.includes('sk-proj-1234567890abcdefghijklmnop'), false)
    await act(async () => (container.querySelector('.tool-card-actions button') as HTMLButtonElement).click())
    assert.deepEqual(opened, ['docs/plan.md'])
  })
  await test('command tools expose exit code and command summary', async () => {
    await mount({ id: 'inv_cmd', name: 'run_command', status: 'SUCCEEDED', arguments: { command: 'printf ok' }, result: { ok: true, data: { exit_code: 0, output: 'ok' } } })
    assert.match(container.textContent || '', /执行命令/)
    assert.match(container.textContent || '', /printf ok/)
    assert.match(container.textContent || '', /exit 0/)
  })
  await test('web tools open the current URL and failed calls stay visibly distinct', async () => {
    const opened: string[] = []
    await mount({ id: 'inv_web', name: 'web_fetch', status: 'FAILED', arguments: { url: 'https://example.com/docs' }, result: { ok: false, error: 'timeout' } }, () => {}, url => opened.push(url))
    assert.equal(container.querySelector('.tool-card')?.getAttribute('data-state'), 'fail')
    await act(async () => (container.querySelector('.tool-card-actions button') as HTMLButtonElement).click())
    assert.deepEqual(opened, ['https://example.com/docs'])
  })
  await test('unknown tools retain a generic inspect path', async () => {
    let inspected = 0
    await mount({ id: 'inv_unknown', name: 'custom_tool', status: 'RUNNING', arguments: { value: 1 }, result: { ok: true, data: { working: true } } }, () => {}, () => {}, () => { inspected++ })
    assert.match(container.textContent || '', /custom_tool/)
    await act(async () => (container.querySelector('.tool-card-actions button') as HTMLButtonElement).click())
    assert.equal(inspected, 1)
  })
} finally {
  if (root) await act(async () => root!.unmount())
  dom.window.close()
}
