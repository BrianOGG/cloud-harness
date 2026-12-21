import { useEffect, useState } from 'react';
import { req, isNotFound } from './api';
import { Icon } from './Icon';
import { Button } from './components/ui/button';
import { useToast } from './components/ui/toastContext';
import { errorText } from './format';

type Mode = 'tailscale' | 'proxy';
type Status = {
  enabled: boolean;
  mode?: Mode;
  port?: number;
  address?: string;
  tailscale?: 'missing' | 'offline' | 'ready';
  message?: string;
  token?: string;
};

const endpoint = '/v1/settings/remote';
const detection = { missing: '未找到 Tailscale', offline: '请启动并登录 Tailscale', ready: 'Tailscale 已连接' };

function remoteError(reason: unknown) {
  return isNotFound(reason) ? '请在主机的管理界面设置远程连接。' : errorText(reason);
}

export function RemoteAccess() {
  const toast = useToast();
  const [status, setStatus] = useState<Status>();
  const [mode, setMode] = useState<Mode>('tailscale');
  const [port, setPort] = useState('8443');
  const [address, setAddress] = useState('');
  const [visibleToken, setVisibleToken] = useState('');
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const [revision, setRevision] = useState(0);
  const proxy = mode === 'proxy';

  function selectMode(value: Mode) {
    if (value === mode) return;
    setMode(value);
    setPort(value === 'proxy' ? '19422' : '8443');
    setError('');
  }

  function apply(next: Status) {
    setStatus({ ...next, token: undefined });
    if (next.enabled && next.mode && next.port) {
      setMode(next.mode);
      setPort(String(next.port));
      if (next.mode === 'proxy') setAddress(next.address ?? '');
    }
  }

  function refresh() {
    setBusy(true);
    setError('');
    setVisibleToken('');
    setRevision(n => n + 1);
  }

  useEffect(() => {
    const controller = new AbortController();
    req<Status>(endpoint, { signal: controller.signal, cache: 'no-store' })
      .then(next => { if (!controller.signal.aborted) apply(next); })
      .catch(reason => { if (!controller.signal.aborted) setError(remoteError(reason)); })
      .finally(() => { if (!controller.signal.aborted) setBusy(false); });
    return () => controller.abort();
  }, [revision]);

  useEffect(() => {
    if (!visibleToken) return;
    const timer = setTimeout(() => setVisibleToken(''), 30000);
    return () => clearTimeout(timer);
  }, [visibleToken]);

  async function copy(value: string, label: string) {
    try {
      await navigator.clipboard.writeText(value);
      toast.show(label + '已复制');
    } catch {
      setError('浏览器未允许访问剪贴板，请选中文字手动复制。');
      if (label === '令牌') setVisibleToken(value);
    }
  }

  async function perform(action: 'start' | 'stop' | 'rotate' | 'token', reveal = false) {
    if (busy) return;
    if (action === 'rotate' && !window.confirm('重置后，所有已连接的设备都需要填写新令牌。确定重置？')) return;
    setBusy(true);
    setError('');
    setVisibleToken('');
    try {
      const body = action === 'start' ? { action, mode, port: Number(port), address: proxy ? address.trim() : '' } : { action };
      const next = await req<Status>(endpoint, { method: 'POST', body: JSON.stringify(body) });
      apply(next);
      if (action === 'rotate') toast.show('令牌已重置，请重新复制');
      if (action === 'token' && next.token) {
        if (reveal) setVisibleToken(next.token);
        else await copy(next.token, '令牌');
      }
    } catch (reason) {
      setError(remoteError(reason));
    } finally {
      setBusy(false);
    }
  }

  return <section className="remote-access" aria-label="远程连接">
    <div className="page-head">
      <h2>远程连接</h2>
      <Button variant="ghost" size="small" disabled={busy} onClick={refresh}>
        <Icon name={busy ? 'loading' : 'refresh'} />重新检测
      </Button>
    </div>
    {error && <p role="alert" className="settings-error">{error}</p>}
    {status?.message && <p role="status">{status.message}</p>}
    {status && <>
      <div className="remote-summary">
        <Icon name={status.enabled ? 'shield' : 'globe'} size={21} />
        <div><strong>{status.enabled ? '已开启远程连接' : '远程连接已关闭'}</strong>
          <p>{status.enabled ? (proxy ? '反向代理 · 127.0.0.1:' : 'Tailscale · HTTPS ') + status.port
            : '持有令牌的设备可操作当前工作区。服务退出时自动关闭。'}</p>
        </div>
        {status.enabled && <Button disabled={busy} onClick={() => perform('stop')}>关闭连接</Button>}
      </div>
      {status.enabled ? <>
        <p className="muted">{!proxy && '手机加入同一 Tailscale 网络后，'}在 Cloud Harness 手机端填写以下两项。</p>
        <div className="remote-field">
          <span>服务地址</span>
          <code>{status.address}</code>
          <Button size="small" onClick={() => copy(status.address!, '地址')}><Icon name="copy" />复制地址</Button>
        </div>
        <div className="remote-field">
          <span>HTTP 令牌</span>
          <code>{visibleToken || '••••••••••••'}</code>
          <div className="settings-actions">
            <Button variant="ghost" size="small" disabled={busy} onClick={() => visibleToken ? setVisibleToken('') : perform('token', true)}>
              {visibleToken ? '隐藏' : '显示'}
            </Button>
            <Button size="small" disabled={busy} onClick={() => perform('token')}><Icon name="copy" />复制令牌</Button>
          </div>
        </div>
        <Button variant="ghost" disabled={busy} onClick={() => perform('rotate')}>重置令牌</Button>
      </> : <form className="provider-form" onSubmit={event => { event.preventDefault(); void perform('start'); }}>
        <div className="provider-form-fields">
          <div className="settings-actions" role="group" aria-label="连接方式">
            {(['tailscale', 'proxy'] as const).map(value => <Button key={value} type="button"
              aria-pressed={mode === value} disabled={busy} variant={mode === value ? 'primary' : 'secondary'}
              onClick={() => selectMode(value)}>
              {value === 'proxy' ? '反向代理' : 'Tailscale'}
            </Button>)}
          </div>
          {proxy ? <label>外部 HTTPS 地址
            <input required type="url" placeholder="https://chat.example.com" value={address} disabled={busy}
              onChange={event => setAddress(event.target.value)} />
          </label> : <div className="settings-actions" role="status">
            {status.tailscale && detection[status.tailscale]}
            {status.tailscale !== 'ready' && <a href="https://tailscale.com/download" target="_blank" rel="noreferrer">安装 Tailscale</a>}
          </div>}
          <label>{proxy ? '本机转发端口' : 'HTTPS 端口'}
            <input required min="1" max="65535" type="number" value={port} disabled={busy} onChange={event => setPort(event.target.value)} />
          </label>
          {proxy && <small>将已有 HTTPS 反向代理指向 http://127.0.0.1:{port}，保留 Authorization 请求头。</small>}
        </div>
        <Button type="submit" variant="primary" disabled={busy || (!proxy && status.tailscale !== 'ready')}>
          {busy ? '处理中…' : '开启远程连接'}
        </Button>
      </form>}
    </>}
  </section>;
}
