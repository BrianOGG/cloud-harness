import { useCallback, useEffect, useRef, useState } from 'react';
import { api, isNotFound } from './api';
import type { GoalRunLink, SessionGoal } from './api';

export const GOAL_DEFAULTS = { max_turns: 20, max_seconds: 7200, max_tokens: 2_000_000 } as const;
export const GOAL_BOUNDS = {
  turns: [1, 200],
  minutes: [1, 1440],
  tokens: [10_000, 50_000_000],
} as const;

export type WorkMode = 'normal' | 'plan' | 'goal';
export type GoalDraft = {
  objective: string;
  criteria: string;
  turns: string;
  minutes: string;
  tokens: string;
  expanded: boolean;
};
export const emptyGoalDraft: GoalDraft = { objective: '', criteria: '', turns: '', minutes: '', tokens: '', expanded: false };
export const openGoalStatus = (status?: string) => status === 'active' || status === 'waiting' || status === 'paused' || status === 'blocked' || status === 'budget_limited';
export const terminalGoalStatus = (status?: string) => status === 'complete' || status === 'cleared';

export function formatTokensCompact(value: number) {
  if (value >= 10_000) {
    const wan = value / 10_000;
    return `${Number.isInteger(wan) ? wan : wan.toFixed(wan >= 100 ? 0 : 1)} 万`;
  }
  return String(value);
}
export function parseTokensInput(text: string): number | null {
  const compact = text.trim().replace(/[,\s]/g, '');
  const match = /^(\d+(?:\.\d+)?)(万)?$/.exec(compact);
  if (!match) return null;
  const value = Number(match[1]) * (match[2] ? 10_000 : 1);
  return Number.isFinite(value) && Number.isInteger(value) ? value : null;
}
export function formatSecondsCompact(seconds: number) {
  if (seconds < 60) return `${seconds} 秒`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest ? `${hours} 小时 ${rest} 分钟` : `${hours} 小时`;
}

export function validateGoalDraft(draft: GoalDraft, usage?: { turns: number; seconds: number; tokens: number }, requireAboveUsage = false) {
  const errors: Record<string, string> = {};
  const values: { max_turns?: number; max_seconds?: number; max_tokens?: number } = {};
  if ([...draft.objective].length > 4000) errors.objective = '目标最多 4000 字';
  if (!draft.objective.trim()) errors.objective = '请填写目标';
  if ([...draft.criteria].length > 4000) errors.criteria = '完成标准最多 4000 字';
  const number = (text: string) => /^\d+$/.test(text.trim()) ? Number(text.trim()) : null;
  if (draft.turns.trim()) {
    const value = number(draft.turns);
    if (value === null || value < GOAL_BOUNDS.turns[0] || value > GOAL_BOUNDS.turns[1]) errors.turns = `轮次上限为 ${GOAL_BOUNDS.turns[0]}–${GOAL_BOUNDS.turns[1]}`;
    else if (requireAboveUsage && usage && value <= usage.turns) errors.turns = `轮次上限必须高于已用 ${usage.turns}`;
    else values.max_turns = value;
  }
  if (draft.minutes.trim()) {
    const value = number(draft.minutes);
    if (value === null || value < GOAL_BOUNDS.minutes[0] || value > GOAL_BOUNDS.minutes[1]) errors.minutes = '时间上限为 1–1440 分钟';
    else if (requireAboveUsage && usage && value * 60 <= usage.seconds) errors.minutes = `时间上限必须高于已用 ${formatSecondsCompact(usage.seconds)}`;
    else values.max_seconds = value * 60;
  }
  if (draft.tokens.trim()) {
    const value = parseTokensInput(draft.tokens);
    if (value === null || value < GOAL_BOUNDS.tokens[0] || value > GOAL_BOUNDS.tokens[1]) errors.tokens = 'tokens 上限为 1 万–5000 万';
    else if (requireAboveUsage && usage && value <= usage.tokens) errors.tokens = `tokens 上限必须高于已用 ${formatTokensCompact(usage.tokens)}`;
    else values.max_tokens = value;
  }
  return { errors, values, valid: Object.keys(errors).length === 0 };
}

