export type BrowserInputEventType = 'mouse_move' | 'mouse_down' | 'mouse_up' | 'wheel' | 'key_down' | 'key_up' | 'text';

export interface BrowserInputEvent {
  type: BrowserInputEventType;
  x?: number;
  y?: number;
  button?: 'none' | 'left' | 'right' | 'middle' | 'back' | 'forward';
  buttons?: number;
  click_count?: number;
  modifiers?: number;
  delta_x?: number;
  delta_y?: number;
  key?: string;
  code?: string;
  windows_virtual_key_code?: number;
  text?: string;
}

export interface CSSRect {
  left: number;
  top: number;
  width: number;
  height: number;
}

export interface FrameDimensions {
  imageWidth: number;
  imageHeight: number;
  viewportWidth: number;
  viewportHeight: number;
}

export interface ViewportPoint {
  x: number;
  y: number;
}

function positiveFinite(...values: number[]): boolean {
  return values.every(value => Number.isFinite(value) && value > 0);
}

// objectContainContentRect returns the painted bitmap rectangle inside an img
// element's CSS border box. The img element may already be exactly the painted
// size (the current preview sizes it explicitly), or it may be larger with
// object-fit: contain producing internal letterbox bars. The calculation uses
// encoded-image dimensions only for aspect ratio; output coordinates are scaled
// separately from viewport DIP metadata, never from JPEG naturalWidth.
export function objectContainContentRect(rect: CSSRect, imageWidth: number, imageHeight: number): CSSRect | undefined {
  if (!positiveFinite(rect.width, rect.height, imageWidth, imageHeight)) return;
  const scale = Math.min(rect.width / imageWidth, rect.height / imageHeight);
  const width = imageWidth * scale;
  const height = imageHeight * scale;
  return {
    left: rect.left + (rect.width - width) / 2,
    top: rect.top + (rect.height - height) / 2,
    width,
    height,
  };
}

// mapObjectContainPoint converts a client CSS-pixel point into viewport DIP.
// It returns undefined for hits in either internal object-fit bars or the outer
// frame letterbox, so those hits are focus events rather than remote clicks.
export function mapObjectContainPoint(clientX: number, clientY: number, elementRect: CSSRect, frame: FrameDimensions, options?: { clamp?: boolean }): ViewportPoint | undefined {
  if (!positiveFinite(frame.imageWidth, frame.imageHeight, frame.viewportWidth, frame.viewportHeight)) return;
  const content = objectContainContentRect(elementRect, frame.imageWidth, frame.imageHeight);
  if (!content) return;
  const epsilon = 1e-6;
  const inside = clientX >= content.left - epsilon && clientY >= content.top - epsilon &&
    clientX <= content.left + content.width + epsilon && clientY <= content.top + content.height + epsilon;
  if (!inside && !options?.clamp) return;
  const pointX = Math.min(content.left + content.width, Math.max(content.left, clientX));
  const pointY = Math.min(content.top + content.height, Math.max(content.top, clientY));
  const x = (pointX - content.left) / content.width * frame.viewportWidth;
  const y = (pointY - content.top) / content.height * frame.viewportHeight;
  return {
    x: Math.min(frame.viewportWidth, Math.max(0, x)),
    y: Math.min(frame.viewportHeight, Math.max(0, y)),
  };
}

interface ModifierKeys {
  altKey: boolean;
  ctrlKey: boolean;
  metaKey: boolean;
  shiftKey: boolean;
}

// CDP modifier bits are Alt=1, Control=2, Meta=4, Shift=8.
export function modifierBits(event: ModifierKeys): number {
  return (event.altKey ? 1 : 0) | (event.ctrlKey ? 2 : 0) | (event.metaKey ? 4 : 0) | (event.shiftKey ? 8 : 0);
}

export function mouseButtonName(button: number): BrowserInputEvent['button'] {
  switch (button) {
    case 0: return 'left';
    case 1: return 'middle';
    case 2: return 'right';
    case 3: return 'back';
    case 4: return 'forward';
    default: return 'none';
  }
}

export function normalizeWheelDelta(deltaX: number, deltaY: number, deltaMode: number, viewportWidth: number, viewportHeight: number) {
  if (deltaMode === 1) return { x: deltaX * 16, y: deltaY * 16 };
  if (deltaMode === 2) return { x: deltaX * viewportWidth, y: deltaY * viewportHeight };
  return { x: deltaX, y: deltaY };
}

interface KeyLikeEvent extends ModifierKeys {
  key: string;
  getModifierState?: (key: string) => boolean;
}

export function isPasteShortcut(event: KeyLikeEvent): boolean {
  return (event.ctrlKey || event.metaKey) && !event.altKey && event.key.toLowerCase() === 'v';
}

export function isIMEProcessKey(event: KeyLikeEvent): boolean {
  return event.key === 'Process' || event.key === 'Unidentified' || event.getModifierState?.('IME') === true;
}

export function isPrintableTextKey(event: KeyLikeEvent): boolean {
  if (event.key.length !== 1 || event.metaKey) return false;
  const altGraph = event.getModifierState?.('AltGraph') === true;
  if (event.ctrlKey && !altGraph) return false;
  if (event.altKey && !altGraph) return false;
  return true;
}

export interface LocalPortTarget {
  port: number;
  path: string;
}

export function parseBrowserAddress(value: string): URL | undefined {
  let address = value.trim();
  if (/[\s\\]/u.test(address)) return;
  if (/^(?:localhost|127\.0\.0\.1|\[::1\])(?::\d+)?(?:[/?#]|$)/i.test(address)) address = 'http://' + address;
  if (!/^https?:\/\/[^/]/i.test(address)) return;
  try {
    const url = new URL(address);
    if (url.hostname && !url.username && !url.password && url.port !== '0') return url;
  } catch { /* Report invalid input in the form. */ }
}

export function extractLocalPortTarget(rawUrl?: string): LocalPortTarget | undefined {
  if (!rawUrl) return undefined;
  try {
    const url = new URL(rawUrl);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return undefined;
    const host = url.hostname.toLowerCase();
    if (host !== 'localhost' && host !== '127.0.0.1' && host !== '::1' && host !== '[::1]') return undefined;
    const port = url.port ? Number(url.port) : (url.protocol === 'https:' ? 443 : 80);
    if (!Number.isInteger(port) || port < 1 || port > 65535) return undefined;
    const path = `${url.pathname || '/'}${url.search}${url.hash}`;
    return { port, path };
  } catch {
    return undefined;
  }
}

export function parsePortTarget(value: string): LocalPortTarget | undefined {
  const trimmed = value.trim();
  if (!trimmed || /[\s\\]/u.test(trimmed)) return undefined;
  const bare = trimmed.match(/^:?(\d{1,5})([/?#].*)?$/);
  if (bare) {
    const port = Number(bare[1]);
    if (!Number.isInteger(port) || port < 1 || port > 65535) return undefined;
    const tail = bare[2] || '/';
    return { port, path: tail.startsWith('/') ? tail : `/${tail}` };
  }
  const url = parseBrowserAddress(trimmed);
  if (!url) return undefined;
  return extractLocalPortTarget(url.href);
}
