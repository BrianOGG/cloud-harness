import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent as ReactClipboardEvent, type CompositionEvent as ReactCompositionEvent, type FormEvent, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent, type RefObject } from 'react';
import { ExternalLink, Globe } from 'lucide-react';
import { ApiError, api, fetchWithToken, type BrowserControlState, type BrowserStatus } from './api';
import {
  isIMEProcessKey,
  isPasteShortcut,
  isPrintableTextKey,
  mapObjectContainPoint,
  modifierBits,
  mouseButtonName,
  normalizeWheelDelta,
  type BrowserInputEvent,
  type ViewportPoint,
} from './browserInput';
import { EventStreamDecoder } from './sse';
import { Icon } from './Icon';

function parseAddress(value: string): URL | undefined {
  let address = value.trim();
  if (/[\s\\]/u.test(address)) return;
  if (/^(?:localhost|127\.0\.0\.1|\[::1\])(?::\d+)?(?:[/?#]|$)/i.test(address)) address = 'http://' + address;
  if (!/^https?:\/\/[^/]/i.test(address)) return;
  try {
    const url = new URL(address);
    if (url.hostname && !url.username && !url.password) return url;
  } catch { /* Report invalid input in the form. */ }
}

export function BrowserEntry({ sessionId }: { sessionId?: string }) {
  const [open, setOpen] = useState(false);
  const opener = useRef<HTMLButtonElement>(null);
  return <>
    <button ref={opener} type="button" className="icon-button" aria-label="内置浏览器" title="内置浏览器" onClick={() => {
      const native = window.webkit?.messageHandlers?.workspaceBrowser;
      if (native) native.postMessage('open');
      else setOpen(true);
    }}><Globe size={14} strokeWidth={1.75} aria-hidden="true" /></button>
    {open && <BrowserPreview sessionId={sessionId} opener={opener} close={() => setOpen(false)} />}
  </>;
}

interface FrameMessage {
  data: string;
  media_type?: string;
  viewport_width?: number;
  viewport_height?: number;
  image_width?: number;
  image_height?: number;
}

interface LiveFrame {
  src: string;
  viewportWidth: number;
  viewportHeight: number;
  imageWidth: number;
  imageHeight: number;
}

interface FrameBox {
  width: number;
  height: number;
  devicePixelRatio: number;
}

function readFrameBox(element: HTMLDivElement | null): FrameBox {
  return {
    width: element?.clientWidth || 0,
    height: element?.clientHeight || 0,
    devicePixelRatio: window.devicePixelRatio || 1,
  };
}

function crispFrameSize(frame: LiveFrame, box: FrameBox) {
  const ratio = Number.isFinite(box.devicePixelRatio) && box.devicePixelRatio > 0 ? box.devicePixelRatio : 1;
  let scale = Math.min(1, 1 / ratio);
  if (box.width > 0) scale = Math.min(scale, box.width / frame.imageWidth);
  if (box.height > 0) scale = Math.min(scale, box.height / frame.imageHeight);
  return { width: frame.imageWidth * scale, height: frame.imageHeight * scale };
}

function realPageURL(status?: BrowserStatus): string {
  if (!status?.url || status.url === 'about:blank') return '';
  return status.url;
}

function hasLivePage(status?: BrowserStatus): boolean {
  return Boolean(status?.active && status.ready && realPageURL(status));
}

function browserStatusMessage(status?: BrowserStatus): string {
  if (!status) return '正在连接浏览器。';
  if (status.error) return status.error;
  if (!status.available) return '主机未安装 Chromium 或 Chrome。';
  if (status.starting) return '正在启动浏览器。';
  if (!status.active) return '浏览器尚未打开页面。输入网址开始，或等待 Agent 打开页面。';
  if (!status.ready) return '正在连接浏览器。';
  if (!realPageURL(status)) return '浏览器尚未打开页面。输入网址开始，或等待 Agent 打开页面。';
  return '';
}

async function streamFrames(id: string, signal: AbortSignal, show: (frame: LiveFrame) => void, problem: (message: string) => void) {
  try {
    const response = await fetchWithToken(`/v1/sessions/${encodeURIComponent(id)}/browser/frames`, { signal });
    if (!response.ok || !response.body) {
      problem(response.status === 404 ? '会话不存在。' : '无法连接浏览器画面。');
      return;
    }
    const reader = response.body.getReader();
    const decoder = new EventStreamDecoder();
    while (!signal.aborted) {
      const { done, value } = await reader.read();
      if (done) break;
      for (const event of decoder.push(value)) {
        if (event.type !== 'browser.frame') continue;
        try {
          const frame = JSON.parse(event.data) as FrameMessage;
          const imageWidth = frame.image_width || 0;
          const imageHeight = frame.image_height || 0;
          if (!Number.isFinite(imageWidth) || !Number.isFinite(imageHeight) || imageWidth <= 0 || imageHeight <= 0) continue;
          show({
            src: `data:${frame.media_type || 'image/jpeg'};base64,${frame.data}`,
            viewportWidth: frame.viewport_width || 0,
            viewportHeight: frame.viewport_height || 0,
            imageWidth,
            imageHeight,
          });
          problem('');
        } catch { /* Ignore malformed live frames. */ }
      }
    }
  } catch (reason) {
    if (!signal.aborted) problem(reason instanceof Error ? reason.message : '浏览器画面连接中断。');
  }
}

function BrowserPreview({ sessionId, opener, close }: { sessionId?: string; opener: RefObject<HTMLButtonElement | null>; close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const frameBox = useRef<HTMLDivElement>(null);
  const frameImage = useRef<HTMLImageElement>(null);
  const inputCapture = useRef<HTMLTextAreaElement>(null);
  const [address, setAddress] = useState('');
  const [history, setHistory] = useState<string[]>([]);
  const [index, setIndex] = useState(-1);
  const [frame, setFrame] = useState<LiveFrame>();
  const [status, setStatus] = useState<BrowserStatus>();
  const [box, setBox] = useState<FrameBox>(() => readFrameBox(null));
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [controlBusy, setControlBusy] = useState(false);
  const [holdingControl, setHoldingControl] = useState(false);
  const controlToken = useRef('');
  const inputQueue = useRef<BrowserInputEvent[]>([]);
  const inputChain = useRef<Promise<void>>(Promise.resolve());
  const moveTimer = useRef<number | undefined>(undefined);
  const pendingMove = useRef<BrowserInputEvent | undefined>(undefined);
  const lastMoveAt = useRef(0);
  const draggingPointer = useRef<number | undefined>(undefined);
  const canDriveRef = useRef(false);
  const wheelHandler = useRef<((event: WheelEvent) => void) | undefined>(undefined);
  const current = history[index];
  const livePage = hasLivePage(status);
  const controlOwner = status?.control?.owner === 'user' ? 'user' : 'agent';
  const userControls = controlOwner === 'user';
  const canDrive = userControls && holdingControl;
  const controlReady = Boolean(sessionId && livePage && status?.ready);
  const shownURL = current || realPageURL(status);

  useEffect(() => {
    canDriveRef.current = canDrive;
  }, [canDrive]);

  useLayoutEffect(() => {
    const element = dialog.current!;
    const returnTarget = opener.current;
    element.showModal();
    field.current?.focus();
    return () => { element.close(); returnTarget?.focus(); };
  }, [opener]);

  useLayoutEffect(() => {
    const measure = () => setBox(readFrameBox(frameBox.current));
    measure();
    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== 'undefined' && frameBox.current) {
      observer = new ResizeObserver(measure);
      observer.observe(frameBox.current);
    }
    window.addEventListener('resize', measure);
    return () => {
      observer?.disconnect();
      window.removeEventListener('resize', measure);
    };
  }, []);

  useEffect(() => {
    if (!sessionId) {
      setStatus(undefined);
      setNotice('选择一个会话后，才能使用会话浏览器。');
      return;
    }
    const id = sessionId;
    let cancelled = false;
    async function poll() {
      try {
        const next = await api.browserStatus(id);
        if (cancelled) return;
        setStatus(next);
        setNotice('');
        const url = realPageURL(next);
        if (url) {
          setAddress(previous => document.activeElement === field.current && previous ? previous : url);
        }
      } catch (reason) {
        if (!cancelled) setNotice(reason instanceof Error ? reason.message : '无法读取浏览器状态。');
      }
    }
    void poll();
    const timer = window.setInterval(() => void poll(), 1500);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [sessionId]);

  useEffect(() => {
    if (!sessionId || !livePage) {
      setFrame(undefined);
      return;
    }
    const id = sessionId;
    const controller = new AbortController();
    let stopped = false;
    async function pump() {
      while (!stopped && !controller.signal.aborted) {
        await streamFrames(id, controller.signal, setFrame, setNotice);
        if (stopped || controller.signal.aborted) break;
        await new Promise(resolve => window.setTimeout(resolve, 800));
      }
    }
    void pump();
    return () => {
      stopped = true;
      controller.abort();
      setFrame(undefined);
    };
  }, [sessionId, livePage]);

    const mergeControlState = useCallback((next: BrowserControlState) => {
    setStatus(previous => previous ? {
      ...previous,
      control: { owner: next.owner, expires_at: next.expires_at },
    } : previous);
  }, []);

  function clearPendingInput() {
    inputQueue.current = [];
    pendingMove.current = undefined;
    if (moveTimer.current !== undefined) {
      window.clearTimeout(moveTimer.current);
      moveTimer.current = undefined;
    }
    draggingPointer.current = undefined;
  }

  useEffect(() => {
    return () => {
      const token = controlToken.current;
      if (sessionId && token) void api.browserControlRelease(sessionId, token).catch(() => undefined);
      controlToken.current = '';
      clearPendingInput();
    };
  }, [sessionId]);

  useEffect(() => {
    if (!sessionId || !holdingControl) return;
    const id = sessionId;
    let stopped = false;
    async function beat() {
      const token = controlToken.current;
      if (!token) return;
      try {
        const next = await api.browserControlHeartbeat(id, token);
        if (!stopped) mergeControlState(next);
      } catch (reason) {
        if (stopped) return;
        controlToken.current = '';
        setHoldingControl(false);
        clearPendingInput();
        setError(reason instanceof Error ? reason.message : '浏览器控制权已失效。');
      }
    }
    const timer = window.setInterval(() => void beat(), 5000);
    return () => {
      stopped = true;
      window.clearInterval(timer);
    };
  }, [sessionId, holdingControl, mergeControlState]);

  function queueInput(event: BrowserInputEvent) {
    if (!sessionId || !controlToken.current) return;
    inputQueue.current.push(event);
    const id = sessionId;
    inputChain.current = inputChain.current.then(async () => {
      const batch = inputQueue.current.splice(0, 32);
      const token = controlToken.current;
      if (!token || batch.length === 0) return;
      try {
        await api.browserInput(id, token, batch);
      } catch (reason) {
        if (reason instanceof ApiError && (reason.status === 403 || reason.status === 409)) {
          controlToken.current = '';
          setHoldingControl(false);
          clearPendingInput();
        }
        setError(reason instanceof Error ? reason.message : '浏览器输入发送失败。');
      }
    });
  }

  function emitPendingMove() {
    if (moveTimer.current !== undefined) {
      window.clearTimeout(moveTimer.current);
      moveTimer.current = undefined;
    }
    const event = pendingMove.current;
    pendingMove.current = undefined;
    if (!event) return;
    lastMoveAt.current = performance.now();
    queueInput(event);
  }

  function queueMouseMove(event: BrowserInputEvent) {
    pendingMove.current = event;
    const wait = 25 - (performance.now() - lastMoveAt.current);
    if (wait <= 0) {
      emitPendingMove();
    } else if (moveTimer.current === undefined) {
      moveTimer.current = window.setTimeout(emitPendingMove, wait);
    }
  }

  function viewportPoint(clientX: number, clientY: number, clamp = false): ViewportPoint | undefined {
    const element = frameImage.current;
    if (!element || !frame) return;
    const rect = element.getBoundingClientRect();
    return mapObjectContainPoint(clientX, clientY, rect, {
      imageWidth: frame.imageWidth,
      imageHeight: frame.imageHeight,
      viewportWidth: frame.viewportWidth,
      viewportHeight: frame.viewportHeight,
    }, { clamp });
  }

  function mouseEvent(type: 'mouse_down' | 'mouse_up', event: ReactPointerEvent<HTMLDivElement>) {
    const dragging = draggingPointer.current === event.pointerId;
    const point = viewportPoint(event.clientX, event.clientY, dragging);
    if (!point) return false;
    emitPendingMove();
    queueInput({
      type,
      x: point.x,
      y: point.y,
      button: mouseButtonName(event.button),
      buttons: event.buttons,
      click_count: Math.min(3, Math.max(1, event.detail || 1)),
      modifiers: modifierBits(event),
    });
    return true;
  }

  function pointerDown(event: ReactPointerEvent<HTMLDivElement>) {
    if (!canDriveRef.current) return;
    event.preventDefault();
    inputCapture.current?.focus();
    const point = viewportPoint(event.clientX, event.clientY);
    if (!point) return;
    if (!mouseEvent('mouse_down', event)) return;
    draggingPointer.current = event.pointerId;
    try {
      event.currentTarget.setPointerCapture(event.pointerId);
    } catch { /* Pointer capture is best-effort in test DOMs. */ }
  }

  function pointerMove(event: ReactPointerEvent<HTMLDivElement>) {
    if (!canDriveRef.current) return;
    const dragging = draggingPointer.current === event.pointerId;
    const point = viewportPoint(event.clientX, event.clientY, dragging);
    if (!point) return;
    queueMouseMove({
      type: 'mouse_move',
      x: point.x,
      y: point.y,
      button: 'none',
      buttons: event.buttons,
      modifiers: modifierBits(event),
    });
  }

  function pointerUp(event: ReactPointerEvent<HTMLDivElement>) {
    if (!canDriveRef.current) return;
    event.preventDefault();
    if (draggingPointer.current !== event.pointerId) return;
    mouseEvent('mouse_up', event);
    draggingPointer.current = undefined;
  }

  function pointerCancel(event: ReactPointerEvent<HTMLDivElement>) {
    if (draggingPointer.current === event.pointerId) {
      mouseEvent('mouse_up', event);
      draggingPointer.current = undefined;
    }
  }

  function keyPayload(event: ReactKeyboardEvent<HTMLTextAreaElement>, type: 'key_down' | 'key_up'): BrowserInputEvent | undefined {
    if (event.nativeEvent.isComposing || isIMEProcessKey(event.nativeEvent)) return;
    if (!event.key || event.key.length > 64 || event.code.length > 64) return;
    return {
      type,
      key: event.key,
      code: event.code,
      windows_virtual_key_code: event.keyCode || undefined,
      modifiers: modifierBits(event),
    };
  }

  function keyDown(event: ReactKeyboardEvent<HTMLTextAreaElement>) {
    if (!canDriveRef.current) return;
    if (isPasteShortcut(event.nativeEvent)) return;
    const payload = keyPayload(event, 'key_down');
    if (!payload) return;
    if (!isPrintableTextKey(event.nativeEvent)) event.preventDefault();
    queueInput(payload);
  }

  function keyUp(event: ReactKeyboardEvent<HTMLTextAreaElement>) {
    if (!canDriveRef.current) return;
    if (isPasteShortcut(event.nativeEvent)) return;
    const payload = keyPayload(event, 'key_up');
    if (!payload) return;
    event.preventDefault();
    queueInput(payload);
  }

  function textInput(event: FormEvent<HTMLTextAreaElement>) {
    if (!canDriveRef.current) return;
    const element = event.currentTarget;
    const input = event.nativeEvent as InputEvent;
    if (input.isComposing) return;
    const text = input.data ?? element.value;
    if (text) queueInput({ type: 'text', text });
    element.value = '';
  }

  function compositionEnd(event: ReactCompositionEvent<HTMLTextAreaElement>) {
    if (!canDriveRef.current) return;
    if (event.data) queueInput({ type: 'text', text: event.data });
    event.currentTarget.value = '';
  }

  function paste(event: ReactClipboardEvent<HTMLTextAreaElement>) {
    if (!canDriveRef.current) return;
    event.preventDefault();
    const text = event.clipboardData.getData('text/plain');
    if (text) queueInput({ type: 'text', text });
    event.currentTarget.value = '';
  }

  useEffect(() => {
    wheelHandler.current = event => {
      if (!canDriveRef.current || !frame) return;
      event.preventDefault();
      const point = viewportPoint(event.clientX, event.clientY);
      if (!point) return;
      emitPendingMove();
      const delta = normalizeWheelDelta(event.deltaX, event.deltaY, event.deltaMode, frame.viewportWidth, frame.viewportHeight);
      queueInput({
        type: 'wheel',
        x: point.x,
        y: point.y,
        delta_x: delta.x,
        delta_y: delta.y,
        modifiers: modifierBits(event),
      });
    };
  });

  useEffect(() => {
    const element = frameBox.current;
    if (!element) return;
    const listener = (event: WheelEvent) => wheelHandler.current?.(event);
    element.addEventListener('wheel', listener, { passive: false });
    return () => element.removeEventListener('wheel', listener);
  }, []);

  async function navigate(next: number, url: string) {
    if (!sessionId) return;
    setIndex(next);
    setAddress(url);
    setError('');
    setNotice('正在打开网页。');
    try {
      const page = await api.browserNavigate(sessionId, url, controlToken.current || undefined);
      setAddress(page.url || url);
      setStatus(previous => previous ? {
        ...previous,
        active: true,
        ready: true,
        url: page.url || url,
        title: page.title,
      } : previous);
      setNotice('');
    } catch (reason) {
      setNotice('');
      setError(reason instanceof Error ? reason.message : '网页打开失败。');
    }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    const url = parseAddress(address);
    if (!url) {
      setError('请输入 HTTP 或 HTTPS 网址，地址中不能包含用户名或密码。');
      field.current?.focus();
      return;
    }
    if (url.href === current) void navigate(index, current);
    else {
      setHistory([...history.slice(0, index + 1), url.href]);
      void navigate(index + 1, url.href);
    }
  }

  async function takeControl() {
    if (!sessionId || controlBusy || !controlReady) return;
    setControlBusy(true);
    setError('');
    try {
      const next = await api.browserControlAcquire(sessionId);
      if (!next.control_token) throw new Error('浏览器控制权响应不完整。');
      controlToken.current = next.control_token;
      setHoldingControl(true);
      mergeControlState(next);
      window.setTimeout(() => inputCapture.current?.focus(), 0);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '无法接管浏览器控制。');
    } finally {
      setControlBusy(false);
    }
  }

  async function handBack() {
    if (!sessionId || controlBusy) return;
    setControlBusy(true);
    setError('');
    clearPendingInput();
    try {
      const next = await api.browserControlRelease(sessionId, controlToken.current);
      mergeControlState(next);
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '交还控制失败，控制权将在超时后自动释放。');
    } finally {
      controlToken.current = '';
      setHoldingControl(false);
      setControlBusy(false);
      field.current?.focus();
    }
  }

  const emptyMessage = notice || browserStatusMessage(status) || '等待浏览器画面。';
  const waitingForFrame = livePage && !frame;

  return <dialog ref={dialog} className="browser-preview" aria-labelledby="browser-preview-title"
    onCancel={event => { event.preventDefault(); close(); }}>
    <div className="browser-preview-body">
      <div className="browser-preview-heading">
        <h2 id="browser-preview-title">会话浏览器</h2>
        <button type="button" className="icon-button" aria-label="关闭预览" title="关闭预览" onClick={close}><Icon name="close" /></button>
      </div>
      <form className="browser-preview-toolbar" onSubmit={submit}>
        <button type="button" className="icon-button" disabled={!sessionId || index <= 0} aria-label="上一个预览地址" title="上一个预览地址"
          onClick={() => void navigate(index - 1, history[index - 1])}><Icon name="left" /></button>
        <button type="button" className="icon-button" disabled={!sessionId || index + 1 >= history.length} aria-label="下一个预览地址" title="下一个预览地址"
          onClick={() => void navigate(index + 1, history[index + 1])}><Icon name="right" /></button>
        <button type="button" className="icon-button" disabled={!sessionId || !current} aria-label="重新加载预览" title="重新加载预览"
          onClick={() => void navigate(index, current)}><Icon name="refresh" /></button>
        <input ref={field} aria-label="网址" placeholder="输入网址，例如 https://example.com" inputMode="url" autoComplete="off"
          autoCapitalize="none" spellCheck={false} value={address} onChange={event => { setAddress(event.target.value); setError(''); }} />
        <button className="button" type="submit" disabled={!sessionId}>前往</button>
      </form>
      {error && <p className="browser-preview-error" role="alert">{error}</p>}
      {shownURL && <div className="browser-preview-source">
        <span title={shownURL}>页面来源 <bdi>{new URL(shownURL).origin}</bdi></span>
        <a href={shownURL} target="_blank" rel="noopener noreferrer">外部打开 <ExternalLink size={14} strokeWidth={1.75} aria-hidden="true" /></a>
      </div>}
      {controlReady && <div className="browser-control" data-owner={controlOwner} role="status">
        <span className="browser-control-owner">{userControls ? '你正在控制' : 'Agent 正在控制'}</span>
        <span className="browser-control-help">{userControls ? '鼠标、键盘和滚动会直接作用于页面' : '预览为只读，接管后才能点击或输入'}</span>
        {userControls ?
          <button type="button" className="button small" disabled={controlBusy} onClick={() => void handBack()}>交还给 Agent</button> :
          <button type="button" className="button primary small" disabled={controlBusy} onClick={() => void takeControl()}>接管控制</button>}
      </div>}
      <div ref={frameBox} className="browser-frame" data-testid="browser-frame" data-controlling={canDrive ? 'true' : undefined}
        onPointerDown={pointerDown} onPointerMove={pointerMove} onPointerUp={pointerUp} onPointerCancel={pointerCancel}
        onContextMenu={event => { if (canDriveRef.current) event.preventDefault(); }}>
        {frame && livePage ? <>
          <img ref={frameImage} alt="会话浏览器画面" src={frame.src} style={crispFrameSize(frame, box)} draggable={false}
            data-viewport-width={frame.viewportWidth} data-viewport-height={frame.viewportHeight}
            data-image-width={frame.imageWidth} data-image-height={frame.imageHeight} />
          <textarea ref={inputCapture} className="browser-input-capture" aria-label="远程浏览器输入" tabIndex={canDrive ? 0 : -1}
            autoCapitalize="off" autoCorrect="off" spellCheck={false} defaultValue=""
            onKeyDown={keyDown} onKeyUp={keyUp} onInput={textInput} onCompositionEnd={compositionEnd} onPaste={paste} />
        </> : waitingForFrame ?
          <p className="browser-preview-empty">{emptyMessage || '正在连接浏览器画面。'}</p> :
          <div className="browser-preview-empty-state">
            <Globe size={22} strokeWidth={1.5} aria-hidden="true" />
            <p>{emptyMessage}</p>
          </div>}
      </div>
      {notice && frame && <p className="browser-preview-note" role="status">{notice}</p>}
    </div>
  </dialog>;
}
