import type { UsageAnalyticsResponse, UsageDailyPoint, UsagePeriod } from './api';

export type HeatmapMetric = 'tokens' | 'output' | 'calls';

export interface HeatmapCell {
  date: string;
  inRange: boolean;
  value: number;
  level: 0 | 1 | 2 | 3 | 4;
  point?: UsageDailyPoint;
}

export interface HeatmapGrid {
  weeks: HeatmapCell[][];
  monthLabels: { weekIndex: number; label: string }[];
  maxValue: number;
}

const integers = new Intl.NumberFormat('en-US');

export function formatCompactNumber(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return '0';
  if (value >= 1_000_000_000) return `${(value / 1_000_000_000).toFixed(2)}B`;
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(value >= 10_000_000 ? 1 : 2)}M`;
  if (value >= 10_000) return `${(value / 1_000).toFixed(1)}K`;
  if (value >= 1_000) return `${(value / 1_000).toFixed(2)}K`;
  return integers.format(Math.round(value));
}

export function formatUsageRate(rate: number | null | undefined): string {
  if (typeof rate !== 'number' || !Number.isFinite(rate)) return '未上报';
  const pct = Math.min(100, Math.max(0, rate * 100));
  if (pct === 0 || pct === 100) return `${Math.round(pct)}%`;
  return `${pct.toFixed(1)}%`;
}

export function formatUsageSpeed(tokPerSec: number | null | undefined): string {
  if (typeof tokPerSec !== 'number' || !Number.isFinite(tokPerSec) || tokPerSec <= 0) return '—';
  const formatted = tokPerSec >= 100 ? formatCompactNumber(tokPerSec) : tokPerSec.toFixed(1);
  return `${formatted} tok/s`;
}

function parseISODate(date: string): Date {
  const [y, m, d] = date.split('-').map(Number);
  return new Date(Date.UTC(y, (m || 1) - 1, d || 1));
}

function formatISODate(date: Date): string {
  const y = date.getUTCFullYear();
  const m = String(date.getUTCMonth() + 1).padStart(2, '0');
  const d = String(date.getUTCDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

function addDaysUTC(date: Date, delta: number): Date {
  const next = new Date(date.getTime());
  next.setUTCDate(next.getUTCDate() + delta);
  return next;
}

function metricValue(point: Pick<UsageDailyPoint, 'total_tokens' | 'output_tokens' | 'model_calls'> | undefined, metric: HeatmapMetric): number {
  if (!point) return 0;
  if (metric === 'output') return point.output_tokens;
  if (metric === 'calls') return point.model_calls;
  return point.total_tokens;
}

export function usageTrend(data: UsageAnalyticsResponse, period: UsagePeriod, metric: HeatmapMetric) {
  if (period === 'day') {
    return (data.hourly ?? []).map((hour) => ({
      date: String(hour.hour).padStart(2, '0') + ':00',
      value: metricValue(hour, metric),
    }));
  }
  const start = parseISODate(data.start_date);
  const end = parseISODate(data.end_date);
  const monthly = period === 'all' && data.days > 60;
  const values = new Map<string, number>();
  for (let d = start; d <= end; d = addDaysUTC(d, 1)) {
    const date = formatISODate(d);
    values.set(monthly ? date.slice(0, 7) : date, 0);
  }
  for (const point of data.daily) {
    const date = monthly ? point.date.slice(0, 7) : point.date;
    if (values.has(date)) values.set(date, values.get(date)! + metricValue(point, metric));
  }
  return Array.from(values, ([date, value]) => ({ date, value }));
}

function intensityLevel(value: number, maxValue: number): 0 | 1 | 2 | 3 | 4 {
  if (value <= 0 || maxValue <= 0) return 0;
  const score = Math.sqrt(value / maxValue);
  if (score <= 0.28) return 1;
  if (score <= 0.55) return 2;
  if (score <= 0.8) return 3;
  return 4;
}

// Builds a Sunday-to-Saturday calendar matrix covering [startDate, endDate]
// with square-root intensity binning (Codex / Magpie / GitHub style).
export function buildHeatmapGrid(
  startDate: string,
  endDate: string,
  daily: readonly UsageDailyPoint[],
  metric: HeatmapMetric,
): HeatmapGrid {
  const start = parseISODate(startDate);
  const end = parseISODate(endDate);
  if (Number.isNaN(start.getTime()) || Number.isNaN(end.getTime()) || start > end) {
    return { weeks: [], monthLabels: [], maxValue: 0 };
  }
  const byDate = new Map<string, UsageDailyPoint>();
  let maxValue = 0;
  for (const point of daily) {
    byDate.set(point.date, point);
    const v = metricValue(point, metric);
    if (v > maxValue) maxValue = v;
  }

  const gridStart = addDaysUTC(start, -start.getUTCDay());
  const gridEnd = addDaysUTC(end, 6 - end.getUTCDay());
  const weeks: HeatmapCell[][] = [];
  const monthLabels: { weekIndex: number; label: string }[] = [];
  let prevMonth = -1;

  for (let cursor = gridStart, weekIndex = 0; cursor <= gridEnd; cursor = addDaysUTC(cursor, 7), weekIndex++) {
    const col: HeatmapCell[] = [];
    let monthForWeek = -1;
    for (let dow = 0; dow < 7; dow++) {
      const day = addDaysUTC(cursor, dow);
      const iso = formatISODate(day);
      const inRange = day >= start && day <= end;
      if (inRange && monthForWeek < 0) monthForWeek = day.getUTCMonth();
      if (inRange && day.getUTCDate() === 1) monthForWeek = day.getUTCMonth();
      const point = inRange ? byDate.get(iso) : undefined;
      const value = metricValue(point, metric);
      col.push({
        date: iso,
        inRange,
        value,
        level: inRange ? intensityLevel(value, maxValue) : 0,
        point,
      });
    }
    if (monthForWeek >= 0 && monthForWeek !== prevMonth) {
      // A partial first month can leave only one column before the next label.
      // Use the next full week of that month instead of skipping its label.
      const labelWeek = weekIndex === 1 ? 2 : weekIndex;
      if (labelWeek === weekIndex || addDaysUTC(cursor, 7) <= end) {
        monthLabels.push({ weekIndex: labelWeek, label: `${monthForWeek + 1}月` });
      }
      prevMonth = monthForWeek;
    }
    weeks.push(col);
  }
  return { weeks, monthLabels, maxValue };
}

export function dayDetailSummary(cell: HeatmapCell): string {
  const p = cell.point;
  if (!p || (p.total_tokens <= 0 && p.model_calls <= 0)) {
    return `${cell.date} · 当日无模型调用`;
  }
  const parts = [
    cell.date,
    `总计 ${formatCompactNumber(p.total_tokens)}（输入 ${formatCompactNumber(p.input_tokens)} · 输出 ${formatCompactNumber(p.output_tokens)}）`,
  ];
  if (p.cache_reported_input_tokens > 0) {
    parts.push(`缓存 ${formatUsageRate(p.cached_tokens / p.cache_reported_input_tokens)}`);
  }
  if (p.output_tokens > 0 && p.latency_ms > 0) {
    parts.push(formatUsageSpeed(p.output_tokens / (p.latency_ms / 1000)));
  }
  parts.push(`${integers.format(p.model_calls)} 次调用`);
  if (p.top_model) parts.push(`主力 ${p.top_model}`);
  return parts.join(' · ');
}
