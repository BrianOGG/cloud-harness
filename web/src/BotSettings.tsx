import { useEffect, useState, type ReactNode } from 'react';
import { botApi, botError, hostOrigin, loopback, type Device, type Host } from './botApi';
import type { Hosts } from './useHosts';
import { rememberApproval } from './credentials';
import { Button } from './components/ui/button';
import { Select } from './components/ui/select';
import { Skeleton } from './components/ui/skeleton';
import { ConfirmAction } from './components/shared/ConfirmAction';
import { useToast } from './components/ui/toastContext';

const scopes = { client: '客户端连接', dispatch: '助手派发任务', approve: '通过助手审批' };

function Row({ title, detail, children }: { title: string; detail: string; children: ReactNode }) {
  return <div className="flex min-w-0 items-center gap-2 py-1 text-sm">
    <div className="min-w-0 flex-1 break-words">
      <strong>{title}</strong>
      <div className="text-xs text-muted-foreground">{detail}</div>
    </div>
    {children}
  </div>;
}

function Devices() {
  const toast = useToast();
  const [rows, setRows] = useState<Device[]>();
  const [error, setError] = useState('');
  const [name, setName] = useState('');
  const [busy, setBusy] = useState(false);
  const [scope, setScope] = useState<Device['scope']>('client');
  const [revision, setRevision] = useState(0);
  const [issued, setIssued] = useState<(Device & { token: string })>();
  useEffect(() => {
    const controller = new AbortController();
    botApi.devices(controller.signal).then(devices => {
      if (!controller.signal.aborted) { setRows(devices || []); setError(''); }
    }).catch(reason => {
      if (!controller.signal.aborted) setError(botError(reason));
    });
    return () => controller.abort();
  }, [revision]);

  async function change(device?: Device) {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      if (device) {
        await botApi.revoke(device.id);
        if (issued?.id === device.id) setIssued(undefined);
        toast.show('已撤销设备令牌');
      } else {
        setIssued(await botApi.createDevice(name.trim(), scope));
        setName('');
        toast.show('已生成设备令牌');
      }
      setRevision(value => value + 1);
    } catch (reason) { setError(botError(reason)); }
    finally { setBusy(false); }
  }
  return <section className="provider-form space-y-4" aria-label="设备令牌">
    <h3>设备令牌</h3>
    {!rows && !error && <Skeleton className="h-16 w-full" />}
    {rows && <>
      {rows.length === 0 && <p className="muted">暂无设备。为每个客户端或助手单独生成令牌。</p>}
      {rows.map(device => <Row key={device.id} title={device.name} detail={scopes[device.scope] + ' · ' + device.id}>
        <ConfirmAction label="撤销令牌" disabled={busy} onConfirm={() => void change(device)}>
          「{device.name}」此后将无法使用该令牌访问本机。
        </ConfirmAction>
      </Row>)}
      {issued ? <div className="provider-form-fields">
        <label>请立即复制「{issued.name}」的{scopes[issued.scope]}令牌，关闭后无法再次查看
          <input type="password" autoComplete="off" readOnly value={issued.token} onFocus={e => e.target.select()} />
        </label>
        <div className="settings-actions">
          <Button onClick={async () => {
            try { await navigator.clipboard.writeText(issued.token); toast.show('已复制令牌'); }
            catch { setError('浏览器未允许复制，请授予剪贴板权限后重试。'); }
          }}>复制令牌</Button>
          <Button variant="ghost" onClick={() => setIssued(undefined)}>关闭令牌</Button>
        </div>
      </div> : <form className="provider-form-fields" onSubmit={event => { event.preventDefault(); if (name.trim()) void change(); }}>
        <label>设备名称<input required value={name} disabled={busy} placeholder="例如 我的手机" onChange={e => setName(e.target.value)} /></label>
        <label htmlFor="device-scope">用途</label>
        <Select id="device-scope" value={scope} options={Object.entries(scopes).map(([value, label]) => ({ value, label }))}
          disabled={busy} onChange={value => setScope(value as Device['scope'])} />
        <div><Button disabled={busy || !name.trim()}>{busy ? '正在处理…' : '生成令牌'}</Button></div>
      </form>}
    </>}
    {error && <p role="alert" className="settings-error">{error}<Button variant="ghost" onClick={() => setRevision(n => n + 1)}>重试</Button></p>}
  </section>;
}

