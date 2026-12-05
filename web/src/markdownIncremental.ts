export type MarkdownRenderMode = 'incremental' | 'whole'

export interface MarkdownSourceBlock {
  /** Stable across append-only updates for a given source offset. */
  key: string
  source: string
  start: number
  end: number
  stable: boolean
}

export interface MarkdownPlan {
  mode: MarkdownRenderMode
  blocks: MarkdownSourceBlock[]
}

export interface RenderedMarkdownBlock<T> extends MarkdownSourceBlock {
  content: T
}

export interface IncrementalMarkdownState<T> {
  text: string
  variant: string
  generation: number
  mode: MarkdownRenderMode
  blocks: Array<RenderedMarkdownBlock<T>>
}

interface MarkdownLine {
  start: number
  end: number
  text: string
}

interface Fence {
  marker: '`' | '~'
  length: number
}

const LIST_MARKER = /^ {0,3}(?:[-+*]|\d{1,9}[.)])(?:[ \t]+|$)/
const BLOCKQUOTE_MARKER = /^ {0,3}>/
const INDENTED_MARKER = /^(?: {4}|\t)/
const HTML_BLOCK_START = /^ {0,3}<(?:[A-Za-z!/?])/m
const REFERENCE_OR_SHORTCUT = /\[[^\]\r\n]*\](?!\()/

function readLines(text: string): MarkdownLine[] {
  const lines: MarkdownLine[] = []
  let start = 0
  while (start < text.length) {
    let contentEnd = start
    while (contentEnd < text.length && text[contentEnd] !== '\n' && text[contentEnd] !== '\r') contentEnd += 1
    let end = contentEnd
    if (text[end] === '\r' && text[end + 1] === '\n') end += 2
    else if (end < text.length) end += 1
    lines.push({ start, end, text: text.slice(start, contentEnd) })
    start = end
  }
  return lines
}

function isBlank(line: string): boolean {
  return /^[ \t]*$/.test(line)
}

function isComplexBoundary(line: string): boolean {
  return LIST_MARKER.test(line) || BLOCKQUOTE_MARKER.test(line) || INDENTED_MARKER.test(line)
}

/** Remove container prefixes only for conservative fence tracking. */
function fenceText(line: string): string {
  let value = line.replace(/^ {0,3}>[ \t]?/, '')
  value = value.replace(/^ {0,3}(?:[-+*]|\d{1,9}[.)])[ \t]+/, '')
  return value.replace(/^[ \t]+/, '')
}

function updateFence(line: string, open: Fence | null): Fence | null {
  const value = fenceText(line)
  if (open) {
    const closing = /^(`{3,}|~{3,})[ \t]*$/.exec(value)
    if (closing && closing[1][0] === open.marker && closing[1].length >= open.length) return null
    return open
  }
  const opening = /^(`{3,}|~{3,})(.*)$/.exec(value)
  if (!opening) return null
  const marker = opening[1][0] as '`' | '~'
  // CommonMark forbids backticks in a backtick fence's info string.
  if (marker === '`' && opening[2].includes('`')) return null
  return { marker, length: opening[1].length }
}

/**
 * Reference links can be completed by definitions in later blocks, footnotes
 * render a document-level section, and some raw HTML blocks span blank lines.
 * Those documents deliberately use the exact whole-document parser path.
 */
export function requiresWholeDocument(text: string): boolean {
  return HTML_BLOCK_START.test(text) || REFERENCE_OR_SHORTCUT.test(text)
}

function sameBlockSource(previous: string, next: string): boolean {
  return previous === next
    || next === previous + '\n'
    || next === previous + '\r\n'
    || next === previous + '\r'
}

function sourceBlock(text: string, start: number, end: number, stable: boolean, generation: number): MarkdownSourceBlock {
  return {
    key: `md-${generation}-${start}`,
    source: text.slice(start, end),
    start,
    end,
    stable,
  }
}

/**
 * Split append-only Markdown at blank lines that cannot continue a list,
 * blockquote, indented code block, or fence. Everything before the final
 * unstable suffix can then be rendered once and reused by stable key.
 */
export function planIncrementalMarkdown(text: string, generation = 0): MarkdownPlan {
  if (!text) return { mode: 'incremental', blocks: [] }

  const lines = readLines(text)
  const blocks: MarkdownSourceBlock[] = []
  let segmentStart = 0
  let segmentComplex = false
  let previousContentLine = -1
  let openFence: Fence | null = null
  let index = 0

  while (index < lines.length) {
    const line = lines[index]
    if (isBlank(line.text)) {
      if (openFence) {
        index += 1
        continue
      }

      let nextIndex = index + 1
      while (nextIndex < lines.length && isBlank(lines[nextIndex].text)) nextIndex += 1
      const next = nextIndex < lines.length ? lines[nextIndex] : undefined
      const previous = previousContentLine >= 0 ? lines[previousContentLine] : undefined
      const cannotCut = !previous
        || (next ? segmentComplex && isComplexBoundary(next.text) : segmentComplex)

      if (!cannotCut) {
        const end = line.start
        if (end > segmentStart) blocks.push(sourceBlock(text, segmentStart, end, true, generation))
        if (!next) {
          segmentStart = text.length
          previousContentLine = -1
          segmentComplex = false
          index = lines.length
          break
        }
        segmentStart = next.start
        segmentComplex = false
        previousContentLine = -1
        index = nextIndex
        continue
      }
      index += 1
      continue
    }

    segmentComplex ||= isComplexBoundary(line.text)
    previousContentLine = index
    openFence = updateFence(line.text, openFence)
    index += 1
  }

  if (segmentStart < text.length) {
    const source = text.slice(segmentStart)
    if (!/^[ \t\r\n]*$/.test(source)) blocks.push(sourceBlock(text, segmentStart, text.length, false, generation))
  }

  // Keep a safe completed prefix frozen, but parse the entire suffix from the
  // first context-sensitive block. A later definition can therefore complete a
  // reference in that suffix without invalidating already-safe blocks.
  const unsafeIndex = blocks.findIndex(block => requiresWholeDocument(block.source))
  if (unsafeIndex >= 0) {
    const prefix = blocks.slice(0, unsafeIndex)
    const start = blocks[unsafeIndex].start
    return {
      mode: prefix.length ? 'incremental' : 'whole',
      blocks: [...prefix, sourceBlock(text, start, text.length, false, generation)],
    }
  }
  return { mode: 'incremental', blocks }
}

/**
 * Append-aware render cache. Stable blocks keep both their parsed content and
 * offset-based key; only a changed trailing suffix is parsed again.
 */
export function updateIncrementalMarkdown<T>(
  previous: IncrementalMarkdownState<T> | undefined,
  text: string,
  variant: string,
  render: (source: string) => T,
): IncrementalMarkdownState<T> {
  if (previous && previous.text === text && previous.variant === variant) return previous

  const appendOnly = Boolean(previous && previous.variant === variant && text.startsWith(previous.text))
  const generation = appendOnly ? previous!.generation : (previous?.generation ?? 0) + 1
  const plan = planIncrementalMarkdown(text, generation)
  const priorBlocks = new Map(appendOnly ? previous!.blocks.map(block => [block.key, block]) : [])
  const blocks = plan.blocks.map(block => {
    const prior = priorBlocks.get(block.key)
    if (prior && prior.source === block.source && prior.stable === block.stable) return prior
    const content = prior && sameBlockSource(prior.source, block.source) ? prior.content : render(block.source)
    return { ...block, content }
  })
  return { text, variant, generation, mode: plan.mode, blocks }
}
