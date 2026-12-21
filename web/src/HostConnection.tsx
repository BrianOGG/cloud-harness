import { clientToken, setClientToken } from './credentials';
import { Button } from './components/ui/button';
import { useState } from 'react';
import { errorText } from './format';

export function HostConnection({ onConnected }: { onConnected: () => void }) {
  const [token, setToken] = useState('');
  const [saved, setSaved] = useState(() => Boolean(clientToken()));
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  return <section aria-label="服务连接">
    <div className="page-head"><h2>服务连接</h2></div>
    <p className="muted">{window.location.origin}</p>
    {window.__cloudHarnessDesktopToken
      ? <p role="status">桌面端已自动连接本地服务。</p>
      : <form className="provider-form host-credential-form" onSubmit={async event => {
        event.preventDefault();
        setBusy(true); setError(''); setNotice('');
        const candidate = token.trim();
        try {
          if (!/^[!-~]+$/.test(candidate)) {
            setError('HTTP Token 格式不正确，请从目标主机重新复制，不要包含中文、空格或换行。');
            return;
          }
          const result = await fetch('/v1/sessions', { headers: { Authorization: 'Bearer ' + candidate }, redirect: 'error', mode: 'same-origin', cache: 'no-store' });
          if (!result.ok) throw new Error(result.status === 401 ? '凭据无效，请重新输入。' : '服务连接失败（' + result.status + '）。');
          const stored = await setClientToken(candidate);
          setToken(''); setSaved(true); setNotice(stored ? '已验证并加密保存。' : '已验证，本次仅在当前页面使用。');
          onConnected();
        } catch (reason) { setError(errorText(reason)); }
        finally { setBusy(false); }
      }}>
        <label htmlFor="host-token">HTTP Token</label>
        <input id="host-token" type="password" autoComplete="one-time-code" spellCheck={false} value={token} disabled={busy}
          aria-invalid={Boolean(error)} aria-describedby={error ? 'host-token-error' : undefined}
          placeholder={saved ? '当前已验证凭据' : '客户端令牌或原有 HTTP Token'} onChange={event => { setToken(event.target.value); setError(''); setNotice(''); }} />
        <div className="settings-actions">
          <Button variant="primary" disabled={busy || !token.trim()}>{busy ? '正在验证…' : '验证并保存'}</Button>
          {saved && <Button type="button" disabled={busy} onClick={async () => {
            setBusy(true);
            try { await setClientToken(''); window.location.reload(); }
            catch { setError('无法清除本机凭据，请检查浏览器存储权限。'); setBusy(false); }
          }}>清除本机凭据并重新载入</Button>}
        </div>
        {error && <p id="host-token-error" role="alert" className="settings-error">{error}</p>}
        {notice && <p role="status">{notice}</p>}
      </form>}
  </section>;
}
