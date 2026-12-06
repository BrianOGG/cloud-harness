/* oxlint-disable react/only-export-components */
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
} from 'react'
import { createPortal } from 'react-dom'
import { usePortalRoot } from './portalRoot'
import { Icon } from './Icon'
import { useToast } from './components/ui/toastContext'
import { cn } from './lib/cn'
import {
  captureContextMenuTarget,
  contextMenuError,
  contextMenuRegistry,
  type ContextMenuEntry,
  type ContextMenuItem,
  type ContextMenuOpenOptions,
  type ContextMenuProvider,
  type ContextMenuRegistry,
  type ContextMenuRequest,
  type ContextMenuTarget,
} from './contextMenu'

const RegistryContext = createContext<ContextMenuRegistry>(contextMenuRegistry)
const menuSurfaceClass = 'workspace-popover context-menu-surface'

function isContextMenuItem(entry: ContextMenuEntry): entry is ContextMenuItem {
  return entry.type !== 'separator'
}

export function useContextMenuRegistry(): ContextMenuRegistry {
  return useContext(RegistryContext)
}

/** Imperative escape hatch for keyboard buttons and non-DOM launch points. */
export function useContextMenu() {
  const registry = useContextMenuRegistry()
  return useMemo(() => ({
    open: (target: ContextMenuTarget, x: number, y: number, options?: Omit<ContextMenuOpenOptions, 'target' | 'x' | 'y'>) =>
      registry.open({ target, x, y, ...options }),
    close: registry.close,
    capture: captureContextMenuTarget,
  }), [registry])
}

export function ContextMenuRegistryProvider({
  children,
  registry = contextMenuRegistry,
}: {
  children: ReactNode
  registry?: ContextMenuRegistry
}) {
  useEffect(() => {
    const onContextMenu = (event: MouseEvent) => {
      if (event.defaultPrevented) return
      const target = captureContextMenuTarget(event.target)
      if (!target || !registry.has(target.id)) return
      event.preventDefault()
      event.stopPropagation()
      registry.open({
        target,
        x: event.clientX,
        y: event.clientY,
        trigger: 'pointer',
        returnFocus: document.activeElement instanceof Element ? document.activeElement : null,
      })
    }

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing || event.altKey || event.metaKey || event.ctrlKey) return
      const contextKey = event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10')
      if (!contextKey) return
      const target = captureContextMenuTarget(event.target)
      if (!target || !registry.has(target.id)) return
      event.preventDefault()
      event.stopPropagation()
      const rect = target.element.getBoundingClientRect()
      const active = document.activeElement
      registry.open({
        target,
        x: rect.left + Math.min(rect.width / 2, 160),
        y: rect.bottom,
        trigger: 'keyboard',
        returnFocus: active instanceof Element && active !== document.body ? active : target.element,
      })
    }

    document.addEventListener('contextmenu', onContextMenu, true)
    document.addEventListener('keydown', onKeyDown, true)
    return () => {
      document.removeEventListener('contextmenu', onContextMenu, true)
      document.removeEventListener('keydown', onKeyDown, true)
      registry.close()
    }
  }, [registry])

  return (
    <RegistryContext.Provider value={registry}>
      {children}
      <ContextMenuSurface registry={registry} />
    </RegistryContext.Provider>
  )
}

function ContextMenuSurface({ registry }: { registry: ContextMenuRegistry }) {
  const portalRoot = usePortalRoot()
  const snapshot = useSyncExternalStore(registry.subscribe, registry.getSnapshot, registry.getSnapshot)
  const request = snapshot.request
  const { show } = useToast()
  const notifiedRequest = useRef<number | null>(null)

  useEffect(() => {
    if (!request || notifiedRequest.current === request.id) return
    if (!request.error && !request.warning) return
    notifiedRequest.current = request.id
    const message = request.error
      ? '无法加载“' + requestLabel(request) + '”菜单：' + request.error
      : request.warning!
    show(message, { tone: 'error' })
  }, [request, show])

  if (!request || typeof document === 'undefined') return null
  return createPortal(<ContextMenuRoot key={request.id} request={request} registry={registry} />, portalRoot ?? document.body)
}

function requestLabel(request: ContextMenuRequest): string {
  if (request.label?.trim()) return request.label
  const captured = request.target.data.menuLabel
  if (typeof captured === 'string' && captured.trim()) return captured
  return request.target.id + ' 操作'
}

