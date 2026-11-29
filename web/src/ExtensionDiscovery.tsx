import { useEffect, useRef, useState, type ReactNode } from 'react';
import { req } from './api';
import { Button } from './components/ui/button';
import { errorText } from './format';
import { Icon } from './Icon';

type Entry = { name: string; version: string; description: string; source_url: string };
type Skill = Entry & { owner: string; slug: string };
type Server = Entry & { title: string; remotes: string[]; packages: string[]; notes?: string[] };
type Preview = { files: string[]; content?: string; reason?: string };
type Page = { items: (Skill | Server)[]; next_cursor?: string };
type Props = { onClose: () => void } & (
  { kind: 'skills'; renderImport: (content: string) => ReactNode } |
  { kind: 'mcp'; configure: (name: string, url: string) => void; canEdit: boolean }
);

function title(item: Skill | Server) {
  return 'title' in item ? item.title || item.name : item.name;
}

function identity(item: Skill | Server) {
  return 'owner' in item ? item.owner + '/' + item.slug : item.name;
}

function SkillPreview({ item, renderImport }: {
  item: Skill; renderImport: (content: string) => ReactNode;
}) {
  const [preview, setPreview] = useState<Preview>();
  const [error, setError] = useState('');
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    const params = new URLSearchParams({ owner: item.owner, slug: item.slug, version: item.version });
    req<Preview>('/v1/catalog/skills/preview?' + params, { signal: controller.signal })
      .then(result => { if (!controller.signal.aborted) { setPreview(result); setError(''); } })
      .catch(e => { if (!controller.signal.aborted) setError(errorText(e)); });
    return () => controller.abort();
  }, [item, attempt]);
  if (error) return <div><p role="alert">{error}</p><Button onClick={() => { setError(''); setAttempt(n => n + 1); }}>重试预览</Button></div>;
  if (!preview) return <p role="status">正在读取版本文件…</p>;
  if (preview.content) return renderImport(preview.content);
  return <div><p>{preview.reason || '此版本需要手动安装。'}</p>
    {!!preview.files.length && <details><summary>版本文件（{preview.files.length}）</summary>
      <pre>{preview.files.join('\n')}</pre></details>}</div>;
}

function SourceLink({ url }: { url: string }) {
  if (!url?.startsWith('https://')) return null;
  return <a href={url} target="_blank" rel="noreferrer">查看来源</a>;
}

