import { useEffect, useMemo, useRef, useState } from 'react';
import { ApiError, api } from './api';
import type { GoalRunLink, SessionGoal } from './api';
import { Button } from './components/ui/button';
import { useToast } from './components/ui/toastContext';
import { Icon } from './Icon';
import { formatSecondsCompact, formatTokensCompact, goalDraftFrom, openGoalStatus, validateGoalDraft, verdictInfo, waitReasonLabel, type GoalDraft } from './goalUtils';
import { GoalLimitsFields } from './GoalEditor';

const statusLabels: Record<string, string> = {
  active: '进行中', waiting: '等待你的操作', paused: '已暂停', blocked: '受阻', budget_limited: '已到上限', complete: '已完成', cleared: '已清除',
};
const verdictLabels: Record<string, string> = { met: '已满足', not_met: '未满足', impossible: '不可能完成' };

function Meter({ label, used, limit, format }: { label: string; used: number; limit: number; format: (n: number) => string }) {
  const ratio = limit > 0 ? used / limit : 0;
  return <div className="goal-usage-item" data-warning={ratio >= .8 || undefined}>
    <div className="goal-usage-line"><span>{label}</span><strong>{format(used)} / {format(limit)}</strong></div>
    <div className="goal-meter" aria-hidden="true"><span style={{ width: `${Math.min(100, ratio * 100)}%` }} /></div>
  </div>;
}

function GoalDialog({ goal, mode, onClose, onSaved }: {
  goal: SessionGoal;
  mode: 'edit' | 'limits' | 'clear' | null;
  onClose: () => void;
  onSaved: (goal: SessionGoal) => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const [draft, setDraft] = useState<GoalDraft>(() => goalDraftFrom(goal));
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [attempted, setAttempted] = useState(false);
  const usage = { turns: goal.turns_used, seconds: goal.seconds_used, tokens: goal.tokens_used };
  useEffect(() => {
    const node = dialog.current;
    if (!node || !mode) return;
    if (!node.open) node.showModal();
    node.querySelector<HTMLTextAreaElement>('textarea')?.focus();
    return () => { if (node.open) node.close(); };
  }, [mode]);
  if (!mode) return null;
  const validation = validateGoalDraft(draft, usage, mode === 'limits');
  const errors = attempted ? validation.errors : {};
  const close = () => { if (!busy) onClose(); };
  const save = async () => {
    setAttempted(true);
    setError('');
    if (!validation.valid) return;
    setBusy(true);
    try {
      const patch = mode === 'limits'
        ? { version: goal.version, ...validation.values }
        : { version: goal.version, objective: draft.objective.trim(), success_criteria: draft.criteria.trim(), ...validation.values };
      let next = await api.patchGoal(goal.session_id, patch);
      if (mode === 'limits') next = await api.resumeGoal(goal.session_id, next.version);
      onSaved(next);
      onClose();
    } catch (reason) {
      if (reason instanceof ApiError && reason.status === 409) {
        setError(reason.message.includes('已达上限') ? reason.message : '目标已被更新，请刷新后重试');
        if (!reason.message.includes('已达上限')) onSaved(goal);
      } else setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };
  const clear = async () => {
    setBusy(true);
    setError('');
    try {
      onSaved(await api.clearGoal(goal.session_id));
      onClose();
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason));
    } finally { setBusy(false); }
  };
  return <dialog ref={dialog} className="goal-dialog" aria-label={mode === 'clear' ? '清除目标' : mode === 'limits' ? '提高目标上限' : '编辑目标'}
    onCancel={(event) => { event.preventDefault(); close(); }} onClick={(event) => { if (event.target === event.currentTarget) close(); }}>
    {mode === 'clear' ? <>
      <h2>清除目标？</h2>
      <p className="goal-confirm-copy">清除后目标停止续跑，并保留为“已清除”的结果。正在运行的回合不会被取消。</p>
      {error && <p className="goal-card-error" role="alert">{error}</p>}
      <div className="goal-dialog-actions"><Button type="button" disabled={busy} onClick={close}>取消</Button><Button type="button" variant="destructive" disabled={busy} onClick={() => void clear()}>{busy ? '正在清除…' : '确认清除'}</Button></div>
    </> : <>
      <h2>{mode === 'limits' ? '提高上限并继续' : '编辑目标'}</h2>
      <form onSubmit={(event) => { event.preventDefault(); void save(); }}>
        {mode === 'edit' && <>
          <label className="goal-field">目标
            <textarea rows={4} maxLength={4000} value={draft.objective} aria-invalid={Boolean(errors.objective) || undefined} onChange={(event) => setDraft({ ...draft, objective: event.target.value })} />
            {errors.objective && <small><span role="alert">{errors.objective}</span></small>}
          </label>
          <label className="goal-field">完成标准
            <textarea rows={3} maxLength={4000} value={draft.criteria} aria-invalid={Boolean(errors.criteria) || undefined} onChange={(event) => setDraft({ ...draft, criteria: event.target.value })} />
            <small>每行会作为一条独立标准检查{errors.criteria && <span role="alert"> · {errors.criteria}</span>}</small>
          </label>
        </>}
        <GoalLimitsFields draft={draft} onChange={setDraft} errors={errors} usage={usage} requireAboveUsage={mode === 'limits'} />
        {error && <p className="goal-card-error" role="alert">{error}</p>}
        <div className="goal-dialog-actions"><Button type="button" disabled={busy} onClick={close}>取消</Button><Button type="submit" variant="primary" disabled={busy}>{busy ? '正在保存…' : mode === 'limits' ? '保存并继续' : '保存目标'}</Button></div>
      </form>
    </>}
  </dialog>;
}

