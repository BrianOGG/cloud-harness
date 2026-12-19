import assert from 'node:assert/strict'
import { test } from 'node:test'
import { JSDOM } from 'jsdom'
import React, { act, isValidElement } from 'react'
import type { ReactNode } from 'react'
import type { Root } from 'react-dom/client'
import { renderToStaticMarkup } from 'react-dom/server'
import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import {
  planIncrementalMarkdown,
  requiresWholeDocument,
  updateIncrementalMarkdown,
} from '../src/markdownIncremental'
import type { IncrementalMarkdownState } from '../src/markdownIncremental'

const REMARK_PLUGINS = [remarkGfm]

function baselinePre({ children }: { children?: ReactNode }) {
  const child = Array.isArray(children) ? children[0] : children
  const className = isValidElement<{ className?: string }>(child) ? child.props.className || '' : ''
  const language = /language-([\w+-]+)/.exec(className)?.[1] || ''
  return <div className="code-block">
    {language && <div className="code-block-bar"><span>{language}</span></div>}
    <pre>{children}</pre>
  </div>
}

function baselineMarkup(text: string): string {
  return renderToStaticMarkup(<ReactMarkdown
    remarkPlugins={REMARK_PLUGINS}
    components={{ pre: baselinePre, table: ({ children }) => <div className="table-scroll"><table>{children}</table></div> }}
  >{text}</ReactMarkdown>)
}

function markupBody(markup: string): string {
  const fixture = new JSDOM('<!doctype html><div id="fixture"></div>')
  try {
    const host = fixture.window.document.getElementById('fixture')!
    host.innerHTML = markup
    // Compare exact code text and structure independently of syntax colors.
    host.querySelectorAll('code span[class^="syntax-"]').forEach(token => token.replaceWith(token.textContent ?? ''))
    return host.querySelector('.markdown')?.innerHTML || host.innerHTML
  } finally {
    fixture.window.close()
  }
}

await test('planner freezes completed blocks and keeps only the trailing suffix unstable', () => {
  const text = '# Title\n\nFirst paragraph\n\nSecond'
  const plan = planIncrementalMarkdown(text, 7)
  assert.equal(plan.mode, 'incremental')
  assert.deepEqual(plan.blocks.map(block => [block.source, block.stable]), [
    ['# Title\n', true],
    ['First paragraph\n', true],
    ['Second', false],
  ])
  assert.deepEqual(plan.blocks.map(block => block.key), ['md-7-0', 'md-7-9', 'md-7-26'])
  assert.ok(plan.blocks.every(block => text.slice(block.start, block.end) === block.source))
})

await test('append updates reuse stable content and offset-based keys', () => {
  let state: IncrementalMarkdownState<{ source: string }> | undefined
  const parsed: string[] = []
  const render = (source: string) => {
    parsed.push(source)
    return { source }
  }
  state = updateIncrementalMarkdown(state, 'Alpha\n\nBeta', 'default', render)
  const alpha = state.blocks[0]
  assert.equal(alpha.stable, true)
  assert.equal(state.blocks[1].stable, false)

  parsed.length = 0
  state = updateIncrementalMarkdown(state, 'Alpha\n\nBeta continued', 'default', render)
  assert.deepEqual(parsed, ['Beta continued'])
  assert.strictEqual(state.blocks[0], alpha)
  assert.equal(state.blocks[0].key, alpha.key)

  parsed.length = 0
  state = updateIncrementalMarkdown(state, 'Alpha\n\nBeta continued\n\nGamma', 'default', render)
  assert.deepEqual(parsed, ['Gamma'])
  assert.equal(state.blocks[0].key, alpha.key)
  assert.equal(state.blocks[1].stable, true)
  assert.equal(state.blocks[2].stable, false)

  const generation = state.generation
  state = updateIncrementalMarkdown(state, 'Replacement', 'default', render)
  assert.equal(state.generation, generation + 1)
  assert.deepEqual(parsed, ['Gamma', 'Replacement'])
})

await test('unclosed fences remain unstable across blank lines and freeze only after closing', () => {
  const opening = 'Before\n\n```ts\nconst x = 1\n\nstill code'
  const openPlan = planIncrementalMarkdown(opening, 1)
  assert.equal(openPlan.blocks.length, 2)
  assert.deepEqual(openPlan.blocks.map(block => block.stable), [true, false])
  assert.equal(openPlan.blocks[1].source, '```ts\nconst x = 1\n\nstill code')

  const closed = opening + '\n```\n\nAfter'
  const closedPlan = planIncrementalMarkdown(closed, 1)
  assert.equal(closedPlan.blocks.length, 3)
  assert.deepEqual(closedPlan.blocks.map(block => block.stable), [true, true, false])
  assert.equal(closedPlan.blocks[1].source, '```ts\nconst x = 1\n\nstill code\n```\n')
  assert.equal(closedPlan.blocks[2].source, 'After')
})

