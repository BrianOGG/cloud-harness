import assert from 'node:assert/strict'
import { test } from 'node:test'
import { JSDOM } from 'jsdom'
import React, { act } from 'react'
import type { Root } from 'react-dom/client'
import type { RunView, TraceView } from '../src/api'
import { installRadixTestGlobals } from './radix-test-shims'

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true })
installRadixTestGlobals(dom)
for (const key of ['window', 'document', 'HTMLElement', 'Event', 'Node'] as const) Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key] })
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true, localStorage: dom.window.localStorage })
dom.window.HTMLDialogElement.prototype.showModal = function () { this.open = true }
dom.window.HTMLDialogElement.prototype.close = function () { this.open = false }
const { createRoot } = await import('react-dom/client')
const { QuestionOptions } = await import('../src/QuestionOptions')
const { parseQuestionOptions } = await import('../src/questionOptionsParser')
const { MessageFeedback } = await import('../src/MessageFeedback')
const { SubagentBoard } = await import('../src/SubagentBoard')
const { ToastProvider } = await import('../src/components/ui/toast')
const { api } = await import('../src/api')
const container = document.getElementById('root')!
let root: Root | undefined
async function mount(node: React.ReactNode) { if (root) await act(async () => root!.unmount()); root = createRoot(container); await act(async () => root!.render(<ToastProvider>{node}</ToastProvider>)) }
const run = (id: string, status: string, wait_reason?: string): RunView => ({ id, session_id: 'ses_root', turn_id: 'turn_root', status, wait_reason, budget: { used_model_calls: 1, max_model_calls: 4, used_tool_calls: 0, max_tool_calls: 4, used_child_runs: 0, max_child_runs: 2, used_script_calls: 0, max_script_calls: 2 }, version: 1, created_at: '2026-12-05T00:00:00Z', updated_at: '2026-12-05T00:00:00Z' })
try {
  await test('question options parse recommendations and return clean answers', async () => {
    assert.deepEqual(parseQuestionOptions('Which fruit? Options: (1) Apple (2) Pear. Please reply with your selection.').map(item => item.value), ['Apple', 'Pear'])
    const question = 'Choose a path:\n1. Fast (推荐)\n2. Safe\n- Custom'
    assert.deepEqual(parseQuestionOptions(question), [{ value: 'Fast', label: 'Fast', recommended: true }, { value: 'Safe', label: 'Safe', recommended: false }, { value: 'Custom', label: 'Custom', recommended: false }])
    const answers: string[] = []
    await mount(<QuestionOptions question={question} onAnswer={value => answers.push(value)} />)
    await act(async () => ([...container.querySelectorAll('button')].find(button => button.textContent?.includes('Safe')) as HTMLButtonElement).click())
    assert.deepEqual(answers, ['Safe'])
  })
  await test('message feedback persists rating, category, and note locally', async () => {
    await mount(<MessageFeedback runId="run_feedback" messageId="turn_feedback" />)
    await act(async () => (container.querySelector('[aria-label="回答需要改进"]') as HTMLButtonElement).click())
    const dialog = document.querySelector<HTMLElement>('[role="dialog"]')!
    assert.ok(dialog)
    await act(async () => ([...dialog.querySelectorAll('button')].find(button => button.textContent === '不完整') as HTMLButtonElement).click())
    const note = dialog.querySelector<HTMLTextAreaElement>('textarea')!
    await act(async () => { Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, 'value')!.set!.call(note, 'missing rollback'); note.dispatchEvent(new Event('input', { bubbles: true })) })
    await act(async () => ([...dialog.querySelectorAll('button')].find(button => button.textContent === '提交反馈') as HTMLButtonElement).click())
    const saved = JSON.parse(localStorage.getItem('cloud-harness.web-message-feedback') || '{}')['run_feedback:turn_feedback']
    assert.equal(saved.rating, 'down'); assert.equal(saved.category, '不完整'); assert.equal(saved.note, 'missing rollback')
  })
  await test('subagent board groups children and supports inspect, answer, and stop', async () => {
    const children = [run('child_run', 'RUNNING'), run('child_wait', 'WAITING', 'USER'), run('child_done', 'COMPLETED')]
    const trace = { run: { children: children.map(child => ({ id: child.id, status: child.status, wait_reason: child.wait_reason })) } } as unknown as TraceView
    api.getTrace = async () => trace
    api.getRun = async id => children.find(child => child.id === id)!
    let stopped = ''; api.cancel = async id => { stopped = id; return children[0] }
    let inspected = ''; let answered = ''
    await mount(<SubagentBoard runId="root" onInspect={id => { inspected = id }} onAnswer={id => { answered = id }} onChanged={() => {}} />)
    await act(async () => new Promise(resolve => setTimeout(resolve, 10)))
    assert.match(container.textContent || '', /进行中 · 1/)
    assert.match(container.textContent || '', /等待中 · 1/)
    assert.match(container.textContent || '', /已结束 · 1/)
    const buttons = [...container.querySelectorAll<HTMLButtonElement>('button')]
    await act(async () => buttons.find(button => button.textContent === '查看详情')!.click()); assert.equal(inspected, 'child_run')
    await act(async () => buttons.find(button => button.textContent === '继续提问')!.click()); assert.equal(answered, 'child_wait')
    await act(async () => buttons.find(button => button.textContent === '停止')!.click()); assert.equal(stopped, 'child_run')
  })
} finally { if (root) await act(async () => root!.unmount()); dom.window.close() }
