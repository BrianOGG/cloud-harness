import type { JSDOM } from 'jsdom';

export function installRadixTestGlobals(dom: JSDOM) {
  const win = dom.window as unknown as Record<string, unknown>;
  // Component tests model a foreground tab unless a test explicitly overrides it.
  Object.defineProperty(dom.window.document, 'visibilityState', { configurable: true, value: 'visible' });
  const keys = [
    'window', 'document', 'localStorage', 'Node', 'NodeFilter', 'Element', 'HTMLElement', 'SVGElement', 'DocumentFragment',
    'Event', 'CustomEvent', 'KeyboardEvent', 'MouseEvent', 'FocusEvent', 'MutationObserver', 'FormData', 'getComputedStyle',
  ];
  for (const key of keys) {
    if (win[key]) Object.defineProperty(globalThis, key, { configurable: true, writable: true, value: win[key] });
  }
  if (!('PointerEvent' in globalThis)) {
    const PointerEventShim = dom.window.MouseEvent;
    Object.defineProperty(globalThis, 'PointerEvent', { configurable: true, writable: true, value: PointerEventShim });
    if (!('PointerEvent' in dom.window)) {
      Object.defineProperty(dom.window, 'PointerEvent', { configurable: true, writable: true, value: PointerEventShim });
    }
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
