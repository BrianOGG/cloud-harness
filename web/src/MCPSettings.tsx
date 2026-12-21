import { Button } from './components/ui/button';
import { useEffect, useState } from 'react';
import { errorText } from './format';
import { MCPConnectorForm } from './MCPConnectorForm';
import { SettingsAction, SettingsEmpty } from './SettingsEmpty';
import { ExtensionDiscovery } from './ExtensionDiscovery';
import { Icon } from './Icon';
import { mcpApi, type MCPForm, type MCPManagement, type MCPServer } from './mcpApi';

const states: Record<string, string> = { running: '已连接', failed: '连接失败', auth_required: '需要授权', disconnected: '已断开' };

function loadMCPSettings(signal?: AbortSignal) {
  return Promise.all([mcpApi.list(signal), mcpApi.management(signal)]);
}

export function MCPSettings() {
  const [servers, setServers] = useState<MCPServer[]>([]);
  const [error, setError] = useState('');
  const [listError, setListError] = useState('');
  const [loading, setLoading] = useState(true);
  const [working, setWorking] = useState(false);
  const [revision, setRevision] = useState(0);
  const busy = loading || working;
  const [query, setQuery] = useState('');
  const [discovering, setDiscovering] = useState(false);
  const [access, setAccess] = useState<MCPManagement>({ can_edit: false, can_edit_operator: false });
  const [editor, setEditor] = useState<{ initial: MCPForm; editing: boolean; operator: boolean }>();
  const [deleting, setDeleting] = useState('');
  const [notice, setNotice] = useState('');
  useEffect(() => {
    const abort = new AbortController();
    loadMCPSettings(abort.signal).then(([items, permissions]) => {
      if (!abort.signal.aborted) { setServers(items); setAccess(permissions); setListError(''); }
    })
      .catch((reason: unknown) => { if (!abort.signal.aborted) setListError(errorText(reason)); })
      .finally(() => { if (!abort.signal.aborted) setLoading(false); });
    return () => abort.abort();
  }, [revision]);
  useEffect(() => {
    if (busy || !window.__cloudHarnessDesktopToken) return;
    const controller = new AbortController();
    const refreshAfterLogin = () => {
      mcpApi.list(controller.signal).then(items => {
        if (!controller.signal.aborted) setServers(items);
      }).catch(() => { /* The manual refresh button also displays connection errors. */ });
    };
    window.addEventListener('focus', refreshAfterLogin);
    return () => {
      controller.abort();
      window.removeEventListener('focus', refreshAfterLogin);
    };
  }, [busy]);
  async function update(action?: () => Promise<unknown>) {
    setWorking(true); setError(''); setNotice('');
    try { await action?.(); }
    catch (reason) { setError(errorText(reason)); }
    setLoading(true);
    setRevision(value => value + 1);
    setWorking(false);
  }
  async function edit(s: MCPServer) {
    setWorking(true); setError(''); setNotice(''); setDeleting('');
    try {
      const initial = await mcpApi.configuration(s.name);
      setEditor({ initial, editing: true, operator: s.transport === 'stdio' || s.auth === 'token_env' });
    } catch (reason) { setError(errorText(reason)); }
    finally { setWorking(false); }
  }
  const empty = !servers.length && !editor && !error && !listError && !busy;
  const add = () => {
    setDeleting(''); setNotice(''); setError(''); setEditor({ initial: { name: '', readonly: false }, editing: false, operator: false });
  };
  if (discovering) return <ExtensionDiscovery kind="mcp" canEdit={access.can_edit} onClose={() => setDiscovering(false)}
    configure={(id, url) => {
      const name = (id.split('/').at(-1) || '').replace(/[^A-Za-z0-9_-]/g, '-').slice(0, 64);
      setDiscovering(false); setDeleting(''); setNotice(''); setError('');
      setEditor({ initial: { name, url, readonly: false }, editing: false, operator: false });
    }} />;
  return <section className="mcp-settings" aria-label="MCP 服务">
    {!editor && <div className="page-head"><h2>MCP 服务</h2><div className="settings-actions">
      <SettingsAction label="刷新状态" icon="refresh" disabled={busy} onClick={() => void update()} />
      {!empty && <>
        <SettingsAction label="发现 MCP" icon="globe" disabled={busy} onClick={() => setDiscovering(true)} />
        <SettingsAction label="添加 MCP 服务" icon="plus" disabled={busy || !access.can_edit} onClick={add} />
      </>}
    </div></div>}
    {error && <p role="alert" className="settings-error">{error}</p>}
    {listError && <p role="alert" className="settings-error">{listError}</p>}
    {notice && <p className="muted" role="status">{notice}</p>}
    {!busy && !error && !listError && !access.can_edit && <p className="muted">请从本机回环地址打开，或启用 HTTP 令牌后管理服务。</p>}
    {editor ? <MCPConnectorForm key={editor.editing ? 'edit:' + editor.initial.name : 'create'} {...editor} localEdit={access.can_edit_local} busy={busy} onCancel={() => { setEditor(undefined); setError(''); }}
      onSave={(value) => void update(async () => {
        await (editor.editing ? mcpApi.edit(value) : mcpApi.create(value));
        setEditor(undefined); setNotice('已保存配置。点击连接以读取工具列表。');
      })} /> : <>
    {!servers.length && !editor && !error && !listError && busy && <p className="muted" role="status">正在读取服务…</p>}
    {empty && <SettingsEmpty icon="plug" title="暂无 MCP 服务" description="连接 MCP 服务，让对话可以调用它提供的工具。">
      <Button variant="primary" disabled={!access.can_edit} onClick={add}><Icon name="plus" />添加 MCP 服务</Button>
      <Button variant="ghost" onClick={() => setDiscovering(true)}>发现 MCP</Button>
    </SettingsEmpty>}
    {servers.some((s) => s.tools?.length) && <div className="settings-toolbar"><input aria-label="搜索 MCP 工具" placeholder="搜索工具名称" type="search" value={query} onChange={(e) => setQuery(e.target.value)} /></div>}
    <ul className="provider-list">{servers.map((s, index) => {
      const matches = s.tools?.filter((name) => name.toLowerCase().includes(query.trim().toLowerCase())) || [];
      const operator = s.transport === 'stdio' || s.auth === 'token_env';
      const editable = access.can_edit && (!operator || access.can_edit_operator);
      const relocate = editable && access.can_edit_local && s.transport === 'stdio' && s.state === 'failed';
      return <li className="provider-card" key={s.name + index}>
        <div className="provider-heading"><strong>{s.name}</strong><span className={s.state === 'failed' ? 'settings-error' : 'muted'}>{states[s.state] || s.state}</span></div>
        <p className="muted">{s.transport === 'stdio' ? '本地 stdio' : 'Streamable HTTP'} · {s.readonly ? '只读' : '可写'}{s.auth === 'oauth' ? ' · OAuth' : s.auth === 'token_env' ? ' · 环境令牌' : ''}</p>
        {s.error && <p className="settings-error mcp-diagnostic">{s.error}</p>}
        {s.warnings?.map((warning, i) => <p className="muted mcp-diagnostic" key={i}>{warning}</p>)}
        {s.state === 'running' && !s.tools?.length && <p className="muted">此服务没有提供工具。</p>}
        {!!s.tools?.length && <details open={query ? true : undefined}><summary>工具列表（<span className="font-mono tabular-nums">{query ? matches.length + '/' : ''}{s.tools.length}</span>）</summary><MCPInventory key={query} names={matches} /></details>}
        <div className="settings-actions">
          <Button disabled={busy} onClick={() => void update(() => mcpApi.connect(s.name))}>{s.state === 'running' ? '重新连接' : '连接'}</Button>
          {s.state !== 'disconnected' && <Button disabled={busy} onClick={() => void update(() => mcpApi.disconnect(s.name))}>断开</Button>}
          {s.auth === 'oauth' && <Button disabled={busy} onClick={() => void update(async () => {
            const { url } = await mcpApi.authorize(s.name); window.location.assign(url);
          })}>{s.state === 'running' ? '重新授权' : '授权'}</Button>}
          {relocate ? <Button disabled={busy} variant="primary" onClick={() => void edit(s)}>重新选择可执行文件</Button> :
            <SettingsAction label="编辑配置" icon="sliders" disabled={busy || !editable} onClick={() => void edit(s)} />}
          <SettingsAction label="删除" icon="trash" disabled={busy || !editable} onClick={() => { setDeleting(s.name); setNotice(''); }} />
        </div>
        {operator && !editable && <p className="muted">此服务由本地配置管理。启用 HTTP 令牌后可修改只读设置或删除服务。</p>}
        {deleting === s.name && <div className="mcp-delete" role="group" aria-label="确认删除服务">
          <p>删除「{s.name}」将断开连接并移除已保存的配置。</p>
          <div className="settings-actions">
            <Button disabled={busy} onClick={() => void update(async () => {
              await mcpApi.remove(s.name); setDeleting(''); setNotice('已删除服务。');
            })}>确认删除</Button>
            <Button disabled={busy} onClick={() => setDeleting('')}>取消</Button>
          </div>
        </div>}
      </li>;
    })}</ul>
    </>}
  </section>;
}

function MCPInventory({ names }: { names: string[] }) {
  const [count, setCount] = useState(50);
  if (!names.length) return <p className="muted" role="status">没有匹配的工具。</p>;
  return <><ul className="mcp-inventory">{names.slice(0, count).map((name) => <li key={name}>{name}</li>)}</ul>
    {count < names.length && <Button onClick={() => setCount(count + 50)}>显示更多</Button>}</>;
}
