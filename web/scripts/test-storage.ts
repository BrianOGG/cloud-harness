import assert from 'node:assert/strict';
import { test } from 'node:test';
import { getStored, persist, mergeTable } from '../src/storage';
import { DRAFT_CONTEXTS_KEY, saveDraftContexts } from '../src/draftStore';

test('editing and deleting local drafts preserves another tab’s newer entries', () => {
  const saved = new Map<string, string>();
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: (key: string) => saved.get(key) ?? null,
    setItem: (key: string, value: string) => saved.set(key, value),
  } });
  const original = { a: 'initial', b: 'old' };
  mergeTable('draft', {}, { ...original, b: 'new', c: 'other' });
  mergeTable('draft', original, { b: 'old' });
  assert.deepEqual(JSON.parse(saved.get('draft')!), { b: 'new', c: 'other' });

  const stale = { files: ['old'], images: [], plan: false };
  const fresh = { ...stale, files: ['new'] };
  saveDraftContexts({ a: stale, b: fresh });
  saveDraftContexts({ b: stale }, { a: stale, b: stale });
  assert.deepEqual(JSON.parse(saved.get(DRAFT_CONTEXTS_KEY)!), { b: { files: ['new'], plan: false } });
});

test('unavailable browser storage leaves reads and writes usable in memory', () => {
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, get() { throw new Error('blocked'); } });
  assert.equal(getStored('draft'), null);
  assert.equal(persist('draft', 'value'), false);
  assert.doesNotThrow(() => mergeTable('draft', {}, { a: 'content' }));
});
