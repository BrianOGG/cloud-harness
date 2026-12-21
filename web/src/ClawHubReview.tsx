import { useContext, useEffect, useState } from 'react';
import { req } from './api';
import { Button } from './components/ui/button';
import { errorText } from './format';
import { SkillSettingsContext, type SkillOrigin, type SkillScope } from './skillSettingsApi';
import { Select } from './components/ui/select';

type Change = { path: string; kind: 'added' | 'modified' | 'removed'; before?: string; after?: string; old_sha256?: string; sha256?: string };
type Preview = {
  files: string[]; content?: string; reason?: string;
  plan?: { name: string; digest: string; revision?: string; manual_import?: boolean; installed?: SkillOrigin; changes: Change[]; reason?: string };
};
const action = { added: '新增', modified: '修改', removed: '移除' };

function Review({ query, scope, installedName, onDone }: { query: string; installedName?: string; scope: SkillScope; onDone: (message: string) => void }) {
  const skillSettingsApi = useContext(SkillSettingsContext);
  const [preview, setPreview] = useState<Preview>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    req<Preview>(skillSettingsApi.url('/v1/catalog/skills/preview?' + query), { signal: controller.signal })
      .then(result => { if (!controller.signal.aborted) setPreview(result); })
      .catch(e => { if (!controller.signal.aborted) setError(errorText(e)); });
    return () => controller.abort();
  }, [query, attempt, skillSettingsApi]);
  const plan = preview?.plan;
  async function apply(manual = false) {
    if (!plan || busy) return;
    setBusy(true);
    try {
      if (manual) {
        if (!preview?.content || !plan.manual_import) return;
        await skillSettingsApi.create(scope, preview.content);
      } else {
        await req(skillSettingsApi.url('/v1/catalog/skills/install?' + query), { method: 'POST', body: JSON.stringify({ digest: plan.digest, revision: plan.revision }) });
      }
      onDone(`已保存${scope === 'project' ? '项目' : '全局'}技能 ${plan.name}`);
    } catch (e) { setError(errorText(e)); }
    finally { setBusy(false); }
  }
  if (error) return <div><p role="alert">{error}</p><Button onClick={() => { setError(''); setPreview(undefined); setAttempt(n => n + 1); }}>重新预览</Button></div>;
  if (!preview) return <p role="status">正在核对版本文件…</p>;
  const changedName = installedName && (plan?.name !== installedName || !plan.installed);
  const reason = preview.reason || plan?.reason || (changedName ? '此版本不再对应当前安装的技能，请返回目录查看。' : '');
  return <>
    {plan?.installed && <p>已安装 {plan.installed.owner}/{plan.installed.slug} · {plan.installed.version}</p>}
    {reason && <p role="status" className="settings-error">{reason}</p>}
    <details><summary>版本文件（{preview.files.length}）</summary><pre>{preview.files.join('\n')}</pre></details>
    {preview.content && <details><summary>查看 SKILL.md</summary><pre>{preview.content}</pre></details>}
    {plan?.changes.map(change => <details key={change.path}>
      <summary>{action[change.kind]} · {change.path}</summary>
      {change.old_sha256 && <><small>当前 · {change.old_sha256}</small><pre>{change.before}</pre></>}
      {change.sha256 && <><small>发布 · {change.sha256}</small><pre>{change.after}</pre></>}
    </details>)}
    {plan?.manual_import && !installedName && !plan.installed && preview.content && preview.files.length === 1 && preview.files[0] === 'SKILL.md' &&
      <div><Button disabled={busy} onClick={() => void apply(true)}>作为手动技能导入</Button><small>仅保存 SKILL.md，不跟踪版本。</small></div>}
    {plan && !reason && (plan.digest === plan.revision ? <p>已安装此版本。</p> :
      <Button variant="primary" disabled={busy} onClick={() => void apply()}>{busy ? '正在保存…' : plan.installed ? '确认更新' : '导入技能'}</Button>)}
  </>;
}

export function ClawHubReview({ origin, lockedScope, installedName, onDone }: {
  origin: SkillOrigin; lockedScope?: SkillScope; installedName?: string; onDone: (message: string) => void;
}) {
  const { projectLabel } = useContext(SkillSettingsContext);
  const [scope, setScope] = useState<SkillScope>(lockedScope || 'project');
  const [version, setVersion] = useState(origin.version);
  const [draft, setDraft] = useState(version);
  const [checking, setChecking] = useState(false);
  const [notice, setNotice] = useState('');
  async function checkLatest() {
    setChecking(true); setNotice('');
    try {
      const { version: latest } = await req<SkillOrigin>('/v1/catalog/skills/latest?' + new URLSearchParams({ owner: origin.owner, slug: origin.slug }));
      setDraft(latest); setVersion(latest);
      if (latest === origin.version) setNotice('已安装目录中的最新版本。');
    } catch (e) { setNotice(errorText(e)); }
    finally { setChecking(false); }
  }
  const query = new URLSearchParams({ owner: origin.owner, slug: origin.slug, version, scope }).toString();
  return <section className="skill-settings-form" aria-label="审核版本">
    <div className="skill-identity">
      <label>作用域<Select menuLabel="作用域" value={scope} disabled={!!lockedScope} onChange={value => setScope(value as SkillScope)} options={[
        { value: 'project', label: projectLabel }, { value: 'global', label: '全局 · 所有项目' },
      ]} /></label>
      <form onSubmit={e => { e.preventDefault(); setVersion(draft.trim()); setDraft(draft.trim()); setNotice(''); }}>
        <label>确切版本<input value={draft} maxLength={128} disabled={checking} onChange={e => setDraft(e.target.value)} /></label>
        {draft !== version && <Button type="submit" disabled={!draft.trim()}>预览版本</Button>}
      </form>
    </div>
    {installedName && <Button disabled={checking} onClick={() => void checkLatest()}>{checking ? '正在检查…' : '检查最新版本'}</Button>}
    {notice && <p role="status">{notice}</p>}
    {!checking && draft === version && <Review installedName={installedName} key={query} query={query} scope={scope} onDone={onDone} />}
  </section>;
}