export function GoalCard({ goal, runs, error, onRefresh, onOpenRun, onNewGoal }: {
  goal: SessionGoal;
  runs: GoalRunLink[];
  error?: string;
  onRefresh: () => void;
  onOpenRun: (runId: string) => void;
  onNewGoal: () => void;
}) {
  const toast = useToast();
  const [expanded, setExpanded] = useState(true);
  const [dialog, setDialog] = useState<'edit' | 'limits' | 'clear' | null>(null);
  const [action, setAction] = useState('');
  const [actionError, setActionError] = useState('');
  const card = useRef<HTMLElement>(null);
  const info = useMemo(() => verdictInfo(goal, runs), [goal, runs]);
  const open = openGoalStatus(goal.status);
  const turnPercent = goal.max_turns > 0 ? Math.min(100, (goal.turns_used / goal.max_turns) * 100) : 0;
  const pauseLabel = goal.status === 'paused' && goal.pause_reason ? waitReasonLabel(goal.pause_reason) : goal.status === 'waiting' && goal.pause_reason ? waitReasonLabel(goal.pause_reason) : '';
  const act = async (kind: 'pause' | 'resume') => {
    setAction(kind);
    setActionError('');
    try {
      await (kind === 'pause' ? api.pauseGoal(goal.session_id, goal.version) : api.resumeGoal(goal.session_id, goal.version));
      toast.show(kind === 'pause' ? '已暂停持久目标' : '已继续执行目标');
      onRefresh();
    } catch (reason) {
      setActionError(reason instanceof Error ? reason.message : String(reason));
      if (reason instanceof ApiError && reason.status === 409) onRefresh();
    } finally { setAction(''); }
  };
  return <section ref={card} className="goal-card" data-collapsed={!expanded || undefined} aria-label="目标状态" tabIndex={-1}>
    <div className="goal-card-head">
      <button type="button" className="goal-card-title" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        <Icon name="goal" size={16} /><span className="goal-card-objective" title={goal.objective}>{goal.objective}</span>
        {!expanded && <span className="goal-island-progress"><span className="goal-island-bar" aria-hidden="true"><span style={{ width: `${turnPercent}%` }} /></span><span>{goal.turns_used}/{goal.max_turns}</span></span>}
        <Icon name={expanded ? 'down' : 'right'} size={14} />
      </button>
      <span className={`goal-badge goal-badge-${goal.status}`}>{statusLabels[goal.status] || goal.status}</span>
    </div>
    {goal.status === 'budget_limited' && goal.pause_reason === 'goal_tokens' && <p className="goal-card-reason">剩余 token 不足，请提高上限后继续。</p>}
    {pauseLabel && <p className="goal-card-reason">{pauseLabel}</p>}
    {expanded && <div className="goal-card-body">
      <p className="goal-card-text">{goal.objective}</p>
      {goal.success_criteria && <p className="goal-card-text"><strong>完成标准</strong>{'\n'}{goal.success_criteria}</p>}
      <div className="goal-usage" aria-label="目标用量">
        <Meter label="轮次" used={goal.turns_used} limit={goal.max_turns} format={(n) => String(n)} />
        <Meter label="时间" used={goal.seconds_used} limit={goal.max_seconds} format={formatSecondsCompact} />
        <Meter label="tokens" used={goal.tokens_used} limit={goal.max_tokens} format={formatTokensCompact} />
      </div>
      {(info.verdict || goal.status === 'blocked') && <div className="goal-verdict">
        {info.verdict && <><strong>验证结果：{verdictLabels[info.verdict] || info.verdict}</strong>{info.reason && <div>{info.reason}</div>}</>}
        {info.missing.length > 0 && <ul>{info.missing.map((item) => <li key={item}>{item}</li>)}</ul>}
        {goal.status === 'blocked' && goal.last_blocker && <div><strong>阻塞原因：</strong>{goal.last_blocker}</div>}
      </div>}
      {error && <p className="goal-card-error" role="alert">目标状态刷新失败：{error}</p>}
      {actionError && <p className="goal-card-error" role="alert">{actionError}</p>}
      <div className="goal-card-actions">
        {(goal.status === 'active' || goal.status === 'waiting') && <Button type="button" size="small" disabled={Boolean(action)} onClick={() => void act('pause')}>{action === 'pause' ? '正在暂停…' : '暂停'}</Button>}
        {(goal.status === 'paused' || goal.status === 'blocked') && <Button type="button" size="small" variant="primary" disabled={Boolean(action)} onClick={() => void act('resume')}>{action === 'resume' ? '正在继续…' : '继续'}</Button>}
        {goal.status === 'budget_limited' && <Button type="button" size="small" variant="primary" onClick={() => setDialog('limits')}>提高上限并继续</Button>}
        {open && <Button type="button" size="small" onClick={() => setDialog('edit')}>编辑</Button>}
        {(open || goal.status === 'complete') && <Button type="button" size="small" onClick={() => setDialog('clear')}>清除目标</Button>}
        {(goal.status === 'complete' || goal.status === 'cleared') && <Button type="button" size="small" variant="primary" onClick={onNewGoal}>新目标</Button>}
        {goal.last_run_id && <Button type="button" size="small" variant="ghost" onClick={() => onOpenRun(goal.last_run_id)}>查看最近运行</Button>}
        {(goal.status === 'active' || goal.status === 'waiting') && <p className="goal-card-note">暂停不会停止正在运行的目标回合；普通停止按钮仍可结束当前运行。</p>}
      </div>
    </div>}
    <GoalDialog goal={goal} mode={dialog} onClose={() => setDialog(null)} onSaved={() => onRefresh()} />
  </section>;
}
