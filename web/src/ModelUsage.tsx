import { useEffect, useMemo, useRef, useState } from 'react';
import { api } from './api';
import type { UsageAnalyticsResponse, UsagePeriod } from './api';
import { Button } from './components/ui/button';
import { SegmentedControl } from './components/ui/segmented-control';
import { Skeleton } from './components/ui/skeleton';
import { Icon } from './Icon';
import { SettingsEmpty } from './SettingsEmpty';
import {
  buildHeatmapGrid,
  dayDetailSummary,
  formatCompactNumber,
  formatUsageRate,
  formatUsageSpeed,
  type HeatmapMetric,
  usageTrend,
} from './usageHeatmap';

const integers = new Intl.NumberFormat('en-US');
const currency = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 4 });
const weekdayLabels = ['日', '一', '二', '三', '四', '五', '六'];

function usageProviderLabel(row: UsageAnalyticsResponse['by_model'][number]): string {
  const providerName = 'provider_name' in row && typeof row.provider_name === 'string' ? row.provider_name.trim() : '';
  return providerName || row.provider || '';
}

function useUsage(period: UsagePeriod | undefined, model: string, revision: number) {
  const key = JSON.stringify([period, model, revision]);
  const [result, setResult] = useState<{ key: string; data?: UsageAnalyticsResponse; error?: string }>();
  useEffect(() => {
    const controller = new AbortController();
    api.getUsageAnalytics({
      period,
      days: period ? undefined : 365,
      tzOffsetMinutes: -new Date().getTimezoneOffset(),
      model: model || undefined,
      signal: controller.signal,
    }).then((data) => {
      if (!controller.signal.aborted) setResult({ key, data });
    }).catch((reason: unknown) => {
      if (controller.signal.aborted) return;
      const error = reason instanceof Error && reason.message ? reason.message : '读取模型用量失败，请重试。';
      setResult({ key, error });
    });
    return () => controller.abort();
  }, [period, model, key]);
  return result?.key === key ? result : { key };
}

function OutputSpeed({ value }: { value: number | null | undefined }) {
  const [number, unit] = formatUsageSpeed(value).split(' ');
  return <strong className="tabular-nums">{number}{unit && <span className="unit"> {unit}</span>}</strong>;
}

