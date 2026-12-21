import { useMemo, type ReactNode } from 'react'
import { Icon, type IconName } from './Icon'
import { maskUserText } from './secretFormats'
import { useWorkspaceLinks } from './workspaceLinkContext'

export interface ToolCardCall {
  id: string
  name: string
  status: string
  arguments?: unknown
  result?: { ok?: boolean; data?: unknown; error?: unknown }
}

function objectValue(value: unknown): Record<string, unknown> | undefined {
  if (typeof value === 'string') {
    try { const parsed = JSON.parse(value); return parsed && typeof parsed === 'object' && !Array.isArray(parsed) ? parsed as Record<string, unknown> : undefined } catch { return undefined }
  }
  return value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : undefined
}

function stringValue(value: unknown): string | undefined {
  return typeof value === 'string' && value.trim() ? value : undefined
}

function resultText(call: ToolCardCall): string {
  const data = call.result?.data
  if (typeof data === 'string') return data
  const object = objectValue(data)
  if (object) {
    const content = stringValue(object.content) || stringValue(object.output) || stringValue(object.text) || stringValue(object.message)
    if (content) return content
  }
  if (call.result?.error) return typeof call.result.error === 'string' ? call.result.error : JSON.stringify(call.result.error)
  return data === undefined ? '' : JSON.stringify(data, null, 2)
}

function compact(value: string, max = 600): string {
  return value.length > max ? value.slice(0, max) + '\n…' : value
}

const toolMeta: Record<string, { label: string; icon: IconName }> = {
  read_file: { label: '读取文件', icon: 'file' },
  write_file: { label: '写入文件', icon: 'file' },
  edit_file: { label: '编辑文件', icon: 'file' },
  list_files: { label: '浏览文件', icon: 'folder' },
  list_dir: { label: '浏览目录', icon: 'folder' },
  grep: { label: '搜索内容', icon: 'search' },
  run_command: { label: '执行命令', icon: 'terminal' },
  web_fetch: { label: '读取网页', icon: 'globe' },
  browser_navigate: { label: '浏览器导航', icon: 'globe' },
  ask_user: { label: '询问用户', icon: 'question' },
}

export function ToolCallCard({ call, onInspect }: { call: ToolCardCall; onInspect?: () => void }) {
  const links = useWorkspaceLinks()
  const args = useMemo(() => objectValue(call.arguments), [call.arguments])
  const path = stringValue(args?.path) || stringValue(args?.file_path) || stringValue(args?.target_file)
  const command = stringValue(args?.command)
  const pattern = stringValue(args?.pattern) || stringValue(args?.query)
  const url = stringValue(args?.url)
  const output = useMemo(() => compact(maskUserText(resultText(call))), [call])
  const meta = toolMeta[call.name] || { label: call.name || '工具调用', icon: 'tool' as IconName }
  const title = path || command || pattern || url || stringValue(args?.summary) || meta.label
  const state = call.status === 'SUCCEEDED' || call.status === 'COMPLETED' ? 'ok' : call.status === 'FAILED' || call.status === 'ERROR' ? 'fail' : 'run'
  const data = objectValue(call.result?.data)
  const exitCode = typeof data?.exit_code === 'number' ? data.exit_code : undefined
  let detail: ReactNode = null
  if (path) detail = <code className="tool-card-path">{path}</code>
  else if (command) detail = <code className="tool-card-command">{command}</code>
  else if (pattern) detail = <code className="tool-card-pattern">{pattern}</code>
  else if (url) detail = <a href={url} target="_blank" rel="noreferrer noopener">{url}</a>
  return <details className="tool-card" data-tool-kind={call.name} data-state={state}>
    <summary>
      <span className="tool-card-icon"><Icon name={meta.icon} size={14} /></span>
      <span className="tool-card-label">{meta.label}</span>
      <span className="tool-card-title">{title}</span>
      {exitCode !== undefined && <span className={exitCode === 0 ? 'tool-card-exit ok' : 'tool-card-exit fail'}>exit {exitCode}</span>}
      <span className="tool-card-status" aria-label={call.status}>{state === 'ok' ? '✓' : state === 'fail' ? '×' : '…'}</span>
    </summary>
    <div className="tool-card-body">
      {detail}
      {output && <pre className="tool-card-output">{output}</pre>}
      <div className="tool-card-actions">
        {path && links?.openFile && <button type="button" className="ghost-button" onClick={() => links.openFile(path)}>在右侧打开</button>}
        {url && links?.openUrl && <button type="button" className="ghost-button" onClick={() => links.openUrl?.(url)}>在浏览器打开</button>}
        {onInspect && <button type="button" className="ghost-button" onClick={onInspect}>查看调用详情</button>}
      </div>
    </div>
  </details>
}
