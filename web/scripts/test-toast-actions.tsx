/* oxlint-disable react/only-export-components */
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { JSDOM } from 'jsdom'
import { installRadixTestGlobals } from './radix-test-shims'
import React, { act, useEffect } from 'react'
import type { Root } from 'react-dom/client'
import type { ToastAPI, ToastOptions, ToastTone } from '../src/components/ui/toastContext'

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true })
installRadixTestGlobals(dom)
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })
const { createRoot } = await import('react-dom/client')
const { ToastProvider } = await import('../src/components/ui/toast')
const { useToast } = await import('../src/components/ui/toastContext')
const container = document.getElementById('root')!

const nativeSetTimeout = dom.window.setTimeout.bind(dom.window)
const nativeClearTimeout = dom.window.clearTimeout.bind(dom.window)
const nativeDateNow = Date.now
let now = 0
let nextTimerId = 1
const timers = new Map<number, { at: number; callback: () => void }>()

dom.window.setTimeout = ((callback: () => void, delay = 0) => {
  const id = nextTimerId++
  timers.set(id, { at: now + Math.max(0, delay), callback })
  return id
}) as typeof dom.window.setTimeout
dom.window.clearTimeout = ((id?: number) => {
  if (id !== undefined) timers.delete(id)
}) as typeof dom.window.clearTimeout
Date.now = () => now

let root: Root | undefined
let api: ToastAPI

function CaptureToast() {
  const toast = useToast()
  useEffect(() => { api = toast }, [toast])
  return <button id="outside">外部</button>
}

async function flush() {
  await act(async () => { await Promise.resolve() })
}

async function advance(ms: number) {
  await act(async () => {
    const target = now + ms
    while (true) {
      const next = [...timers.entries()]
        .filter(([, timer]) => timer.at <= target)
        .sort((a, b) => a[1].at - b[1].at)[0]
      if (!next) break
      now = next[1].at
      timers.delete(next[0])
      next[1].callback()
    }
    now = target
  })
}

async function mount() {
  if (root) await act(async () => root!.unmount())
  timers.clear()
  now = 0
  root = createRoot(container)
  await act(async () => root!.render(<React.StrictMode><ToastProvider><CaptureToast /></ToastProvider></React.StrictMode>))
}

function show(message: string, options?: ToastOptions) {
  let id = ''
  act(() => { id = api.show(message, options) })
  return id
}

function toastElement() {
  return container.querySelector<HTMLElement>('[data-slot="toast"]')
}

function actionButton() {
  return [...toastElement()!.querySelectorAll<HTMLButtonElement>('button')]
    .find(button => !button.hasAttribute('aria-label'))
}

function closeButton() {
  return toastElement()!.querySelector<HTMLButtonElement>('[aria-label="关闭提示"]')
}

function isOpen() {
  return toastElement()!.hasAttribute('data-open')
}

async function click(button: HTMLButtonElement) {
  await act(async () => { button.click() })
  await flush()
}

function pointerEnter() {
  act(() => toastElement()!.dispatchEvent(new dom.window.MouseEvent('mouseover', { bubbles: true })))
}

function pointerLeave() {
  act(() => toastElement()!.dispatchEvent(new dom.window.MouseEvent('mouseout', { bubbles: true, relatedTarget: document.body })))
}

