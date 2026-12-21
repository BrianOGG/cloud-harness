import { Button } from './components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from './components/ui/popover';
import { useEffect, useMemo, useRef, useState } from 'react';
import { api } from './api';
import type { CatalogModel, CustomProvider, ProviderProtocol } from './api';
import { errorText } from './format';
import { Icon, type IconName } from './Icon';
import { ProjectMemories } from './ProjectMemory';
import { HostConnection } from './HostConnection';
import { BotSettings } from './BotSettings';
import type { Hosts } from './useHosts';
import { RemoteAccess } from './RemoteAccess';
import { SkillSettings } from './SkillSettings';
import { SkillSettingsContext, skillSettingsFor } from './skillSettingsApi';
import { MCPSettings } from './MCPSettings';
import { ModelUsage } from './ModelUsage';
import { ModelRoleSettings } from './ModelRoleSettings';
import { Observability } from './Observability';
import { TaskCenter } from './TaskCenter';
import { SettingsPanel } from './SettingsPanel';
import { SettingsEmpty } from './SettingsEmpty';
import { Select } from './components/ui/select';
import { Skeleton } from './components/ui/skeleton';
import { useToast } from './components/ui/toastContext';
import { EFFORT_VALUE_OPTIONS, MODALITY_OPTIONS, formatModalities, formatReasoningSpec, formatTokenLimit, hasAnySpec, isOtherModel, specSourceLabel } from './modelSpecs';

export type SettingsSection = '模型服务' | '模型用量' | '项目记忆' | '服务连接' | '远程连接' | 'Skills' | 'MCP 服务' | '观测' | '任务中心';

function ProviderActions({ disabled, refresh, remove }: { disabled: boolean; refresh: () => void; remove: () => void }) {
  const [open, setOpen] = useState(false);
  return <Popover open={open && !disabled} onOpenChange={setOpen}>
    <PopoverTrigger asChild>
      <Button type="button" variant="ghost" size="icon" disabled={disabled} title="更多操作"><Icon name="more" size={16} /><span className="sr-only">更多操作</span></Button>
    </PopoverTrigger>
    <PopoverContent align="end" className="w-40" aria-label="模型服务操作">
      <Button variant="ghost" className="w-full justify-start" onClick={() => { setOpen(false); refresh(); }}><Icon name="refresh" />刷新模型列表</Button>
      <hr className="my-1 border-border" />
      <Button variant="ghost" className="w-full justify-start text-destructive" onClick={() => { setOpen(false); remove(); }}><Icon name="trash" />删除</Button>
    </PopoverContent>
  </Popover>;
}

const navGroups: { heading: string; items: { value: SettingsSection; label: string; icon: IconName }[] }[] = [
  {
    heading: '模型',
    items: [
      { value: '模型服务', label: '模型服务', icon: 'provider' },
      { value: '模型用量', label: '模型用量', icon: 'chart' },
      { value: '项目记忆', label: '记忆中心', icon: 'bookmark' },
    ],
  },
  {
    heading: '扩展',
    items: [
      { value: 'Skills', label: '技能', icon: 'spark' },
      { value: 'MCP 服务', label: 'MCP 服务', icon: 'plug' },
    ],
  },
  {
    heading: '运行',
    items: [
      { value: '任务中心', label: '任务中心', icon: 'goal' },
      { value: '观测', label: '观测', icon: 'activity' },
    ],
  },
  {
    heading: '通用',
    items: [
      { value: '服务连接', label: '服务连接', icon: 'plug' },
      { value: '远程连接', label: '远程连接', icon: 'globe' },
    ],
  },
];
const protocolNames: Record<ProviderProtocol, string> = { openai: 'OpenAI 兼容', anthropic: 'Anthropic', gemini: 'Gemini' };

function serviceOrigin(base: string) {
  try { return new URL(base).origin; }
  catch { return undefined; }
}

