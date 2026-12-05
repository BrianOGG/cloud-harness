import { useCallback, useEffect, useMemo, useRef, useState, type FocusEvent as ReactFocusEvent, type ReactNode } from 'react'
import { CircleAlert, CircleCheck, Info, TriangleAlert, X, type LucideIcon } from 'lucide-react'
import { ToastContext, type ToastAction, type ToastOptions, type ToastTone } from './toastContext'

const DEFAULT_DURATION_MS = 2400

const toneClasses: Record<ToastTone, string> = {
  default: 'bg-primary text-primary-foreground',
  success: 'bg-success-soft text-success',
  warning: 'bg-warning-soft text-warning',
  error: 'bg-destructive text-destructive-foreground',
  info: 'bg-info-soft text-info',
}

const toneIcons: Partial<Record<ToastTone, LucideIcon>> = {
  success: CircleCheck,
  warning: TriangleAlert,
  error: CircleAlert,
  info: Info,
}

interface ToastRecord {
  id: string
  message: string
  tone: ToastTone
  action?: ToastAction
  durationMs: number
  anchor?: string
}

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toast, setToast] = useState<ToastRecord | null>(null)
  const [visible, setVisible] = useState(false)
  const [pendingAction, setPendingAction] = useState<ToastRecord | null>(null)
  const toastRef = useRef<ToastRecord | null>(null)
  const toastElementRef = useRef<HTMLDivElement | null>(null)
  const visibleRef = useRef(false)
  const pendingRef = useRef(false)
  const hoveredRef = useRef(false)
  const focusedRef = useRef(false)
  const timerRef = useRef<number | undefined>(undefined)
  const remainingRef = useRef(0)
  const startedAtRef = useRef(0)
  const sequenceRef = useRef(0)

  const updateVisible = useCallback((next: boolean) => {
    visibleRef.current = next
    setVisible(next)
  }, [])

  const clearTimer = useCallback(() => {
    if (timerRef.current !== undefined) window.clearTimeout(timerRef.current)
    timerRef.current = undefined
  }, [])

  const armTimer = useCallback((delayMs: number) => {
    clearTimer()
    remainingRef.current = Math.max(0, delayMs)
    if (remainingRef.current === 0 || !visibleRef.current || hoveredRef.current || focusedRef.current || pendingRef.current) return

    startedAtRef.current = Date.now()
    timerRef.current = window.setTimeout(() => {
      timerRef.current = undefined
      remainingRef.current = 0
      updateVisible(false)
    }, remainingRef.current)
  }, [clearTimer, updateVisible])

  const pauseTimer = useCallback(() => {
    if (timerRef.current === undefined) return
    window.clearTimeout(timerRef.current)
    timerRef.current = undefined
    remainingRef.current = Math.max(0, remainingRef.current - (Date.now() - startedAtRef.current))
  }, [])

  const syncPause = useCallback(() => {
    if (hoveredRef.current || focusedRef.current) {
      pauseTimer()
      return
    }
    if (visibleRef.current && toastRef.current && !pendingRef.current) armTimer(remainingRef.current)
  }, [armTimer, pauseTimer])

  const dismiss = useCallback((id?: string) => {
    const current = toastRef.current
    if (!current || (id !== undefined && id !== current.id)) return
    clearTimer()
    remainingRef.current = 0
    updateVisible(false)
  }, [clearTimer, updateVisible])

  const show = useCallback((message: string, options: ToastOptions = {}) => {
    clearTimer()
    const anchor = options.anchor?.trim() || undefined
    const id = anchor ?? `toast-${++sequenceRef.current}`
    const requestedDuration = options.durationMs ?? DEFAULT_DURATION_MS
    const durationMs = Number.isFinite(requestedDuration) ? Math.max(0, requestedDuration) : DEFAULT_DURATION_MS
    const next: ToastRecord = {
      id,
      message,
      tone: options.tone ?? 'default',
      action: options.action,
      durationMs,
      anchor,
    }

    toastRef.current = next
    pendingRef.current = false
    setPendingAction(null)
    setToast(next)
    updateVisible(true)
    armTimer(durationMs)
    return id
  }, [armTimer, clearTimer, updateVisible])

  const runAction = useCallback(async () => {
    const current = toastRef.current
    const action = current?.action
    if (!current || !action || pendingRef.current) return

    pendingRef.current = true
    setPendingAction(current)
    pauseTimer()
    try {
      await action.onPress()
      if (toastRef.current === current) dismiss(current.id)
    } catch {
      // The action owns error reporting. Keep this toast available for a retry.
    } finally {
      if (toastRef.current === current) {
        pendingRef.current = false
        setPendingAction(previous => previous === current ? null : previous)
        if (visibleRef.current && !hoveredRef.current && !focusedRef.current) armTimer(remainingRef.current)
      }
    }
  }, [armTimer, dismiss, pauseTimer])

  useEffect(() => () => clearTimer(), [clearTimer])

  useEffect(() => {
    if (toastElementRef.current?.contains(document.activeElement)) return
    focusedRef.current = false
    syncPause()
  }, [syncPause, toast, visible])

  const value = useMemo(() => ({ show, dismiss }), [dismiss, show])
  const tone = toast?.tone ?? 'default'
  const ToneIcon = toneIcons[tone]
  const hasControls = Boolean(toast?.action || toast?.durationMs === 0)
  const actionPending = Boolean(toast && pendingAction === toast)

  const handleBlur = (event: ReactFocusEvent<HTMLDivElement>) => {
    if (event.currentTarget.contains(event.relatedTarget as Node | null)) return
    focusedRef.current = false
    syncPause()
  }

  return (
    <ToastContext.Provider value={value}>
      {children}
      <div className="pointer-events-none fixed bottom-6 left-1/2 z-[90] w-max max-w-[calc(100vw-2rem)] -translate-x-1/2">
        <div
          ref={toastElementRef}
          role={tone === 'error' ? 'alert' : 'status'}
          aria-live={tone === 'error' ? 'assertive' : 'polite'}
          aria-atomic="true"
          aria-hidden={!visible}
          data-slot="toast"
          data-open={visible || undefined}
          data-tone={tone}
          data-toast-id={toast?.id}
          data-anchor={toast?.anchor}
          onMouseEnter={() => { hoveredRef.current = true; syncPause() }}
          onMouseLeave={() => { hoveredRef.current = false; syncPause() }}
          onFocus={() => { focusedRef.current = true; syncPause() }}
          onBlur={handleBlur}
          className={`flex items-center gap-2 shadow-popover transition-all duration-200 ${toneClasses[tone]} ${
            hasControls
              ? 'w-[calc(100vw-2rem)] max-w-md rounded-2xl px-3 py-2.5'
              : 'w-max max-w-[calc(100vw-2rem)] rounded-full px-4 py-2 text-center text-[12.5px] font-medium'
          } ${
            visible ? 'pointer-events-auto translate-y-0 opacity-100' : 'pointer-events-none translate-y-3 opacity-0'
          }`}
        >
          {ToneIcon && <ToneIcon className="h-4 w-4 shrink-0" aria-hidden="true" />}
          <span className={`min-w-0 flex-1 break-words ${hasControls ? 'text-left text-[13px] font-medium leading-snug' : ''}`}>
            {toast?.message ?? ''}
          </span>
          {toast?.action && (
            <button
              type="button"
              onClick={() => void runAction()}
              disabled={!visible || actionPending}
              aria-busy={actionPending || undefined}
              tabIndex={visible ? 0 : -1}
              className="inline-flex min-h-11 shrink-0 items-center rounded-full bg-black/5 px-2.5 text-[12px] font-semibold text-current transition-colors hover:bg-black/10 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-current disabled:cursor-wait disabled:opacity-60 dark:bg-white/10 dark:hover:bg-white/20 sm:min-h-7"
            >
              {toast.action.label}
            </button>
          )}
          {hasControls && (
            <button
              type="button"
              aria-label="关闭提示"
              title="关闭提示"
              onClick={() => dismiss(toast?.id)}
              disabled={!visible || actionPending}
              tabIndex={visible ? 0 : -1}
              className="inline-flex h-11 w-11 shrink-0 items-center justify-center rounded-full bg-black/5 text-current transition-colors hover:bg-black/10 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-current disabled:cursor-wait disabled:opacity-60 dark:bg-white/10 dark:hover:bg-white/20 sm:h-7 sm:w-7"
            >
              <X className="h-3.5 w-3.5" aria-hidden="true" />
            </button>
          )}
        </div>
      </div>
    </ToastContext.Provider>
  )
}
