import { useEffect, useState, type FormEvent } from 'react';
import { ApiError, api } from './api';
import type { ModelOption, ModelRole, ModelRoleConfig, ModelRoles } from './api';
import { errorText } from './format';
import { Icon } from './Icon';
import { SettingsEmpty } from './SettingsEmpty';
import { Button } from './components/ui/button';
import { Select, type SelectOption } from './components/ui/select';
import { Skeleton } from './components/ui/skeleton';
import { useToast } from './components/ui/toastContext';

const roleDefinitions: { key: ModelRole; label: string; description: string }[] = [
  { key: 'executor', label: '执行器', description: '处理工具调用与代码修改等执行任务。' },
  { key: 'fast', label: '快速任务', description: '处理轻量、低延迟任务。' },
  { key: 'planner', label: '规划器', description: '制定计划并拆分复杂任务。' },
];

const unconfiguredOption: SelectOption = { value: '', label: '未配置' };

function isUnconfigured(roles: ModelRoles) {
  return roleDefinitions.every(({ key }) => !roles[key].model_id && !roles[key].fallback_model_id);
}

function modelLabel(model: ModelOption) {
  return [model.name || model.display_name || model.model || model.id, model.provider_name].filter(Boolean).join(' · ');
}

function sameProvider(left: ModelOption, right: ModelOption) {
  if (left.provider_id || right.provider_id) return Boolean(left.provider_id) && left.provider_id === right.provider_id;
  return left.provider === right.provider;
}