function ContextMenuRoot({ request, registry }: { request: ContextMenuRequest; registry: ContextMenuRegistry }) {
  const menuRef = useRef<HTMLDivElement>(null)
  const [position, setPosition] = useState<CSSProperties>({ left: request.x, top: request.y, visibility: 'hidden' })
  const close = useCallback(() => registry.close(), [registry])

  const place = useCallback(() => {
    const viewportWidth = window.innerWidth || 1024
    const viewportHeight = window.innerHeight || 768
    const rect = menuRef.current?.getBoundingClientRect()
    const width = rect?.width || Math.min(272, viewportWidth - 16)
    const height = rect?.height || Math.min(360, Math.max(120, 44 + request.entries.length * 38))
    const margin = 8
    const preferLeft = request.x + width > viewportWidth - margin && request.x - width > margin
    const preferAbove = request.y + height > viewportHeight - margin && request.y - height > margin
    const left = preferLeft ? request.x - width : request.x
    const top = preferAbove ? request.y - height : request.y
    setPosition({
      left: Math.max(margin, Math.min(left, viewportWidth - width - margin)),
      top: Math.max(margin, Math.min(top, viewportHeight - height - margin)),
      visibility: 'visible',
    })
  }, [request.x, request.y, request.entries.length])

  useLayoutEffect(() => {
    place()
  }, [place, request.status])

  useLayoutEffect(() => {
    if (request.status === 'ready') return
    const first = menuRef.current?.querySelector<HTMLElement>('[role="menuitem"]')
    if (first) first.focus()
    else menuRef.current?.focus()
  }, [request.status])

  useEffect(() => {
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target
      if (target instanceof Element && target.closest('[data-context-menu-layer]')) return
      close()
    }
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      event.preventDefault()
      close()
    }
    const onScroll = (event: Event) => {
      if (event.target instanceof Element && event.target.closest('[data-context-menu-layer]')) return
      close()
    }
    const onResize = () => place()
    document.addEventListener('pointerdown', onPointerDown, true)
    document.addEventListener('keydown', onKeyDown)
    document.addEventListener('scroll', onScroll, true)
    window.addEventListener('resize', onResize)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true)
      document.removeEventListener('keydown', onKeyDown)
      document.removeEventListener('scroll', onScroll, true)
      window.removeEventListener('resize', onResize)
    }
  }, [close, place])

  useEffect(() => () => {
    const target = request.returnFocus
    if (target instanceof HTMLElement && target.isConnected) target.focus()
  }, [request.returnFocus])

  return (
    <div
      ref={menuRef}
      role={request.status === 'ready' ? 'presentation' : 'menu'}
      aria-label={request.status === 'ready' ? undefined : requestLabel(request)}
      aria-busy={request.status === 'loading'}
      tabIndex={-1}
      data-context-menu-layer
      data-context-menu-root
      className={cn(menuSurfaceClass, 'outline-none')}
      style={{
        ...position,
        width: 'min(272px, calc(100vw - 16px))',
        maxHeight: 'calc(100dvh - 16px)',
      }}
    >
      {request.status === 'loading' && (
        <div role="status" className="flex items-center gap-2 px-3 py-3 text-sm text-[var(--ink-2)]">
          <Icon name="loading" size={15} />
          正在加载菜单…
        </div>
      )}
      {request.status === 'error' && (
        <div role="alert" className="flex flex-col items-start gap-2 px-3 py-3 text-sm text-[var(--ink-2)]">
          <span className="break-words">菜单加载失败：{request.error}</span>
          <button
            type="button"
            role="menuitem"
            tabIndex={-1}
            className="workspace-menu-item"
            onClick={() => registry.retry()}
          >
            <Icon name="retry" size={15} />
            重试
          </button>
        </div>
      )}
      {request.status === 'ready' && (
        <MenuList
          entries={request.entries}
          target={request.target}
          label={requestLabel(request)}
          depth={0}
          autoFocus
          onCloseAll={close}
          onCloseSelf={close}
        />
      )}
    </div>
  )
}

interface MenuListProps {
  entries: readonly ContextMenuEntry[]
  target: ContextMenuTarget
  label: string
  depth: number
  autoFocus: boolean
  focusTicket?: number
  onCloseAll: () => void
  onCloseSelf: () => void
}

