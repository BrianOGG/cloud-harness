import { Button } from './components/ui/button';
import { useState, type FormEvent } from 'react';
import type { MCPForm } from './mcpApi';
import { Select } from './components/ui/select';

type Props = {
  initial: MCPForm;
  editing: boolean;
  operator: boolean;
  // The desktop app lets its user set the local command; elsewhere it stays in operator configuration.
  localEdit?: boolean;
  busy: boolean;
  onSave: (form: MCPForm) => void;
  onCancel: () => void;
};

// Browser Location canonicalizes IP literals. Match ParseMCPEndpoint's HTTPS
// and loopback HTTP rules, including IPv4-mapped IPv6 loopback addresses.
function callbackForPage({ protocol, hostname, origin }: Location): string {
  const loopback = hostname === 'localhost' || hostname === '[::1]' ||
    /^127(?:\.\d{1,3}){3}$/.test(hostname) || /^\[::ffff:7f[\da-f]{2}:[\da-f]{1,4}\]$/.test(hostname);
  return protocol === 'https:' || (protocol === 'http:' && loopback)
    ? origin + '/v1/mcp/oauth/callback' : '';
}

export function MCPConnectorForm({ initial, editing, operator, localEdit, busy, onSave, onCancel }: Props) {
  const [name, setName] = useState(initial.name);
  const [url, setURL] = useState(initial.url || '');
  const localForm = !!localEdit && (!editing || initial.command !== undefined);
  const [local, setLocal] = useState(editing && localForm);
  const [command, setCommand] = useState(initial.command || '');
  const [args, setArgs] = useState(initial.args?.join('\n') || '');
  const [picking, setPicking] = useState(false);
  const picker = window.webkit?.messageHandlers?.workspaceExecutable;
  const [auth, setAuth] = useState(initial.oauth ? 'oauth' : 'none');
  const [issuer, setIssuer] = useState(initial.oauth?.issuer || '');
  const [client, setClient] = useState(initial.oauth?.client_id || '');
  const [scopes, setScopes] = useState(initial.oauth?.scopes?.join(' ') || '');
  const [readonly, setReadonly] = useState(initial.readonly);
  const currentCallback = callbackForPage(window.location);
  const registered = (editing && initial.oauth?.redirect_uri) || '';
  const [callback, setCallback] = useState(registered || currentCallback);
  const instructions = (local && !localForm) || (!local && auth === 'token_env');

  async function pick() {
    if (!picker || picking) return;
    setPicking(true);
    try {
      const chosen = await picker.postMessage(command.trim());
      if (chosen) setCommand(chosen);
    } catch { /* The panel was dismissed with the window; the typed path stays. */ }
    finally { setPicking(false); }
  }

  function submit(event: FormEvent) {
    event.preventDefault();
    if (instructions || busy) return;
    const form: MCPForm = { name: name.trim(), readonly };
    if (local) {
      form.command = command.trim();
      // Untouched arguments go back verbatim; the textarea cannot hold every value (an empty or multi-line argument).
      form.args = args === (initial.args?.join('\n') || '') ? initial.args || [] : args.split('\n').filter(Boolean);
    } else if (!operator) {
      form.url = url.trim();
      if (auth === 'oauth') form.oauth = { issuer: issuer.trim(), client_id: client.trim(), redirect_uri: callback, scopes: scopes.trim().split(/\s+/).filter(Boolean) };
    }
    onSave(form);
  }

  return <form className="mcp-form provider-form" onSubmit={submit}>
    <h3>{editing ? '编辑 MCP 服务' : '添加 MCP 服务'}</h3>
    <fieldset disabled={busy} className="provider-form-fields">
      {!editing && <label>连接方式<Select id="mcp-connection" menuLabel="连接方式" value={local ? 'stdio' : 'http'} onChange={(value) => setLocal(value === 'stdio')} options={[
        { value: 'http', label: '远程 URL' }, { value: 'stdio', label: localForm ? '本地命令（stdio）' : '本地命令（stdio，需运维配置）' },
      ]} /></label>}
      {local && localForm && <>
        <label>服务名称<input name="name" required maxLength={64} pattern="[A-Za-z0-9_\-]+" value={name} disabled={editing} onChange={(e) => setName(e.target.value)} placeholder="例如 local_docs" /></label>
        <label>可执行文件
          <span className="mcp-command-row">
            <input name="command" required value={command} onChange={(e) => setCommand(e.target.value)} placeholder="/opt/homebrew/bin/npx" spellCheck={false} autoCapitalize="off" autoCorrect="off" />
            {picker && <Button type="button" disabled={picking} onClick={() => void pick()}>{picking ? '选择中…' : '选择…'}</Button>}
          </span>
        </label>
        <small>填写绝对路径。从访达启动的应用不会读取终端的 PATH；所选程序所在目录会自动加入它的 PATH。</small>
        <label>参数（每行一个，可选）<textarea name="args" rows={3} value={args} onChange={(e) => setArgs(e.target.value)} placeholder={'-y\n@modelcontextprotocol/server-filesystem'} spellCheck={false} /></label>
      </>}
      {!local && <>
        <label>服务名称<input name="name" required maxLength={64} pattern="[A-Za-z0-9_\-]+" value={name} disabled={editing} onChange={(e) => setName(e.target.value)} placeholder="例如 docs" /></label>
        {!operator && <>
          <label>远程 MCP URL<input name="url" required type="url" value={url} onChange={(e) => setURL(e.target.value)} placeholder="https://example.com/mcp" /></label>
          <label>认证方式<Select id="mcp-auth" name="auth" menuLabel="认证方式" value={auth} onChange={setAuth} options={[
            { value: 'none', label: '无需认证' },
            { value: 'oauth', label: callback ? 'OAuth（公开客户端）' : 'OAuth（需要 HTTPS 或回环地址）', disabled: !callback },
            ...(!editing ? [{ value: 'token_env', label: '环境令牌（运维配置）' }] : []),
          ]} /></label>
          {auth === 'oauth' && <>
            <label>授权服务器 URL<input name="issuer" required type="url" value={issuer} onChange={(e) => setIssuer(e.target.value)} /></label>
            <label>公开客户端 ID<input name="client_id" required value={client} onChange={(e) => setClient(e.target.value)} /></label>
            <label>权限范围（空格分隔，可选）<input value={scopes} onChange={(e) => setScopes(e.target.value)} /></label>
            <label>注册时填写的回调地址<input readOnly value={callback} /></label>
            {registered && currentCallback && registered !== currentCallback && !window.__cloudHarnessDesktopToken &&
              <button type="button" className="link-button" onClick={() => setCallback(callback === registered ? currentCallback : registered)}>
                {callback === registered ? '使用当前 Web 地址' : '使用已登记的地址'}
              </button>}
          </>}
        </>}
      </>}
      {instructions ? <OperatorSetup local={local} /> : <>
        {operator && !local && <p className="muted">命令、参数和环境令牌绑定仅可在本地配置中修改。</p>}
        <label className="mcp-readonly"><input type="checkbox" checked={readonly} onChange={(e) => setReadonly(e.target.checked)} /> 此服务的所有工具均为只读</label>
        {readonly && <small>只读工具仍按审批策略执行。</small>}
        {editing && <small>保存后断开当前连接；重新连接后使用新配置。</small>}
      </>}
    </fieldset>
    <div className="settings-actions">
      {!instructions && <Button disabled={busy} variant="primary" type="submit">保存配置</Button>}
      <Button disabled={busy} type="button" onClick={onCancel}>{instructions ? '关闭' : '取消'}</Button>
    </div>
  </form>;
}

function OperatorSetup({ local }: { local: boolean }) {
  const example = local ? { name: 'local_docs', command: '/absolute/path/to/mcp-server', args: [] }
    : { name: 'docs', url: 'https://example.com/mcp', token_env: 'DOCS_MCP_TOKEN' };
  return <div className="mcp-operator">
    <strong>{local ? '由运维批准本地命令' : '由运维绑定令牌和地址'}</strong>
    <ol><li>在 CLOUD_HARNESS_CONFIG 指向的 JSON 文件中，将以下条目追加到 servers 数组。使用 mcp_servers 的配置可继续沿用该字段。</li>
      <li>{local ? '将示例路径替换为已审核的本地程序绝对路径，并按需填写参数。' : '填写受信任的目标地址，并在服务进程环境中设置对应令牌。'}</li>
      <li>使用此配置重新启动 cloud-harness serve，刷新后即可管理连接。</li></ol>
    <pre>{JSON.stringify(example, null, 2)}</pre>
  </div>;
}