await test('list and blockquote continuations are grouped instead of frozen at unsafe blank lines', () => {
  const list = '- one\n\n- two\n\nTail'
  const listPlan = planIncrementalMarkdown(list, 2)
  assert.equal(listPlan.blocks.length, 2)
  assert.equal(listPlan.blocks[0].source, '- one\n\n- two\n')
  assert.equal(listPlan.blocks[0].stable, true)
  assert.equal(listPlan.blocks[1].source, 'Tail')

  const quote = '> quoted\n>\n> continued\n\nTail'
  const quotePlan = planIncrementalMarkdown(quote, 3)
  assert.equal(quotePlan.blocks.length, 2)
  assert.equal(quotePlan.blocks[0].source, '> quoted\n>\n> continued\n')
  assert.equal(quotePlan.blocks[0].stable, true)
})

await test('reference links and footnotes use the exact whole-document path', () => {
  for (const text of [
    'Read [docs][id]',
    'Read [docs]',
    '![image][id]',
    'A footnote[^note]',
    '[id]: https://example.test',
  ]) {
    assert.equal(requiresWholeDocument(text), true, text)
    assert.equal(planIncrementalMarkdown(text).mode, 'whole', text)
  }
  assert.equal(requiresWholeDocument('[inline](https://example.test)'), false)

  const prefixed = planIncrementalMarkdown('Safe paragraph\n\nRead [docs][id]', 4)
  assert.equal(prefixed.mode, 'incremental')
  assert.deepEqual(prefixed.blocks.map(block => [block.source, block.stable]), [
    ['Safe paragraph\n', true],
    ['Read [docs][id]', false],
  ])

  const parsed: string[] = []
  let state: IncrementalMarkdownState<string> | undefined
  const render = (source: string) => {
    parsed.push(source)
    return source
  }
  state = updateIncrementalMarkdown(state, 'Read [docs][id]', 'default', render)
  state = updateIncrementalMarkdown(state, 'Read [docs][id]\n\n[id]: https://example.test', 'default', render)
  assert.equal(state.mode, 'whole')
  assert.deepEqual(parsed, [
    'Read [docs][id]',
    'Read [docs][id]\n\n[id]: https://example.test',
  ])
})

const dom = new JSDOM('<!doctype html><div id="root"></div>', { url: 'http://fixture.invalid/ui/', pretendToBeVisual: true })
for (const key of ['window', 'document', 'navigator', 'HTMLElement', 'Node'] as const) {
  Object.defineProperty(globalThis, key, { configurable: true, value: dom.window[key] })
}
Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })
const { createRoot } = await import('react-dom/client')
const { Markdown } = await import('../src/Markdown')
const container = document.getElementById('root')!
let root: Root | undefined

async function render(element: React.ReactNode) {
  if (!root) root = createRoot(container)
  await act(async () => root!.render(element))
}

function assertMatchesBaseline(text: string) {
  const actual = markupBody(container.innerHTML)
  const expected = markupBody('<div class="markdown">' + baselineMarkup(text) + '</div>')
  assert.equal(actual, expected, text)
}

