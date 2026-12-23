import type { WorkspaceScope } from './workspacePaths';
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ClipboardEvent as ReactClipboardEvent, type CompositionEvent as ReactCompositionEvent, type FormEvent, type KeyboardEvent as ReactKeyboardEvent } from 'react';
import { Eraser, RotateCcw, SquareTerminal, Zap } from 'lucide-react';
import { terminalApi, type TerminalSessionView } from './terminalApi';
import { encodeTerminalKey, TerminalEmulator, type CellStyle, type TerminalSnapshot } from './terminalEmulator';
import { isIMEProcessKey, isPasteShortcut, isPrintableTextKey } from './browserInput';
import { Skeleton } from './components/ui/skeleton';
import { useToast } from './components/ui/toastContext';

export interface WorkspaceTerminalPanelProps extends WorkspaceScope {
  onRunningChange?: (running: boolean) => void;
}

function baseNameOf(path?: string): string {
  if (!path) return '工作区';
  return path.split('/').filter(Boolean).at(-1) || path;
}

function spanClassName(style: CellStyle, cursor?: boolean): string {
  const classes: string[] = [];
  if (style.fg && style.fg.startsWith('ansi-')) classes.push(`term-fg-${style.fg.slice(5)}`);
  if (style.bg && style.bg.startsWith('ansi-')) classes.push(`term-bg-${style.bg.slice(5)}`);
  if (style.bold) classes.push('term-bold');
  if (style.dim) classes.push('term-dim');
  if (style.italic) classes.push('term-italic');
  if (style.underline) classes.push('term-underline');
  if (style.inverse) classes.push('term-inverse');
  if (cursor) classes.push('term-cursor');
  return classes.join(' ');
}

function spanInlineColor(style: CellStyle): { color?: string; backgroundColor?: string } | undefined {
  const fgRgb = style.fg && style.fg.startsWith('rgb(') ? style.fg : undefined;
  const bgRgb = style.bg && style.bg.startsWith('rgb(') ? style.bg : undefined;
  if (!fgRgb && !bgRgb) return undefined;
  return { color: fgRgb, backgroundColor: bgRgb };
}

