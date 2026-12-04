import { createContext, useContext } from 'react';

export interface ToastAPI {
  show: (message: string) => void;
}

export const ToastContext = createContext<ToastAPI>({ show: () => undefined });

export function useToast() {
  return useContext(ToastContext);
}