function HostForm({ dispatch, busy, onSave }: {
  dispatch?: boolean; busy: boolean; onSave: (host: Host, token: string, workspace: string, capabilities: string) => Promise<boolean>;
}) {
  const [error, setError] = useState('');
  return <details>
    <summary className="cursor-pointer py-2 text-sm">{dispatch ? '关联执行主机' : '添加开发主机'}</summary>
    <form className="provider-form-fields" onSubmit={async event => {
      event.preventDefault();
      const form = event.currentTarget;
      const data = new FormData(form);
      const field = (key: string) => String(data.get(key) || '').trim();
      const url = hostOrigin(field('url'));
      if (!url || url === window.location.origin) return setError('请输入其他主机的 HTTPS 地址或本机回环地址，只填写协议、主机和端口。');
      const token = field('token');
      if (dispatch && !/^[!-~]+$/.test(token)) return setError('请填写执行主机的派发令牌。');
      setError('');
      const ok = await onSave({ url, id: field('id'), name: field('name') || new URL(url).host }, token, field('workspace'), field('capabilities'));
      if (ok) form.reset();
    }}>
      <label>主机地址<input name="url" type="url" required placeholder="https://host.example.com" /></label>
      <label>名称<input name="name" placeholder="默认使用主机地址" /></label>
      {dispatch ? <>
        <label>派发令牌<input type="password" name="token" required autoComplete="one-time-code" /></label>
        <label>工作区<input name="workspace" placeholder="目标主机上的项目路径" /></label>
        <label>能力说明<input name="capabilities" placeholder="例如 编译与测试" /></label>
      </> : <label>服务 ID（选作主助手时填写）<input name="id" placeholder="从目标主机的服务连接页复制" /></label>}
      {error && <p role="alert" className="settings-error">{error}</p>}
      <div><Button disabled={busy}>{busy ? '正在保存…' : dispatch ? '关联主机' : '保存主机'}</Button></div>
    </form>
  </details>;
}

export function BotSettings({ state }: { state: Hosts }) {
  const { config, mainId, hosts, saved, save, refresh, patch } = state;
  const toast = useToast();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  async function apply(action: () => Promise<void>) {
    if (busy) return false;
    setBusy(true);
    setError('');
    try {
      await action();
      toast.show('已更新主机设置');
      return true;
    } catch (reason) { setError(botError(reason)); return false; }
    finally { setBusy(false); }
  }
  function store(rows: Host[]) {
    const ok = save(rows);
    setError(ok ? '' : '无法保存主机，请检查浏览器存储权限。');
    if (ok) toast.show('已更新开发主机');
    return ok;
  }
  const options = hosts.filter(host => host.id).map(host => ({ value: host.id, label: host.name + ' · ' + new URL(host.url).host }));
  if (mainId && !state.main) options.push({ value: mainId, label: '未关联 · ' + mainId });
  return <div className="max-w-2xl space-y-4">
    <section className="provider-form" aria-label="开发主机">
      <h3>开发主机</h3>
      {saved.map(host => <Row key={host.url} title={host.name} detail={host.url}>
        <ConfirmAction label="移除主机" onConfirm={() => store(saved.filter(row => row.url !== host.url))}>
          将从此浏览器的切换列表移除「{host.name}」。远程任务会继续运行。
        </ConfirmAction>
      </Row>)}
      <HostForm busy={busy} onSave={async host => {
        if (hosts.some(row => row.url === host.url || (host.id && row.id === host.id))) {
          setError('主机地址或服务 ID 已存在。');
          return false;
        }
        return store([...saved, host]);
      }} />
    </section>
    <section aria-label="日常助手" className="provider-form space-y-4">
      <h3>日常助手</h3>
      {state.loading && <Skeleton className="h-16 w-full" />}
      {!!options.length && <div className="provider-form-fields">
        <label htmlFor="main-bot">主助手</label>
        <Select id="main-bot" value={mainId || ''} placeholder="选择主助手" disabled={busy || state.loading}
          options={options} onChange={main_id => void apply(() => patch({ main_id }))} />
        {mainId && !state.main && <small>请添加对应服务 ID 的开发主机或重新选择主助手。</small>}
      </div>}
      {config && <>
        <Row title={config.name} detail={'服务 ID · ' + config.id}>
          <Button disabled={busy} onClick={() => void apply(() => patch({ enabled: !config.enabled }))}>
            {config.enabled ? '停用助手' : '启用助手'}
          </Button>
        </Row>
        <form key={config.auto_fetch_mb} className="provider-form-fields" onSubmit={event => {
          event.preventDefault();
          const auto_fetch_mb = Number(new FormData(event.currentTarget).get('size'));
          void apply(() => patch({ auto_fetch_mb }));
        }}>
          <label>自动取回文件上限（MB）<input name="size" type="number" defaultValue={config.auto_fetch_mb} min="1" max="1024" required /></label>
          <div><Button disabled={busy}>保存上限</Button></div>
        </form>
        <h3>执行主机</h3>
        {config.peers.map(peer => <Row key={peer.id} title={peer.name}
          detail={[hostOrigin(peer.url), peer.workspace, peer.capabilities].filter(Boolean).join(' · ')}>
          <ConfirmAction label="解除关联" disabled={busy} onConfirm={() => void apply(async () => {
            await botApi.unlink(peer.id);
            await rememberApproval(peer.id);
            await refresh();
          })}>解除后，助手将无法向「{peer.name}」派发新任务。</ConfirmAction>
        </Row>)}
        <HostForm dispatch busy={busy} onSave={(host, token, workspace, capabilities) => apply(async () => {
          await botApi.link({ url: host.url, name: host.name, token, workspace, capabilities });
          await refresh();
        })} />
      </>}
      {(error || state.error) && <p role="alert" className="settings-error">{error || state.error}
        <Button variant="ghost" onClick={() => { setError(''); void refresh(); }}>重试</Button>
      </p>}
    </section>
    {loopback(window.location.hostname) ? <Devices /> : <p className="muted">请在主机本地的服务连接页生成和撤销设备令牌。</p>}
  </div>;
}
