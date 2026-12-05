import assert from 'node:assert/strict'
import { test } from 'node:test'
import { JSDOM } from 'jsdom'
import { DRAFTS_KEY, DRAFT_CONTEXTS_KEY, loadDraftContexts, saveDraftContexts } from '../src/draftStore'

const dom = new JSDOM('', { url: 'http://fixture.invalid/' })
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: dom.window.localStorage })
Object.defineProperty(globalThis, 'File', { configurable: true, value: dom.window.File })
Object.defineProperty(globalThis, 'Storage', { configurable: true, value: dom.window.Storage })

test('draft text and file references survive reload while image bytes stay in memory', () => {
  localStorage.setItem(DRAFTS_KEY, JSON.stringify({ ses_a: 'hello', '': 'new draft' }))
  saveDraftContexts({ ses_a: { files: ['docs/plan.md'], images: [new File(['pixel'], 'pixel.png', { type: 'image/png' })], plan: true } })
  const loaded = loadDraftContexts()
  assert.equal(JSON.parse(localStorage.getItem(DRAFTS_KEY)!).ses_a, 'hello')
  assert.deepEqual(loaded.ses_a.files, ['docs/plan.md'])
  assert.equal(loaded.ses_a.plan, true)
  assert.deepEqual(loaded.ses_a.images, [])
})

test('invalid draft context data is ignored without breaking the composer', () => {
  localStorage.setItem(DRAFT_CONTEXTS_KEY, '{bad json')
  assert.deepEqual(loadDraftContexts(), {})
  localStorage.setItem(DRAFT_CONTEXTS_KEY, JSON.stringify({ ses_a: { files: ['ok', 42], plan: 1 } }))
  assert.deepEqual(loadDraftContexts().ses_a, { files: ['ok'], images: [], plan: true })
})

test('saving draft contexts is quota-safe', () => {
  const original = Storage.prototype.setItem
  Storage.prototype.setItem = () => { throw new Error('quota') }
  try { assert.doesNotThrow(() => saveDraftContexts({ ses_a: { files: [], images: [], plan: false } })) }
  finally { Storage.prototype.setItem = original }
  dom.window.close()
})