export function goalDraftFrom(goal: SessionGoal): GoalDraft {
  return {
    objective: goal.objective,
    criteria: goal.success_criteria,
    turns: String(goal.max_turns),
    minutes: String(Math.round(goal.max_seconds / 60)),
    tokens: formatTokensCompact(goal.max_tokens),
    expanded: true,
  };
}

export function goalPayload(draft: GoalDraft) {
  const { values } = validateGoalDraft(draft);
  return {
    objective: draft.objective.trim(),
    ...(draft.criteria.trim() ? { success_criteria: draft.criteria.trim() } : {}),
    ...values,
  };
}

export function verdictInfo(goal: SessionGoal, runs: GoalRunLink[]) {
  const row = [...runs].reverse().find((run) => run.verdict);
  if (row?.verdict) return { verdict: row.verdict, reason: row.verdict_reason || '', missing: row.verdict_missing || [] };
  const text = goal.last_verdict || '';
  const match = /^(met|not_met|impossible):?\s*([\s\S]*)$/.exec(text);
  if (match) return { verdict: match[1], reason: match[2] || '', missing: [] };
  return { verdict: '', reason: text, missing: [] };
}

export function waitReasonLabel(reason: string) {
  const labels: Record<string, string> = {
    wait_approval: '等待批准',
    wait_user: '等待你的回答',
    wait_budget: '等待补充预算',
    wait_reconciliation: '等待核对工具结果',
    wait_unknown: '等待处理',
    server_restart: '服务重启后已暂停',
    user_stop: '已手动停止',
  };
  return labels[reason] || reason;
}

export function useSessionGoal(sessionId: string | null, activityKey: string) {
  const [state, setState] = useState<{ session: string | null; goal?: SessionGoal; runs: GoalRunLink[]; loading: boolean; error: string }>({ session: null, runs: [], loading: false, error: '' });
  const request = useRef(0);
  const refresh = useCallback(async () => {
    if (!sessionId) return;
    const identity = ++request.current;
    try {
      const goal = await api.getGoal(sessionId);
      const runs = goal ? await api.listGoalRuns(sessionId).catch(() => [] as GoalRunLink[]) : [];
      if (request.current !== identity) return;
      setState({ session: sessionId, goal: goal ?? undefined, runs, loading: false, error: '' });
    } catch (reason) {
      if (request.current !== identity) return;
      if (isNotFound(reason)) setState({ session: sessionId, runs: [], loading: false, error: '' });
      else setState((previous) => ({ session: sessionId, goal: previous.session === sessionId ? previous.goal : undefined, runs: previous.session === sessionId ? previous.runs : [], loading: false, error: reason instanceof Error ? reason.message : String(reason) }));
    }
  }, [sessionId]);

  useEffect(() => {
    request.current += 1;
    if (!sessionId) return;
    void Promise.resolve().then(refresh);
  }, [sessionId, refresh]);

  // Run events mean goal accounting, verification, or waiting state may have changed.
  useEffect(() => {
    if (!sessionId || !activityKey) return;
    const timer = window.setTimeout(() => void refresh(), 250);
    return () => window.clearTimeout(timer);
  }, [sessionId, activityKey, refresh]);

  const open = sessionId && state.session === sessionId && state.goal && openGoalStatus(state.goal.status);
  useEffect(() => {
    if (!sessionId || !open) return;
    const tick = () => { if (document.visibilityState === 'visible') void refresh(); };
    const timer = window.setInterval(tick, 4000);
    document.addEventListener('visibilitychange', tick);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', tick);
    };
  }, [sessionId, open, refresh]);

  const matches = state.session === sessionId;
  return {
    goal: matches ? state.goal : undefined,
    runs: matches ? state.runs : [],
    loading: Boolean(sessionId && (!matches || state.loading)),
    error: matches ? state.error : '',
    refresh,
  };
}
