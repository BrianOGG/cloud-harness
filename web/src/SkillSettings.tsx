import { Button } from './components/ui/button';
import { useContext, useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { errorText } from './format';
import { editDocument, newDocument, splitDocument } from './skillDocument';
import { SkillSettingsContext, type ScopedSkill, type SkillDocument, type SkillScope } from './skillSettingsApi';
import { skillCatalogChanged } from './skills';
import { SettingsAction, SettingsEmpty } from './SettingsEmpty';
import { ClawHubReview } from './ClawHubReview';
import { ExtensionDiscovery } from './ExtensionDiscovery';
import { Icon } from './Icon';
import { Select } from './components/ui/select';

const scopeLabel = { project: '项目', global: '全局' };
type Editor = { kind: 'new' } | { kind: 'import'; content: string } | { kind: 'edit'; doc: SkillDocument };

function SkillEditor({ editor, onDone, onCancel }: {
  editor: Editor;
  onDone: (message: string) => void;
  onCancel?: () => void;
}) {
  const skillSettingsApi = useContext(SkillSettingsContext);
  const doc = editor.kind === 'edit' ? editor.doc : undefined;
  const [scope, setScope] = useState<SkillScope>(doc?.scope || 'project');
  const [name, setName] = useState(doc?.name || '');
  const [description, setDescription] = useState(doc?.description || '');
  const [body, setBody] = useState(() => doc && !doc.truncated ? splitDocument(doc.content).body : '');
  const [review, setReview] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  async function save(event: FormEvent) {
    event.preventDefault();
    if (busy || doc?.truncated) return;
    setBusy(true);
    setError('');
    try {
      let saved: SkillDocument;
      if (editor.kind === 'edit') {
        const content = editDocument(editor.doc.content, editor.doc.description, description, body);
        saved = await skillSettingsApi.update(editor.doc, content);
      } else {
        const content = editor.kind === 'import' ? editor.content : newDocument(name, description, body);
        saved = await skillSettingsApi.create(scope, content);
      }
      onDone(`已保存${scopeLabel[saved.scope]}技能 ${saved.name}`);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  async function remove() {
    if (!doc || !confirm || busy) return;
    setBusy(true);
    setError('');
    try {
      await skillSettingsApi.remove(doc);
      onDone(`已删除${scopeLabel[doc.scope]}技能 ${doc.name}`);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }

  if (review && doc?.origin) return <section className="skill-settings-form">
    <h2>{doc.name}</h2>
    <p>{doc.origin.owner}/{doc.origin.slug} · {doc.origin.version}</p>
    <ClawHubReview origin={doc.origin} lockedScope={doc.scope} installedName={doc.name} onDone={onDone} />
    <Button onClick={() => setReview(false)}>返回编辑</Button>
  </section>;
  return <form className="skill-settings-form" onSubmit={save}>
    <h2>{doc ? doc.name : editor.kind === 'import' ? '导入 SKILL.md' : '新建技能'}</h2>
    {doc?.origin && <div>
      <p>ClawHub · {doc.origin.owner}/{doc.origin.slug} · {doc.origin.version} · {doc.modified ? '本地已修改' : '与发布版本一致'}</p>
      <Button type="button" onClick={() => setReview(true)}>查看版本与更新</Button>
    </div>}
    <fieldset disabled={busy}>
      <div className="skill-identity">
        {editor.kind !== 'import' && !doc?.truncated &&
          <label>名称<input value={name} readOnly={!!doc} required pattern="[A-Za-z0-9_\-]+" placeholder="review-code"
            onChange={e => setName(e.target.value)} /></label>}
        <label>作用域<Select menuLabel="作用域" value={scope} disabled={!!doc} onChange={value => setScope(value as SkillScope)} options={[
          { value: 'project', label: skillSettingsApi.projectLabel }, { value: 'global', label: '全局 · 所有项目' },
        ]} /></label>
      </div>
      {doc?.truncated ? <>
        <p>文件超过 64 KiB，以下为只读预览。请在磁盘上编辑或删除。</p>
        <pre>{doc.content}</pre>
      </> : editor.kind === 'import' ? <label>文件内容<textarea readOnly rows={10} value={editor.content} /></label> : <>
        <label>简介<input value={description} required onChange={e => setDescription(e.target.value)} /></label>
        <label>Markdown 指令<textarea rows={6} value={body} required={!doc} onChange={e => setBody(e.target.value)} /></label>
        {doc && <details><summary>原始元数据</summary><pre>{splitDocument(doc.content).header}</pre></details>}
      </>}
      {error && <p className="settings-error" role="alert">{error}</p>}
      {confirm && doc ? <div role="group" aria-label="确认删除">
        <p>删除{scopeLabel[doc.scope]}技能 {doc.name} 的 SKILL.md？目录中的其他文件会保留。</p>
        <div className="skill-settings-actions">
          <Button type="button" onClick={() => setConfirm(false)}>取消删除</Button>
          <Button type="button" className="danger" onClick={() => void remove()}>确认删除</Button>
        </div>
      </div> : <div className="skill-settings-actions">
        {!doc?.truncated && <Button type="submit" variant="primary">{busy ? '正在保存…' : '保存'}</Button>}
        <Button type="button" onClick={onCancel}>返回列表</Button>
        {doc && !doc.truncated && <Button type="button" className="danger" onClick={() => setConfirm(true)}>删除</Button>}
      </div>}
    </fieldset>
  </form>;
}

export function SkillSettings() {
  const skillSettingsApi = useContext(SkillSettingsContext);
  const [rows, setRows] = useState<ScopedSkill[]>([]);
  const [version, setVersion] = useState(0);
  const [loading, setLoading] = useState(true);
  const [listError, setListError] = useState('');
  const [busy, setBusy] = useState(false);
  const [notice, setNotice] = useState('');
  const [error, setError] = useState('');
  const [editor, setEditor] = useState<Editor | null>(null);
  const [discovering, setDiscovering] = useState(false);
  const fileInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const controller = new AbortController();
    skillSettingsApi.list(controller.signal).then(items => {
      if (!controller.signal.aborted) {
        setRows(items);
        setListError('');
      }
    }).catch(e => {
      if (!controller.signal.aborted) setListError(errorText(e));
    }).finally(() => { if (!controller.signal.aborted) setLoading(false); });
    return () => controller.abort();
  }, [version, skillSettingsApi]);

  function reload() {
    setLoading(true);
    setVersion(v => v + 1);
  }
  function begin() {
    setNotice('');
    setError('');
  }
  async function open(row: ScopedSkill) {
    begin();
    setBusy(true);
    try {
      const doc = await skillSettingsApi.open(row);
      setEditor({ kind: 'edit', doc });
    } catch (e) { setError(errorText(e)); }
    finally { setBusy(false); }
  }
  async function importFile(file: File) {
    begin();
    setBusy(true);
    try {
      if (file.size > 65536) throw new Error('SKILL.md 不能超过 64 KiB');
      const content = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(await file.arrayBuffer());
      setEditor({ kind: 'import', content });
    } catch (e) { setError(errorText(e)); }
    finally { setBusy(false); }
  }
  function done(message: string) {
    setDiscovering(false);
    window.dispatchEvent(new Event(skillCatalogChanged));
    setEditor(null);
    setNotice(message);
    reload();
  }

  const empty = !loading && !listError && !rows.length;
  const create = () => { begin(); setEditor({ kind: 'new' }); };
  const discover = () => { begin(); setDiscovering(true); };
  const pick = () => fileInput.current?.click();
  if (discovering) return <ExtensionDiscovery kind="skills" onClose={() => setDiscovering(false)}
    onDone={done} />;
  return <section className="skill-settings" aria-label="技能管理">
    {editor ? <SkillEditor editor={editor} onDone={done} onCancel={() => { setEditor(null); reload(); }} /> : <>
      <div className="page-head"><h2>技能</h2><div className="settings-actions">
        <SettingsAction label="刷新" icon="refresh" disabled={busy || loading} onClick={reload} />
        {!empty && <>
          <SettingsAction label="发现技能" icon="globe" disabled={busy} onClick={discover} />
          <SettingsAction label="导入 SKILL.md" icon="file" disabled={busy} onClick={pick} />
          <SettingsAction label="新建技能" icon="plus" disabled={busy} onClick={create} />
        </>}
      </div></div>
      <input type="file" accept=".md,text/markdown" ref={fileInput} hidden onChange={e => {
        const file = e.target.files?.[0];
        e.target.value = '';
        if (file) void importFile(file);
      }} />
      {error && <p className="settings-error" role="alert">{error}</p>}
      {notice && <p role="status">{notice}</p>}
      {loading ? <p role="status">正在读取技能…</p> : listError ? <p className="settings-error" role="alert">{listError}</p> :
        !rows.length ? <SettingsEmpty icon="skill" title="暂无技能" description="把常用指令保存为技能，在对话中输入 / 即可调用。">
          <Button variant="primary" disabled={busy} onClick={create}><Icon name="plus" />新建技能</Button>
          <Button variant="ghost" disabled={busy} onClick={pick}>导入 SKILL.md</Button>
          <Button variant="ghost" disabled={busy} onClick={discover}>发现技能</Button>
        </SettingsEmpty> : <ul>{rows.map(row => <li key={row.scope + '/' + row.name}>
          <button type="button" disabled={busy} onClick={() => void open(row)} aria-label={`打开${scopeLabel[row.scope]}技能 ${row.name}`}>
            <strong>{row.name}</strong><small>{scopeLabel[row.scope]}{!row.effective && ' · 被项目覆盖'}</small>
            <span>{row.description}</span>
          </button>
        </li>)}</ul>}
    </>}
  </section>;
}
