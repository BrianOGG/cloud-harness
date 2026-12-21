import assert from 'node:assert/strict'
import { test } from 'node:test'
import { JSDOM } from 'jsdom'
import React, { act } from 'react'
import type { Root } from 'react-dom/client'
import type { RunView } from '../src/api'
import { installRadixTestGlobals } from './radix-test-shims'

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true })
installRadixTestGlobals(dom)
for (const key of ['window', 'document', 'HTMLElement', 'Event', 'Node'] as const) Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key] })
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })
dom.window.HTMLDialogElement.prototype.showModal = function () { this.open = true }
dom.window.HTMLDialogElement.prototype.close = function () { this.open = false }
const { createRoot } = await import('react-dom/client')
const { PlanReviewCard } = await import('../src/PlanReview')
const container = document.getElementById('root')!
let root: Root | undefined
const run: RunView = { id: 'run_plan', session_id: 'ses_plan', turn_id: 'turn_plan', status: 'COMPLETED', plan_mode: true, final_answer: '# Plan\n\n1. Inspect\n2. Implement', budget: { used_model_calls: 1, max_model_calls: 10, used_tool_calls: 0, max_tool_calls: 10, used_child_runs: 0, max_child_runs: 2, used_script_calls: 0, max_script_calls: 2 }, version: 1, created_at: '2026-12-05T00:00:00Z', updated_at: '2026-12-05T00:00:00Z' }
async function mount(props: Partial<React.ComponentProps<typeof PlanReviewCard>> = {}) {
  if (root) await act(async () => root!.unmount())
  root = createRoot(container)
  await act(async () => root!.render(<PlanReviewCard run={run} canReview canRevise onApprove={() => {}} onRevise={() => {}} {...props} />))
}
async function click(selector: string) {
  const node = document.querySelector<HTMLButtonElement>(selector)
  assert.ok(node, selector)
  await act(async () => node.click())
}
try {
  await test('completed plan exposes a persistent review card and full-plan dialog', async () => {
    await mount()
    assert.match(container.textContent || '', /计划待评审/)
    // The plan is the reply right above the card; the card must not repeat it.
    assert.doesNotMatch(container.textContent || '', /Inspect|Implement/)
    assert.doesNotMatch(container.textContent || '', new RegExp(run.id))
    await click('.plan-review-actions button')
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')
    assert.ok(dialog)
    assert.match(dialog.textContent || '', /评审实施计划/)
    assert.match(dialog.textContent || '', /Inspect/)
    assert.equal(document.activeElement?.getAttribute('aria-label'), '关闭计划评审')
    await click('[aria-label="关闭计划评审"]')
    assert.equal(document.querySelector('[role="dialog"]'), null)
  })
  await test('request changes submits trimmed feedback and closes on success', async () => {
    const calls: string[] = []
    await mount({ onRevise: async feedback => { calls.push(feedback) } })
    await click('.plan-review-actions button')
    const area = document.querySelector<HTMLTextAreaElement>('.plan-review-feedback textarea')!
    await act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value')!.set!.call(area, '  add rollback steps  ')
      area.dispatchEvent(new Event('input', { bubbles: true }))
    })
    await click('[role="dialog"] .button:not(.primary)')
    assert.deepEqual(calls, ['add rollback steps'])
    assert.equal(document.querySelector('[role="dialog"]'), null)
  })
  await test('failed revision stays open with actionable error', async () => {
    await mount({ onRevise: async () => { throw new Error('plan revision failed') } })
    await click('.plan-review-actions button')
    const area = document.querySelector<HTMLTextAreaElement>('.plan-review-feedback textarea')!
    await act(async () => {
      Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value')!.set!.call(area, 'change it')
      area.dispatchEvent(new Event('input', { bubbles: true }))
    })
    await click('[role="dialog"] .button:not(.primary)')
    assert.match(document.querySelector('[role="alert"]')?.textContent || '', /plan revision failed/)
    assert.ok(document.querySelector('[role="dialog"]'))
  })
  await test('approve implements the exact plan run', async () => {
    let approved = 0
    await mount({ onApprove: () => { approved++ } })
    await click('.plan-review-actions .primary')
    assert.equal(approved, 1)
  })
} finally {
  if (root) await act(async () => root!.unmount())
  dom.window.close()
}
