import type { Budget, BudgetExtension } from './api';
import type { IconName } from './Icon';

const counters = [
  ['模型调用', 'used_model_calls', 'max_model_calls', 'spark'],
  ['工具调用', 'used_tool_calls', 'max_tool_calls', 'tool'],
  ['脚本调用', 'used_script_calls', 'max_script_calls', 'terminal'],
  ['子任务', 'used_child_runs', 'max_child_runs', 'branch'],
] as const;

const usedTokens = (budget: Budget) => (budget?.used_input_tokens ?? 0) + (budget?.used_output_tokens ?? 0);
const usd = (amount: number) => `$${amount.toFixed(amount > 0 && amount < 0.01 ? 4 : 2)}`;
const tokenCount = (value: number) => value.toLocaleString('en-US');

function formatPercent(ratio: number): string {
  const pct = Math.min(100, Math.max(0, ratio * 100));
  if (pct === 0 || pct === 100) return `${Math.round(pct)}%`;
  return `${pct.toLocaleString('en-US', { minimumFractionDigits: 1, maximumFractionDigits: 1 })}%`;
}

function formatTokenSpeed(outputTokens: number, latencyMs: number): string {
  const tokPerSec = outputTokens / (latencyMs / 1000);
  if (!Number.isFinite(tokPerSec) || tokPerSec <= 0) return '';
  const value = tokPerSec >= 100
    ? Math.round(tokPerSec).toLocaleString('en-US')
    : tokPerSec.toFixed(1);
  return `${value} tok/s`;
}

export interface TurnReplyMetrics {
  items: string[];
  tooltip: string;
}

// Compact secondary metrics displayed beside reply actions: output tokens,
// generation speed (tok/s), and prompt-cache hit rate.
export function getTurnReplyMetrics(total: Budget | undefined): TurnReplyMetrics | null {
  const budget = total?.reply_usage ?? total;
  if (!budget) return null;
  const input = budget.used_input_tokens ?? 0;
  const output = budget.used_output_tokens ?? 0;
  const cached = budget.used_cached_input_tokens ?? 0;
  const reasoning = budget.used_reasoning_tokens ?? 0;
  const latencyMs = budget.used_model_latency_ms ?? 0;
  const hasCache = Boolean((budget.cache_reported || cached > 0) && input > 0);
  if (output <= 0 && !hasCache) return null;

  const items: string[] = [];
  if (output > 0) items.push(`输出 ${tokenCount(output)}`);
  const speed = output > 0 && latencyMs > 0 ? formatTokenSpeed(output, latencyMs) : '';
  if (speed) items.push(speed);
  if (hasCache) items.push(`缓存 ${formatPercent(cached / input)}`);
  if (items.length === 0) return null;

  const tooltipParts: string[] = [];
  if (input > 0 || output > 0) {
    const outDetail = reasoning > 0 ? `${tokenCount(output)}（含推理 ${tokenCount(reasoning)}）` : tokenCount(output);
    tooltipParts.push(`输入 ${tokenCount(input)} · 输出 ${outDetail}`);
  }
  if (hasCache) tooltipParts.push(`缓存命中 ${tokenCount(cached)}（${formatPercent(cached / input)}）`);
  if (speed && latencyMs > 0) tooltipParts.push(`模型耗时 ${(latencyMs / 1000).toFixed(1)}s（${speed}）`);
  return { items, tooltip: tooltipParts.join(' · ') };
}

// Input already includes cache reads/writes; reasoning is a subset of output.
export function getTokenBreakdown(budget: Budget): string[] {
  const input = budget?.used_input_tokens ?? 0;
  const output = budget?.used_output_tokens ?? 0;
  const cached = budget?.used_cached_input_tokens ?? 0;
  const creation = budget?.used_cache_creation_input_tokens ?? 0;
  const reasoning = budget?.used_reasoning_tokens ?? 0;
  const latencyMs = budget?.used_model_latency_ms ?? 0;
  const details = [`输入 ${tokenCount(input)} · 输出 ${tokenCount(output)}`];
  if (budget?.cache_reported || cached > 0) {
    const rate = input > 0 ? `（占总输入 ${((cached / input) * 100).toLocaleString('en-US', { maximumFractionDigits: 1 })}%）` : '';
    details.push(`缓存命中 ${tokenCount(cached)}${rate}`);
  }
  if (creation > 0) details.push(`缓存写入 ${tokenCount(creation)}`);
  if (budget?.reasoning_reported || reasoning > 0) details.push(`其中推理 ${tokenCount(reasoning)}`);
  if (output > 0 && latencyMs > 0) {
    const speed = formatTokenSpeed(output, latencyMs);
    if (speed) details.push(`生成速度 ${speed}（模型耗时 ${(latencyMs / 1000).toFixed(1)}s）`);
  }
  return details;
}