try {
  await test('streaming output matches whole-document rendering at every prefix and final output exactly', async () => {
    const prefixes = [
      '# Heading',
      '# Heading\n\nParagraph with **bold** and *em*.',
      '# Heading\n\nParagraph with **bold** and *em*.\n\n- one\n- two',
      '# Heading\n\nParagraph with **bold** and *em*.\n\n- one\n- two\n\n> quote',
      '# Heading\n\nParagraph with **bold** and *em*.\n\n- one\n- two\n\n> quote\n\n---',
      '# Heading\n\nParagraph with **bold** and *em*.\n\n- one\n- two\n\n> quote\n\n---\n\nTail',
    ]
    for (const text of prefixes) {
      await render(<Markdown text={text} copyReply />)
      assertMatchesBaseline(text)
    }
  })

  await test('tables, fenced code, setext headings, hard breaks, and CRLF preserve exact output', async () => {
    const fixtures = [
      '| A | B |\n| - | - |\n| 1 | 2 |\n\nTail',
      '```ts\nconst answer = 42\n```\n\nTail',
      'Setext heading\n===\n\nLine with a hard break  \nnext line',
      '# CRLF\r\n\r\nFirst\r\n\r\nSecond',
      '1. ordered\n2. list\n\nTail',
    ]
    for (const text of fixtures) {
      await render(<Markdown text={text} copyReply />)
      assertMatchesBaseline(text)
    }
  })

  await test('stable blocks retain their DOM identity while the trailing block changes', async () => {
    await render(<Markdown text={'Alpha\n\nBeta'} copyReply />)
    const alpha = container.querySelector('.markdown > p')
    assert.ok(alpha)
    await render(<Markdown text={'Alpha\n\nBeta continued'} copyReply />)
    assert.strictEqual(container.querySelector('.markdown > p'), alpha)
    assert.equal(container.querySelector('.markdown > p')?.textContent, 'Alpha')
    assert.equal(container.querySelectorAll('.markdown > p')[1]?.textContent, 'Beta continued')
  })

  await test('unclosed fences render safely while streaming and settle to exact final markup', async () => {
    const prefixes = [
      'Before\n\n```ts\nconst x = 1',
      'Before\n\n```ts\nconst x = 1\n\nconst y = 2',
      'Before\n\n```ts\nconst x = 1\n\nconst y = 2\n```\n\nAfter',
    ]
    for (const text of prefixes) {
      await render(<Markdown text={text} copyReply />)
      assertMatchesBaseline(text)
    }
    assert.equal(container.querySelectorAll('.markdown > .code-block').length, 1)
    assert.equal(container.querySelector('.markdown > p:last-child')?.textContent, 'After')
  })

  await test('later reference definitions update previously literal text without stale frozen output', async () => {
    const prefixes = [
      'Read [docs][id].',
      'Read [docs][id].\n\n',
      'Read [docs][id].\n\n[id]: https://example.test/path\n',
    ]
    for (const text of prefixes) {
      await render(<Markdown text={text} />)
      if (text.includes('[id]:')) {
        assert.equal(container.querySelector('.markdown a')?.getAttribute('href'), 'https://example.test/path')
        assert.equal(container.querySelector('.markdown a')?.textContent, 'docs')
      } else {
        assert.equal(container.querySelector('.markdown a'), null)
        assert.match(container.querySelector('.markdown')?.textContent || '', /\[docs\]\[id\]/)
      }
    }
  })

  await test('long-stream benchmark parses each stable block once and keeps parsed characters linear', () => {
    const paragraphCount = 60
    const updates: string[] = []
    let text = ''
    for (let index = 0; index < paragraphCount; index += 1) {
      for (const piece of [
        `Paragraph ${index} `,
        'with **bo',
        'ld** and `code`.',
        '\n\n',
      ]) {
        text += piece
        updates.push(text)
      }
    }

    let incrementalState: IncrementalMarkdownState<React.ReactElement> | undefined
    let incrementalParses = 0
    let incrementalCharacters = 0
    const incrementalSources: string[] = []
    const incrementalStart = performance.now()
    for (const update of updates) {
      incrementalState = updateIncrementalMarkdown(incrementalState, update, 'benchmark', source => {
        incrementalParses += 1
        incrementalCharacters += source.length
        incrementalSources.push(source)
        return ReactMarkdown({ children: source, remarkPlugins: REMARK_PLUGINS })
      })
    }
    const incrementalMs = performance.now() - incrementalStart

    let wholeParses = 0
    let wholeCharacters = 0
    const wholeStart = performance.now()
    for (const update of updates) {
      wholeParses += 1
      wholeCharacters += update.length
      ReactMarkdown({ children: update, remarkPlugins: REMARK_PLUGINS })
    }
    const wholeMs = performance.now() - wholeStart

    let naiveBlockParses = 0
    let naiveBlockCharacters = 0
    const naiveStart = performance.now()
    for (const update of updates) {
      for (const block of planIncrementalMarkdown(update, 0).blocks) {
        naiveBlockParses += 1
        naiveBlockCharacters += block.source.length
        ReactMarkdown({ children: block.source, remarkPlugins: REMARK_PLUGINS })
      }
    }
    const naiveBlockMs = performance.now() - naiveStart

    const firstBlock = planIncrementalMarkdown(updates[3], 0).blocks[0].source.replace(/\r?\n$/, '')
    assert.equal(incrementalSources.filter(source => source === firstBlock).length, 1)
    assert.ok(incrementalParses < naiveBlockParses / 4)
    assert.ok(incrementalCharacters < wholeCharacters / 4)
    assert.ok(incrementalCharacters < naiveBlockCharacters / 4)
    assert.equal(incrementalState?.mode, 'incremental')
    console.info('markdown incremental benchmark ' + JSON.stringify({
      updates: updates.length,
      incrementalParses,
      wholeParses,
      naiveBlockParses,
      incrementalCharacters,
      wholeCharacters,
      naiveBlockCharacters,
      incrementalMs: Number(incrementalMs.toFixed(2)),
      wholeMs: Number(wholeMs.toFixed(2)),
      naiveBlockMs: Number(naiveBlockMs.toFixed(2)),
    }))
  })
} finally {
  if (root) await act(async () => root!.unmount())
  dom.window.close()
}