export function Settings({ hosts, sessionId, workspace, connectionRevision = 0, section: controlledSection, onSectionChange, onModelsChanged, onConnected, onOpenRun, onBack }: {
  hosts?: Hosts;
  sessionId?: string;
  workspace?: string;
  section?: SettingsSection;
  onSectionChange?: (section: SettingsSection) => void;
  onModelsChanged: () => Promise<void>;
  connectionRevision?: number;
  onConnected?: () => void;
  onOpenRun?: (runId: string) => void;
  onBack: () => void;
}) {
  const [internalSection, setInternalSection] = useState<SettingsSection>(controlledSection ?? '模型服务');
  const projectSkills = useMemo(() => skillSettingsFor(
    sessionId ? { sessionId } : { draftWorkspace: workspace }, workspace,
  ), [sessionId, workspace]);
  const section = controlledSection ?? internalSection;
  const [search, setSearch] = useState('');
  const query = search.trim().toLowerCase();
  const groups = navGroups.map(group => ({
    ...group,
    items: group.items.filter(item => (item.label + item.value + group.heading + (item.value === 'Skills' ? '技能' : '')).toLowerCase().includes(query)),
  })).filter(group => group.items.length > 0);
  useEffect(() => {
    document.querySelector('.settings-nav-item.active')?.scrollIntoView?.({ block: 'nearest', inline: 'center' });
  }, [section]);
  const selectSection = (next: SettingsSection) => {
    setInternalSection(next);
    onSectionChange?.(next);
  };
  return <section className="settings-shell settings-page" aria-label="设置">
    <aside className="settings-nav-col">
      <div className="settings-nav-foot">
        <button type="button" className="link-button" onClick={onBack}>
          <Icon name="left" size={14} /><span>返回会话</span>
        </button>
      </div>
      <div className="settings-search">
        <Icon name="search" size={14} />
        <input placeholder="搜索设置" aria-label="搜索设置" value={search} onChange={event => setSearch(event.target.value)} />
        {search && <button type="button" aria-label="清除搜索" onClick={() => setSearch('')}><Icon name="close" /></button>}
      </div>
      <nav className="settings-nav" aria-label="设置类别">
        {!groups.length && <span role="status">没有匹配的设置</span>}
        {groups.map((group) => (
          <div key={group.heading} className="settings-nav-group">
            <h3>{group.heading}</h3>
            {group.items.map((item) => (
              <button
                key={item.value}
                type="button"
                className={`settings-nav-item${section === item.value ? ' active' : ''}`}
                aria-current={section === item.value ? 'page' : undefined}
                onClick={() => selectSection(item.value)}
              >
                <Icon name={item.icon} size={15} />
                <span>{item.label}</span>
              </button>
            ))}
          </div>
        ))}
      </nav>
    </aside>
    <div className="settings-content-col">
      <div className="settings-content-inner">
        <SettingsPanel active={section === '模型服务'}><ProviderSettings key={connectionRevision} onModelsChanged={onModelsChanged} /></SettingsPanel>
        <SettingsPanel active={section === '模型用量'}><ModelUsage /></SettingsPanel>
        <SettingsPanel active={section === '项目记忆'}><ProjectMemories /></SettingsPanel>
        <SettingsPanel active={section === '服务连接'}><HostConnection onConnected={() => onConnected?.()} /></SettingsPanel>
        {section === '服务连接' && hosts && <BotSettings key={connectionRevision} state={hosts} />}
        {section === '远程连接' && <RemoteAccess key={connectionRevision} />}
        <SettingsPanel active={section === 'Skills'}>
          <SkillSettingsContext.Provider value={projectSkills}>
            <SkillSettings key={projectSkills.url('skills')} />
          </SkillSettingsContext.Provider>
        </SettingsPanel>
        <SettingsPanel active={section === 'MCP 服务'}><MCPSettings /></SettingsPanel>
        <SettingsPanel active={section === '任务中心'}><TaskCenter onOpenRun={(runId) => onOpenRun?.(runId)} onOpenSkills={() => selectSection('Skills')} /></SettingsPanel>
        <SettingsPanel active={section === '观测'}><Observability onOpenRun={(runId) => onOpenRun?.(runId)} /></SettingsPanel>
      </div>
    </div>
  </section>;
}