export function ModelRoleSettings() {
  const toast = useToast();
  const [models, setModels] = useState<ModelOption[]>([]);
  const [draft, setDraft] = useState<ModelRoles | null>(null);
  const [revision, setRevision] = useState(0);
  const [loadedRevision, setLoadedRevision] = useState<number | null>(null);
  const loading = loadedRevision !== revision;
  const [loadError, setLoadError] = useState('');
  const [saveError, setSaveError] = useState('');
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let cancelled = false;
    Promise.all([api.listModels(), api.getModelRoles()]).then(([modelItems, roles]) => {
      if (cancelled) return;
      setModels(modelItems);
      setDraft(roles);
    }).catch((reason) => {
      if (!cancelled) setLoadError(errorText(reason));
    }).finally(() => {
      if (!cancelled) setLoadedRevision(revision);
    });
    return () => { cancelled = true; };
  }, [revision]);

  const retry = () => {
    setLoadError('');
    setSaveError('');
    setRevision((value) => value + 1);
  };
  const updateRole = (role: ModelRole, field: keyof ModelRoleConfig, value: string) => {
    setDraft((current) => current ? { ...current, [role]: { ...current[role], [field]: value } } : current);
    setSaveError('');
  };
  const save = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!draft || saving) return;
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

  const modelById = new Map(models.map((model) => [model.id, model]));
  const availableOptions: SelectOption[] = [...modelById.values()].map((model) => ({
    value: model.id,
    label: modelLabel(model),
    title: model.id,
  }));
  const optionsFor = (role: ModelRole, field: keyof ModelRoleConfig) => {
    const value = draft?.[role][field] || '';
    let options = [...availableOptions];
    const primary = draft?.[role].model_id ? modelById.get(draft[role].model_id) : undefined;
    if (field === 'fallback_model_id' && primary) {
      options = options.filter((option) => {
        const candidate = modelById.get(option.value);
        return Boolean(candidate && sameProvider(primary, candidate));
      });
    }
    if (value && !options.some((option) => option.value === value)) {
      const selected = modelById.get(value);
      options.push({
        value,
        label: `${selected ? modelLabel(selected) : value}（${selected ? '供应商不同' : '已不可用'}）`,
        title: selected ? 'fallback 必须与主模型使用同一 provider' : `${value} 不在当前模型列表中`,
        disabled: true,
      });
    }
    return options;
  };

  return <section className="model-role-settings mt-8 max-w-2xl border-t border-border pt-6" aria-label="模型角色路由" aria-busy={loading || saving}>
    <div className="mb-4 space-y-1">
      <h3 className="text-base font-semibold">角色路由</h3>
      <p className="text-sm text-muted-foreground">为不同任务角色指定主模型与 fallback 模型，留空表示不配置；fallback 需与主模型来自同一 provider。保存后不会改变当前会话的模型选择。</p>
    </div>
    {loading && <div className="space-y-4" role="status">
      <span className="sr-only">正在加载角色路由与模型列表…</span>
      {roleDefinitions.map(({ key }) => <div key={key} className="space-y-3 rounded-lg border border-border p-4">
        <Skeleton className="h-4 w-32" />
        <div className="grid gap-3 md:grid-cols-2"><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /></div>
      </div>)}
    </div>}
    {!loading && loadError && <div className="rounded-lg border border-destructive/40 bg-destructive/5 p-4" role="alert">
      <p className="mb-3 text-sm text-destructive">角色路由加载失败：{loadError}</p>
      <Button type="button" variant="outline" onClick={retry}><Icon name="retry" size={16} />重试</Button>
    </div>}
    {!loading && !loadError && models.length === 0 && <SettingsEmpty icon="provider" title="还没有可分配的模型" description="请先在模型服务中启用模型，再为角色配置主模型与 fallback 模型。">
      <Button type="button" variant="outline" onClick={retry}><Icon name="refresh" size={16} />刷新模型列表</Button>
    </SettingsEmpty>}
    {!loading && !loadError && models.length > 0 && draft && <form aria-label="模型角色路由配置" onSubmit={(event) => void save(event)}>
      {isUnconfigured(draft) && <p role="status" className="mb-4 rounded-lg bg-surface px-3 py-2 text-sm text-muted-foreground">尚未配置角色路由；留空表示不指定模型。</p>}
      <fieldset className="m-0 min-w-0 space-y-4 border-0 p-0" disabled={saving}>
        {roleDefinitions.map(({ key, label, description }) => <div key={key} className="space-y-3 rounded-lg border border-border p-4" role="group" aria-label={`${label}（${key}）`}>
          <div>
            <h4 className="text-sm font-semibold">{label}<span className="ml-2 font-mono text-xs font-normal text-muted-foreground">{key}</span></h4>
            <p className="mt-1 text-xs text-muted-foreground">{description}</p>
          </div>
          <div className="grid gap-3 md:grid-cols-2">
            <div className="min-w-0 space-y-1.5">
              <label htmlFor={`model-role-${key}-model`} className="block text-xs font-medium text-secondary-foreground">主模型</label>
              <Select id={`model-role-${key}-model`} ariaLabel={`${key} 主模型`} menuLabel={`${label}主模型`} value={draft[key].model_id} options={optionsFor(key, 'model_id')} emptyOption={unconfiguredOption} placeholder="未配置" disabled={saving} onChange={(value) => updateRole(key, 'model_id', value)} />
            </div>
            <div className="min-w-0 space-y-1.5">
              <label htmlFor={`model-role-${key}-fallback`} className="block text-xs font-medium text-secondary-foreground">Fallback 模型</label>
              <Select id={`model-role-${key}-fallback`} ariaLabel={`${key} fallback 模型`} menuLabel={`${label} fallback 模型`} value={draft[key].fallback_model_id} options={optionsFor(key, 'fallback_model_id')} emptyOption={unconfiguredOption} placeholder="未配置" disabled={saving} onChange={(value) => updateRole(key, 'fallback_model_id', value)} />
            </div>
          </div>
        </div>)}
      </fieldset>
      {saveError && <div className="mt-4 rounded-lg border border-destructive/40 bg-destructive/5 p-4" role="alert">
        <p className="mb-3 text-sm text-destructive">{saveError}</p>
        <Button type="button" variant="ghost" onClick={retry}><Icon name="retry" size={16} />重新加载配置</Button>
      </div>}
      <div className="mt-4"><Button type="submit" variant="secondary" disabled={saving}>{saving && <Icon name="loading" size={16} />}{saving ? '保存中…' : '保存角色路由'}</Button></div>
    </form>}
  </section>;
}
