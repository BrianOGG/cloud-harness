import { useState } from 'react';
import { errorText } from './format';
import { followUps, type FollowUpItem } from './followUpApi';
import { Icon } from './Icon';
import { Select } from './components/ui/select';
import { useToast } from './components/ui/toastContext';
import { keyOf, type FollowUpState } from './useFollowUps';

const labels = {
  pending: '待处理',
  starting: '正在派发',
  applied: '已加入本轮',
  dispatched: '已开始下一轮',
  cancelled: '已撤回',
  missed: '本轮已结束，未送达',
  failed: '未能启动',
};

function FollowUpRow({ item, changed }: { item: FollowUpItem; changed: (item: FollowUpItem) => void }) {
  const toast = useToast();
  const [editing, setEditing] = useState<FollowUpItem | null>(null);
  const [text, setText] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const change = async (value?: string) => {
    if (saving) return;
    setSaving(true);
    setError('');
    try {
      const updated = await followUps.change(editing || item, value);
      changed(updated);
      setEditing(null);
      if (value === undefined && updated.status === 'cancelled') {
        toast.show('已撤回待发消息');
      }
    } catch (reason) { setError(errorText(reason)); }
    finally { setSaving(false); }
  };
  const pending = item.status === 'pending' || item.status === 'starting';
  return <li className="follow-up-row">
    <div className="follow-up-row-head">
      <span className="follow-up-badge">{item.mode === 'steer' ? '插话本轮' : '下一轮'}</span>
      <small>{labels[item.status]}</small>
      {pending && !editing && <div className="follow-up-row-tools">
        <button type="button" disabled={saving} onClick={() => { setEditing(item); setText(item.content); setError(''); }}>编辑</button>
        <button type="button" disabled={saving} onClick={() => void change()}>撤回</button>
      </div>}
    </div>
    {editing && pending ? <div className="follow-up-edit">
      <textarea aria-label="编辑待发消息" rows={2} value={text} onChange={event => setText(event.target.value)} />
      <div className="follow-up-edit-actions">
        <button type="button" disabled={saving} onClick={() => { setEditing(null); setError(''); }}>取消编辑</button>
        <button type="button" className="follow-up-save" disabled={saving || !text.trim()} onClick={() => void change(text.trim())}>保存</button>
      </div>
    </div> : <div className="follow-up-content">{item.content}</div>}
    {item.detail && <small className="follow-up-detail">{item.detail}</small>}
    {error && <small className="follow-up-error" role="alert">{error}</small>}
  </li>;
}

export function FollowUpTray({ state }: { state: FollowUpState }) {
  const { targets, target, setSelectedId, waiting, finished, merge, sendError, loadError, load } = state;
  const needsTargetSelect = targets.length > 1 || (targets.length === 1 && !target);
  if (!waiting.length && !finished.length && !needsTargetSelect && !sendError && !loadError) return null;
  const row = (item: FollowUpItem) => <FollowUpRow key={keyOf(item)} item={item} changed={merge} />;
  return <div className="follow-up-tray">
    {waiting.length > 0 && <ul className="follow-up-list" aria-label="待发消息">{waiting.map(row)}</ul>}
    {finished.length > 0 && <details className="follow-up-history"><summary><Icon name="queue" size={13} /><span>已处理消息 · {finished.length}</span></summary><ul className="follow-up-list">{finished.map(row)}</ul></details>}
    {needsTargetSelect && <label className="follow-up-target">目标运行 <Select compact ariaLabel="目标运行" menuLabel="目标运行" placeholder="选择运行" value={target?.id ?? ''} onChange={setSelectedId} options={
      targets.map(run => ({ value: run.id, label: run.id, title: run.id }))
    } /></label>}
    {(sendError || loadError) && <div className="follow-up-alert" role="alert">
      <span>{sendError || loadError}</span>
      {loadError && <button type="button" onClick={() => void load()}>重试</button>}
    </div>}
  </div>;
}