function ProviderSettings({ onModelsChanged }: { onModelsChanged: () => Promise<void> }) {
  const toast = useToast();
  const [providers, setProviders] = useState<CustomProvider[]>([]);
  const [loading, setLoading] = useState(true);
  const [revision, setRevision] = useState(0);
  const [catalogRevision, setCatalogRevision] = useState(0);
  const [listError, setListError] = useState('');
  const [error, setError] = useState('');
  const [notice, setNotice] = useState('');
  const [query, setQuery] = useState('');
  const [searching, setSearching] = useState(false);
  const [editing, setEditing] = useState<CustomProvider | 'new' | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  const [removing, setRemoving] = useState(false);
  const [saving, setSaving] = useState(false);
  const mutating = saving || removing;
  const [checks, setChecks] = useState<Record<string, { busy?: boolean; error?: string; message?: string }>>({});
  useEffect(() => {
    let cancelled = false;
    api.listProviders().then(items => {
      if (!cancelled) { setProviders(items); setListError(''); }
    }).catch(reason => {
      if (!cancelled) setListError(errorText(reason));
    }).finally(() => { if (!cancelled) setLoading(false); });
    return () => { cancelled = true; };
  }, [revision]);
  const reload = () => {
    setCatalogRevision(value => value + 1);
    setLoading(true); setError(''); setListError(''); setChecks({});
    setRevision(value => value + 1);
  };
  const changed = async () => {
    reload();
    try { await onModelsChanged(); }
    catch (reason) { setError(errorText(reason)); }
  };
  const testConnection = async (id: string) => {
    setChecks((previous) => ({ ...previous, [id]: { busy: true } }));
    try {
      const result = await api.testProvider(id);
      const message = result.model_available ? '连接成功，模型已列出' : '连接成功，未列出此模型；请核对模型 ID';
      setChecks((previous) => ({ ...previous, [id]: { message } }));
      toast.show(message);
    } catch (reason) {
      setChecks((previous) => ({ ...previous, [id]: { error: errorText(reason) } }));
    }
  };
  const refreshCatalog = async (id: string) => {
    setChecks((previous) => ({ ...previous, [id]: { busy: true } }));
    try {
      const result = await api.refreshProviderModels(id);
      setCatalogRevision(value => value + 1);
      setProviders((previous) => previous.map((p) => p.id === id ? result : p));
      await onModelsChanged();
      setChecks((previous) => ({ ...previous, [id]: { message: '已刷新模型列表' } }));
    } catch (reason) {
      setChecks((previous) => ({ ...previous, [id]: { error: errorText(reason) } }));
    }
  };
  const moveKey = async (id: string) => {
    setChecks((previous) => ({ ...previous, [id]: { busy: true } }));
    try {
      const result = await api.moveProviderKeyToKeychain(id);
      setProviders((previous) => previous.map((p) => p.id === id ? result : p));
      setChecks((previous) => ({ ...previous, [id]: { message: '密钥已移入钥匙串，配置文件中的副本已清除' } }));
    } catch (reason) {
      setChecks((previous) => ({ ...previous, [id]: { error: errorText(reason) } }));
    }
  };
  const remove = async (id: string) => {
    setRemoving(true); setError(''); setNotice('');
    try {
      await api.deleteProvider(id);
      if (editing !== 'new' && editing?.id === id) setEditing(null);
      setDeleting(null);
      setNotice('已删除模型服务。');
      toast.show('已删除模型服务');
      await changed();
    } catch (reason) { setError(errorText(reason)); }
    finally { setRemoving(false); }
  };
  const filtered = providers.filter((p) => (p.name + ' ' + p.model).toLowerCase().includes(query.toLowerCase()));
  const empty = !loading && !error && !listError && !providers.length && !editing;
  const add = <Button type="button" variant={empty ? 'primary' : 'ghost'} size={empty ? 'default' : 'icon'} title="添加模型服务" disabled={mutating} onClick={() => { setEditing('new'); setNotice(''); }}>
    <Icon name="plus" size={16} /><span className={empty ? undefined : 'sr-only'}>添加模型服务</span>
  </Button>;
  return <section aria-label="模型服务设置">
    <div className="page-head"><h2>模型服务</h2><div className="settings-actions">
      {providers.length > 0 && <Button type="button" variant="ghost" size="icon" title="搜索模型服务" aria-label="搜索模型服务"
        aria-expanded={searching} onClick={() => { setSearching(!searching); setQuery(''); }}><Icon name="search" size={16} /></Button>}
      <Button type="button" variant="ghost" size="icon" title="刷新模型服务" disabled={loading || mutating} onClick={() => void reload()}><Icon name="refresh" size={16} /><span className="sr-only">刷新</span></Button>
      {!empty && add}
    </div></div>
    {providers.length > 0 && searching && <div className="settings-toolbar"><input type="search" autoFocus aria-label="搜索名称或模型" placeholder="搜索名称或模型" value={query} onChange={(event) => setQuery(event.target.value)}
      onKeyDown={event => { if (event.key === 'Escape') { event.stopPropagation(); setQuery(''); setSearching(false); } }} /></div>}
    {error && <p className="settings-error" role="alert">{error}</p>}
    {listError && <p className="settings-error" role="alert">{listError}</p>}
    {notice && <p role="status" className="settings-notice">{notice}</p>}
    {loading && <div className="space-y-3 py-3" role="status">
      <span className="sr-only">正在加载模型服务…</span>
      <Skeleton className="h-20 w-full rounded-lg" />
      <Skeleton className="h-20 w-full rounded-lg" />
    </div>}
    {empty && <SettingsEmpty compact icon="provider" title="还没有自定义模型服务" description="接入服务并启用模型后，就能在对话中切换模型。">{add}</SettingsEmpty>}
    {!loading && providers.length > 0 && filtered.length === 0 && <p>没有匹配的模型服务。</p>}
    {editing && <ProviderForm key={editing === 'new' ? 'new' : editing.id} provider={editing === 'new' ? undefined : editing} saving={mutating} onCancel={() => setEditing(null)} onSave={async (value) => {
      setSaving(true);
      try {
        await api.saveProvider(value);
        setEditing(null); setNotice('已保存。');
        toast.show('模型服务已保存');
        setChecks((previous) => { const next = { ...previous }; delete next[value.id]; return next; });
        await changed();
      } finally { setSaving(false); }
    }} />}
    <ul className="provider-list">
      {filtered.map((p) => {
        const enabledIds = [...new Set([...(p.models || []), ...(p.model ? [p.model] : [])])];
        const catalogMap = new Map((p.catalog || []).map((item) => [item.id, item]));
        return <li key={p.id} className="provider-card">
        <div className="provider-heading">
          <strong>{p.name}</strong>
          <div className="settings-actions">
            <Button type="button" variant="ghost" size="icon" title="编辑模型服务" disabled={mutating} onClick={() => { setEditing(p); setNotice(''); }}><Icon name="edit" size={16} /><span className="sr-only">编辑</span></Button>
            <Button type="button" variant="ghost" size="icon" title="连接检测" disabled={checks[p.id]?.busy || mutating} onClick={() => void testConnection(p.id)}><Icon name={checks[p.id]?.busy ? 'loading' : 'activity'} size={16} /><span className="sr-only">{checks[p.id]?.busy ? '处理中…' : '连接检测'}</span></Button>
            <ProviderActions disabled={mutating || !!checks[p.id]?.busy} refresh={() => void refreshCatalog(p.id)} remove={() => setDeleting(p.id)} />
          </div>
        </div>
        <dl className="provider-info">
          <div><dt>{protocolNames[p.protocol || 'openai']}</dt><dd>{p.base_url}</dd></div>
          <div><dt>密钥</dt><dd>{p.key_storage === 'keychain'
            ? (p.has_api_key ? '已配置 · 保存在钥匙串' : '钥匙串中的密钥不可读，请编辑后重新输入')
            : p.has_api_key ? (p.keychain_available ? '已配置 · 保存在配置文件' : '已配置') : '未配置'}
            {p.has_api_key && p.key_storage === 'file' && p.keychain_available &&
              <> <button type="button" className="link-button" disabled={checks[p.id]?.busy} onClick={() => void moveKey(p.id)}>移入钥匙串</button></>}
          </dd></div>
        </dl>
        {enabledIds.length > 0 && <details className="provider-other-models">
          <summary>已启用模型（{enabledIds.length}）</summary>
          <ul className="provider-enabled-models" aria-label="已启用模型规格">
          {enabledIds.map((id) => {
            const spec = catalogMap.get(id) || { id };
            return <li key={id} className="provider-enabled-model">
              <div className="provider-enabled-model-head">
                <strong>{spec.display_name || id}</strong>
                {spec.display_name && spec.display_name !== id && <code>{id}</code>}
                {id === p.model && <span className="chip">默认</span>}
              </div>
              <ModelSpecTags item={spec} />
            </li>;
          })}
          </ul>
        </details>}
        {checks[p.id]?.message && <p role="status">{checks[p.id].message}</p>}
        {checks[p.id]?.error && <p role="alert" className="settings-error">{checks[p.id].error}</p>}
        {deleting === p.id && <div className="provider-delete" role="group" aria-label="确认删除模型服务"><p>删除「{p.name}」？当前模型可能不可用，请重新选择。</p><div className="settings-actions"><Button type="button" disabled={mutating} onClick={() => setDeleting(null)}>取消</Button><Button type="button" variant="destructive" disabled={mutating} onClick={() => void remove(p.id)}>{removing ? '删除中…' : '确认删除'}</Button></div></div>}
      </li>;
      })}
    </ul>
    <ModelRoleSettings catalogRevision={catalogRevision} />
  </section>;
}

