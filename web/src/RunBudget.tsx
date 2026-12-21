import { useId, useState } from 'react';
import type { Budget } from './api';
import { getBudgetCounters } from './budget';
import { Icon } from './Icon';
import { ActionHint } from './components/ui/tooltip';

const secondaryLabels = new Set(['脚本调用', '子任务']);

export function RunBudget({ budget }: { budget: Budget }) {
  const [expanded, setExpanded] = useState(false);
  const detailId = useId();
  const visible = getBudgetCounters(budget).filter(({ label, used, max, usedText }) =>
    (!secondaryLabels.has(label) || used > 0) && (max > 0 || usedText !== '费用未知'));
  const breakdown = visible.find(counter => counter.icon === 'tokens')?.details;
  const maxDuration = budget.max_duration_sec ?? 0;
  return (
    <div className="budget-grid" aria-label="运行预算">
      {maxDuration > 0 && <div className="budget-stat" key="运行时长" title="运行时长上限；0 表示不限">
        <div className="budget-stat-top">运行时长</div>
        <div className="budget-value"><strong>{maxDuration.toLocaleString('en-US')}</strong><span> 秒</span></div>
      </div>}
      {visible.map(({ label, used, max, icon, usedText, maxText, details, title }) => {
        const ratio = max > 0 ? Math.min(100, Math.round((used / max) * 100)) : 0;
        return (
          <div className="budget-stat" key={label}>
            <div className="budget-stat-top">
              {icon === 'tokens' && breakdown
                ? <ActionHint label={title || label} disabled={expanded}>
                  <button type="button" className="budget-toggle" aria-label="Token 明细" aria-description={title} aria-expanded={expanded} aria-controls={detailId} onClick={() => setExpanded(!expanded)}>
                    {label}<Icon name={expanded ? 'down' : 'right'} size={14} />
                  </button>
                </ActionHint>
                : <span>{label}</span>}
            </div>
            {/^[\d$]/.test(usedText)
              ? <div className="budget-value"><strong>{usedText}</strong>{max > 0 && <span> / {maxText}</span>}</div>
              : <div className="budget-value budget-unknown">{usedText}{max > 0 && <span> · 上限 {maxText}</span>}</div>}
            {max > 0 && <div className="budget-track"><span style={{ width: `${ratio}%` }} /></div>}
            {icon !== 'tokens' && details && <div className="budget-details">{details.map((detail) => <span key={detail}>{detail}</span>)}</div>}
          </div>
        );
      })}
      {breakdown && <div id={detailId} hidden={!expanded} className="budget-breakdown">
        {breakdown.map(detail => <span key={detail}>{detail}</span>)}
      </div>}
    </div>
  );
}
