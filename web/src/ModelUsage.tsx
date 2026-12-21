import { useEffect, useMemo, useRef, useState } from 'react';
import { api } from './api';
import type { UsageAnalyticsResponse } from './api';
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
  type HeatmapCell,
  type HeatmapMetric,
  type UsageWindow,
} from './usageHeatmap';

const integers = new Intl.NumberFormat('en-US');
const currency = new Intl.NumberFormat('en-US', { style: 'currency', currency: 'USD', maximumFractionDigits: 4 });
const weekdayLabels = ['日', '一', '二', '三', '四', '五', '六'];

function usageProviderLabel(row: UsageAnalyticsResponse['by_model'][number]): string {
  const providerName = 'provider_name' in row && typeof row.provider_name === 'string' ? row.provider_name.trim() : '';
  return providerName || row.provider || '';
}

export function ModelUsage() {
  const [windowDays, setWindowDays] = useState<UsageWindow>('365');
  const [metric, setMetric] = useState<HeatmapMetric>('tokens');
  const [selectedModel, setSelectedModel] = useState<string>('');
  const [revision, setRevision] = useState(0);
  const [data, setData] = useState<UsageAnalyticsResponse | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [hoveredCell, setHoveredCell] = useState<HeatmapCell | null>(null);
  const [pinnedDate, setPinnedDate] = useState<string | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);

  const changeWindow = (value: UsageWindow) => {
    setLoading(true);
    setWindowDays(value);
    setPinnedDate(null);
  };

  const toggleModel = (model: string) => {
    setLoading(true);
    setSelectedModel((prev) => (prev === model ? '' : model));
  };

  const clearModel = () => {
    setLoading(true);
    setSelectedModel('');
  };

  const refresh = () => {
    setLoading(true);
    setRevision((value) => value + 1);
  };

  useEffect(() => {
    const controller = new AbortController();
    const tzOffsetMinutes = -new Date().getTimezoneOffset();
    api.getUsageAnalytics({
      days: Number(windowDays),
      tzOffsetMinutes,
      model: selectedModel || undefined,
      signal: controller.signal,
    }).then((response) => {
      if (controller.signal.aborted) return;
      setData(response);
      setError('');
      setHoveredCell(null);
      setPinnedDate((prev) => (prev && response.daily.some((item) => item.date === prev) ? prev : null));
    }).catch((reason: unknown) => {
      if (controller.signal.aborted) return;
      setError(reason instanceof Error && reason.message ? reason.message : '读取模型用量失败，请重试。');
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false);
    });
    return () => controller.abort();
  }, [windowDays, selectedModel, revision]);

  const grid = useMemo(() => {
    if (!data) return { weeks: [], monthLabels: [], maxValue: 0 };
    return buildHeatmapGrid(data.start_date, data.end_date, data.daily, metric);
  }, [data, metric]);

  // Keep the most recent weeks (today) visible immediately when scrolled on narrow screens.
  useEffect(() => {
    const node = scrollRef.current;
    if (node) node.scrollLeft = node.scrollWidth;
  }, [grid.weeks.length, windowDays]);

  const monthByWeek = useMemo(() => {
    const map = new Map<number, string>();
    for (const item of grid.monthLabels) map.set(item.weekIndex, item.label);
    return map;
  }, [grid.monthLabels]);

  const peakDay = data?.summary.peak_day;
  const activeCell = useMemo(() => {
    if (hoveredCell) return hoveredCell;
    if (pinnedDate) {
      for (const col of grid.weeks) {
        const hit = col.find((c) => c.inRange && c.date === pinnedDate);
        if (hit) return hit;
      }
    }
    if (peakDay) {
      for (const col of grid.weeks) {
        const hit = col.find((c) => c.inRange && c.date === peakDay);
        if (hit) return hit;
      }
    }
    return null;
  }, [hoveredCell, pinnedDate, grid.weeks, peakDay]);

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
          <SegmentedControl<UsageWindow>
            label="统计时间范围"
            value={windowDays}
            onChange={changeWindow}
            options={[
              { value: '30', label: '30 天' },
              { value: '90', label: '90 天' },
              { value: '365', label: '近 1 年' },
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

      {data && !error && !hasAnyData && (
        <SettingsEmpty
          icon="chart"
          title={selectedModel ? `模型 ${selectedModel} 在近 ${data.days} 天内暂无用量记录` : `近 ${data.days} 天暂无模型用量记录`}
          description={selectedModel ? '当前模型筛选没有匹配记录。清除筛选可查看全部模型的用量。' : '发起对话并完成模型调用后，这里会自动生成活动热力图与各模型消耗分布。'}
        >
          {modelFilterChip}
          {selectedModel ? (
            <Button type="button" variant="primary" onClick={clearModel}>查看全部模型</Button>
          ) : windowDays !== '365' && (
            <Button type="button" variant="primary" onClick={() => changeWindow('365')}>查看近 1 年</Button>
          )}
          <Button type="button" variant="ghost" onClick={refresh}>刷新数据</Button>
        </SettingsEmpty>
      )}

      {data && summary && !error && hasAnyData && (
        <div className="usage-sections">
          <section className="stat-grid" aria-label="模型用量总览">
            <article className="stat-tile" title={`总计 ${integers.format(summary.total_tokens)} Token（输入 ${integers.format(summary.input_tokens)} · 输出 ${integers.format(summary.output_tokens)}）`}>
              <span>总 Token{selectedModel ? ` · ${selectedModel}` : ''}</span>
              <strong className="tabular-nums">{formatCompactNumber(summary.total_tokens)}</strong>
              <small className="tabular-nums">输入 {formatCompactNumber(summary.input_tokens)} · 输出 {formatCompactNumber(summary.output_tokens)}</small>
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
            <article className="stat-tile" title={summary.total_latency_ms > 0 ? `累计模型耗时 ${(summary.total_latency_ms / 1000).toFixed(1)}s` : '暂无耗时记录'}>
              <span>平均输出速度</span>
              <strong className="tabular-nums">{formatUsageSpeed(summary.avg_output_tok_per_sec)}</strong>
              <small className="tabular-nums">
                {integers.format(summary.model_calls)} 次调用
                {typeof summary.estimated_cost_usd === 'number' ? ` · ${currency.format(summary.estimated_cost_usd)}` : ''}
              </small>
            </article>
            <article className="stat-tile" title={summary.peak_day ? `单日峰值：${summary.peak_day}（${integers.format(summary.peak_day_tokens)} Token）` : undefined}>
              <span>活跃天数</span>
              <strong className="tabular-nums">{summary.active_days} 天</strong>
              <small className="tabular-nums">连续 {summary.current_streak} 天 · 最长 {summary.longest_streak} 天</small>
            </article>
          </section>

          <section className="usage-heatmap-card" aria-label="每日模型用量热力图">
            <div className="usage-heatmap-head">
              <div className="usage-heatmap-title">
                <Icon name="flame" size={15} />
                <h3>活动热力图</h3>
                <span className="usage-range-label tabular-nums">{data.start_date} ~ {data.end_date}</span>
                {modelFilterChip}
              </div>
              <SegmentedControl<HeatmapMetric>
                label="热力图指标"
                value={metric}
                onChange={setMetric}
                options={[
                  { value: 'tokens', label: '总 Token' },
                  { value: 'output', label: '输出' },
                  { value: 'calls', label: '调用' },
                ]}
              />
            </div>

            <div className="usage-heatmap-scroll" ref={scrollRef}>
              <div className="usage-heatmap-matrix" data-window={windowDays} role="grid" aria-label="每日消耗热力图矩阵">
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
                              aria-label={label}
                              aria-pressed={isPinned}
                              title={label}
                              className={`usage-cell level-${cell.level}${isPinned ? ' pinned' : ''}`}
                              onMouseEnter={() => setHoveredCell(cell)}
                              onMouseLeave={() => setHoveredCell(null)}
                              onFocus={() => setHoveredCell(cell)}
                              onBlur={() => setHoveredCell(null)}
                              onClick={() => setPinnedDate((prev) => (prev === cell.date ? null : cell.date))}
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
                  ? (hoveredCell || pinnedDate ? dayDetailSummary(activeCell) : `峰值 ${dayDetailSummary(activeCell)}`)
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

          <section className="usage-models-section" aria-label="按模型用量分布">
            <div className="usage-models-head">
              <div>
                <h3>模型分布</h3>
                <span className="usage-models-hint">点击任意模型可筛选热力图</span>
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