function ProviderForm({ provider, saving, onSave, onCancel }: { provider?: CustomProvider; saving: boolean; onSave: (value: Parameters<typeof api.saveProvider>[0]) => Promise<void>; onCancel: () => void }) {
  const form = useRef<HTMLFormElement>(null);
  const [name, setName] = useState(provider?.name || '');
  const [baseURL, setBaseURL] = useState(provider?.base_url || '');
  const [model, setModel] = useState(provider?.model || '');
  const [modelQuery, setModelQuery] = useState('');
  const [key, setKey] = useState('');
  const origin = serviceOrigin(baseURL);
  const needsNewKey = provider?.has_api_key && (!origin || origin !== serviceOrigin(provider.base_url));
  const keyRequired = !provider || Boolean(needsNewKey);
  const [protocol, setProtocol] = useState<ProviderProtocol>(provider?.protocol || 'openai');
  const [source, setSource] = useState<'auto' | 'manual'>(provider?.protocol_source || 'auto');
  const [catalog, setCatalog] = useState<CatalogModel[]>(provider?.catalog || []);
  const [fetchedAt, setFetchedAt] = useState(provider?.catalog_fetched_at);
  const [enabled, setEnabled] = useState<string[]>([...new Set([...(provider?.models || []), ...(provider?.model ? [provider.model] : [])])]);
  const [detecting, setDetecting] = useState(false);
  const [detected, setDetected] = useState(false);
  const [detectError, setDetectError] = useState('');
  const [alternatives, setAlternatives] = useState<ProviderProtocol[]>([]);
  const [editingSpec, setEditingSpec] = useState<string | null>(null);
  const [error, setError] = useState('');
  const generation = useRef({ version: 0 });
  const opened = useRef(false);
  useEffect(() => {
    const requests = generation.current;
    if (!opened.current) {
      form.current?.scrollIntoView({ block: 'nearest' });
      form.current?.querySelector('input')?.focus({ preventScroll: true });
      opened.current = true;
    }
    return () => { requests.version++; setDetecting(false); };
  }, []);
  const invalidate = () => { generation.current.version++; setDetected(false); setDetecting(false); setDetectError(''); setAlternatives([]); };
  const upsertCatalogItem = (updated: CatalogModel) => {
    setCatalog((previous) => {
      const idx = previous.findIndex((item) => item.id === updated.id);
      if (idx >= 0) {
        const next = [...previous];
        next[idx] = updated;
        return next;
      }
      return [...previous, updated];
    });
  };
  const enrichModelID = (id: string, force = false) => {
    const identity = generation.current.version;
    void api.enrichModels({
      base_url: baseURL || undefined,
      protocol,
      models: [{ id }],
    }).then((res) => {
      if (identity !== generation.current.version) return;
      const found = res.models?.find((item) => item.id === id);
      if (!found) return;
      setCatalog((previous) => {
        const idx = previous.findIndex((item) => item.id === id);
        if (idx >= 0) {
          if (!force && previous[idx].spec_source === 'manual') return previous;
          const next = [...previous];
          next[idx] = found;
          return next;
        }
        return [...previous, found];
      });
    }).catch(() => undefined);
  };
  const detect = async () => {
    if (!origin || (!key && keyRequired) || saving) return;
    const identity = ++generation.current.version;
    setDetecting(true); setDetectError('');
    try {
      const result = await api.detectProvider({ base_url: baseURL, ...(key ? { api_key: key } : provider ? { provider_id: provider.id } : {}), ...(source === 'manual' ? { protocol } : {}) });
      if (identity !== generation.current.version) return;
      setProtocol(result.protocol);
      setCatalog((previous) => {
        const manual = new Map(previous.filter((item) => item.spec_source === 'manual').map((item) => [item.id, item]));
        return result.models.map((item) => manual.get(item.id) ?? item);
      });
      setFetchedAt(result.fetched_at); setDetected(true); setAlternatives(result.alternatives || []);
      const first = result.models.find((item) => !isOtherModel(item));
      if (!model && first) { setModel(first.id); setEnabled((previous) => [...new Set([...previous, first.id])]); }
    } catch (reason) { if (identity === generation.current.version) setDetectError(`${errorText(reason)}。可手填模型名并保存。`); }
    finally { if (identity === generation.current.version) setDetecting(false); }
  };
  const choices: CatalogModel[] = [...new Map<string, CatalogModel>([...enabled.map((id) => ({ id })), ...(model ? [{ id: model }] : []), ...catalog].map((item) => [item.id, item] as [string, CatalogModel])).values()];
  const filteredChoices = choices.filter((item) => (item.id + ' ' + (item.display_name || '')).toLowerCase().includes(modelQuery.trim().toLowerCase()));
  const visibleChoices = filteredChoices.filter((item) => !isOtherModel(item));
  const otherChoices = filteredChoices.filter((item) => isOtherModel(item));
  const addModel = () => {
    const id = modelQuery.trim();
    if (!id || id.length > 200) return;
    const existing = catalog.find((item) => item.id === id);
    if (existing && isOtherModel(existing)) { setError('该模型不是对话模型，无法启用。'); return; }
    generation.current.version++; setDetecting(false); setError('');
    setEnabled((previous) => [...new Set([...previous, id])]);
    if (!model) setModel(id);
    setModelQuery('');
    if (!existing || !hasAnySpec(existing)) {
      enrichModelID(id);
    }
  };
  const renderModel = (item: CatalogModel) => {
    const nonChat = isOtherModel(item);
    const isEnabled = enabled.includes(item.id) || item.id === model;
    const specOpen = editingSpec === item.id;
    return <div className="provider-model-entry" key={item.id}>
      <div className="provider-model-row" data-model-id={item.id}>
        <label title={item.id}><input className="model-choice" type="checkbox" aria-label={`启用 ${item.id}`} checked={isEnabled} disabled={nonChat || item.id === model} onChange={(event) => {
          if (nonChat) return;
          generation.current.version++; setDetecting(false);
          setEnabled((previous) => event.target.checked ? [...new Set([...previous, item.id])] : previous.filter((id) => id !== item.id));
          if (!event.target.checked && editingSpec === item.id) setEditingSpec(null);
          if (event.target.checked && !model) setModel(item.id);
        }} /><span className="provider-model-main"><span className="provider-model-title">{item.display_name || item.id}{item.display_name && item.display_name !== item.id && <small>{item.id}</small>}{nonChat && <small>非对话模型，不可启用</small>}</span><ModelSpecTags item={item} compact /></span></label>
        <div className="provider-model-controls">
          {isEnabled && !nonChat && <button type="button" className="ghost-button model-spec-toggle" aria-expanded={specOpen} aria-label={`配置 ${item.id} 规格`} onClick={() => setEditingSpec(specOpen ? null : item.id)}>规格</button>}
          <label className="provider-model-default"><input className="model-choice" type="radio" name="default-model" aria-label={`默认模型 ${item.id}`} checked={item.id === model} disabled={!isEnabled || nonChat} onChange={() => { if (nonChat) return; generation.current.version++; setDetecting(false); setModel(item.id); }} />默认</label>
        </div>
      </div>
      {isEnabled && !nonChat && specOpen && <ModelSpecEditor item={item} onChange={upsertCatalogItem} onReset={() => enrichModelID(item.id, true)} />}
    </div>;
  };
  return <form ref={form} className="provider-form" aria-label={provider ? '编辑模型服务' : '添加模型服务'} onSubmit={async (event) => {
    event.preventDefault();
    if (saving || (!key && keyRequired)) return;
    const chatEnabled = enabled.filter((id) => {
      const item = catalog.find((entry) => entry.id === id);
      return !item || !isOtherModel(item);
    });
    if (!model || !chatEnabled.includes(model)) {
      const defaultItem = catalog.find((item) => item.id === model);
      setError(defaultItem && isOtherModel(defaultItem) ? '默认模型不是对话模型，请选择对话模型。' : '请先勾选模型并设为默认。');
      return;
    }
    generation.current.version++; setDetecting(false); setError('');
    try {
      await onSave({ id: provider?.id || crypto.randomUUID(), name, base_url: baseURL, model, protocol, protocol_source: source, models: [...new Set([model, ...chatEnabled])], catalog, ...(fetchedAt ? { catalog_fetched_at: fetchedAt } : {}), ...(key ? { api_key: key } : {}) });
      setKey('');
    } catch (reason) { setError(errorText(reason)); }
  }}>
    <h3>{provider ? '编辑模型服务' : '添加模型服务'}</h3>
    <fieldset className="provider-form-fields m-0 mb-4 min-w-0 border-0 p-0" disabled={saving}>
      <label htmlFor="provider-name">显示名称<input id="provider-name" value={name} maxLength={100} required onChange={(event) => setName(event.target.value)} /></label>
      <label htmlFor="provider-url">Base URL<input id="provider-url" type="url" title="仅支持 HTTPS 或本机回环 HTTP" value={baseURL} required placeholder="https://api.example.com/v1" onChange={(event) => {
        invalidate();
        if (origin && serviceOrigin(event.target.value) !== origin) setKey('');
        setBaseURL(event.target.value); setCatalog([]); setFetchedAt(undefined);
      }} onBlur={() => void detect()} /></label>
      <label htmlFor="provider-key">API key<input id="provider-key" type="password" autoComplete="new-password" value={key} required={keyRequired} placeholder={needsNewKey ? '服务来源已更改，请输入新密钥' : provider?.has_api_key ? '已保存；留空保留原值' : keyRequired ? '输入 API key' : '可留空'} onChange={(event) => { invalidate(); setKey(event.target.value); }} onBlur={() => void detect()} /></label>
      <div className="settings-actions provider-protocol"><label htmlFor="provider-protocol">协议<Select compact id="provider-protocol" menuLabel="协议" title={alternatives.length ? `该服务也兼容 ${alternatives.map((item) => protocolNames[item]).join('、')}；可手动更改` : '可手动更改自动识别结果'} value={protocol} onChange={(value) => { invalidate(); setProtocol(value as ProviderProtocol); setSource('manual'); setCatalog([]); setFetchedAt(undefined); }} options={Object.entries(protocolNames).map(([value, label]) => ({ value, label }))} /></label><Button type="button" title="识别协议并读取模型目录" disabled={detecting || saving || !origin || (!key && keyRequired)} onClick={() => void detect()}>{detecting ? '识别中…' : '识别'}</Button>{detected && <span role="status">{source === 'auto' ? '已识别' : '已选择'}：{protocolNames[protocol]}</span>}</div>
      <div className="provider-model-picker" role="group" aria-label="模型列表">
        <div className="provider-model-search"><label htmlFor="provider-model-search">模型<input id="provider-model-search" type="search" placeholder="搜索名称或输入模型 ID" value={modelQuery} maxLength={200} onChange={(event) => setModelQuery(event.target.value)} onKeyDown={(event) => { if (event.key === 'Enter') { event.preventDefault(); addModel(); } }} /></label><Button type="button" disabled={!modelQuery.trim()} onClick={addModel}>添加并勾选</Button></div>
        <div className="provider-model-list">
          {visibleChoices.map(renderModel)}
          {otherChoices.length > 0 && <details className="provider-other-models"><summary>其他（{otherChoices.length}）</summary>{otherChoices.map(renderModel)}</details>}
          {filteredChoices.length === 0 && <p className="muted">{modelQuery ? '没有匹配的模型，可添加此 ID。' : '识别模型目录或输入模型 ID 添加。'}</p>}
        </div>
      </div>
    </fieldset>
    {detectError && <p role="status" className="settings-error">{detectError}</p>}
    {error && <p role="alert" className="settings-error">{error}</p>}
    <div className="settings-actions"><Button type="submit" variant="primary" disabled={saving}>{saving ? '保存中…' : '保存模型服务'}</Button><Button type="button" disabled={saving} onClick={onCancel}>取消</Button></div>
  </form>;
}

