import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent as ReactClipboardEvent, type CompositionEvent as ReactCompositionEvent, type FormEvent, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent, type RefObject } from 'react';
import { ExternalLink, Globe, Monitor, PanelRight, Plug, RefreshCw, Unplug } from 'lucide-react';
import { ApiError, api, fetchWithToken, type BrowserControlState, type BrowserStatus, type PreviewStatus } from './api';
import {
  extractLocalPortTarget,
  isIMEProcessKey,
  isPasteShortcut,
  isPrintableTextKey,
  mapObjectContainPoint,
  modifierBits,
  mouseButtonName,
  normalizeWheelDelta,
  parseBrowserAddress,
  parsePortTarget,
  type BrowserInputEvent,
  type LocalPortTarget,
  type ViewportPoint,
} from './browserInput';
import { EventStreamDecoder } from './sse';
import { Icon } from './Icon';
import { startVisiblePolling } from './polling';
import { SegmentedControl } from './components/ui/segmented-control';
import { Skeleton } from './components/ui/skeleton';
import { useToast } from './components/ui/toastContext';
import { PortalScope } from './portalRoot';

const WorkspaceFilesPanel = lazy(() => import('./WorkspaceFilesPanel').then(module => ({ default: module.WorkspaceFilesPanel })));
const WorkspaceTerminalPanel = lazy(() => import('./WorkspaceTerminalPanel').then(module => ({ default: module.WorkspaceTerminalPanel })));

export type DockTab = 'files' | 'port' | 'agent' | 'terminal';

export interface DockIntent {
  id: number;
  tab: DockTab;
  filePath?: string;
  portTarget?: LocalPortTarget;
  browserUrl?: string;
}

export interface BrowserEntryProps {
  disabled?: boolean;
  sessionId?: string;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  active?: boolean;
  buttonRef?: RefObject<HTMLButtonElement | null>;
}

export interface BrowserPanelProps {
  sessionId?: string;
  draftWorkspace?: string;
  docked?: boolean;
  width?: number;
  resizing?: boolean;
  onResizeStart?: (event: ReactPointerEvent<HTMLDivElement>) => void;
  onResizeReset?: () => void;
  opener?: RefObject<HTMLButtonElement | null>;
  onClose: () => void;
  onActivityChange?: (active: boolean) => void;
  intent?: DockIntent;
  onTabChange?: (tab: DockTab) => void;
}

const MODAL_MODE_OPTIONS = [
  { value: 'port', label: '端口预览' },
  { value: 'agent', label: 'Agent 浏览器' },
] as const;

const dockIcons = { files: 'folder', terminal: 'terminal', agent: 'globe', port: 'plug' } as const;
const DOCK_ALL_OPTIONS = [
  { value: 'files', label: '文件' },
  { value: 'port', label: '端口' },
  { value: 'terminal', label: '终端' },
  { value: 'agent', label: '浏览器' },
] as const;

const DOCK_NO_PORT_OPTIONS = [
  { value: 'files', label: '文件' },
  { value: 'terminal', label: '终端' },
  { value: 'agent', label: '浏览器' },
] as const;

const DOCK_STATE_PREFIX = 'cloud-harness.web-dock:';
const DOCK_TABS: readonly DockTab[] = ['files', 'port', 'agent', 'terminal'];

function dockTabLabel(tab: DockTab): string {
  return DOCK_ALL_OPTIONS.find(option => option.value === tab)?.label || tab;
}

function readDockState(sessionId?: string): { tabs: DockTab[]; active: DockTab } | undefined {
  try {
    const value = JSON.parse(sessionStorage.getItem(DOCK_STATE_PREFIX + (sessionId || 'new')) || (sessionId ? sessionStorage.getItem(DOCK_STATE_PREFIX + 'new') : null) || '{}') as { tabs?: unknown; active?: unknown };
    const tabs = Array.isArray(value.tabs) ? value.tabs.filter((tab): tab is DockTab => typeof tab === 'string' && DOCK_TABS.includes(tab as DockTab)) : [];
    const active = typeof value.active === 'string' && DOCK_TABS.includes(value.active as DockTab) ? value.active as DockTab : tabs[0];
    return active ? { tabs: tabs.length ? tabs : [active], active } : undefined;
  } catch { return undefined }
}

const COMMON_DEV_PORTS = new Set([3000, 3001, 4173, 4321, 5000, 5173, 5174, 8000, 8080, 8081, 8888, 9000]);

function orderListeningPorts<T extends { port: number }>(ports: T[], activePort: number): T[] {
  return [...ports].sort((a, b) => {
    if (a.port === activePort && b.port !== activePort) return -1;
    if (b.port === activePort && a.port !== activePort) return 1;
    const aCommon = COMMON_DEV_PORTS.has(a.port);
    const bCommon = COMMON_DEV_PORTS.has(b.port);
    if (aCommon !== bCommon) return aCommon ? -1 : 1;
    return a.port - b.port;
  });
}

