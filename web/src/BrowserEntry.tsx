import { useEffect, useLayoutEffect, useRef, useState, type FormEvent, type RefObject } from 'react';
import { ExternalLink, Globe } from 'lucide-react';
import { api, fetchWithToken } from './api';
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

interface FrameMessage { data: string; media_type?: string }

function BrowserPreview({ sessionId, opener, close }: { sessionId?: string; opener: RefObject<HTMLButtonElement | null>; close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const [address, setAddress] = useState('');
  const [history, setHistory] = useState<string[]>([]);
  const [index, setIndex] = useState(-1);
  const [frame, setFrame] = useState('');
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('正在连接浏览器。');
  const current = history[index];

  useLayoutEffect(() => {
    const element = dialog.current!;
    const returnTarget = opener.current;
    element.showModal();
    field.current?.focus();
    return () => { element.close(); returnTarget?.focus(); };
  }, [opener]);

  useEffect(() => {
    if (!sessionId) {
      setNotice('选择一个会话后，才能使用会话浏览器。');
      return;
    }
    const controller = new AbortController();
    api.browserStatus(sessionId).then(status => {
      if (controller.signal.aborted) return;
      if (status.error) setNotice(status.error);
      else if (!status.available) setNotice('主机未安装 Chromium 或 Chrome。');
      else if (status.url && status.url !== 'about:blank') {
        setAddress(status.url);
        setNotice('');
      } else setNotice('输入网址以启动会话浏览器。');
    }).catch(reason => { if (!controller.signal.aborted) setNotice(reason instanceof Error ? reason.message : '无法读取浏览器状态。'); });
    void streamFrames(sessionId, controller.signal, setFrame, setNotice);
    return () => controller.abort();
  }, [sessionId]);

  async function streamFrames(id: string, signal: AbortSignal, show: (frame: string) => void, problem: (message: string) => void) {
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
            show(`data:${frame.media_type || 'image/jpeg'};base64,${frame.data}`);
            problem('');
          } catch { /* Ignore malformed live frames. */ }
        }
      }
    } catch (reason) {
      if (!signal.aborted) problem(reason instanceof Error ? reason.message : '浏览器画面连接中断。');
    }
  }

  async function navigate(next: number, url: string) {
    if (!sessionId) return;
    setIndex(next);
    setAddress(url);
    setError('');
    setNotice('正在打开网页。');
    try {
      const page = await api.browserNavigate(sessionId, url);
      setAddress(page.url || url);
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
        <input ref={field} aria-label="网址" placeholder="http://localhost:3000" inputMode="url" autoComplete="off"
          autoCapitalize="none" spellCheck={false} value={address} onChange={event => { setAddress(event.target.value); setError(''); }} />
        <button className="button" type="submit" disabled={!sessionId}>前往</button>
      </form>
      {error && <p className="browser-preview-error" role="alert">{error}</p>}
      {current && <div className="browser-preview-source">
        <span title={current}>页面来源 <bdi>{new URL(current).origin}</bdi></span>
        <a href={current} target="_blank" rel="noopener noreferrer">外部打开 <ExternalLink size={14} strokeWidth={1.75} aria-hidden="true" /></a>
      </div>}
      <div className="browser-frame" data-testid="browser-frame">
        {frame ? <img alt="会话浏览器画面" src={frame} /> : <p className="browser-preview-empty">{notice || '等待浏览器画面。'}</p>}
      </div>
      {notice && frame && <p className="browser-preview-note" role="status">{notice}</p>}
    </div>
  </dialog>;
}
