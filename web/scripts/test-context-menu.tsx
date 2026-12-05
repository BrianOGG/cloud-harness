/* oxlint-disable react/only-export-components */
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { JSDOM } from 'jsdom'
import React, { act, StrictMode } from 'react'
import type { Root } from 'react-dom/client'
import type { ToastAPI } from '../src/components/ui/toastContext'
import type { ContextMenuEntry, ContextMenuTarget } from '../src/contextMenu'
import { installRadixTestGlobals } from './radix-test-shims'

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true })
installRadixTestGlobals(dom)
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })
const { createRoot } = await import('react-dom/client')
const { ContextMenuRegistryProvider } = await import('../src/ContextMenuRegistry')
const { ContextMenuRegistry, captureContextMenuTarget } = await import('../src/contextMenu')
const { ToastContext } = await import('../src/components/ui/toastContext')

const container = document.getElementById('root')!
let root: Root | undefined
let toastCalls: { message: string; options?: { tone?: string } }[] = []
const toast: ToastAPI = {
  show: (message, options) => {
    toastCalls.push({ message, options })
    return String(toastCalls.length)
  },
  dismiss: () => undefined,
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

async function flush() {
  await act(async () => { await new Promise(resolve => setTimeout(resolve, 0)) })
}

async function mount(registry: ContextMenuRegistry) {
  if (root) await act(async () => root!.unmount())
  toastCalls = []
  root = createRoot(container)
  await act(async () => {
    root!.render(
      <StrictMode>
        <ToastContext.Provider value={toast}>
          <ContextMenuRegistryProvider registry={registry}>
            <div id="fixture">
              <button
                id="target"
                type="button"
                data-context-menu-target="file"
                data-context-file-id="file-1"
                data-context-menu-label="文件操作"
              >
                <span id="target-child">target</span>
              </button>
              <button id="outside" type="button">outside</button>
            </div>
          </ContextMenuRegistryProvider>
        </ToastContext.Provider>
      </StrictMode>,
    )
  })
}

const target = () => container.querySelector<HTMLButtonElement>('#target')!
const targetChild = () => container.querySelector<HTMLSpanElement>('#target-child')!
const rootMenu = () => document.querySelector<HTMLElement>('[data-context-menu-root]')
const items = () => [...document.querySelectorAll<HTMLButtonElement>('[role="menuitem"][data-context-item-id]')]
const item = (id: string) => items().find(candidate => candidate.dataset.contextItemId === id)

async function openMenu(at: Element = targetChild()) {
  target().focus()
  const event = new dom.window.MouseEvent('contextmenu', {
    bubbles: true,
    cancelable: true,
    button: 2,
    clientX: 40,
    clientY: 50,
  })
  await act(async () => { at.dispatchEvent(event) })
  return event
}

async function press(key: string, init: KeyboardEventInit = {}) {
  const event = new dom.window.KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...init })
  await act(async () => { (document.activeElement ?? document.body).dispatchEvent(event) })
  return event
}

async function click(element: HTMLElement) {
  await act(async () => { element.click() })
}