export function ModelUsage() {
  const [period, setPeriod] = useState<UsagePeriod>('month');
  const [metric, setMetric] = useState<HeatmapMetric>('tokens');
  const [selectedModel, setSelectedModel] = useState('');
  const [revision, setRevision] = useState(0);
  const { data, error } = useUsage(period, selectedModel, revision);
  const activity = useUsage(undefined, selectedModel, revision);
  const loading = !data && !error;
  const clearModel = () => setSelectedModel('');
  const toggleModel = (model: string) => setSelectedModel(model === selectedModel ? '' : model);
  const refresh = () => setRevision((value) => value + 1);
  const summary = data?.summary;
  const hasAnyData = Boolean(data && (data.summary.model_calls > 0 || data.by_model.length > 0));
  const modelFilterChip = selectedModel ? (
    <button
      type="button"
      className="usage-filter-chip"
      onClick={clearModel}
      title="清除模型筛选"
      aria-label={`清除模型筛选：${selectedModel}`}
    >
      <code>{selectedModel}</code>
      <Icon name="close" size={12} />
    </button>
  ) : null;

  return (
    <section className="usage-page" aria-label="模型用量统计">
      <div className="page-head">
        <div>
          <h2>模型用量</h2>
          <p className="usage-subtitle">按本地日历统计模型 Token 消耗、缓存命中率与输出速度</p>
        </div>
        <div className="settings-actions">
          <SegmentedControl<UsagePeriod>
            label="统计时间范围"
            value={period}
            onChange={setPeriod}
            options={[
              { value: 'day', label: '日' },
              { value: 'week', label: '周' },
              { value: 'month', label: '月' },
              { value: 'all', label: '累计' },
            ]}
          />
          <Button type="button" variant="ghost" disabled={loading} onClick={refresh}>
            <Icon name={loading ? 'loading' : 'refresh'} size={14} />刷新
          </Button>
        </div>
      </div>

      {!data && loading && (
        <div className="usage-loading" role="status">
          <span className="sr-only">正在读取模型用量统计…</span>
          <div className="stat-grid">
            <Skeleton className="h-24 rounded-lg" />
            <Skeleton className="h-24 rounded-lg" />
            <Skeleton className="h-24 rounded-lg" />
            <Skeleton className="h-24 rounded-lg" />
          </div>
          <Skeleton className="h-44 w-full rounded-lg" />
          <Skeleton className="h-32 w-full rounded-lg" />
        </div>
      )}

      {error && (
        <div className="observability-error" role="alert">
          <strong>模型用量加载失败</strong>
          <span>{error}</span>
          <Button type="button" variant="secondary" onClick={refresh}>重试</Button>
        </div>
      )}

      {data && summary && (
        <div className="usage-heatmap-title">
          <span className="usage-range-label tabular-nums">{data.start_date === data.end_date ? data.end_date : data.start_date + ' – ' + data.end_date}</span>
          {modelFilterChip}
          {typeof summary.estimated_cost_usd === 'number' && <span className="usage-range-label">预估费用 {currency.format(summary.estimated_cost_usd)}</span>}
        </div>
      )}
      {summary && hasAnyData && (
        <section className="stat-grid" aria-label="模型用量总览">
          <article className="stat-tile" title={`总计 ${integers.format(summary.total_tokens)} Token（输入 ${integers.format(summary.input_tokens)} · 输出 ${integers.format(summary.output_tokens)}）`}>
            <span>总 Token{selectedModel ? ` · ${selectedModel}` : ''}</span>
            <strong className="tabular-nums">{formatCompactNumber(summary.total_tokens)}</strong>
            <small className="tabular-nums">输入 {formatCompactNumber(summary.input_tokens)} · 输出 {formatCompactNumber(summary.output_tokens)}</small>
          </article>
          <article className="stat-tile">
            <span>模型调用</span>
            <strong className="tabular-nums">{integers.format(summary.model_calls)}</strong>
            <small>累计耗时 {(summary.total_latency_ms / 1000).toFixed(1)} 秒</small>
          </article>
          <article className="stat-tile" title={summary.cache_reported_input_tokens > 0 ? `缓存命中 ${integers.format(summary.cached_tokens)} / 已上报输入 ${integers.format(summary.cache_reported_input_tokens)}` : '模型未上报缓存指标'}>
            <span>缓存命中率</span>
            <strong className="tabular-nums">{formatUsageRate(summary.cache_hit_rate)}</strong>
            <small className="tabular-nums">
              {summary.cache_reported_input_tokens > 0
                ? `命中 ${formatCompactNumber(summary.cached_tokens)} / 已上报输入 ${formatCompactNumber(summary.cache_reported_input_tokens)} Token`
                : '当前范围未上报缓存'}
            </small>
          </article>
          <article className="stat-tile">
            <span>平均输出速度</span>
            <OutputSpeed value={summary.avg_output_tok_per_sec} />
            <small>输出 {integers.format(summary.output_tokens)} Token</small>
          </article>
        </section>
      )}
      {(activity.data || hasAnyData) && (
        <div className="usage-metric">
          <SegmentedControl<HeatmapMetric>
            label="用量指标"
            value={metric}
            onChange={setMetric}
            options={[
              { value: 'tokens', label: '总 Token' },
              { value: 'output', label: '输出' },
              { value: 'calls', label: '调用' },
            ]}
          />
        </div>
      )}
      {activity.data && <ActivityHeatmap data={activity.data} metric={metric} />}
      {activity.error && (
        <div className="observability-error" role="alert">
          <strong>热力图加载失败</strong>
          <span>{activity.error}</span>
          <Button type="button" variant="secondary" onClick={refresh}>重试</Button>
        </div>
      )}
      {data && !hasAnyData && (
        <SettingsEmpty
          icon="chart"
          title={selectedModel ? `模型 ${selectedModel} 在此期间暂无用量记录` : '暂无用量记录'}
          description={selectedModel ? '当前模型筛选没有匹配记录。清除筛选可查看全部模型的用量。' : '发起对话并完成模型调用后，这里会自动生成活动热力图与各模型消耗分布。'}
        >
          {selectedModel ? (
            <Button type="button" variant="primary" onClick={clearModel}>查看全部模型</Button>
          ) : period !== 'all' && (
            <Button type="button" variant="primary" onClick={() => setPeriod('all')}>查看累计用量</Button>
          )}
          <Button type="button" variant="ghost" onClick={refresh}>刷新数据</Button>
        </SettingsEmpty>
      )}

      {data && hasAnyData && (
        <div className="usage-sections">
          <section aria-label="用量趋势">
            <div className="usage-heatmap-head">
              <h3>用量趋势</h3>
            </div>
            <UsageTrend data={data} period={period} metric={metric} />
          </section>
          <section className="usage-models-section" aria-label="按模型用量分布">
            <div className="usage-models-head">
              <div>
                <h3>模型分布</h3>
                <span className="usage-models-hint">点击模型筛选用量和热力图</span>
              </div>
              {selectedModel && (
                <button type="button" className="ghost-button" onClick={clearModel}>查看全部模型</button>
              )}
            </div>

            <div className="usage-model-list">
              {data.by_model.map((row) => {
                const active = selectedModel === row.model;
                const sharePct = Math.round(row.share * 1000) / 10;
                const cachedShare = row.total_tokens > 0 ? Math.min(100, (row.cached_tokens / row.total_tokens) * 100) : 0;
                const provider = usageProviderLabel(row);
                return (
                  <button
                    key={row.model}
                    type="button"
                    aria-pressed={active}
                    className={`usage-model-row${active ? ' selected' : ''}`}
                    onClick={() => toggleModel(row.model)}
                  >
                    <div className="usage-model-top">
                      <div className="usage-model-id">
                        <code title={row.model}>{row.model}</code>
                        {provider && <span className="usage-provider-pill">{provider}</span>}
                      </div>
                      <div className="usage-model-total tabular-nums">
                        <strong>{formatCompactNumber(row.total_tokens)}</strong>
                        <span>{sharePct.toFixed(1)}%</span>
                      </div>
                    </div>
                    <div className="usage-model-bar" aria-hidden="true">
                      <div className="usage-model-bar-fill" style={{ width: `${Math.max(row.share * 100, row.total_tokens > 0 ? 2 : 0)}%` }}>
                        {cachedShare > 0 && <span className="usage-model-bar-cache" style={{ width: `${cachedShare}%` }} />}
                      </div>
                    </div>
                    <div className="usage-model-meta tabular-nums">
                      <span>输入 {formatCompactNumber(row.input_tokens)}</span>
                      <span>输出 {formatCompactNumber(row.output_tokens)}</span>
                      {row.reasoning_tokens > 0 && <span>含推理 {formatCompactNumber(row.reasoning_tokens)}</span>}
                      <span>缓存 {formatUsageRate(row.cache_hit_rate)}</span>
                      <span>速度 {formatUsageSpeed(row.avg_output_tok_per_sec)}</span>
                      <span>{integers.format(row.model_calls)} 次调用</span>
                      {typeof row.estimated_cost_usd === 'number' && <span>{currency.format(row.estimated_cost_usd)}</span>}
                    </div>
                  </button>
                );
              })}
            </div>
          </section>
        </div>
      )}
    </section>
  );
}