export function WorkspaceTerminalPanel({ sessionId, draftWorkspace, onRunningChange }: WorkspaceTerminalPanelProps) {
  const toast = useToast();
  const viewportRef = useRef<HTMLDivElement>(null);
  const measureRef = useRef<HTMLSpanElement>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const [initialEmulator] = useState(() => new TerminalEmulator(80, 24));
  const emulatorRef = useRef(initialEmulator);
  const stickBottomRef = useRef(true);
  const pendingInputRef = useRef('');
  const inputChainRef = useRef<Promise<void>>(Promise.resolve());
  const terminalIdRef = useRef('');
  const sizeRef = useRef({ cols: 80, rows: 24 });
  const resizeTimerRef = useRef<number | undefined>(undefined);
  const rafRenderRef = useRef<number | undefined>(undefined);

  const [term, setTerm] = useState<TerminalSessionView>();
  const [snapshot, setSnapshot] = useState<TerminalSnapshot>(() => initialEmulator.snapshot());
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [streamError, setStreamError] = useState('');
  const [focused, setFocused] = useState(false);
  const [bootNonce, setBootNonce] = useState(0);
  const restartFlagRef = useRef(false);
  const reattachRef = useRef<{ id: string; sessionId?: string; draftWorkspace?: string } | undefined>(undefined);

  const scheduleRender = useCallback(() => {
    if (rafRenderRef.current !== undefined) return;
    rafRenderRef.current = window.requestAnimationFrame(() => {
      rafRenderRef.current = undefined;
      setSnapshot(emulatorRef.current.snapshot());
    });
  }, []);

  useEffect(() => () => {
    if (rafRenderRef.current !== undefined) window.cancelAnimationFrame(rafRenderRef.current);
    if (resizeTimerRef.current !== undefined) window.clearTimeout(resizeTimerRef.current);
  }, []);

  useEffect(() => {
    onRunningChange?.(Boolean(term?.running));
  }, [onRunningChange, term?.running]);

  const measureGridSize = useCallback(() => {
    const box = viewportRef.current;
    const probe = measureRef.current;
    if (!box || !probe) return sizeRef.current;
    const rect = probe.getBoundingClientRect();
    const charW = rect.width > 0 ? rect.width / 10 : 7.5;
    const charH = rect.height > 0 ? rect.height : 18;
    const innerW = Math.max(120, box.clientWidth - 24);
    const innerH = Math.max(80, box.clientHeight - 20);
    const cols = Math.max(24, Math.min(240, Math.floor(innerW / charW)));
    const rows = Math.max(8, Math.min(100, Math.floor(innerH / charH)));
    return { cols, rows };
  }, []);

  // Observe container resizes and push TIOCSWINSZ to backend PTY.
  useLayoutEffect(() => {
    const syncSize = () => {
      const next = measureGridSize();
      if (next.cols === sizeRef.current.cols && next.rows === sizeRef.current.rows) return;
      sizeRef.current = next;
      emulatorRef.current.resize(next.cols, next.rows);
      setSnapshot(emulatorRef.current.snapshot());
      const id = terminalIdRef.current;
      if (!id) return;
      if (resizeTimerRef.current !== undefined) window.clearTimeout(resizeTimerRef.current);
      resizeTimerRef.current = window.setTimeout(() => {
        resizeTimerRef.current = undefined;
        void terminalApi.resize(id, next.cols, next.rows).then(updated => {
          setTerm(prev => prev && prev.id === updated.id ? updated : prev);
        }).catch(() => undefined);
      }, 120);
    };
    syncSize();
    let observer: ResizeObserver | undefined;
    if (typeof ResizeObserver !== 'undefined' && viewportRef.current) {
      observer = new ResizeObserver(syncSize);
      observer.observe(viewportRef.current);
    }
    window.addEventListener('resize', syncSize);
    return () => {
      observer?.disconnect();
      window.removeEventListener('resize', syncSize);
    };
  }, [measureGridSize]);

  // Boot / attach to session PTY terminal and open SSE output stream.
  useEffect(() => {
    const controller = new AbortController();
    const shouldRestart = restartFlagRef.current;
    restartFlagRef.current = false;
    const requested = reattachRef.current;
    reattachRef.current = undefined;
    const reattachId = !shouldRestart && requested && requested.sessionId === sessionId
      && requested.draftWorkspace === draftWorkspace ? requested.id : '';
    let disposed = false;

    async function connect() {
      setError('');
      setStreamError('');
      if (!reattachId) {
        setLoading(true);
        setTerm(undefined);
        const { cols, rows } = measureGridSize();
        sizeRef.current = { cols, rows };
        emulatorRef.current = new TerminalEmulator(cols, rows);
        setSnapshot(emulatorRef.current.snapshot());
      } else {
        setStreamError('正在重新连接终端输出…');
      }
      try {
        let id = reattachId;
        if (!id) {
          const created = await terminalApi.ensure({
            sessionId,
            draftWorkspace,
            ...sizeRef.current,
            restart: shouldRestart,
          });
          if (disposed || controller.signal.aborted) return;
          id = created.id;
          setTerm(created);
          setLoading(false);
        }
        terminalIdRef.current = id;

        await terminalApi.stream(id, controller.signal, {
          onSnapshot: (bytes, running, exitCode) => {
            if (disposed) return;
            setStreamError('');
            emulatorRef.current.reset();
            emulatorRef.current.resize(sizeRef.current.cols, sizeRef.current.rows);
            if (bytes.byteLength > 0) emulatorRef.current.writeBytes(bytes);
            setSnapshot(emulatorRef.current.snapshot());
            setTerm(prev => prev ? { ...prev, running, exit_code: exitCode } : prev);
            if (!reattachId) window.setTimeout(() => { if (!disposed) inputRef.current?.focus(); }, 0);
          },
          onOutput: (bytes) => {
            if (disposed) return;
            emulatorRef.current.writeBytes(bytes);
            scheduleRender();
          },
          onExit: (exitCode) => {
            if (disposed) return;
            setStreamError('');
            setTerm(prev => prev ? { ...prev, running: false, exit_code: exitCode } : prev);
            scheduleRender();
          },
          onError: (msg) => {
            if (!disposed) setStreamError(msg);
          },
        });
      } catch (reason) {
        if (!disposed && !controller.signal.aborted) {
          setLoading(false);
          const message = reason instanceof Error ? reason.message : '无法启动终端会话。';
          if (reattachId) setStreamError(message);
          else setError(message);
        }
      }
    }

    void connect();
    return () => {
      disposed = true;
      terminalIdRef.current = '';
      pendingInputRef.current = '';
      controller.abort();
    };
  }, [sessionId, draftWorkspace, bootNonce, measureGridSize, scheduleRender]);

  // Keep scrolled to bottom when following live output.
  useLayoutEffect(() => {
    const box = viewportRef.current;
    if (!box || !stickBottomRef.current) return;
    box.scrollTop = box.scrollHeight;
  }, [snapshot]);

  const sendRaw = useCallback((data: string) => {
    const id = terminalIdRef.current;
    if (!id || !data || streamError || !term?.running) return;
    stickBottomRef.current = true;
    pendingInputRef.current += data;
    inputChainRef.current = inputChainRef.current.then(async () => {
      if (terminalIdRef.current !== id) return;
      const payload = pendingInputRef.current;
      pendingInputRef.current = '';
      if (!payload) return;
      try {
        await terminalApi.sendInput(id, payload);
      } catch (reason) {
        setError(reason instanceof Error ? reason.message : '发送终端输入失败。');
      }
    });
  }, [streamError, term?.running]);

  const handleReconnect = () => {
    if (!term?.id) return;
    reattachRef.current = { id: term.id, sessionId, draftWorkspace };
    setBootNonce(n => n + 1);
  };

  const handleRestart = () => {
    restartFlagRef.current = true;
    setBootNonce(n => n + 1);
    toast.show('正在重启工作区终端');
  };

  const handleClear = () => {
    emulatorRef.current.reset();
    emulatorRef.current.resize(sizeRef.current.cols, sizeRef.current.rows);
    setSnapshot(emulatorRef.current.snapshot());
    if (term?.running) sendRaw('\x0c');
    inputRef.current?.focus();
  };

  const handleKeyDown = (event: ReactKeyboardEvent<HTMLTextAreaElement>) => {
    if (event.nativeEvent.isComposing || isIMEProcessKey(event.nativeEvent)) return;
    if (isPasteShortcut(event.nativeEvent)) return;
    // Allow native copy when the user selected text inside the terminal.
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'c') {
      const sel = window.getSelection()?.toString();
      if (sel) return;
    }
    if (event.metaKey) return;
    // Let normal single-character printable input flow through onInput/IME to avoid double-sending.
    if (!event.ctrlKey && !event.altKey && isPrintableTextKey(event.nativeEvent)) return;

    const encoded = encodeTerminalKey(event, { appCursor: snapshot.appCursor });
    if (encoded !== undefined) {
      event.preventDefault();
      sendRaw(encoded);
    }
  };

  const handleTextInput = (event: FormEvent<HTMLTextAreaElement>) => {
    const el = event.currentTarget;
    const native = event.nativeEvent as InputEvent;
    if (native.isComposing) return;
    const text = native.data ?? el.value;
    if (text) sendRaw(text);
    el.value = '';
  };

  const handleCompositionEnd = (event: ReactCompositionEvent<HTMLTextAreaElement>) => {
    if (event.data) sendRaw(event.data);
    event.currentTarget.value = '';
  };

  const handlePaste = (event: ReactClipboardEvent<HTMLTextAreaElement>) => {
    event.preventDefault();
    const text = event.clipboardData.getData('text/plain');
    if (text) {
      const normalized = text.replace(/\r?\n/gu, '\r');
      sendRaw(snapshot.bracketedPaste ? `\x1b[200~${normalized}\x1b[201~` : normalized);
    }
    event.currentTarget.value = '';
  };

  const focusInputIfNoSelection = () => {
    const sel = window.getSelection()?.toString();
    if (!sel) inputRef.current?.focus();
  };

  return <div className="ws-term-shell">
    <div className="ws-term-bar">
      <div className="ws-term-status" title={term?.workspace || ''}>
        <span className="ws-term-dot" data-running={term?.running && !streamError ? 'true' : undefined} aria-hidden="true" />
        <span className="ws-term-shell-name">{term?.shell || 'shell'}</span>
        <span className="ws-term-cwd">{baseNameOf(term?.workspace)}</span>
        <span className="ws-term-dim-meta">{snapshot.cols}×{snapshot.rows}</span>
      </div>
      <div className="ws-term-actions">
        <button
          type="button"
          className="browser-source-btn"
          disabled={!term?.running || Boolean(streamError)}
          title="发送中断信号 (Ctrl+C)"
          onClick={() => { sendRaw('\x03'); inputRef.current?.focus(); }}
        >
          <Zap size={12} strokeWidth={1.75} aria-hidden="true" /> Ctrl+C
        </button>
        <button
          type="button"
          className="icon-button"
          aria-label="清空终端屏幕"
          title="清屏 (Ctrl+L)"
          disabled={loading}
          onClick={handleClear}
        >
          <Eraser size={13} strokeWidth={1.75} aria-hidden="true" />
        </button>
        <button
          type="button"
          className="icon-button"
          aria-label="重启终端"
          title="重启工作区终端"
          disabled={loading}
          onClick={handleRestart}
        >
          <RotateCcw size={13} strokeWidth={1.75} aria-hidden="true" />
        </button>
      </div>
    </div>

    {error && <div className="browser-preview-error-row" role="alert">
      <span>{error}</span>
      <button type="button" className="button small" onClick={() => setBootNonce(n => n + 1)}>重试</button>
    </div>}


    {streamError && <div className="browser-preview-error-row" role="alert">
      <span>{streamError}</span>
      <button type="button" className="button small" onClick={handleReconnect}>重新连接输出</button>
    </div>}

    {term && !term.running && !loading && <div className="ws-term-exit-banner" role="status">
      <span>终端进程已退出（退出码 {term.exit_code}）</span>
      <button type="button" className="button primary small" onClick={handleRestart}>重新启动终端</button>
    </div>}

    <div
      ref={viewportRef}
      className="ws-term-viewport"
      data-focused={focused || undefined}
      onClick={focusInputIfNoSelection}
      onScroll={event => {
        const el = event.currentTarget;
        stickBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight < 36;
      }}
    >
      <span ref={measureRef} className="ws-term-measure" aria-hidden="true">0123456789</span>

      {loading ? <div className="ws-term-loading" role="status">
        <Skeleton className="h-4 w-48" />
        <Skeleton className="h-4 w-64" />
        <Skeleton className="h-4 w-40" />
      </div> : !term && error ? <div className="ws-empty-state">
        <SquareTerminal size={24} strokeWidth={1.5} aria-hidden="true" />
        <p>{error}</p>
        <button type="button" className="button small" onClick={() => setBootNonce(n => n + 1)}>重试连接</button>
      </div> : (
        <div className="ws-term-screen" role="log" aria-label="工作区终端输出" aria-live="off">
          {snapshot.lines.map(line => (
            <div key={line.key} className="ws-term-line">
              {line.spans.map((span, idx) => {
                const cls = spanClassName(span.style, span.cursor);
                const inline = spanInlineColor(span.style);
                return <span key={idx} className={cls || undefined} style={inline}>{span.text}</span>;
              })}
            </div>
          ))}
        </div>
      )}

      <textarea
        ref={inputRef}
        className="ws-term-input"
        aria-label="终端输入"
        autoCapitalize="off"
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        defaultValue=""
        readOnly={Boolean(streamError)}
        onFocus={() => setFocused(true)}
        onBlur={() => setFocused(false)}
        onKeyDown={handleKeyDown}
        onInput={handleTextInput}
        onCompositionEnd={handleCompositionEnd}
        onPaste={handlePaste}
      />
    </div>

    <div className="ws-term-quick-keys" aria-label="终端快捷按键">
      {[
        { label: 'Tab', data: '\t' },
        { label: 'Esc', data: '\x1b' },
        { label: 'Ctrl+C', data: '\x03' },
        { label: 'Ctrl+D', data: '\x04' },
        { label: '↑', data: snapshot.appCursor ? '\x1bOA' : '\x1b[A' },
        { label: '↓', data: snapshot.appCursor ? '\x1bOB' : '\x1b[B' },
        { label: '←', data: snapshot.appCursor ? '\x1bOD' : '\x1b[D' },
        { label: '→', data: snapshot.appCursor ? '\x1bOC' : '\x1b[C' },
      ].map(item => (
        <button
          key={item.label}
          type="button"
          className="ws-term-key"
          disabled={!term?.running || Boolean(streamError)}
          onMouseDown={e => e.preventDefault()}
          onClick={() => { sendRaw(item.data); inputRef.current?.focus(); }}
        >
          {item.label}
        </button>
      ))}
    </div>
  </div>;
}
