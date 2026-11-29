import { useLayoutEffect, useRef, useState, type FormEvent, type RefObject } from 'react';
import { ExternalLink, Globe } from 'lucide-react';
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

export function BrowserEntry() {
  const [open, setOpen] = useState(false);
  const opener = useRef<HTMLButtonElement>(null);
  return <>
    <button ref={opener} type="button" className="icon-button" aria-label="内置浏览器" title="内置浏览器" onClick={() => {
      const native = window.webkit?.messageHandlers?.workspaceBrowser;
      if (native) native.postMessage('open');
      else setOpen(true);
    }}><Globe size={14} strokeWidth={1.75} aria-hidden="true" /></button>
    {open && <BrowserPreview opener={opener} close={() => setOpen(false)} />}
  </>;
}

function BrowserPreview({ opener, close }: { opener: RefObject<HTMLButtonElement | null>; close: () => void }) {
  const dialog = useRef<HTMLDialogElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const [address, setAddress] = useState('');
  const [history, setHistory] = useState<string[]>([]);
  const [index, setIndex] = useState(-1);
  const [revision, setRevision] = useState(0);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const current = history[index];

  useLayoutEffect(() => {
    const element = dialog.current!;
    const returnTarget = opener.current;
    element.showModal();
    field.current?.focus();
    return () => { element.close(); returnTarget?.focus(); };
  }, [opener]);

  function display(next: number, url: string) {
    setIndex(next);
    setAddress(url);
    setError('');
    setLoading(true);
    setRevision(value => value + 1);
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    const url = parseAddress(address);
    if (!url) {
      setError('请输入 HTTP 或 HTTPS 网址，地址中不能包含用户名或密码。');
      field.current?.focus();
      return;
    }
    if (url.href === current) display(index, current);
    else {
      setHistory([...history.slice(0, index + 1), url.href]);
      display(index + 1, url.href);
    }
  }

  return <dialog ref={dialog} className="browser-preview" aria-labelledby="browser-preview-title"
    onCancel={event => { event.preventDefault(); close(); }}>
    <div className="browser-preview-body">
      <div className="browser-preview-heading">
        <h2 id="browser-preview-title">网页预览</h2>
        <button type="button" className="icon-button" aria-label="关闭预览" title="关闭预览" onClick={close}><Icon name="close" /></button>
      </div>
      <form className="browser-preview-toolbar" onSubmit={submit}>
        <button type="button" className="icon-button" disabled={index <= 0} aria-label="上一个预览地址" title="上一个预览地址"
          onClick={() => display(index - 1, history[index - 1])}><Icon name="left" /></button>
        <button type="button" className="icon-button" disabled={index + 1 >= history.length} aria-label="下一个预览地址" title="下一个预览地址"
          onClick={() => display(index + 1, history[index + 1])}><Icon name="right" /></button>
        <button type="button" className="icon-button" disabled={!current} aria-label="重新加载预览" title="重新加载预览"
          onClick={() => display(index, current)}><Icon name="refresh" /></button>
        <input ref={field} aria-label="网址" placeholder="http://localhost:3000" inputMode="url" autoComplete="off"
          autoCapitalize="none" spellCheck={false} value={address} onChange={event => { setAddress(event.target.value); setError(''); }} />
        <button className="button" type="submit">前往</button>
      </form>
      {error && <p className="browser-preview-error" role="alert">{error}</p>}
      {current ? <>
        <div className="browser-preview-source">
          <span title={current}>请求来源 <bdi>{new URL(current).origin}</bdi></span>
          <a href={current} target="_blank" rel="noopener noreferrer">外部打开 <ExternalLink size={14} strokeWidth={1.75} aria-hidden="true" /></a>
        </div>
        <p className="browser-preview-note" role="status">{loading && '正在请求网页。'}若预览空白，网站可能通过 X-Frame-Options 或 CSP 禁止嵌入，可在外部打开。</p>
        <iframe key={revision} title="网页预览内容" src={current} sandbox="allow-scripts allow-forms" referrerPolicy="no-referrer"
          {...{ credentialless: true }} allow="camera 'none'; microphone 'none'; geolocation 'none'"
          onLoad={() => setLoading(false)} onError={() => { setLoading(false); setError('预览加载失败，可在外部打开。'); }} />
      </> : <p className="browser-preview-empty">输入网址，预览网页或本地应用。</p>}
    </div>
  </dialog>;
}