function ActivityHeatmap({ data, metric }: { data: UsageAnalyticsResponse; metric: HeatmapMetric }) {
  const [previewDate, setPreviewDate] = useState<string | null>(null);
  const [focusDate, setFocusDate] = useState(data.end_date);
  const [pinnedDate, setPinnedDate] = useState<string | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const [canScroll, setCanScroll] = useState({ earlier: false, later: false });
  const grid = useMemo(() => {
    return buildHeatmapGrid(data.start_date, data.end_date, data.daily, metric);
  }, [data, metric]);

  // Keep the most recent weeks (today) visible immediately when scrolled on narrow screens.
  useEffect(() => {
    const node = scrollRef.current;
    if (!node) return;
    const updateEdges = () => {
      const earlier = node.scrollLeft > 1;
      const later = node.scrollWidth - node.clientWidth - node.scrollLeft > 1;
      setCanScroll(current => current.earlier === earlier && current.later === later ? current : { earlier, later });
    };
    node.scrollLeft = node.scrollWidth;
    updateEdges();
    node.addEventListener('scroll', updateEdges);
    const observer = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(updateEdges);
    observer?.observe(node);
    return () => {
      node.removeEventListener('scroll', updateEdges);
      observer?.disconnect();
    };
  }, [grid.weeks.length]);

  const monthByWeek = useMemo(() => {
    const map = new Map<number, string>();
    for (const item of grid.monthLabels) map.set(item.weekIndex, item.label);
    return map;
  }, [grid.monthLabels]);

  const days = useMemo(() => grid.weeks.flat().filter(cell => cell.inRange), [grid]);
  const selectedDate = previewDate ?? pinnedDate;
  const activeCell = selectedDate
    ? days.find(cell => cell.date === selectedDate)
    : days.findLast(cell => cell.value > 0 && cell.value === grid.maxValue);

  function navigate(event: React.KeyboardEvent<HTMLButtonElement>, date: string) {
    const index = days.findIndex(cell => cell.date === date);
    let next: number;
    switch (event.key) {
      case 'ArrowLeft': next = index - 7; break;
      case 'ArrowRight': next = index + 7; break;
      case 'ArrowUp': next = index - 1; break;
      case 'ArrowDown': next = index + 1; break;
      case 'Home': next = 0; break;
      case 'End': next = days.length - 1; break;
      default: return;
    }
    event.preventDefault();
    const target = scrollRef.current?.querySelectorAll<HTMLButtonElement>('button.usage-cell')[next];
    target?.focus();
  }

  return (
    <section className="usage-heatmap-card" aria-label="每日模型用量热力图">
      <div className="usage-heatmap-head">
        <div className="usage-heatmap-title">
          <Icon name="flame" size={15} />
          <h3>活动热力图</h3>
          <span className="usage-range-label tabular-nums">近一年 · 活跃 {data.summary.active_days} 天</span>
          <span className="usage-range-label">连续 {data.summary.current_streak} 天 · 最长 {data.summary.longest_streak} 天</span>
        </div>
        {(canScroll.earlier || canScroll.later) && <div className="settings-actions">
          <button type="button" className="icon-button" aria-label="查看更早月份" disabled={!canScroll.earlier}
            onClick={() => scrollRef.current?.scrollBy({ left: -scrollRef.current.clientWidth * 0.85 })}><Icon name="left" /></button>
          <button type="button" className="icon-button" aria-label="查看更晚月份" disabled={!canScroll.later}
            onClick={() => scrollRef.current?.scrollBy({ left: scrollRef.current.clientWidth * 0.85 })}><Icon name="right" /></button>
        </div>}
      </div>
      <div className="usage-heatmap-scroll" ref={scrollRef}>
        <div className="usage-heatmap-matrix" role="grid" aria-label="每日消耗热力图矩阵">
          <div className="usage-month-row" aria-hidden="true">
            <span className="usage-axis-spacer" />
            <div className="usage-month-track">
              {grid.weeks.map((_, weekIndex) => (
                <span key={weekIndex} className="usage-month-cell">{monthByWeek.get(weekIndex) ?? ''}</span>
              ))}
            </div>
          </div>
          <div className="usage-grid-body">
            <div className="usage-weekday-col" aria-hidden="true">
              {weekdayLabels.map((label, dow) => (
                <span key={label} className="usage-weekday-label">{dow === 1 || dow === 3 || dow === 5 ? label : ''}</span>
              ))}
            </div>
            <div className="usage-weeks-track">
              {grid.weeks.map((week, weekIndex) => (
                <div key={weekIndex} className="usage-week-col" role="row">
                  {week.map((cell) => {
                    if (!cell.inRange) {
                      return <span key={cell.date} className="usage-cell outside" aria-hidden="true" />;
                    }
                    const isPinned = pinnedDate === cell.date;
                    const label = dayDetailSummary(cell);
                    return (
                      <button
                        key={cell.date}
                        type="button"
                        role="gridcell"
                        tabIndex={cell.date === focusDate ? 0 : -1}
                        aria-label={label}
                        aria-selected={isPinned}
                        title={label}
                        className={`usage-cell level-${cell.level}${isPinned ? ' pinned' : ''}`}
                        onKeyDown={event => navigate(event, cell.date)}
                        onPointerEnter={event => {
                          if (event.pointerType === 'mouse') setPreviewDate(cell.date);
                        }}
                        onPointerLeave={() => setPreviewDate(null)}
                        onFocus={event => {
                          setFocusDate(cell.date);
                          if (event.currentTarget.matches(':focus-visible')) setPreviewDate(cell.date);
                        }}
                        onBlur={() => setPreviewDate(null)}
                        onClick={() => {
                          setPreviewDate(null);
                          setPinnedDate(prev => prev === cell.date ? null : cell.date);
                        }}
                      />
                    );
                  })}
                </div>
              ))}
            </div>
          </div>
        </div>
      </div>

      <div className="usage-heatmap-foot">
        <span className="usage-day-detail tabular-nums" role="status">
          {activeCell
            ? (selectedDate ? dayDetailSummary(activeCell) : `峰值 ${dayDetailSummary(activeCell)}`)
            : '悬停或点击任意日期格查看当日明细'}
        </span>
        <div className="usage-legend" aria-label="热力图图例">
          <span>少</span>
          <span className="usage-legend-swatch level-0" />
          <span className="usage-legend-swatch level-1" />
          <span className="usage-legend-swatch level-2" />
          <span className="usage-legend-swatch level-3" />
          <span className="usage-legend-swatch level-4" />
          <span>多</span>
        </div>
      </div>
    </section>
  );
}

