import { useEffect, useRef, useState, type FormEvent } from 'react';
import { ApiError, api } from './api';
import type { ModelOption, ModelRole, ModelRoleConfig, ModelRoles } from './api';
import { errorText } from './format';
import { Icon } from './Icon';
import { SettingsEmpty } from './SettingsEmpty';
import { Button } from './components/ui/button';
import { Select, type SelectOption } from './components/ui/select';
import { Skeleton } from './components/ui/skeleton';
import { useToast } from './components/ui/toastContext';
import { Popover, PopoverContent, PopoverTrigger } from './components/ui/popover';
import { ModelPickerList } from './ModelPicker';

const roleDefinitions: { key: ModelRole; label: string; description: string }[] = [
  { key: 'executor', label: '执行器', description: '处理工具调用与代码修改等执行任务。' },
  { key: 'fast', label: '快速任务', description: '处理轻量、低延迟任务。' },
  { key: 'planner', label: '规划器', description: '制定计划并拆分复杂任务。' },
];

const unconfiguredOption: SelectOption = { value: '', label: '未配置' };

function isUnconfigured(roles: ModelRoles) {
  return roleDefinitions.every(({ key }) => !roles[key].model_id && !roles[key].fallback_model_id);
}

function sameProvider(left: ModelOption, right: ModelOption) {
  if (left.provider_id || right.provider_id) return Boolean(left.provider_id) && left.provider_id === right.provider_id;
  return left.provider === right.provider;
}

function compatible(models: ModelOption[], primary: string) {
  const model = models.find(item => item.id === primary);
  return model ? models.filter(item => item.id !== primary && sameProvider(model, item)) : [];
}

function normalizeRole(models: ModelOption[], role: ModelRoleConfig): ModelRoleConfig {
  const resolve = (id: string) => id ? models.find(m => m.id === id) ?? models.find(m => m.legacy_id === id) : undefined;
  const primary = resolve(role.model_id)?.id ?? role.model_id;
  const backup = resolve(role.fallback_model_id)?.id;
  return { model_id: primary, fallback_model_id: backup && compatible(models, primary).some(m => m.id === backup) ? backup : '' };
}