function formatPortInput(port: number, path?: string): string {
  const cleanPath = path && path !== '/' ? path : '';
  return `${port}${cleanPath}`;
}

export function BrowserEntry({ sessionId, open: controlledOpen, onOpenChange, active, buttonRef, disabled }: BrowserEntryProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(false);
  const localOpener = useRef<HTMLButtonElement>(null);
  const opener = buttonRef ?? localOpener;
  const controlled = onOpenChange !== undefined;
  const isOpen = controlled ? Boolean(controlledOpen) : uncontrolledOpen;
  return <>
    <button
      ref={opener}
      type="button"
      className="icon-button browser-entry-btn"
      disabled={disabled}
      aria-label="内置浏览器"
      aria-pressed={controlled ? isOpen : undefined}
      data-open={isOpen || undefined}
      title={disabled ? '请先选择工作区或打开对话' : controlled ? (isOpen ? '收起右侧边栏' : '展开右侧边栏') : '内置浏览器'}
      onClick={() => {
        const native = window.webkit?.messageHandlers?.workspaceBrowser;
        if (native) native.postMessage('open');
        else if (controlled) onOpenChange(!isOpen);
        else setUncontrolledOpen(true);
      }}
    >
      {controlled
        ? <PanelRight size={16} strokeWidth={1.75} aria-hidden="true" />
        : <Globe size={14} strokeWidth={1.75} aria-hidden="true" />}
      {active && <span className="browser-entry-dot" aria-hidden="true" />}
    </button>
    {!controlled && isOpen && <BrowserPanel key={sessionId} sessionId={sessionId} opener={opener} onClose={() => setUncontrolledOpen(false)} />}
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

interface BrowserHistorySnapshot {
  entries: string[];
  index: number;
}

const BROWSER_HISTORY_PREFIX = 'cloud-harness:browser-history:';
const COMPACT_FRAME_MAX_WIDTH = 480;
const MIN_FRAME_ZOOM = 0.25;
const MAX_FRAME_ZOOM = 4;
const FRAME_ZOOM_STEP = 0.25;

function readBrowserHistory(sessionId?: string): BrowserHistorySnapshot | undefined {
  if (!sessionId) return;
  try {
    const raw = window.sessionStorage.getItem(`${BROWSER_HISTORY_PREFIX}${sessionId}`);
    if (!raw) return;
    const value = JSON.parse(raw) as Partial<BrowserHistorySnapshot>;
    if (!Array.isArray(value.entries) || !Number.isInteger(value.index)) return;
    const validEntry = (entry: unknown): entry is string => (
      typeof entry === 'string' && parseBrowserAddress(entry)?.href === entry
    );
    const entries = value.entries.filter(validEntry);
    const storedIndex = value.index as number;
    const index = value.entries.slice(0, storedIndex + 1).filter(validEntry).length - 1;
    if (!entries.length || index < 0 || index >= entries.length) return;
    return { entries, index };
  } catch {
    return;
  }
}

function writeBrowserHistory(sessionId: string | undefined, history: string[], index: number) {
  if (!sessionId || index < 0 || !history[index]) return;
  try {
    window.sessionStorage.setItem(`${BROWSER_HISTORY_PREFIX}${sessionId}`, JSON.stringify({ entries: history, index }));
  } catch { /* History persistence is best-effort in restricted browser contexts. */ }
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

function frameViewSize(frame: LiveFrame, box: FrameBox, zoom?: number) {
  const fitted = crispFrameSize(frame, box);
  const compact = box.width > 0 && box.width <= COMPACT_FRAME_MAX_WIDTH;
  const fitScale = frame.imageWidth > 0 ? fitted.width / frame.imageWidth : 1;
  const scale = zoom ?? (compact ? 1 : fitScale);
  return { width: frame.imageWidth * scale, height: frame.imageHeight * scale, scale, fitScale };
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

// Keep the same subtree (including editors and terminal) across the dock breakpoint.
function BrowserDock({ children, phone, opener, onClose, width, resizing }: {
  children: React.ReactNode;
  phone?: boolean;
} & Pick<BrowserPanelProps, 'opener' | 'onClose' | 'width' | 'resizing'>) {
  const ref = useRef<HTMLDialogElement>(null);
  const [portal, setPortal] = useState<HTMLDialogElement | null>(null);
  useLayoutEffect(() => {
    const dialog = ref.current!;
    const trigger = opener?.current;
    const media = window.matchMedia('(max-width: 959px)');
    const update = () => {
      const focused = document.activeElement;
      if (dialog.open) dialog.close();
      if (phone || media.matches) {
        dialog.showModal();
        setPortal(dialog);
      } else {
        // A modeless dock should not steal focus from the composer.
        dialog.open = true;
        setPortal(null);
      }
      if (focused instanceof HTMLElement && dialog.contains(focused)) focused.focus();
    };
    update();
    media.addEventListener('change', update);
    return () => {
      media.removeEventListener('change', update);
      dialog.close();
      if (phone || media.matches) trigger?.focus();
    };
  }, [opener, phone]);

  return <dialog ref={ref} className="browser-dock"
    aria-label={phone ? '工作区文件' : undefined}
    aria-labelledby={phone ? undefined : 'browser-preview-title'}
    style={width ? { width: `${width}px` } : undefined}
    data-resizing={resizing || undefined}
    onCancel={event => { event.preventDefault(); onClose(); }}
    onClick={event => {
      if (!portal || event.target !== event.currentTarget) return;
      const bounds = event.currentTarget.getBoundingClientRect();
      if (event.clientX < bounds.left || event.clientX >= bounds.right || event.clientY < bounds.top || event.clientY >= bounds.bottom) onClose();
    }}>
    <PortalScope value={portal}>{children}</PortalScope>
  </dialog>;
}

export function PhoneFiles({ sessionId, draftWorkspace, intent, opener, onClose }: BrowserPanelProps) {
  return <BrowserDock phone opener={opener} onClose={onClose}>
    <div className="browser-preview-body">
      <div className="browser-preview-heading">
        <h2>工作区文件</h2>
        <button type="button" className="icon-button" aria-label="关闭文件" onClick={onClose}><Icon name="close" /></button>
      </div>
      <div className="browser-dock-pane">
        <Suspense fallback={<div role="status">正在加载工作区文件…</div>}>
          <WorkspaceFilesPanel key={draftWorkspace} sessionId={sessionId} draftWorkspace={draftWorkspace}
            requestedPath={intent?.filePath} requestNonce={intent?.id} />
        </Suspense>
      </div>
    </div>
  </BrowserDock>;
}

export function BrowserPanel({
  sessionId,
  draftWorkspace,
  docked = false,
  width,
  resizing = false,
  onResizeStart,
  onResizeReset,
  opener,
  onClose,
  onActivityChange,
  intent,
  onTabChange,
}: BrowserPanelProps) {
  const toast = useToast();
  const dialog = useRef<HTMLDialogElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const portField = useRef<HTMLInputElement>(null);
  const frameBox = useRef<HTMLDivElement>(null);
  const frameImage = useRef<HTMLImageElement>(null);
  const inputCapture = useRef<HTMLTextAreaElement>(null);

  const storedDock = readDockState(sessionId);
  const initialMode: DockTab = docked && intent ? intent.tab : storedDock?.active || 'agent';
  const [mode, setMode] = useState<DockTab>(initialMode);
  const [openTabs, setOpenTabs] = useState<DockTab[]>(storedDock?.tabs?.length ? storedDock.tabs : [initialMode]);
  const userPickedMode = useRef(Boolean(docked && intent));
  const activateMode = useCallback((next: DockTab, picked = true) => {
    if (picked) userPickedMode.current = true;
    setMode(next);
    setOpenTabs(previous => previous.includes(next) ? previous : [...previous, next]);
  }, []);
  useEffect(() => {
    if (!docked) return;
    try { sessionStorage.setItem(DOCK_STATE_PREFIX + (sessionId || 'new'), JSON.stringify({ tabs: openTabs, active: mode })); } catch { /* best effort */ }
  }, [docked, sessionId, openTabs, mode]);
  const closeTab = (tab: DockTab) => {
    if (openTabs.length <= 1) return;
    const index = openTabs.indexOf(tab);
    const next = openTabs.filter(item => item !== tab);
    setOpenTabs(next);
    if (mode === tab) activateMode(next[Math.min(index, next.length - 1)]);
  };
  const requestedFile = docked && intent?.tab === 'files' && intent.filePath ? intent : undefined;
  const [selectedIntentId, setSelectedIntentId] = useState(0);
  const handledIntentId = useRef(0);

  // Port-forwarding preview state
  const [previewStatus, setPreviewStatus] = useState<PreviewStatus>();
  const [previewChecked, setPreviewChecked] = useState(false);
  const [terminalRunning, setTerminalRunning] = useState(false);
  const [portInput, setPortInput] = useState('');
  const [portBusy, setPortBusy] = useState(false);
  const [portScanning, setPortScanning] = useState(false);
  const [portError, setPortError] = useState('');
  const [lastPortTarget, setLastPortTarget] = useState<LocalPortTarget>();
  const [iframeReload, setIframeReload] = useState(0);

  // Agent CDP browser state
  const [address, setAddress] = useState('');
  const editingAddress = useRef(false);
  const [savedHistory] = useState(() => readBrowserHistory(sessionId));
  const [{ entries: history, index }, setHistory] = useState<BrowserHistorySnapshot>({ entries: [], index: -1 });
  const [navigating, setNavigating] = useState(false);
  const navigation = useRef({ pending: false });
  const [frame, setFrame] = useState<LiveFrame>();
  const [frameZoom, setFrameZoom] = useState<{ compact: boolean; scale: number }>();
  const [compactPan, setCompactPan] = useState(true);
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

  const portPreviewEnabled = Boolean(previewStatus?.enabled);
  const activeMode: DockTab = mode === 'files'
    ? (docked ? 'files' : 'agent')
    : mode === 'terminal'
      ? (docked ? 'terminal' : 'agent')
      : (mode === 'port' ? (portPreviewEnabled ? 'port' : 'agent') : 'agent');
  const current = history[index];
  const liveURL = realPageURL(status);
  const livePage = hasLivePage(status);
  const compactFrame = box.width > 0 && box.width <= COMPACT_FRAME_MAX_WIDTH;
  const selectedFrameZoom = frameZoom?.compact === compactFrame ? frameZoom.scale : undefined;
  const frameSize = frame ? frameViewSize(frame, box, selectedFrameZoom) : undefined;
  const pannableFrame = Boolean(compactFrame && frameSize && frameSize.scale > frameSize.fitScale + 0.01);
  const panMode = pannableFrame && compactPan;
  const controlOwner = status?.control?.owner === 'user' ? 'user' : 'agent';
  const userControls = controlOwner === 'user';
  const controlledElsewhere = userControls && !holdingControl;
  const canDrive = activeMode === 'agent' && userControls && holdingControl && !panMode;
  const controlReady = Boolean(sessionId && livePage && status?.ready);
  const shownURL = liveURL || current;
  const reloadURL = shownURL;
  const shownLocalTarget = extractLocalPortTarget(shownURL);
  const livePageRef = useRef(livePage);

  useEffect(() => {
    canDriveRef.current = canDrive;
  }, [canDrive]);

  useEffect(() => {
    livePageRef.current = livePage;
  }, [livePage]);

  const recordPage = useCallback((url: string, target?: number) => {
    const href = parseBrowserAddress(url)?.href;
    if (!href) return;
    setHistory(previous => {
      if (!previous.entries.length && savedHistory?.entries.includes(href)) {
        return savedHistory.entries[savedHistory.index] === href
          ? savedHistory : { ...savedHistory, index: savedHistory.entries.lastIndexOf(href) };
      }
      const { entries, index } = previous;
      if (target !== undefined && entries[target]) {
        const next = entries.slice();
        next[target] = href;
        return { entries: next, index: target };
      }
      if (entries[index] === href) return previous;
      return { entries: [...entries.slice(0, index + 1), href], index: index + 1 };
    });
  }, [savedHistory]);

  useEffect(() => {
    writeBrowserHistory(sessionId, history, index);
  }, [history, index, sessionId]);

  useEffect(() => {
    onActivityChange?.(Boolean(livePage || terminalRunning || (previewStatus?.enabled && previewStatus.active_port > 0)));
  }, [livePage, onActivityChange, previewStatus?.active_port, previewStatus?.enabled, terminalRunning]);

  useEffect(() => {
    onTabChange?.(activeMode);
  }, [activeMode, onTabChange]);

  useLayoutEffect(() => {
    if (docked) return;
    const element = dialog.current;
    if (!element) return;
    const returnTarget = opener?.current;
    element.showModal();
    field.current?.focus();
    return () => { element.close(); returnTarget?.focus(); };
  }, [docked, opener]);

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
  }, [activeMode]);

  const refreshPreviewPorts = useCallback(async (manual = false) => {
    if (!manual && document.visibilityState !== 'visible') return;
    if (manual) setPortScanning(true);
    try {
      const next = await api.previewPorts(sessionId, undefined, { fresh: manual });
      setPreviewStatus(next);
      if (next.enabled) {
        if (next.active_port > 0) {
          const formatted = formatPortInput(next.active_port, next.active_path);
          setPortInput(prev => document.activeElement === portField.current && prev ? prev : formatted);
        }
        if (!userPickedMode.current && !readBrowserHistory(sessionId)) {
          if (next.active_port > 0) activateMode('port', false);
          else if (docked && !livePageRef.current) activateMode('port', false);
        }
      }
    } catch {
      // Preview proxy endpoint is optional (disabled or unavailable in older/mock hosts).
    } finally {
      setPreviewChecked(true);
      if (manual) setPortScanning(false);
    }
  }, [activateMode, docked, sessionId]);

  useEffect(() => {
    // Always perform the initial capability check, but only keep a timer while
    // port discovery is relevant to the visible mode.
    return startVisiblePolling(() => void refreshPreviewPorts(false), 4000, {
      immediate: true,
      repeat: activeMode === 'port' || docked,
    });
  }, [activeMode, docked, refreshPreviewPorts]);

  useEffect(() => {
    if (!sessionId) return;
    const id = sessionId;
    let cancelled = false;
    async function poll() {
      const request = navigation.current;
      if (request.pending) return;
      try {
        const next = await api.browserStatus(id);
        if (cancelled || request !== navigation.current) return;
        setStatus(next);
        setNotice('');
        const url = realPageURL(next);
        if (url) {
          if (!editingAddress.current) setAddress(url);
          if (hasLivePage(next)) recordPage(url);
        }
      } catch (reason) {
        if (!cancelled && request === navigation.current) setNotice(reason instanceof Error ? reason.message : '无法读取浏览器状态。');
      }
    }
    const stopPolling = startVisiblePolling(poll, activeMode === 'agent' ? 1500 : 5000, { immediate: true });
    return () => {
      cancelled = true;
      stopPolling();
    };
  }, [sessionId, activeMode, recordPage]);

  useEffect(() => {
    if (activeMode !== 'agent' || !sessionId || !livePage) return;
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
  }, [activeMode, sessionId, livePage]);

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
        if (stopped || token !== controlToken.current) return;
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
        if (token !== controlToken.current) return;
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
  }, [activeMode]);

  function preparePort(target: LocalPortTarget) {
    setPortBusy(true);
    setPortError('');
    setLastPortTarget(target);
    setPortInput(formatPortInput(target.port, target.path));
  }

  const mapPort = useCallback((target: LocalPortTarget) => {
    return api.previewSetTarget(target.port, target.path, sessionId).then(next => {
      setPreviewStatus(next);
      setIframeReload(n => n + 1);
      activateMode('port');
      toast.show(`已映射到 127.0.0.1:${target.port}`);
    }).catch(reason => {
      setPortError(reason instanceof Error ? reason.message : '无法连接到该本地端口。');
    }).finally(() => setPortBusy(false));
  }, [activateMode, sessionId, toast]);

  function connectPort(target: LocalPortTarget) {
    preparePort(target);
    return mapPort(target);
  }

  async function disconnectPort() {
    setPortBusy(true);
    setPortError('');
    try {
      const next = await api.previewSetTarget(0, '/', sessionId);
      setPreviewStatus(next);
      toast.show('已断开端口预览');
    } catch (reason) {
      setPortError(reason instanceof Error ? reason.message : '断开端口预览失败。');
    } finally {
      setPortBusy(false);
    }
  }

  function submitPort(event: FormEvent) {
    event.preventDefault();
    const target = parsePortTarget(portInput);
    if (!target) {
      setPortError('请输入 1–65535 的本地端口号或 localhost 地址。');
      portField.current?.focus();
      return;
    }
    void connectPort(target);
  }

  function prepareNavigation(url: string) {
    setNavigating(true);
    setAddress(url);
    setError('');
    setNotice('正在打开网页。');
  }

  const openPage = useCallback((url: string, target?: number) => {
    if (!sessionId || controlledElsewhere || navigation.current.pending) return;
    navigation.current = { pending: true };
    editingAddress.current = false;
    return api.browserNavigate(sessionId, url, controlToken.current || undefined).then(page => {
      recordPage(page.url || url, target);
      setAddress(page.url || url);
      setStatus(previous => previous ? {
        ...previous,
        active: true,
        ready: true,
        url: page.url || url,
        title: page.title,
      } : previous);
    }).catch(reason => {
      setError(reason instanceof Error ? reason.message : '网页打开失败。');
    }).finally(() => {
      setNotice('');
      navigation.current.pending = false;
      setNavigating(false);
    });
  }, [sessionId, controlledElsewhere, recordPage]);

  function navigate(url: string, target?: number) {
    if (!sessionId || controlledElsewhere || navigation.current.pending) return;
    prepareNavigation(url);
    return openPage(url, target);
  }

  const nextIntent = docked && intent && (intent.tab !== 'port' || previewChecked) ? intent : undefined;
  const mapTarget = nextIntent?.tab === 'port' && portPreviewEnabled;
  if (nextIntent && nextIntent.id !== selectedIntentId) {
    const tab = nextIntent.tab === 'port' && !portPreviewEnabled ? 'agent' : nextIntent.tab;
    setSelectedIntentId(nextIntent.id);
    setMode(tab);
    if (!openTabs.includes(tab)) setOpenTabs([...openTabs, tab]);
    if (mapTarget) {
      if (nextIntent.portTarget) preparePort(nextIntent.portTarget);
    } else if (nextIntent.browserUrl && sessionId && !controlledElsewhere && !navigating) {
      prepareNavigation(nextIntent.browserUrl);
    }
  }

  // Navigation is external; selecting an already open tab must not replay it.
  useEffect(() => {
    if (!nextIntent || nextIntent.id === handledIntentId.current) return;
    handledIntentId.current = nextIntent.id;
    userPickedMode.current = true;
    if (mapTarget) {
      if (nextIntent.portTarget) void mapPort(nextIntent.portTarget);
    } else if (nextIntent.browserUrl) {
      void openPage(nextIntent.browserUrl);
    }
  }, [mapPort, openPage, nextIntent, mapTarget]);

  function submit(event: FormEvent) {
    event.preventDefault();
    if (controlledElsewhere) return;
    const url = parseBrowserAddress(address);
    if (!url) {
      setError('请输入不含用户名或密码的 HTTP 或 HTTPS 网址，端口范围为 1–65535。');
      field.current?.focus();
      return;
    }
    void navigate(url.href);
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

  const emptyMessage = sessionId ? notice || browserStatusMessage(status) || '等待浏览器画面。' : '选择一个会话后，才能使用会话浏览器。';
  const waitingForFrame = livePage && !frame;
  const activePort = previewStatus?.active_port || 0;
  const activePortPath = previewStatus?.active_path || '/';
  const previewURL = previewStatus?.preview_url || '';
  const listeningPorts = orderListeningPorts(previewStatus?.listening_ports || [], activePort);

  const externalAgentHref = shownLocalTarget && previewStatus?.enabled && previewStatus.public_url && previewStatus.active_port === shownLocalTarget.port
    ? `${previewStatus.public_url}${shownLocalTarget.path}`
    : shownURL;

  const modeOptions = docked
    ? (portPreviewEnabled ? DOCK_ALL_OPTIONS : DOCK_NO_PORT_OPTIONS)
    : (portPreviewEnabled ? MODAL_MODE_OPTIONS : null);
  const panelHeading = docked ? '预览' : (portPreviewEnabled ? '实时预览' : '会话浏览器');

  const content = <div className="browser-preview-body">
    <div className="browser-preview-heading">
      <h2 className={docked ? 'sr-only' : undefined} id="browser-preview-title">{panelHeading}</h2>
      <div className="browser-preview-heading-actions">
        {modeOptions && <SegmentedControl
          label="预览模式"
          value={activeMode}
          options={docked ? modeOptions.map(option => ({
            ...option,
            label: <><Icon name={dockIcons[option.value]} size={14} />{option.label}</>,
          })) : modeOptions}
          onChange={next => {
            activateMode(next);
          }}
        />}
        {docked && openTabs.length > 1 &&
          <button type="button" className="browser-dock-tab-close" aria-label={`关闭${dockTabLabel(activeMode)}标签`} onClick={() => closeTab(activeMode)}>×</button>}
        <button type="button" className="icon-button" aria-label="关闭预览" title="关闭预览" onClick={onClose}>
          <Icon name={docked ? "panel" : "close"} />
        </button>
      </div>
    </div>

    {openTabs.includes('files') && <div className="browser-dock-pane" hidden={activeMode !== 'files'}><Suspense fallback={<div className="browser-port-loading" role="status"><Skeleton className="h-5 w-40" /><Skeleton className="h-44 w-full rounded-lg" /><p>正在加载工作区文件…</p></div>}><WorkspaceFilesPanel
      key={draftWorkspace}
      sessionId={sessionId}
      draftWorkspace={draftWorkspace}
      requestedPath={requestedFile?.filePath}
      requestNonce={requestedFile?.id}
      resizing={resizing}
    /></Suspense></div>}
    {openTabs.includes('terminal') && <div className="browser-dock-pane" hidden={activeMode !== 'terminal'}><Suspense fallback={<div className="browser-port-loading" role="status"><Skeleton className="h-5 w-40" /><Skeleton className="h-44 w-full rounded-lg" /><p>正在加载工作区终端…</p></div>}><WorkspaceTerminalPanel
      key={draftWorkspace}
      sessionId={sessionId}
      draftWorkspace={draftWorkspace}
      onRunningChange={setTerminalRunning}
    /></Suspense></div>}
    {openTabs.includes('port') && <div className="browser-dock-pane" hidden={activeMode !== 'port'}>
      <form className="browser-preview-toolbar" onSubmit={submitPort}>
        <button
          type="button"
          className="icon-button"
          disabled={!activePort || portBusy}
          aria-label="刷新端口预览"
          title="刷新端口预览"
          onClick={() => setIframeReload(n => n + 1)}
        >
          <Icon name="refresh" />
        </button>
        <input
          ref={portField}
          aria-label="本地端口或地址"
          placeholder="输入端口，如 8000 或 localhost:5173/app"
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
          value={portInput}
          onChange={event => { setPortInput(event.target.value); setPortError(''); }}
        />
        <button className="button primary small" type="submit" disabled={portBusy}>
          {portBusy ? '连接中…' : '预览'}
        </button>
      </form>

      <div className="browser-port-bar" aria-label="主机监听端口">
        <div className="browser-port-pills">
          {listeningPorts.length > 0 ? listeningPorts.map(item => {
            const isSelected = activePort === item.port;
            return <button
              key={item.port}
              type="button"
              className="browser-port-pill"
              data-active={isSelected || undefined}
              disabled={portBusy}
              title={`预览 ${item.address}${item.process ? ` (${item.process})` : ''}`}
              onClick={() => void connectPort({ port: item.port, path: isSelected ? activePortPath : '/' })}
            >
              <span className="browser-port-pill-dot" aria-hidden="true" />
              <span className="browser-port-pill-num">:{item.port}</span>
              {item.process && <span className="browser-port-pill-proc">{item.process}</span>}
            </button>;
          }) : <span className="browser-port-empty-hint">
            <Plug size={12} strokeWidth={1.75} aria-hidden="true" />
            当前工作区未检测到本地服务，可手动输入端口
          </span>}
        </div>
        <button
          type="button"
          className="icon-button browser-port-scan-btn"
          aria-label="扫描本地端口"
          title="重新扫描本地监听端口"
          disabled={portScanning}
          onClick={() => void refreshPreviewPorts(true)}
        >
          <RefreshCw size={13} strokeWidth={1.75} className={portScanning ? 'animate-spin' : undefined} aria-hidden="true" />
        </button>
      </div>

      {portError && <div className="browser-preview-error-row" role="alert">
        <span>{portError}</span>
        {lastPortTarget && <button type="button" className="button small" disabled={portBusy} onClick={() => void connectPort(lastPortTarget)}>重试</button>}
      </div>}

      {activePort > 0 && previewURL && <div className="browser-preview-source">
        <span className="browser-port-live-label" title={previewURL}>
          <span className="browser-port-live-dot" aria-hidden="true" />
          <bdi>127.0.0.1:{activePort}{activePortPath}</bdi>
        </span>
        <div className="browser-preview-source-actions">
          <button type="button" className="browser-source-btn" disabled={portBusy} onClick={() => void disconnectPort()} title="断开当前端口映射">
            <Unplug size={13} strokeWidth={1.75} aria-hidden="true" /> 断开
          </button>
          <a href={previewURL} target="_blank" rel="noopener noreferrer">
            新标签页打开 <ExternalLink size={13} strokeWidth={1.75} aria-hidden="true" />
          </a>
        </div>
      </div>}

      <div className="browser-port-viewport" data-resizing={resizing || undefined}>
        {portBusy ? <div className="browser-port-loading" role="status">
          <Skeleton className="h-5 w-40" />
          <Skeleton className="h-44 w-full max-w-[420px] rounded-lg" />
          <p>正在建立端口映射…</p>
        </div> : activePort > 0 && previewURL ? <iframe
          key={`${activePort}:${previewURL}#${iframeReload}`}
          src={previewURL}
          title={`本地端口 ${activePort} 实时预览`}
          className="browser-native-iframe"
        /> : <div className="browser-port-empty">
          <Monitor size={24} strokeWidth={1.5} aria-hidden="true" />
          <h3>本地端口原生预览</h3>
          <p>直接通过独立端口映射加载主机上的开发服务器，支持 60fps 滚动、热更新和独立新标签页访问。</p>
          {listeningPorts.length > 0 && <div className="browser-port-empty-actions">
            {listeningPorts.slice(0, 6).map(item => <button
              key={item.port}
              type="button"
              className="button small"
              onClick={() => void connectPort({ port: item.port, path: '/' })}
            >
              打开 :{item.port}{item.process ? ` · ${item.process}` : ''}
            </button>)}
          </div>}
        </div>}
      </div>
    </div>}
    {openTabs.includes('agent') && <div className="browser-dock-pane" hidden={activeMode !== 'agent'}>
      <form className="browser-preview-toolbar browser-address-bar" onSubmit={submit}>
        <button type="button" className="icon-button" disabled={!sessionId || controlledElsewhere || navigating || index <= 0} aria-label="上一个预览地址" title="上一个预览地址"
          onClick={() => void navigate(history[index - 1], index - 1)}><Icon name="left" /></button>
        <button type="button" className="icon-button" disabled={!sessionId || controlledElsewhere || navigating || index + 1 >= history.length} aria-label="下一个预览地址" title="下一个预览地址"
          onClick={() => void navigate(history[index + 1], index + 1)}><Icon name="right" /></button>
        <button type="button" className="icon-button" disabled={!sessionId || controlledElsewhere || navigating || !livePage || !reloadURL} aria-label="重新加载预览" title="重新加载预览"
          onClick={() => void navigate(reloadURL, index)}><Icon name="refresh" /></button>
        <input ref={field} aria-label="网址" placeholder={compactFrame ? '输入网址' : '输入网址，例如 https://example.com'} inputMode="url" autoComplete="off"
          autoCapitalize="none" spellCheck={false} readOnly={controlledElsewhere || navigating} value={address}
          onBlur={() => { editingAddress.current = false; }}
          onChange={event => { editingAddress.current = true; setAddress(event.target.value); setError(''); }} />
        <button className="button" type="submit" disabled={!sessionId || controlledElsewhere || navigating}>前往</button>
      </form>
      {error && <p className="browser-preview-error" role="alert">{error}</p>}
      {shownURL && <div className="browser-preview-source">
        <span title={shownURL}>页面来源 <bdi>{new URL(shownURL).origin}</bdi></span>
        <div className="browser-preview-source-actions">
          {portPreviewEnabled && shownLocalTarget && <button
            type="button"
            className="browser-source-btn accent"
            disabled={portBusy}
            onClick={() => void connectPort(shownLocalTarget)}
          >
            <Monitor size={13} strokeWidth={1.75} aria-hidden="true" /> 原生预览 (:{shownLocalTarget.port})
          </button>}
          <a href={externalAgentHref} target="_blank" rel="noopener noreferrer">
            外部打开 <ExternalLink size={14} strokeWidth={1.75} aria-hidden="true" />
          </a>
        </div>
      </div>}
      {controlReady && <div className="browser-control" data-owner={controlOwner} role="status">
        <span className="browser-control-owner">{controlledElsewhere ? '其他窗口正在控制' : userControls ? '你正在控制' : 'Agent 正在控制'}</span>
        <span className="browser-control-help">{controlledElsewhere ? '只读预览' : userControls
          ? (panMode ? '当前为平移模式，点击“交互浏览器页面”后可操作页面' : '鼠标、键盘和滚动会直接作用于页面')
          : '预览为只读，接管后才能点击或输入'}</span>
        {!controlledElsewhere && (userControls ?
          <button type="button" className="button small" disabled={controlBusy} onClick={() => void handBack()}>交还给 Agent</button> :
          <button type="button" className="button primary small" disabled={controlBusy} onClick={() => void takeControl()}>接管控制</button>)}
      </div>}
      {frame && compactFrame && frameSize && <div className="browser-frame-zoom" role="group" aria-label="浏览器画面缩放"
        style={{ display: 'flex', alignItems: 'center', gap: 4, padding: '4px 14px', flex: 'none', borderTop: '1px solid var(--line)', background: 'var(--surface)', color: 'var(--ink-2)', fontSize: 12 }}>
        <span style={{ marginRight: 4 }}>缩放 · 平移</span>
        <button type="button" className="icon-button" aria-label="缩小浏览器画面" title="缩小浏览器画面"
          disabled={frameSize.scale <= MIN_FRAME_ZOOM}
          onClick={() => setFrameZoom({ compact: true, scale: Math.max(MIN_FRAME_ZOOM, frameSize.scale - FRAME_ZOOM_STEP) })}>−</button>
        <button type="button" className="button small" aria-label="重置浏览器缩放" title="重置为 100%"
          onClick={() => setFrameZoom({ compact: true, scale: 1 })}>{Math.round(frameSize.scale * 100)}%</button>
        <button type="button" className="icon-button" aria-label="放大浏览器画面" title="放大浏览器画面"
          disabled={frameSize.scale >= MAX_FRAME_ZOOM}
          onClick={() => setFrameZoom({ compact: true, scale: Math.min(MAX_FRAME_ZOOM, frameSize.scale + FRAME_ZOOM_STEP) })}>+</button>
        <button type="button" className="button small" aria-label="适应浏览器画面" title="适应可用空间"
          onClick={() => setFrameZoom({ compact: true, scale: frameSize.fitScale })}>适应</button>
        {pannableFrame && <button type="button" className="button small" aria-label={panMode ? '交互浏览器页面' : '平移浏览器画面'}
          title={panMode ? '关闭平移模式以操作页面' : '开启平移模式以滚动画面'}
          onClick={() => setCompactPan(value => !value)}>{panMode ? '交互' : '平移'}</button>}
      </div>}
      <div ref={frameBox} className="browser-frame" data-testid="browser-frame" data-controlling={canDrive ? 'true' : undefined}
        data-zoom-mode={compactFrame ? 'compact' : 'fit'} data-pan-mode={panMode ? 'true' : undefined}
        style={compactFrame ? { overflow: 'auto', alignItems: 'flex-start', justifyContent: 'flex-start', touchAction: panMode ? 'auto' : undefined } : undefined}
        onPointerDown={pointerDown} onPointerMove={pointerMove} onPointerUp={pointerUp} onPointerCancel={pointerCancel}
        onContextMenu={event => { if (canDriveRef.current) event.preventDefault(); }}>
        {frame && livePage && frameSize ? <>
          <img ref={frameImage} alt="会话浏览器画面" src={frame.src} draggable={false}
            style={{ width: frameSize.width, height: frameSize.height, maxWidth: compactFrame ? 'none' : undefined, maxHeight: compactFrame ? 'none' : undefined }}
            data-viewport-width={frame.viewportWidth} data-viewport-height={frame.viewportHeight}
            data-image-width={frame.imageWidth} data-image-height={frame.imageHeight} data-frame-scale={frameSize.scale} />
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
    </div>}
  </div>;

  if (docked) {
    return <BrowserDock opener={opener} onClose={onClose} width={width} resizing={resizing}>
      {onResizeStart && <div
        className="browser-resize-handle"
        role="separator"
        aria-orientation="vertical"
        aria-label="调整预览侧边栏宽度"
        title="拖动调整宽度，双击恢复默认"
        onPointerDown={onResizeStart}
        onDoubleClick={onResizeReset}
      />}
      {content}
    </BrowserDock>;
  }

  return <dialog ref={dialog} className="browser-preview" aria-labelledby="browser-preview-title"
    onCancel={event => { event.preventDefault(); onClose(); }}>
    {content}
  </dialog>;
}
