import { useMemo, useState, type ReactNode } from 'react';
import { Button } from './components/ui/button';
import { Icon } from './Icon';
import { formatSecondsCompact, formatTokensCompact, validateGoalDraft, GOAL_DEFAULTS, type GoalDraft } from './goalUtils';

export function GoalLimitsFields({ draft, onChange, errors, requireAboveUsage, usage }: {
  draft: GoalDraft;
  onChange: (draft: GoalDraft) => void;
  errors?: Record<string, string>;
  requireAboveUsage?: boolean;
  usage?: { turns: number; seconds: number; tokens: number };
}) {
  const field = (key: 'turns' | 'minutes' | 'tokens') => ({
    value: draft[key],
    inputMode: 'numeric' as const,
    'aria-invalid': Boolean(errors?.[key]) || undefined,
    'aria-describedby': errors?.[key] ? `goal-${key}-error` : undefined,
    onChange: (event: React.ChangeEvent<HTMLInputElement>) => onChange({ ...draft, [key]: event.target.value }),
  });
  return <div className="goal-limits-grid">
    <label>轮次上限
      <input {...field('turns')} placeholder={String(GOAL_DEFAULTS.max_turns)} />
      <small>1–200 轮{requireAboveUsage && usage ? `；需高于已用 ${usage.turns}` : ''}</small>
      {errors?.turns && <span role="alert" id="goal-turns-error">{errors.turns}</span>}
    </label>
    <label>时间上限（分钟）
      <input {...field('minutes')} placeholder={String(GOAL_DEFAULTS.max_seconds / 60)} />
      <small>1–1440 分钟{requireAboveUsage && usage ? `；已用 ${formatSecondsCompact(usage.seconds)}` : ''}</small>
      {errors?.minutes && <span role="alert" id="goal-minutes-error">{errors.minutes}</span>}
    </label>
    <label>tokens 上限
      <input {...field('tokens')} placeholder={formatTokensCompact(GOAL_DEFAULTS.max_tokens)} />
      <small>1 万–5000 万，可写“200 万”{requireAboveUsage && usage ? `；已用 ${formatTokensCompact(usage.tokens)}` : ''}</small>
      <small>按预估输入限制生成量，单次请求的实际用量可能超出上限。</small>
      {errors?.tokens && <span role="alert" id="goal-tokens-error">{errors.tokens}</span>}
    </label>
  </div>;
}

export function GoalEditor({ draft, onChange, onSubmit, onCancel, busy, error, headerControl }: {
  draft: GoalDraft;
  onChange: (draft: GoalDraft) => void;
  onSubmit: () => void;
  onCancel?: () => void;
  busy?: boolean;
  error?: string;
  headerControl?: ReactNode;
}) {
  const [attempted, setAttempted] = useState(false);
  const result = useMemo(() => validateGoalDraft(draft), [draft]);
  const errors = attempted ? result.errors : {};
  const submit = () => {
    setAttempted(true);
    if (!result.valid) return;
    onSubmit();
  };
  return <form className="composer goal-editor" aria-label="目标编辑器" onSubmit={(event) => { event.preventDefault(); submit(); }}>
    {headerControl && <div className="goal-editor-head">
      <span className="goal-editor-title"><Icon name="goal" size={15} /><span>持久目标</span></span>
      {headerControl}
    </div>}
    <label className="goal-field">目标
      <textarea value={draft.objective} rows={4} maxLength={4000} required autoFocus placeholder="描述要完成的结果" aria-invalid={Boolean(errors.objective) || undefined}
        onChange={(event) => onChange({ ...draft, objective: event.target.value })} />
      <small>{[...draft.objective].length}/4000{errors.objective && <span role="alert"> · {errors.objective}</span>}</small>
    </label>
    <label className="goal-field">完成标准 <em>可选</em>
      <textarea value={draft.criteria} rows={3} maxLength={4000} placeholder="每行一条；系统会分别检查" aria-invalid={Boolean(errors.criteria) || undefined}
        onChange={(event) => onChange({ ...draft, criteria: event.target.value })} />
      <small>每行会作为一条独立标准检查{errors.criteria && <span role="alert"> · {errors.criteria}</span>}</small>
    </label>
    <div className="goal-limits-toggle">
      <button type="button" aria-expanded={draft.expanded} onClick={() => onChange({ ...draft, expanded: !draft.expanded })}>
        <Icon name={draft.expanded ? 'down' : 'right'} />上限
      </button>
      {!draft.expanded && <span>20 轮 · 2 小时 · 200 万 tokens</span>}
    </div>
    {draft.expanded && <GoalLimitsFields draft={draft} onChange={onChange} errors={errors} />}
    {error && <p className="goal-error" role="alert">{error}</p>}
    <div className="goal-editor-actions">
      <span>开始后会持续检查进度；不会代替你批准任何操作。</span>
      {onCancel && <Button type="button" disabled={busy} onClick={onCancel}>取消</Button>}
      <Button type="submit" variant="primary" disabled={busy}>{busy ? '正在开始…' : '开始目标'}</Button>
    </div>
  </form>;
}

