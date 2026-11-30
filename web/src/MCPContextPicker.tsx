import { useEffect, useState } from 'react';
import type { FormEvent } from 'react';
import { req } from './api';
import { Button } from './components/ui/button';
import { errorText } from './format';
import { mcpApi, type MCPServer } from './mcpApi';
import { dismissMCPTrigger, mcpTrigger, type MCPContextKind, type MCPInput } from './mcpDraft';
import { Select } from './components/ui/select';

type Entry = { id: string; name: string; description?: string; arguments?: { name: string; required?: boolean; description?: string }[] };
type PickerProps = { kind: MCPContextKind; attach: (input: MCPInput) => void; close: () => void; items: MCPInput[] };

function EntryPreview({ entry, endpoint, attach, items }: {
  entry: Entry; endpoint: string; attach: PickerProps['attach']; items: MCPInput[];
}) {
  const [input, setInput] = useState<MCPInput>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  async function read(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const fields = new FormData(event.currentTarget);
    const args = Object.fromEntries((entry.arguments || []).map(arg => [arg.name, fields.get(arg.name)]).filter(([, value]) => value !== ''));
    setBusy(true); setError(''); setInput(undefined);
    try {
      const result = await req<MCPInput>(endpoint, { method: 'POST', body: JSON.stringify({ id: entry.id, arguments: args }) });
      const bytes = new TextEncoder().encode([...items, result].map(item => item.text).join('')).byteLength;
      if (items.length >= 4 || bytes > 65536) throw Error('最多附加 4 项 MCP 内容，合计 64 KiB。');
      setInput(result);
    } catch (e) { setError(errorText(e)); }
    finally { setBusy(false); }
  }
  return <>
    {entry.description && <p>{entry.description}</p>}
    <form onSubmit={e => void read(e)} onChange={() => { setInput(undefined); setError(''); }}>
      <fieldset disabled={busy}>
        {entry.arguments?.map(arg => <label key={arg.name}>{arg.name}{arg.required && '（必填）'}
          <input name={arg.name} required={arg.required} maxLength={2048} placeholder={arg.description} /></label>)}
        <Button type="submit">{busy ? '正在读取…' : '读取预览'}</Button>
      </fieldset>
    </form>
    {error && <p role="alert">{error}</p>}
    {input && <><pre>{input.text}</pre><Button variant="primary" onClick={() => attach(input)}>附加到消息</Button></>}
  </>;
}

function Picker({ kind, items, attach, close }: PickerProps) {
  const [servers, setServers] = useState<MCPServer[]>();
  const [server, setServer] = useState('');
  const [entries, setEntries] = useState<Entry[]>();
  const [id, setID] = useState('');
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);
  const endpoint = '/v1/mcp/servers/' + encodeURIComponent(server) + '/context/' + kind;
  useEffect(() => {
    const controller = new AbortController();
    if (!server) {
      mcpApi.list(controller.signal).then(all => {
        if (!controller.signal.aborted) setServers(all.filter(s => s.state === 'running' && s[kind]));
      }).catch(e => { if (!controller.signal.aborted) setError(errorText(e)); });
    } else {
      req<Entry[]>(endpoint, { signal: controller.signal }).then(all => {
        if (!controller.signal.aborted) setEntries(all);
      }).catch(e => { if (!controller.signal.aborted) setError(errorText(e)); });
    }
    return () => controller.abort();
  }, [server, kind, endpoint, retry]);
  const entry = entries?.find(row => row.id === id);
  const label = kind === 'resources' ? '资源' : '模板';
  return <section className="skill-settings-form mcp-context-picker" aria-label={'选择 MCP ' + label}
    onKeyDown={e => { if (e.key === 'Escape') { e.preventDefault(); close(); } }}>
    <div className="skill-settings-actions"><strong>MCP {label}</strong><Button variant="ghost" onClick={close}>关闭</Button></div>
    {servers?.length === 0 ? <p role="status">没有提供{label}的已连接服务。</p> : servers &&
      <label>服务<Select menuLabel="服务" placeholder="选择服务" value={server} onChange={value => { setServer(value); setID(''); setEntries(undefined); setError(''); }} options={servers.map(s => ({ value: s.name, label: s.name, title: s.name }))} /></label>}
    {((!servers || server && !entries) && !error) && <p role="status">正在读取…</p>}
    {entries && (entries.length ? <label>{label}<Select menuLabel={label} placeholder={'选择' + label} value={id} onChange={setID} options={
      entries.map(row => ({ value: row.id, label: row.name + ' · ' + row.id, title: row.name + ' · ' + row.id }))
    } /></label> :
      <p role="status">此服务没有可选{label}。</p>)}
    {error && <div><p role="alert">{error}</p><Button onClick={() => { setError(''); setRetry(n => n + 1); }}>重试</Button></div>}
    {entry && <EntryPreview key={endpoint + id} entry={entry} endpoint={endpoint} attach={attach} items={items} />}
  </section>;
}

export function MCPContextPicker({ draft, changeDraft, items, changeItems, focus }: {
  draft: string; changeDraft: (value: string) => void; items: MCPInput[]; changeItems: (value: MCPInput[]) => void; focus: () => void;
}) {
  const kind = mcpTrigger(draft);
  function close() {
    changeDraft(dismissMCPTrigger(draft));
    focus();
  }
  return <>
    {!!items.length && <div className="skill-settings-actions" aria-label="已附加的 MCP 内容">
      {items.map((item, i) => <Button key={i} size="small" title={item.id} aria-label={'移除 ' + item.id}
        onClick={() => changeItems(items.filter((_, index) => index !== i))}>{item.server} · {item.id} ×</Button>)}
    </div>}
    {kind && <Picker key={kind} kind={kind} items={items} close={close} attach={item => { changeItems([...items, item]); close(); }} />}
  </>;
}
