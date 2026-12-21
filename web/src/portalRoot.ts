import { createContext, useContext, useSyncExternalStore } from 'react';

// A modal <dialog> sits in the browser's top layer, above everything portalled
// to <body>. While one is open, overlays opened from inside it (menus,
// confirmations, tooltips) must render inside it to be visible and clickable.
let root: HTMLElement | null = null;
export const PortalScope = createContext<HTMLElement | null>(null);
const listeners = new Set<() => void>();

export function setPortalRoot(next: HTMLElement | null) {
  if (root === next) return;
  root = next;
  listeners.forEach(listener => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function usePortalRoot(): HTMLElement | undefined {
  const scoped = useContext(PortalScope);
  const global = useSyncExternalStore(subscribe, () => root, () => null);
  return scoped ?? global ?? undefined;
}