export function ExtensionDiscovery(props: Props) {
  const skills = props.kind === 'skills';
  const source = skills ? 'ClawHub' : 'MCP Registry';
  const topics = skills ? ['Markdown', 'Git', '写作'] : ['Context7', 'GitHub', 'filesystem'];
  const [draft, setDraft] = useState('');
  const [search, setSearch] = useState<{ q: string; cursors: string[] }>(() => ({ q: topics[0], cursors: [] }));
  const [page, setPage] = useState<Page>();
  const [error, setError] = useState('');
  const [item, setItem] = useState<Skill | Server>();
  const selectedRow = useRef<string | undefined>(undefined);
  const list = useRef<HTMLDivElement>(null);
  const backButton = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    const controller = new AbortController();
    const params = new URLSearchParams({ q: search.q });
    const cursor = search.cursors.at(-1);
    if (cursor) params.set('cursor', cursor);
    req<Page>(`/v1/catalog/${props.kind}?${params}`, { signal: controller.signal })
      .then(result => { if (!controller.signal.aborted) { setPage(result); setError(''); } })
      .catch(e => { if (!controller.signal.aborted) { setPage(undefined); setError(errorText(e)); } });
    return () => controller.abort();
  }, [props.kind, search]);
  useEffect(() => {
    if (item) backButton.current?.focus();
    else if (selectedRow.current && list.current) {
      const row = Array.from(list.current.querySelectorAll('button')).find(el => el.dataset.key === selectedRow.current);
      row?.focus();
    }
  }, [item]);

  function run(q: string, cursors: string[] = []) {
    const term = q.trim();
    if (!term) return;
    selectedRow.current = undefined;
    setDraft(term); setPage(undefined); setError(''); setSearch({ q: term, cursors });
  }

  if (item) return <section className="catalog" aria-label="扩展详情">
    <Button variant="ghost" ref={backButton} onClick={() => setItem(undefined)}><Icon name="left" />返回结果</Button>
    <header className="catalog-detail"><h2>{title(item)}</h2>
      <div className="catalog-meta"><span>{identity(item)}</span><span>{item.version}</span><SourceLink url={item.source_url} /></div>
      {item.description && <p>{item.description}</p>}</header>
    {props.kind === 'skills' && 'owner' in item && (item.version
      ? <SkillPreview item={item} renderImport={props.renderImport} />
      : <p>目录未提供可导入的版本，请查看来源。</p>)}
    {props.kind === 'mcp' && 'remotes' in item && <div className="catalog-methods">
      {item.remotes.map(url => <div className="catalog-endpoint" key={url}><code>{url}</code>
        <Button variant="primary" disabled={!props.canEdit} onClick={() => props.configure(item.name, url)}>配置连接</Button></div>)}
      {!!item.packages.length && <p>本地安装包 · {item.packages.join('、')}。请按来源说明在本地配置。</p>}
      {item.notes?.map(note => <p key={note}>{note}</p>)}
      {!item.remotes.length && !item.packages.length && !item.notes?.length && <p>请查看来源了解配置方式。</p>}
      {!props.canEdit && !!item.remotes.length && <p>请从本机回环地址打开，或启用 HTTP 令牌后配置服务。</p>}
    </div>}
  </section>;

  return <section className="catalog" aria-label={skills ? '发现技能' : '发现 MCP 服务'}>
    <div className="page-head"><div><h2>{skills ? '发现技能' : '发现 MCP 服务'}</h2><p>{source}</p></div>
      <Button variant="ghost" onClick={props.onClose}><Icon name="left" />返回管理</Button></div>
    <form className="catalog-search" onSubmit={event => { event.preventDefault(); run(draft); }} role="search">
      <label><Icon name="search" /><input autoFocus aria-label={'搜索 ' + source} type="search" placeholder={skills ? '搜索技能名称或用途' : '搜索服务名称'} maxLength={80}
        value={draft} onChange={e => setDraft(e.target.value)} /></label>
      <Button type="submit" variant="primary" disabled={!draft.trim()}>搜索</Button></form>
    <div className="catalog-suggestions"><span>探索</span>{topics.map(term =>
      <Button key={term} size="small" variant="ghost" aria-pressed={search.q === term} onClick={() => run(term)}>{term}</Button>)}</div>
    {error && <div><p role="alert">{error}</p><Button onClick={() => run(search.q, search.cursors)}>重新搜索</Button></div>}
    {!page && !error && <p role="status">正在搜索 {source}…</p>}
    {page && <div ref={list} className="catalog-results" aria-label={search.q + ' 搜索结果'}>
      {!page.items.length && <p role="status">没有找到与「{search.q}」匹配的条目。</p>}
      {page.items.map(entry => <button type="button" className="catalog-result" key={identity(entry)} data-key={identity(entry)}
        onClick={() => { selectedRow.current = identity(entry); setItem(entry); }}>
        <span className="catalog-row-text"><strong>{title(entry)}</strong><small>{identity(entry)}{entry.version && ' · ' + entry.version}</small>
          {entry.description && <span>{entry.description}</span>}</span><Icon name="right" /></button>)}
      {(!!search.cursors.length || page.next_cursor) && <div className="catalog-pages">
        {!!search.cursors.length && <Button onClick={() => run(search.q, search.cursors.slice(0, -1))}>上一页</Button>}
        {page.next_cursor && <Button onClick={() => run(search.q, [...search.cursors, page.next_cursor!])}>下一页</Button>}
      </div>}
    </div>}
  </section>;
}