try {
  await test('legacy show(message) keeps the neutral pill and 2400ms default lifetime', async () => {
    await mount()
    show('已保存')
    const toast = toastElement()!
    assert.equal(toast.dataset.tone, 'default')
    assert.equal(toast.getAttribute('role'), 'status')
    assert.equal(toast.getAttribute('aria-live'), 'polite')
    assert.equal(toast.textContent, '已保存')
    assert.equal(actionButton(), undefined)
    assert.match(toast.className, /rounded-full/)
    await advance(2399)
    assert.equal(isOpen(), true)
    await advance(1)
    assert.equal(isOpen(), false)
    assert.equal(toast.getAttribute('aria-hidden'), 'true')
  })

  await test('semantic tones expose matching live-region urgency and a non-color icon', async () => {
    await mount()
    const tones: ToastTone[] = ['success', 'warning', 'info', 'error']
    for (const tone of tones) {
      show('状态更新', { tone, durationMs: 0 })
      const toast = toastElement()!
      assert.equal(toast.dataset.tone, tone)
      assert.equal(toast.getAttribute('role'), tone === 'error' ? 'alert' : 'status')
      assert.equal(toast.getAttribute('aria-live'), tone === 'error' ? 'assertive' : 'polite')
      assert.ok(toast.querySelector('svg[aria-hidden="true"]'), tone + ' has an icon')
    }
  })

  await test('an action is single-flight while pending and dismisses after success', async () => {
    await mount()
    let calls = 0
    let release!: () => void
    const gate = new Promise<void>(resolve => { release = resolve })
    show('对话已归档', {
      tone: 'success',
      durationMs: 0,
      action: { label: '撤销', onPress: () => { calls++; return gate } },
    })
    const button = actionButton()!
    await act(async () => { button.click(); button.click() })
    assert.equal(calls, 1)
    assert.equal(button.disabled, true)
    assert.equal(button.getAttribute('aria-busy'), 'true')
    await advance(10_000)
    assert.equal(isOpen(), true, 'held toast waits for the action')
    await act(async () => { release(); await gate })
    assert.equal(isOpen(), false)
  })

  await test('a failed action re-enables retry without stranding the toast', async () => {
    await mount()
    let calls = 0
    show('归档失败', {
      tone: 'error',
      durationMs: 100,
      action: { label: '重试', onPress: async () => { if (++calls === 1) throw new Error('offline') } },
    })
    await click(actionButton()!)
    assert.equal(calls, 1)
    assert.equal(isOpen(), true)
    assert.equal(actionButton()!.disabled, false)
    await advance(99)
    assert.equal(isOpen(), true)
    await click(actionButton()!)
    assert.equal(calls, 2)
    assert.equal(isOpen(), false)
  })

  await test('held toasts dismiss explicitly and stale ids cannot hide a newer toast', async () => {
    await mount()
    const heldId = show('可撤销操作', { durationMs: 0, anchor: 'archive-current' })
    await advance(10_000)
    assert.equal(isOpen(), true)
    act(() => api.dismiss('missing'))
    assert.equal(isOpen(), true)
    act(() => api.dismiss(heldId))
    assert.equal(isOpen(), false)

    show('新提示', { durationMs: 0 })
    act(() => api.dismiss(heldId))
    assert.equal(isOpen(), true)
    await click(closeButton()!)
    assert.equal(isOpen(), false)
  })

  await test('the same anchor updates in place and stale async work cannot dismiss its replacement', async () => {
    await mount()
    let release!: () => void
    const gate = new Promise<void>(resolve => { release = resolve })
    const firstId = show('正在归档', {
      anchor: 'session-1',
      durationMs: 0,
      action: { label: '撤销', onPress: () => gate },
    })
    await click(actionButton()!)
    const secondId = show('归档失败', { anchor: 'session-1', tone: 'error', durationMs: 0 })
    assert.equal(firstId, secondId)
    assert.equal(toastElement()!.dataset.anchor, 'session-1')
    assert.equal(toastElement()!.textContent, '归档失败')
    assert.equal(actionButton(), undefined)
    await act(async () => { release(); await gate })
    assert.equal(isOpen(), true)
  })

  await test('hover and focus pause independently and preserve the remaining duration', async () => {
    await mount()
    show('悬停暂停', { durationMs: 100, action: { label: '撤销', onPress: () => undefined } })
    await advance(40)
    pointerEnter()
    await advance(1000)
    assert.equal(isOpen(), true)
    pointerLeave()
    await advance(59)
    assert.equal(isOpen(), true)
    await advance(1)
    assert.equal(isOpen(), false)

    show('焦点暂停', { durationMs: 100, action: { label: '撤销', onPress: () => undefined } })
    act(() => actionButton()!.focus())
    pointerEnter()
    pointerLeave()
    await advance(1000)
    assert.equal(isOpen(), true, 'focus still pauses after the pointer leaves')
    act(() => document.getElementById('outside')!.focus())
    await advance(99)
    assert.equal(isOpen(), true)
    await advance(1)
    assert.equal(isOpen(), false)

    show('旧提示', { durationMs: 100, action: { label: '撤销', onPress: () => undefined } })
    act(() => actionButton()!.focus())
    show('替换提示', { durationMs: 100 })
    await advance(100)
    assert.equal(isOpen(), false, 'removing the focused action resumes the replacement timer')
  })
} finally {
  if (root) await act(async () => root!.unmount())
  dom.window.setTimeout = nativeSetTimeout
  dom.window.clearTimeout = nativeClearTimeout
  Date.now = nativeDateNow
  dom.window.close()
}
