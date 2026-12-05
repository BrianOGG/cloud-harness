import { createContext, useContext } from 'react'

export type ToastTone = 'default' | 'success' | 'warning' | 'error' | 'info'

export interface ToastAction {
  label: string
  onPress: () => void | Promise<void>
}

export interface ToastOptions {
  tone?: ToastTone
  action?: ToastAction
  /** Auto-dismiss delay in milliseconds. Defaults to 2400; 0 holds until dismissed. */
  durationMs?: number
  /** Stable identity. Showing the same anchor updates the current toast in place. */
  anchor?: string
}

export interface ToastAPI {
  /** Returns the toast id, or the stable anchor when one was supplied. */
  show: (message: string, options?: ToastOptions) => string
  /** Dismisses the current toast, or only the toast matching id. */
  dismiss: (id?: string) => void
}

export const ToastContext = createContext<ToastAPI>({
  show: () => '',
  dismiss: () => undefined,
})

export function useToast() {
  return useContext(ToastContext)
}