function MenuList({
  entries,
  target,
  label,
  depth,
  autoFocus,
  focusTicket = 0,
  onCloseAll,
  onCloseSelf,
}: MenuListProps) {
  const [openSubmenu, setOpenSubmenu] = useState<{ id: string; focus: boolean; ticket: number; anchor: HTMLElement | null } | null>(null)
  const itemRefs = useRef(new Map<string, HTMLButtonElement>())
  const closeTimer = useRef<number | undefined>(undefined)
  const ticket = useRef(0)

  const cancelClose = useCallback(() => {
    if (closeTimer.current !== undefined) window.clearTimeout(closeTimer.current)
    closeTimer.current = undefined
  }, [])

  useEffect(() => cancelClose, [cancelClose])

  useLayoutEffect(() => {
    if (!autoFocus) return
    const first = itemRefs.current.values().next().value as HTMLButtonElement | undefined
    first?.focus()
  }, [autoFocus, focusTicket, entries])

  const openItem = useCallback((item: ContextMenuItem, focus: boolean) => {
    if (item.disabled) return
    cancelClose()
    if (!item.children) {
      setOpenSubmenu(null)
      return
    }
    setOpenSubmenu({ id: item.id, focus, ticket: ++ticket.current, anchor: itemRefs.current.get(item.id) ?? null })
  }, [cancelClose])

  const closeSubmenu = useCallback((restoreFocus: boolean) => {
    cancelClose()
    setOpenSubmenu(current => {
      if (restoreFocus && current) itemRefs.current.get(current.id)?.focus()
      return null
    })
  }, [cancelClose])

  const scheduleSubmenuClose = useCallback(() => {
    cancelClose()
    closeTimer.current = window.setTimeout(() => setOpenSubmenu(null), 180)
  }, [cancelClose])

  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    const items = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="menuitem"][data-context-item-id]')]
    const activeElement = document.activeElement
    const active = activeElement instanceof HTMLElement && activeElement.hasAttribute('data-context-item-id')
      ? activeElement as HTMLButtonElement
      : null
    const activeIndex = active ? items.indexOf(active) : -1

    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      if (openSubmenu) closeSubmenu(true)
      else onCloseSelf()
      return
    }
    if (event.key === 'ArrowLeft' && depth > 0) {
      event.preventDefault()
      event.stopPropagation()
      onCloseSelf()
      return
    }
    if (event.key === 'ArrowRight' && active) {
      const item = entries.find((entry): entry is ContextMenuItem => isContextMenuItem(entry) && entry.id === active.dataset.contextItemId)
      if (item?.children && !item.disabled) {
        event.preventDefault()
        event.stopPropagation()
        openItem(item, true)
      }
      return
    }
    if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key) && items.length) {
      event.preventDefault()
      event.stopPropagation()
      const next = event.key === 'Home' ? 0
        : event.key === 'End' ? items.length - 1
          : event.key === 'ArrowDown' ? (activeIndex + 1) % items.length
            : activeIndex < 0 ? items.length - 1 : (activeIndex - 1 + items.length) % items.length
      items[next].focus()
      return
    }
    if ((event.key === 'Enter' || event.key === ' ') && active) {
      const item = entries.find((entry): entry is ContextMenuItem => isContextMenuItem(entry) && entry.id === active.dataset.contextItemId)
      if (!item) return
      event.preventDefault()
      event.stopPropagation()
      if (item.children && !item.disabled) openItem(item, true)
      else active.click()
    }
  }

  const openId = openSubmenu?.id
  const submenuItem = openId
    ? entries.find((entry): entry is ContextMenuItem => isContextMenuItem(entry) && entry.id === openId)
    : undefined

  return (
    <>
      <div
        role="menu"
        aria-label={label}
        tabIndex={-1}
        data-context-menu-layer
        className="outline-none"
        onKeyDown={onKeyDown}
        onPointerLeave={scheduleSubmenuClose}
        onPointerEnter={cancelClose}
      >
        {entries.map((entry, index) => {
          if (!isContextMenuItem(entry)) {
            return <div key={entry.id ?? 'separator-' + index} role="separator" className="workspace-menu-separator" />
          }
          const open = openSubmenu?.id === entry.id
          return (
            <MenuItem
              key={entry.id}
              item={entry}
              target={target}
              open={open}
              onOpen={openItem}
              onCloseAll={onCloseAll}
              registerRef={node => {
                if (node) itemRefs.current.set(entry.id, node)
                else itemRefs.current.delete(entry.id)
              }}
            />
          )
        })}
        {!entries.length && (
          <div role="status" className="px-3 py-3 text-sm text-[var(--ink-3)]">没有可用操作</div>
        )}
      </div>
      {openSubmenu && submenuItem && submenuItem.children && (
        <Submenu
          item={submenuItem}
          target={target}
          anchor={openSubmenu.anchor}
          depth={depth + 1}
          autoFocus={Boolean(openSubmenu?.focus)}
          focusTicket={openSubmenu?.ticket}
          onCloseAll={onCloseAll}
          onCloseSelf={() => closeSubmenu(true)}
          onPointerEnter={cancelClose}
        />
      )}
    </>
  )
}

