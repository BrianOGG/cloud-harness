import type { IconName } from './Icon'

export interface ContextMenuTarget {
  /** Value of the closest [data-context-menu-target] marker. */
  readonly id: string
  /** The captured marker element, not the original event target. */
  readonly element: Element
  /** data-context-* attributes with camelCase keys (for example data-context-file-id -> fileId). */
  readonly data: Readonly<Record<string, unknown>>
}

export interface ContextMenuSeparator {
  readonly type: 'separator'
  readonly id?: string
}

export interface ContextMenuItem {
  readonly type?: 'item'
  readonly id: string
  readonly label: string
  readonly icon?: IconName
  readonly shortcut?: string
  readonly disabled?: boolean
  readonly disabledReason?: string
  readonly danger?: boolean
  readonly onSelect: (target: ContextMenuTarget) => void | Promise<void>
  /** Submenus may be static or loaded on demand. */
  readonly children?: ContextMenuChildren
}

export type ContextMenuEntry = ContextMenuItem | ContextMenuSeparator
export type ContextMenuChildren = readonly ContextMenuEntry[] | ContextMenuProvider
export type ContextMenuProvider = (
  target: ContextMenuTarget,
  signal: AbortSignal,
) => readonly ContextMenuEntry[] | Promise<readonly ContextMenuEntry[]>

export interface ContextMenuOpenOptions {
  readonly target: ContextMenuTarget
  readonly x: number
  readonly y: number
  readonly label?: string
  readonly trigger?: 'pointer' | 'keyboard'
  readonly returnFocus?: Element | null
}

export interface ContextMenuRequest extends ContextMenuOpenOptions {
  readonly id: number
  readonly providers: readonly ContextMenuProvider[]
  readonly signal: AbortSignal
  readonly status: 'loading' | 'ready' | 'error'
  readonly entries: readonly ContextMenuEntry[]
  readonly error: string | null
  readonly warning: string | null
}

export interface ContextMenuSnapshot {
  readonly request: ContextMenuRequest | null
}

export function contextMenuError(error: unknown): string {
  if (error instanceof Error && error.message.trim()) return error.message
  if (typeof error === 'string' && error.trim()) return error
  return '未知错误'
}

/**
 * Capture the nearest registered menu marker and a stable snapshot of its context data.
 * Unmarked elements intentionally return null so native browser menus keep working.
 */
export function captureContextMenuTarget(node: EventTarget | null): ContextMenuTarget | null {
  if (typeof Element === 'undefined' || !node) return null
  const element = node instanceof Element ? node : node instanceof Node ? node.parentElement : null
  const marker = element?.closest<HTMLElement>('[data-context-menu-target]')
  const id = marker?.getAttribute('data-context-menu-target')?.trim()
  if (!marker || !id) return null

  const data: Record<string, unknown> = {}
  for (const attribute of marker.attributes) {
    if (!attribute.name.startsWith('data-context-') || attribute.name === 'data-context-menu-target') continue
    const key = attribute.name
      .slice('data-context-'.length)
      .replace(/-([a-z])/g, (_match, letter: string) => letter.toUpperCase())
    data[key] = attribute.value
  }
  return { id, element: marker, data }
}

/** Framework-independent registry. Async work is owned here so closing cancels it even without a mounted view. */
export class ContextMenuRegistry {
  private providers = new Map<string, ContextMenuProvider[]>()
  private listeners = new Set<() => void>()
  private snapshot: ContextMenuSnapshot = { request: null }
  private controller: AbortController | null = null
  private nextRequestId = 0

  register = (targetId: string, provider: ContextMenuProvider): (() => void) => {
    const normalized = targetId.trim()
    if (!normalized) throw new Error('Context menu target id is required')
    const providers = this.providers.get(normalized) ?? []
    if (providers.includes(provider)) return () => undefined
    providers.push(provider)
    this.providers.set(normalized, providers)
    let active = true
    return () => {
      if (!active) return
      active = false
      const current = this.providers.get(normalized)
      if (!current) return
      const next = current.filter(candidate => candidate !== provider)
      if (next.length) this.providers.set(normalized, next)
      else this.providers.delete(normalized)
    }
  }

  has = (targetId: string): boolean => Boolean(this.providers.get(targetId)?.length)

  getProviders = (targetId: string): readonly ContextMenuProvider[] => [...(this.providers.get(targetId) ?? [])]

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener)
    return () => this.listeners.delete(listener)
  }

  getSnapshot = (): ContextMenuSnapshot => this.snapshot

  open = (options: ContextMenuOpenOptions): boolean => {
    const providers = this.providers.get(options.target.id)
    if (!providers?.length) return false

    this.controller?.abort()
    const controller = new AbortController()
    this.controller = controller
    const request: ContextMenuRequest = {
      ...options,
      id: ++this.nextRequestId,
      providers: [...providers],
      signal: controller.signal,
      status: 'loading',
      entries: [],
      error: null,
      warning: null,
    }
    this.snapshot = { request }
    this.emit()
    void this.load(request)
    return true
  }

  close = (): void => {
    this.controller?.abort()
    this.controller = null
    if (!this.snapshot.request) return
    this.snapshot = { request: null }
    this.emit()
  }

  retry = (): boolean => {
    const request = this.snapshot.request
    if (!request) return false
    return this.open({
      target: request.target,
      x: request.x,
      y: request.y,
      label: request.label,
      trigger: request.trigger,
      returnFocus: request.returnFocus,
    })
  }

  private async load(request: ContextMenuRequest): Promise<void> {
    const results = await Promise.allSettled(
      request.providers.map(async provider => provider(request.target, request.signal)),
    )
    if (request.signal.aborted || this.snapshot.request?.id !== request.id) return

    const entries: ContextMenuEntry[] = []
    const errors: unknown[] = []
    for (const result of results) {
      if (result.status === 'fulfilled') entries.push(...result.value)
      else errors.push(result.reason)
    }

    if (!entries.length && errors.length) {
      const message = contextMenuError(errors[0])
      this.snapshot = { request: { ...request, status: 'error', error: message } }
      this.emit()
      return
    }

    const warning = errors.length ? `部分菜单操作加载失败：${contextMenuError(errors[0])}` : null
    this.snapshot = { request: { ...request, status: 'ready', entries, warning } }
    this.emit()
  }

  private emit(): void {
    for (const listener of this.listeners) listener()
  }
}

export const contextMenuRegistry = new ContextMenuRegistry()

export function registerContextMenuProvider(targetId: string, provider: ContextMenuProvider): () => void {
  return contextMenuRegistry.register(targetId, provider)
}