function UsageTrend({ data, period, metric }: { data: UsageAnalyticsResponse; period: UsagePeriod; metric: HeatmapMetric }) {
  const bars = useMemo(() => usageTrend(data, period, metric), [data, period, metric]);
  const [selected, setSelected] = useState('');
  const peak = Math.max(1, ...bars.map((bar) => bar.value));
  const step = Math.max(1, Math.ceil(bars.length / 6));
  const active = bars.find((bar) => bar.date === selected);
  return (
    <div className="usage-trend tabular-nums">
      <div className="usage-trend-detail" role="status">
        {active ? active.date + ' · ' + integers.format(active.value) : ''}
      </div>
      <div className="usage-trend-plot">
        <div className="usage-trend-scale" aria-hidden="true">
          <span>{formatCompactNumber(peak)}</span>
          <span>{peak > 1 ? formatCompactNumber(Math.round(peak / 2)) : ''}</span>
          <span>0</span>
        </div>
        {bars.map(({ date, value }, index) => (
          <button key={date} type="button" className="usage-trend-bar"
            aria-label={date + ' · ' + integers.format(value)}
            onMouseEnter={() => setSelected(date)} onMouseLeave={() => setSelected('')}
            onFocus={() => setSelected(date)} onBlur={() => setSelected('')} onClick={() => setSelected(date)}>
            <span style={{ height: (value / peak) * 100 + '%' }} />
            {index % step === 0 && <small>{date.length === 10 ? date.slice(5) : date}</small>}
          </button>
        ))}
      </div>
    </div>
  );
}
