import { useEffect, useState } from 'react';
import { req } from './api';
import { Select } from './components/ui/select';

export type WorkspaceMode = 'shared' | 'isolated';
type Action = 'merge' | 'retain' | 'discard';
interface WorkspaceStatus {
  mode: WorkspaceMode | 'per_run';
  state?: 'ready' | 'retained' | 'merged' | 'discarded';
  active: boolean;
  base_sha?: string;
  branch?: string;
  worktree_path?: string;
  test_result?: string;
  cleanup_pending?: boolean;
}
interface Diff { diff: string; truncated: boolean }
const states = { ready: '可继续使用', retained: '已保留', merged: '已合并', discarded: '已丢弃' };
const message = (reason: unknown) => reason instanceof Error ? reason.message : '工作树请求失败';

export function WorkspaceChoice({ mode, disabled, onChange, perRunDefault }: { perRunDefault?: boolean; mode: WorkspaceMode; disabled: boolean; onChange: (mode: WorkspaceMode) => void }) {
  return <label className="workspace-choice">工作区
    <Select compact menuLabel="工作区" value={mode} disabled={disabled} onChange={value => onChange(value === 'isolated' ? 'isolated' : 'shared')} options={[
      { value: 'shared', label: perRunDefault ? '每次运行独立工作树' : '当前工作区' },
      { value: 'isolated', label: '隔离工作树' },
    ]} />
    {mode === 'isolated' && <span>从当前提交创建，后续对话沿用此工作树。</span>}
  </label>;
}

export function SessionWorkspace({ sessionId, busy, onBlocked }: {
  sessionId: string; busy: boolean; onBlocked: (sessionId: string, blocked: boolean) => void;
}) {
  const [status, setStatus] = useState<WorkspaceStatus>();
  const [revision, setRevision] = useState(0);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);
  const [confirm, setConfirm] = useState<Action>();
  const [patch, setPatch] = useState<Diff>();
  const path = '/v1/sessions/' + encodeURIComponent(sessionId) + '/worktree';
  const closed = status?.state === 'merged' || status?.state === 'discarded';
  const disabled = Boolean(busy || status?.active || loading);

  useEffect(() => {
    const ctl = new AbortController();
    req<WorkspaceStatus>(path, { signal: ctl.signal }).then(value => {
      if (!ctl.signal.aborted) setStatus(value);
    }).catch(reason => { if (!ctl.signal.aborted) setError(message(reason)); });
    return () => ctl.abort();
  }, [path, busy, revision]);

  useEffect(() => {
    if (!status?.active || busy) return;
    const poll = window.setInterval(() => setRevision(n => n + 1), 2000);
    return () => window.clearInterval(poll);
  }, [status?.active, busy]);

  useEffect(() => {
    onBlocked(sessionId, Boolean(closed || loading));
    return () => onBlocked(sessionId, false);
  }, [sessionId, onBlocked, closed, loading]);

  async function act(action: Action | 'diff') {
    if (disabled) return;
    setLoading(true);
    setConfirm(undefined);
    setError('');
    try {
      if (action === 'diff') setPatch(await req<Diff>(path + '/diff'));
      else {
        setStatus(await req<WorkspaceStatus>(path, { method: 'POST', body: JSON.stringify({ action, confirm: action !== 'retain' }) }));
        setPatch(undefined);
      }
    } catch (reason) {
      setError(message(reason));
    } finally {
      setLoading(false);
      setRevision(n => n + 1);
    }
  }

  if (!status && !error) return null;
  if (status?.mode === 'shared') return <span className="workspace-current">当前工作区</span>;
  if (status?.mode === 'per_run') return <span className="workspace-current">每次运行使用独立工作树</span>;
  return <details className="session-workspace" onToggle={event => {
    if (event.currentTarget.open) setRevision(n => n + 1);
    else { setConfirm(undefined); setPatch(undefined); }
  }}>
    <summary>{status ? '隔离工作树' : '工作区状态不可用'}{status?.state && ' · ' + (busy || status.active ? '运行中' : states[status.state])}</summary>
    <div className="workspace-details">
      {status && <>
        <dl>
          <dt>分支</dt><dd>{status.branch}</dd>
          <dt>基线提交</dt><dd title={status.base_sha}>{status.base_sha?.slice(0, 12)}</dd>
          <dt>位置</dt><dd>{status.worktree_path}</dd>
          <dt>测试</dt><dd>{status.test_result || '暂无结果'}</dd>
        </dl>
        {closed && <p>此工作树已结束。请新建对话继续。</p>}
        {!closed && <div className="workspace-actions">
          <button type="button" disabled={disabled} onClick={() => void act('diff')}>审阅差异</button>
          <button type="button" disabled={disabled || status.state === 'retained'} onClick={() => void act('retain')}>保留</button>
          <button type="button" disabled={disabled} onClick={() => setConfirm('merge')}>合并</button>
          <button type="button" disabled={disabled} onClick={() => setConfirm('discard')}>丢弃</button>
        </div>}
        {status.cleanup_pending && <button type="button" disabled={disabled} onClick={() => setConfirm('discard')}>清理剩余工作树</button>}
        {confirm && <div className="workspace-confirm">
          <p>{confirm === 'merge' ? '将提交工作树更改，在工作树和当前分支运行 go test ./...。通过后合并并移除工作树。' : '将删除此工作树及其分支，未合并的更改会丢失。'}</p>
          <button type="button" onClick={() => setConfirm(undefined)}>取消</button>
          <button type="button" disabled={disabled} onClick={() => void act(confirm)}>确认{confirm === 'merge' ? '合并' : '丢弃'}</button>
        </div>}
        {patch && !closed && <div className="workspace-patch">
          <pre tabIndex={0} aria-label="工作树差异">{patch.diff || '与基线一致'}</pre>
          {patch.truncated && <p>仅显示前 64 KiB。</p>}
        </div>}
        {loading && <p role="status">正在处理…</p>}
      </>}
      {error && <div role={status ? "alert" : "status"}>{error} <button type="button" onClick={() => {setError('');setRevision(n => n + 1);}}>刷新状态</button></div>}
    </div>
  </details>;
}
