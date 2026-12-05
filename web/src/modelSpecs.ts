import type { CatalogModel } from './api';

export const MODALITY_OPTIONS = [
  { id: 'image', label: '图片' },
  { id: 'video', label: '视频' },
  { id: 'audio', label: '音频' },
  { id: 'pdf', label: 'PDF' },
] as const;

export const EFFORT_VALUE_OPTIONS = [
  { id: 'none', label: '关' },
  { id: 'low', label: '低' },
  { id: 'medium', label: '中' },
  { id: 'high', label: '高' },
  { id: 'xhigh', label: '超高' },
  { id: 'max', label: '最高' },
] as const;

const effortLabels: Record<string, string> = {
  off: '关',
  none: '关',
  minimal: '极低',
  low: '低',
  medium: '中',
  high: '高',
  xhigh: '超高',
  max: '最高',
};

const modalityLabels: Record<string, string> = {
  image: '图片',
  video: '视频',
  audio: '音频',
  pdf: 'PDF',
};

export function formatTokenLimit(tokens?: number): string {
  if (!tokens || tokens <= 0) return '';
  if (tokens >= 1_000_000) {
    if (tokens % 1_000 !== 0 && tokens % 1_048_576 === 0) return `${tokens / 1_048_576}M`;
    const m = tokens / 1_000_000;
    return `${Number.isInteger(m) ? m : Number(m.toFixed(2))}M`;
  }
  if (tokens >= 1_000) {
    if (tokens % 1_000 !== 0 && tokens % 1_024 === 0) return `${tokens / 1_024}K`;
    const k = tokens / 1_000;
    return `${Number.isInteger(k) ? k : Number(k.toFixed(1))}K`;
  }
  return String(tokens);
}

export function formatModalities(modalities?: string[]): string[] {
  if (!modalities?.length) return [];
  const extras = modalities
    .map((m) => modalityLabels[m.toLowerCase()])
    .filter((label): label is string => Boolean(label));
  if (extras.length > 0) return [...new Set(extras)];
  return modalities.includes('text') ? ['纯文本'] : [];
}

export function formatReasoningSpec(item: Pick<CatalogModel, 'thinking' | 'reasoning_type' | 'reasoning_values'>): string {
  if (item.thinking === 'unsupported') return '不支持思考';
  if (item.thinking === 'supported') {
    if (item.reasoning_type === 'toggle') return '思考开关';
    if (item.reasoning_type === 'effort' && item.reasoning_values?.length) {
      const levels = [...new Set(item.reasoning_values.map((v) => effortLabels[v] || v))];
      return `思考 · ${levels.join('/')}`;
    }
    return '支持思考';
  }
  return '';
}

export function specSourceLabel(source?: CatalogModel['spec_source']): string {
  switch (source) {
    case 'provider': return '供应商接口';
    case 'models.dev': return 'models.dev';
    case 'mixed': return '接口 + models.dev';
    case 'manual': return '手动配置';
    default: return '';
  }
}

export function hasAnySpec(item: CatalogModel): boolean {
  return Boolean(
    (item.context_window && item.context_window > 0) ||
    (item.max_output_tokens && item.max_output_tokens > 0) ||
    (item.input_modalities && item.input_modalities.length > 0) ||
    item.thinking === 'supported' ||
    item.thinking === 'unsupported',
  );
}

export function isOtherModel(item: Pick<CatalogModel, 'id' | 'display_name' | 'category'>): boolean {
  if (item.category) return item.category === 'other';
  return /tts|asr|realtime|real-time|whisper|embedding|embed-|image|video|router|rerank|transcrib|speech/i.test(item.id + ' ' + (item.display_name || ''));
}
