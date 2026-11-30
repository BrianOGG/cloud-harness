import type { JSDOM } from 'jsdom';

export function installRadixTestGlobals(dom: JSDOM) {
  const win = dom.window as unknown as Record<string, unknown>;
  const keys = [
    'window', 'document', 'localStorage', 'Node', 'Element', 'HTMLElement', 'DocumentFragment',
    'Event', 'CustomEvent', 'KeyboardEvent', 'MouseEvent', 'FocusEvent', 'MutationObserver', 'FormData', 'getComputedStyle',
  ];
  for (const key of keys) {
    if (win[key]) Object.defineProperty(globalThis, key, { configurable: true, writable: true, value: win[key] });
  }
  if (!('ResizeObserver' in globalThis)) {
    class ResizeObserverShim { observe() {} unobserve() {} disconnect() {} }
    Object.defineProperty(globalThis, 'ResizeObserver', { configurable: true, value: ResizeObserverShim });
  }
  const proto = dom.window.HTMLElement.prototype as unknown as Record<string, unknown>;
  proto.scrollIntoView ??= function () {};
  proto.setPointerCapture ??= function () {};
  proto.releasePointerCapture ??= function () {};
  proto.hasPointerCapture ??= function () { return false; };
}