function MenuItem({
  item,
  target,
  open,
  onOpen,
  onCloseAll,
  registerRef,
}: {
  item: ContextMenuItem
  target: ContextMenuTarget
  open: boolean
  onOpen: (item: ContextMenuItem, focus: boolean) => void
  onCloseAll: () => void
  registerRef: (node: HTMLButtonElement | null) => void
}) {
  const reasonId = useId()
  const { show } = useToast()
  const disabled = Boolean(item.disabled)
  const hasChildren = Boolean(item.children)

  const choose = () => {
    if (disabled) return
    if (hasChildren) {
      onOpen(item, true)
      return
    }
    onCloseAll()
    void (async () => {
      try {
        await item.onSelect(target)
      } catch (error) {
        show(item.label + '失败：' + contextMenuError(error), { tone: 'error' })
      }
    })()
  }

  return (
    <button
      ref={registerRef}
      type="button"
      role="menuitem"
      tabIndex={-1}
      data-context-item-id={item.id}
      data-disabled={disabled || undefined}
      aria-disabled={disabled || undefined}
      aria-describedby={disabled && item.disabledReason ? reasonId : undefined}
      aria-haspopup={hasChildren ? 'menu' : undefined}
      aria-expanded={hasChildren ? open : undefined}
      className={cn(
        'workspace-menu-item context-menu-item',
        disabled && 'cursor-not-allowed text-[var(--ink-3)] aria-disabled:bg-transparent',
        item.danger && !disabled && 'text-[var(--red)]',
      )}
      onClick={choose}
      onPointerEnter={() => onOpen(item, false)}
    >
      {item.icon && <Icon name={item.icon} size={15} />}
      <span className="flex min-w-0 flex-1 flex-col items-start gap-0.5">
        <span className="max-w-full truncate">{item.label}</span>
        {disabled && item.disabledReason && (
          <span id={reasonId} className="max-w-full break-words text-2xs font-normal leading-snug text-[var(--ink-3)]">
            {item.disabledReason}
          </span>
        )}
      </span>
      {item.shortcut && (
        <kbd className="shrink-0 rounded-sm bg-[var(--surface)] px-1.5 py-0.5 font-mono text-2xs font-normal text-[var(--ink-3)]">
          {item.shortcut}
        </kbd>
      )}
      {hasChildren && <Icon name="right" size={14} />}
    </button>
  )
}

