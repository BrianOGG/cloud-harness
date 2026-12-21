interface MdNode {
  type: string
  value?: string
  url?: string
  children?: MdNode[]
}

const FILE_EXTENSION = '(?:html?|svg|md|markdown|txt|json|jsonl|ya?ml|toml|mod|sum|lock|js|jsx|ts|tsx|css|scss|less|py|go|rs|java|kt|c|h|cpp|hpp|sh|bash|zsh|sql|xml|csv|tsv|pdf|png|jpe?g|gif|webp|ico|mp4|webm|mp3|wav|zip|tar|gz|docx?|xlsx?|pptx?|ods|ini|conf|config|properties|env|log|rst|tex)'
const WORKSPACE_PATH = new RegExp('(?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_.-]+\\.' + FILE_EXTENSION + '(?![A-Za-z0-9_-])', 'gi')

function validPath(value: string, index: number): boolean {
  if (index > 0 && /[:/\\@_-]/.test(value[index - 1] || '')) return false
  return !value.startsWith('//', index)
}

function linkifyChildren(node: MdNode): void {
  if (node.type === 'link' || node.type === 'definition' || !node.children) return
  const next: MdNode[] = []
  for (const child of node.children) {
    if (node.type === 'tableCell' && child.type === 'html' && /^<br\s*\/?>$/i.test(child.value || '')) {
      next.push({ type: 'break' })
      continue
    }
    if ((child.type === 'text' || child.type === 'inlineCode') && child.value) {
      const matches = [...child.value.matchAll(WORKSPACE_PATH)].filter(match => validPath(child.value!, match.index || 0))
      if (matches.length) {
        let cursor = 0
        for (const match of matches) {
          const index = match.index || 0
          if (index > cursor) next.push({ type: 'text', value: child.value.slice(cursor, index) })
          const path = match[0]
          next.push({ type: 'link', url: path, children: [{ type: 'text', value: path }] })
          cursor = index + path.length
        }
        if (cursor < child.value.length) next.push({ type: 'text', value: child.value.slice(cursor) })
        continue
      }
    }
    linkifyChildren(child)
    next.push(child)
  }
  node.children = next
}

/** Turn bare workspace file paths in prose and inline code into normal Markdown links. */
export function remarkWorkspaceLinks() {
  return (tree: MdNode) => linkifyChildren(tree)
}