function RolePicker({ id, label, value, models, saving, onChange }: {
  id: string; label: string; value: string; models: ModelOption[]; saving: boolean; onChange: (id: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const disabled = saving || !models.length;
  const labels = models.map(m => {
    const prefix = `${m.provider_name || m.provider} · `;
    return m.display_name || (m.name.startsWith(prefix) ? m.name.slice(prefix.length) : m.name) || m.model || m.id;
  });
  const counts = new Map<string, number>();
  for (const label of labels) counts.set(label, (counts.get(label) ?? 0) + 1);
  const options: SelectOption[] = models.map((m, i) => ({
    value: m.id, label: counts.get(labels[i]) === 1 ? labels[i] : `${labels[i]} · ${m.provider_name || m.provider || m.id}`, title: m.name,
  }));
  const selected = models.find(m => m.id === value);
  const unavailable = `${value}（已不可用）`;
  if (value && !selected) options.push({ value, label: unavailable, disabled: true });
  if (models.length < 8) return <Select id={id} ariaLabel={label} menuLabel={label.replace(' ', '')} value={value}
    options={options} emptyOption={unconfiguredOption} placeholder="未配置" disabled={disabled} onChange={onChange} />;
  const name = options.find(option => option.value === value)?.label || '未配置';
  return <Popover open={open} onOpenChange={setOpen}>
    <PopoverTrigger asChild>
      <button type="button" className="select-trigger" id={id} aria-label={`${label}：${name}`} data-value={value} title={name} disabled={disabled}>
        <span className="select-trigger-label">{name}</span><Icon name="down" />
      </button>
    </PopoverTrigger>
    <PopoverContent className="role-model-list" aria-label={label}>
      <ModelPickerList models={models} selectedModel={selected} ariaLabel={label} allowEmpty
        onChange={next => { setOpen(false); onChange(next); }} />
    </PopoverContent>
  </Popover>;
}

export function ModelRoleSettings({ catalogRevision = 0 }: { catalogRevision?: number }) {
  const toast = useToast();
  const [models, setModels] = useState<ModelOption[]>([]);
  const [draft, setDraft] = useState<ModelRoles | null>(null);
  const [revision, setRevision] = useState(0);
  const [loaded, setLoaded] = useState<{ revision: number; catalogRevision: number }>();
  const loading = loaded?.revision !== revision || loaded.catalogRevision !== catalogRevision;
  const loadedRevision = useRef<number | null>(null);
  const [loadError, setLoadError] = useState('');
  const [saveError, setSaveError] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let cancelled = false;
    const refreshOnly = loadedRevision.current === revision;
    Promise.all([api.listModels(), refreshOnly ? null : api.getModelRoles()]).then(([modelItems, roles]) => {
      if (cancelled) return;
      loadedRevision.current = revision;
      setLoadError('');
      setModels(modelItems);
      setDraft(current => {
        const source = roles ?? current;
        if (!source) return null;
        const next = { ...source };
        for (const { key } of roleDefinitions) next[key] = normalizeRole(modelItems, source[key]);
        return next;
      });
      if (roles && roleDefinitions.some(({ key }) => roles[key].fallback_model_id && !normalizeRole(modelItems, roles[key]).fallback_model_id)) {
        toast.show('已清除不兼容的备用模型，请核对后保存');
      }
    }).catch((reason) => {
      if (!cancelled) setLoadError(errorText(reason));
    }).finally(() => {
      if (!cancelled) setLoaded({ revision, catalogRevision });
    });
    return () => { cancelled = true; };
  }, [revision, catalogRevision, toast]);

  const retry = () => {
    setLoadError('');
    setSaveError('');
    setRevision((value) => value + 1);
  };
  const updateRole = (role: ModelRole, field: keyof ModelRoleConfig, value: string) => {
    if (!draft) return;
    const next = normalizeRole(models, { ...draft[role], [field]: value });
    if (field === 'model_id' && draft[role].fallback_model_id && !next.fallback_model_id) toast.show('已清除不兼容的备用模型');
    setDraft({ ...draft, [role]: next });
    setSaveError('');
  };
  const missingPrimary = draft && roleDefinitions.some(({ key }) => draft[key].model_id && !models.some(m => m.id === draft[key].model_id));
  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!draft || saving || missingPrimary) return;
    setSaving(true);
    setSaveError('');
    try {
      const updated = await api.saveModelRoles(draft);
      setDraft(updated);
      toast.show('角色路由已保存');
    } catch (reason) {
      if (reason instanceof ApiError && reason.status === 409) {
        let message = '角色路由配置版本冲突，请重新加载最新配置后重试。';
        try {
          const latest = await api.getModelRoles();
          setDraft((current) => current ? { ...current, version: latest.version } : latest);
          message = `角色路由配置已被其他页面更新。已加载最新版本（v${latest.version}），请核对后重新保存。`;
        } catch {
          // Keep the conflict actionable even when refreshing the latest version fails.
        }
        setSaveError(message);
      } else if (reason instanceof ApiError && reason.status === 400) {
        setSaveError(`模型 ID 无效，请从列表重新选择。${errorText(reason)}`);
      } else {
        setSaveError(`保存角色路由失败：${errorText(reason)}`);
      }
    } finally {
      setSaving(false);
    }
  };

  return <section className="model-role-settings mt-6" aria-label="模型角色路由" aria-busy={loading || saving}>
    <div className="mb-4 space-y-1">
      <h3 className="text-base font-medium" title="主模型和备用模型需来自同一服务商。未配置时沿用当前对话的模型。">角色路由</h3>
    </div>
    {loading && <div className="space-y-4" role="status">
      <span className="sr-only">正在加载角色路由与模型列表…</span>
      {roleDefinitions.map(({ key }) => <div key={key} className="space-y-3 py-4">
        <Skeleton className="h-4 w-32" />
        <div className="grid gap-3 md:grid-cols-2"><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /></div>
      </div>)}
    </div>}
    {!loading && loadError && <div className="rounded-md border border-destructive/40 bg-destructive/5 p-4" role="alert">
      <p className="mb-3 text-sm text-destructive">角色路由加载失败：{loadError}</p>
      <Button type="button" variant="outline" onClick={retry}><Icon name="retry" size={16} />重试</Button>
    </div>}
    {!loading && !loadError && models.length === 0 && <SettingsEmpty compact icon="provider" title="还没有可分配的模型" description="请先启用模型。">
      <Button type="button" variant="outline" onClick={retry}><Icon name="refresh" size={16} />刷新模型列表</Button>
    </SettingsEmpty>}
    {!loading && !loadError && models.length > 0 && draft && <form aria-label="模型角色路由配置" onSubmit={(event) => void save(event)}>
      {isUnconfigured(draft) && <p role="status" className="sr-only">尚未配置角色路由；留空表示不指定模型。</p>}
      <fieldset className="m-0 min-w-0 border-0 p-0" disabled={saving}>
        <div className="role-line text-xs text-muted-foreground" aria-hidden="true">
          <span /><span>主模型</span><span title="须与主模型来自同一服务商">备用模型</span>
        </div>
        {roleDefinitions.map(({ key, label, description }) => <div key={key} className="role-line" role="group" aria-label={`${label}（${key}）`}>
          <h4 className="text-sm font-medium" title={description}>{label}</h4>
          <RolePicker id={`model-role-${key}-model`} label={`${label} 主模型`} value={draft[key].model_id} models={models} saving={saving} onChange={value => updateRole(key, 'model_id', value)} />
          <RolePicker id={`model-role-${key}-fallback`} label={`${label} 备用模型`} value={draft[key].fallback_model_id} models={compatible(models, draft[key].model_id)} saving={saving} onChange={value => updateRole(key, 'fallback_model_id', value)} />
        </div>)}
      </fieldset>
      {saveError && <div className="mt-4 rounded-md border border-destructive/40 bg-destructive/5 p-4" role="alert">
        <p className="mb-3 text-sm text-destructive">{saveError}</p>
        <Button type="button" variant="ghost" onClick={retry}><Icon name="retry" size={16} />重新加载配置</Button>
      </div>}
      <div className="mt-4 text-right"><Button type="submit" variant="secondary" disabled={saving || !!missingPrimary} title={missingPrimary ? '请先更换不可用的主模型' : undefined}>{saving && <Icon name="loading" size={16} />}{saving ? '保存中…' : '保存角色路由'}</Button></div>
    </form>}
  </section>;
}