function Submenu({
  item,
  target,
  anchor,
  depth,
  autoFocus,
  focusTicket,
  onCloseAll,
  onCloseSelf,
  onPointerEnter,
}: {
  item: ContextMenuItem
  target: ContextMenuTarget
  anchor: HTMLElement | null
  depth: number
  autoFocus: boolean
  focusTicket?: number
  onCloseAll: () => void
  onCloseSelf: () => void
  onPointerEnter: () => void
}) {
  const portalRoot = usePortalRoot()
  const source = item.children!
  const menuRef = useRef<HTMLDivElement>(null)
  const { show } = useToast()
  const notified = useRef('')
  const [attempt, setAttempt] = useState(0)
  const [loaded, setLoaded] = useState<{
    source: ContextMenuProvider
    attempt: number
    status: 'ready' | 'error'
    entries: readonly ContextMenuEntry[]
    error: string | null
  } | null>(null)
  const state: { status: 'loading' | 'ready' | 'error'; entries: readonly ContextMenuEntry[]; error: string | null } =
    typeof source === 'function'
      ? loaded?.source === source && loaded.attempt === attempt
        ? loaded
        : { status: 'loading', entries: [], error: null }
      : { status: 'ready', entries: source, error: null }
  const [position, setPosition] = useState<CSSProperties>({ visibility: 'hidden' })

  useEffect(() => {
    if (typeof source !== 'function') return
    const controller = new AbortController()
    void (async () => {
      try {
        const entries = await source(target, controller.signal)
        if (!controller.signal.aborted) setLoaded({ source, attempt, status: 'ready', entries, error: null })
      } catch (error) {
        if (!controller.signal.aborted) setLoaded({ source, attempt, status: 'error', entries: [], error: contextMenuError(error) })
      }
    })()
    return () => controller.abort()
  }, [source, target, attempt])

  useEffect(() => {
    if (state.status !== 'error') return
    const key = item.id + ':' + attempt
    if (notified.current === key) return
    notified.current = key
    show(item.label + '加载失败：' + state.error, { tone: 'error' })
  }, [state.status, state.error, item.id, item.label, attempt, show])

  const place = useCallback(() => {
    const anchorRect = anchor?.getBoundingClientRect()
    const rect = menuRef.current?.getBoundingClientRect()
    const viewportWidth = window.innerWidth || 1024
    const viewportHeight = window.innerHeight || 768
    const width = rect?.width || 240
    const height = rect?.height || Math.min(320, Math.max(100, 40 + state.entries.length * 38))
    const margin = 8
    const left = anchorRect ? anchorRect.right + 4 : margin
    const top = anchorRect?.top ?? margin
    const placedLeft = left + width > viewportWidth - margin && left - width - 8 > margin ? left - width - 8 : left
    setPosition({
      left: Math.max(margin, Math.min(placedLeft, viewportWidth - width - margin)),
      top: Math.max(margin, Math.min(top, viewportHeight - height - margin)),
      visibility: 'visible',
    })
  }, [anchor, state.entries.length])

  useLayoutEffect(() => {
    place()
  }, [place, state.status])

  useLayoutEffect(() => {
    if (state.status === 'ready') return
    const first = menuRef.current?.querySelector<HTMLElement>('[role="menuitem"]')
    if (first) first.focus()
    else menuRef.current?.focus()
  }, [state.status])

  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'Escape' && event.key !== 'ArrowLeft') return
    event.preventDefault()
    event.stopPropagation()
    onCloseSelf()
  }

  if (typeof document === 'undefined') return null
  return createPortal(
    <div
      ref={menuRef}
      role={state.status === 'ready' ? 'presentation' : 'menu'}
      aria-label={state.status === 'ready' ? undefined : item.label}
      aria-busy={state.status === 'loading'}
      tabIndex={-1}
      data-context-menu-layer
      className={cn(menuSurfaceClass, 'outline-none')}
      style={{ ...position, width: 'min(240px, calc(100vw - 16px))', maxHeight: 'calc(100dvh - 16px)' }}
      onKeyDown={onKeyDown}
      onPointerEnter={onPointerEnter}
    >
      {state.status === 'loading' && (
        <div role="status" className="flex items-center gap-2 px-3 py-3 text-sm text-[var(--ink-2)]">
          <Icon name="loading" size={15} />
          正在加载子菜单…
        </div>
      )}
      {state.status === 'error' && (
        <div role="alert" className="flex flex-col items-start gap-2 px-3 py-3 text-sm text-[var(--ink-2)]">
          <span className="break-words">子菜单加载失败：{state.error}</span>
          <button type="button" role="menuitem" tabIndex={-1} className="workspace-menu-item" onClick={() => setAttempt(value => value + 1)}>
            <Icon name="retry" size={15} />
            重试
          </button>
        </div>
      )}
      {state.status === 'ready' && (
        <MenuList
          entries={state.entries}
          target={target}
          label={item.label}
          depth={depth}
          autoFocus={autoFocus}
          focusTicket={focusTicket}
          onCloseAll={onCloseAll}
          onCloseSelf={onCloseSelf}
        />
      )}
    </div>,
    portalRoot ?? document.body,
  )
}