try {
  await test('captures the nearest marker and camelCases context data', () => {
    const marker = document.createElement('div')
    marker.setAttribute('data-context-menu-target', 'file')
    marker.setAttribute('data-context-file-id', 'file-9')
    marker.setAttribute('data-context-menu-label', '文件')
    const child = document.createElement('span')
    marker.append(child)
    document.body.append(marker)
    try {
      const captured = captureContextMenuTarget(child)
      assert.ok(captured)
      assert.equal(captured.id, 'file')
      assert.equal(captured.element, marker)
      assert.equal(captured.data.fileId, 'file-9')
      assert.equal(captured.data.menuLabel, '文件')
      assert.equal(captureContextMenuTarget(document.body), null)
    } finally {
      marker.remove()
    }
  })

  await test('registry cancels replaced requests and ignores stale async results', async () => {
    const registry = new ContextMenuRegistry()
    const first = deferred<readonly ContextMenuEntry[]>()
    const second = deferred<readonly ContextMenuEntry[]>()
    const signals: AbortSignal[] = []
    const unregister = registry.register('file', (menuTarget, signal) => {
      signals.push(signal)
      return menuTarget.data.fileId === 'first' ? first.promise : second.promise
    })
    const firstTarget: ContextMenuTarget = { id: 'file', element: document.createElement('div'), data: { fileId: 'first' } }
    const secondTarget: ContextMenuTarget = { id: 'file', element: document.createElement('div'), data: { fileId: 'second' } }
    try {
      assert.equal(registry.has('file'), true)
      assert.equal(registry.open({ target: firstTarget, x: 10, y: 10 }), true)
      assert.equal(registry.open({ target: secondTarget, x: 20, y: 20 }), true)
      assert.equal(signals[0].aborted, true)
      assert.equal(signals[1].aborted, false)

      second.resolve([{ id: 'second', label: 'Second', onSelect: () => undefined }])
      await flush()
      assert.equal(registry.getSnapshot().request?.status, 'ready')
      assert.equal(registry.getSnapshot().request?.entries[0].id, 'second')

      first.resolve([{ id: 'stale', label: 'Stale', onSelect: () => undefined }])
      await flush()
      assert.equal(registry.getSnapshot().request?.entries[0].id, 'second')

      registry.close()
      assert.equal(signals[1].aborted, true)
      assert.equal(registry.getSnapshot().request, null)
    } finally {
      unregister()
      unregister()
      registry.close()
    }
    assert.equal(registry.has('file'), false)
    assert.equal(registry.open({ target: firstTarget, x: 0, y: 0 }), false)
  })

  await test('captured contextmenu opens an async menu while unmarked targets stay native', async () => {
    const registry = new ContextMenuRegistry()
    const pending = deferred<readonly ContextMenuEntry[]>()
    let captured: ContextMenuTarget | null = null
    let selected = 0
    registry.register('file', (menuTarget, signal) => {
      captured = menuTarget
      assert.equal(signal.aborted, false)
      return pending.promise
    })
    await mount(registry)

    const native = new dom.window.MouseEvent('contextmenu', { bubbles: true, cancelable: true, button: 2 })
    await act(async () => { container.querySelector<HTMLButtonElement>('#outside')!.dispatchEvent(native) })
    assert.equal(native.defaultPrevented, false)
    assert.equal(rootMenu(), null)

    const event = await openMenu()
    assert.equal(event.defaultPrevented, true)
    assert.equal(captured?.element, target())
    assert.equal(captured?.data.fileId, 'file-1')
    assert.match(rootMenu()?.textContent ?? '', /正在加载菜单/)

    await act(async () => {
      pending.resolve([{ id: 'copy', label: '复制', onSelect: () => { selected++ } }])
    })
    await flush()
    assert.equal(document.querySelector<HTMLElement>('[role="menu"][aria-label="文件操作"]') !== null, true)
    assert.equal(document.activeElement, item('copy'))
    await click(item('copy')!)
    assert.equal(selected, 1)
    assert.equal(rootMenu(), null)
    assert.equal(document.activeElement, target())
  })

  await test('Shift+F10 opens the same menu for keyboard users', async () => {
    const registry = new ContextMenuRegistry()
    registry.register('file', () => [{ id: 'copy', label: '复制', onSelect: () => undefined }])
    await mount(registry)
    target().focus()
    const event = await press('F10', { shiftKey: true })
    assert.equal(event.defaultPrevented, true)
    assert.equal(registry.getSnapshot().request?.trigger, 'keyboard')
    assert.equal(document.activeElement, item('copy'))
    await press('Escape')
    assert.equal(rootMenu(), null)
    assert.equal(document.activeElement, target())
  })

  await test('disabled reasons, shortcut hints, and submenus are keyboard accessible', async () => {
    const registry = new ContextMenuRegistry()
    let deleted = 0
    registry.register('file', () => [
      { id: 'copy', label: '复制', shortcut: '⌘C', onSelect: () => undefined },
      { id: 'delete', label: '删除', disabled: true, disabledReason: '文件只读', onSelect: () => { deleted++ } },
      {
        id: 'move',
        label: '移动到',
        children: [{ id: 'docs', label: '文档', onSelect: () => undefined }],
      },
    ])
    await mount(registry)
    await openMenu()
    await flush()

    assert.equal(document.activeElement, item('copy'))
    assert.equal(item('copy')?.querySelector('kbd')?.textContent, '⌘C')
    await press('ArrowDown')
    const disabled = item('delete')!
    assert.equal(document.activeElement, disabled)
    assert.equal(disabled.getAttribute('aria-disabled'), 'true')
    assert.equal(disabled.disabled, false)
    const description = document.getElementById(disabled.getAttribute('aria-describedby')!)
    assert.equal(description?.textContent, '文件只读')
    await press('Enter')
    assert.equal(deleted, 0)
    assert.ok(rootMenu())

    await press('ArrowDown')
    assert.equal(document.activeElement, item('move'))
    await press('ArrowRight')
    assert.equal(item('move')?.getAttribute('aria-expanded'), 'true')
    assert.equal(document.activeElement, item('docs'))
    await press('Escape')
    assert.equal(item('docs'), undefined)
    assert.equal(document.activeElement, item('move'))
    assert.ok(rootMenu())
    await press('Escape')
    assert.equal(rootMenu(), null)
    assert.equal(document.activeElement, target())
  })

  await test('provider failures show an error toast and can be retried', async () => {
    const registry = new ContextMenuRegistry()
    let attempts = 0
    registry.register('file', async () => {
      attempts++
      if (attempts === 1) throw new Error('offline')
      return [{ id: 'copy', label: '复制', onSelect: () => undefined }]
    })
    await mount(registry)
    await openMenu()
    await flush()

    assert.equal(attempts, 1)
    assert.equal(toastCalls.length, 1)
    assert.equal(toastCalls[0].options?.tone, 'error')
    assert.match(toastCalls[0].message, /offline/)
    assert.match(document.querySelector('[role="alert"]')?.textContent ?? '', /菜单加载失败/)
    await click(document.querySelector<HTMLButtonElement>('[role="alert"] button')!)
    await flush()
    assert.equal(attempts, 2)
    assert.ok(item('copy'))
    assert.equal(toastCalls.length, 1)
  })

  await test('action failures close the menu and report the failed action', async () => {
    const registry = new ContextMenuRegistry()
    registry.register('file', () => [{
      id: 'archive',
      label: '归档',
      onSelect: async () => { throw new Error('denied') },
    }])
    await mount(registry)
    await openMenu()
    await flush()
    await click(item('archive')!)
    await flush()
    assert.equal(rootMenu(), null)
    assert.equal(toastCalls.length, 1)
    assert.equal(toastCalls[0].options?.tone, 'error')
    assert.match(toastCalls[0].message, /归档失败：denied/)
  })

  await test('closing an async submenu aborts its provider', async () => {
    const registry = new ContextMenuRegistry()
    const pending = deferred<readonly ContextMenuEntry[]>()
    let signal: AbortSignal | undefined
    registry.register('file', () => [{
      id: 'move',
      label: '移动到',
      children: (_target, childSignal) => {
        signal = childSignal
        return pending.promise
      },
      onSelect: () => undefined,
    }])
    await mount(registry)
    await openMenu()
    await flush()
    await press('ArrowRight')
    assert.ok(signal)
    assert.equal(signal.aborted, false)
    assert.match(document.body.textContent ?? '', /正在加载子菜单/)
    await press('Escape')
    assert.equal(signal.aborted, true)
    assert.doesNotMatch(document.body.textContent ?? '', /正在加载子菜单/)
    assert.ok(rootMenu())
    await press('Escape')
    assert.equal(rootMenu(), null)
  })

  await test('partial provider failure keeps usable entries and emits a warning toast', async () => {
    const registry = new ContextMenuRegistry()
    registry.register('file', () => [{ id: 'copy', label: '复制', onSelect: () => undefined }])
    registry.register('file', async () => { throw new Error('extension unavailable') })
    await mount(registry)
    await openMenu()
    await flush()
    assert.ok(item('copy'))
    assert.equal(toastCalls.length, 1)
    assert.equal(toastCalls[0].options?.tone, 'error')
    assert.match(toastCalls[0].message, /部分菜单操作加载失败/)
  })
} finally {
  if (root) await act(async () => root!.unmount())
  dom.window.close()
}