export interface BudgetCounter {
  label: string;
  used: number;
  max: number;
  icon: IconName;
  usedText: string;
  // "不限" for a token or cost limit of 0.
  maxText: string;
  details?: string[];
  title?: string;
}

export function getBudgetCounters(budget: Budget): BudgetCounter[] {
  const calls = counters.map(([label, usedKey, maxKey, icon]) => {
    const used = budget?.[usedKey] ?? 0;
    const max = budget?.[maxKey] ?? 0;
    return { label, used, max, icon, usedText: String(used), maxText: String(max) };
  });
  const tokens = usedTokens(budget);
  const maxTokens = budget?.max_tokens ?? 0;
  const cost = budget?.used_cost_usd ?? 0;
  const maxCost = budget?.max_cost_usd ?? 0;
  const pricedCalls = budget?.priced_model_calls ?? 0;
  const hasEstimate = pricedCalls > 0 || cost > 0;
  const costText = hasEstimate ? usd(cost) : budget?.used_model_calls ? '费用未知' : '暂无用量';
  const partialCost = hasEstimate && pricedCalls < (budget?.used_model_calls ?? 0);
  return [
    ...calls,
    { label: 'Token', used: tokens, max: maxTokens, icon: 'tokens', usedText: tokens.toLocaleString('en-US'), maxText: maxTokens > 0 ? maxTokens.toLocaleString('en-US') : '不限', details: getTokenBreakdown(budget), title: '总量为输入 + 输出；输入含缓存命中与缓存写入；推理含在输出内。未报告的缓存或推理数据不显示。' },
    { label: '预估费用', used: cost, max: maxCost, icon: 'cost', usedText: costText, maxText: maxCost > 0 ? usd(maxCost) : '不限',
      details: partialCost ? ['仅含已计价用量'] : undefined },
  ];
}

// What a run waiting for budget needs before it can make another model call:
// every limit it has reached is raised. A token or cost limit goes to half of
// the limit above what is already used, since the last call may have crossed it.
export function budgetExtension(budget: Budget): { title: string; label: string; extension: BudgetExtension } {
  const extension: BudgetExtension = {};
  const titles: string[] = [];
  const labels: string[] = [];
  const maxTokens = budget?.max_tokens ?? 0;
  if (maxTokens > 0 && usedTokens(budget) >= maxTokens) {
    extension.extra_tokens = usedTokens(budget) - maxTokens + Math.ceil(maxTokens / 2);
    titles.push('Token 预算已用完');
    labels.push(`${extension.extra_tokens.toLocaleString('en-US')} 个 token`);
  }
  const maxCost = budget?.max_cost_usd ?? 0;
  const cost = budget?.used_cost_usd ?? 0;
  if (maxCost > 0 && cost >= maxCost) {
    extension.extra_cost_usd = Math.max(Math.ceil((cost - maxCost + maxCost / 2) * 100) / 100, 0.01);
    titles.push('费用预算已用完');
    labels.push(`${usd(extension.extra_cost_usd)} 费用上限`);
  }
  if (titles.length === 0 || (budget?.used_model_calls ?? 0) >= (budget?.max_model_calls ?? 0)) {
    extension.extra_model_calls = 10;
    titles.unshift('模型调用预算已用完');
    labels.unshift('10 次模型调用');
  }
  return { title: titles.length === 1 ? titles[0] : '运行预算已用完', label: `增加 ${labels.join('、')}`, extension };
}