function ModelSpecTags({ item, compact }: { item: CatalogModel; compact?: boolean }) {
  const ctx = formatTokenLimit(item.context_window);
  const out = formatTokenLimit(item.max_output_tokens);
  const modalities = formatModalities(item.input_modalities);
  const reasoning = formatReasoningSpec(item);
  const source = specSourceLabel(item.spec_source);
  if (!ctx && !out && modalities.length === 0 && !reasoning && !source) return null;
  return <div className={`model-spec-tags${compact ? ' compact' : ''}`}>
    {ctx && <span className="spec-pill mono">{ctx} 上下文</span>}
    {out && <span className="spec-pill mono">{out} 输出</span>}
    {modalities.map((label) => <span key={label} className="spec-pill">{label}</span>)}
    {reasoning && <span className={`spec-pill${item.thinking === 'supported' ? ' accent' : ' muted'}`}>{reasoning}</span>}
    {source && <span className="spec-source" title={`规格来源：${source}`}>{source}</span>}
  </div>;
}

function ModelSpecEditor({ item, onChange, onReset }: {
  item: CatalogModel;
  onChange: (next: CatalogModel) => void;
  onReset: () => void;
}) {
  const modalities = new Set(item.input_modalities || []);
  const reasoningMode = item.thinking === 'unsupported'
    ? 'unsupported'
    : item.thinking === 'supported'
      ? (item.reasoning_type === 'toggle' ? 'toggle' : 'effort')
      : 'unknown';
  const effortValues = new Set(item.reasoning_values || []);
  const update = (patch: Partial<CatalogModel>) => onChange({ ...item, ...patch, spec_source: 'manual' });
  const parseTokens = (raw: string) => {
    const cleaned = raw.replace(/[,\s_]/g, '');
    if (!cleaned) return undefined;
    const value = Number.parseInt(cleaned, 10);
    return Number.isFinite(value) && value > 0 ? Math.min(value, 100_000_000) : undefined;
  };
  const toggleModality = (mod: string) => {
    const next = new Set(modalities);
    next.add('text');
    if (next.has(mod)) next.delete(mod);
    else next.add(mod);
    update({ input_modalities: [...next] });
  };
  const changeReasoningMode = (mode: string) => {
    if (mode === 'unsupported') update({ thinking: 'unsupported', reasoning_type: undefined, reasoning_values: undefined });
    else if (mode === 'toggle') update({ thinking: 'supported', reasoning_type: 'toggle', reasoning_values: undefined });
    else if (mode === 'effort') update({ thinking: 'supported', reasoning_type: 'effort', reasoning_values: item.reasoning_values?.length ? item.reasoning_values : ['low', 'medium', 'high'] });
    else update({ thinking: 'unknown', reasoning_type: undefined, reasoning_values: undefined });
  };
  const toggleEffortValue = (val: string) => {
    const next = new Set(effortValues);
    if (next.has(val)) next.delete(val);
    else next.add(val);
    const ordered = EFFORT_VALUE_OPTIONS.map((o) => o.id).filter((id) => next.has(id));
    update({ thinking: 'supported', reasoning_type: 'effort', reasoning_values: ordered.length ? ordered : undefined });
  };
  return <div className="model-spec-editor" role="group" aria-label={`${item.id} 模型规格配置`}>
    <div className="model-spec-editor-head">
      <strong>模型规格</strong>
      {item.spec_source && <span className="spec-source">来源：{specSourceLabel(item.spec_source)}</span>}
      <button type="button" className="ghost-button" onClick={onReset}><Icon name="refresh" size={14} />重新匹配</button>
    </div>
    <div className="model-spec-limits">
      <label>
        <span>上下文窗口{item.context_window ? ` (${formatTokenLimit(item.context_window)})` : ''}</span>
        <input type="number" min={0} max={100000000} step={1024} placeholder="例如 200000" value={item.context_window || ''} onChange={(e) => update({ context_window: parseTokens(e.target.value) })} />
      </label>
      <label>
        <span>最大输出{item.max_output_tokens ? ` (${formatTokenLimit(item.max_output_tokens)})` : ''}</span>
        <input type="number" min={0} max={100000000} step={1024} placeholder="例如 65536" value={item.max_output_tokens || ''} onChange={(e) => update({ max_output_tokens: parseTokens(e.target.value) })} />
      </label>
    </div>
    <div className="model-spec-row">
      <span className="model-spec-label">输入模态</span>
      <div className="model-spec-chips">
        {MODALITY_OPTIONS.map((opt) => (
          <button key={opt.id} type="button" className={`spec-toggle${modalities.has(opt.id) ? ' active' : ''}`} aria-pressed={modalities.has(opt.id)} onClick={() => toggleModality(opt.id)}>
            {opt.label}
          </button>
        ))}
      </div>
    </div>
    <div className="model-spec-row">
      <span className="model-spec-label">思考能力</span>
      <div className="model-spec-chips">
        {([
          ['unknown', '自动'],
          ['unsupported', '不支持'],
          ['toggle', '开关'],
          ['effort', '多档位'],
        ] as const).map(([val, label]) => (
          <button key={val} type="button" className={`spec-toggle${reasoningMode === val ? ' active' : ''}`} aria-pressed={reasoningMode === val} onClick={() => changeReasoningMode(val)}>
            {label}
          </button>
        ))}
      </div>
    </div>
    {reasoningMode === 'effort' && <div className="model-spec-row">
      <span className="model-spec-label">思考档位</span>
      <div className="model-spec-chips">
        {EFFORT_VALUE_OPTIONS.map((opt) => (
          <button key={opt.id} type="button" className={`spec-toggle${effortValues.has(opt.id) ? ' active' : ''}`} aria-pressed={effortValues.has(opt.id)} onClick={() => toggleEffortValue(opt.id)}>
            {opt.label}
          </button>
        ))}
      </div>
    </div>}
  </div>;
}
