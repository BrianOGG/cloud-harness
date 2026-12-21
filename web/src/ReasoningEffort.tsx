import { useCallback, useEffect, useImperativeHandle, useLayoutEffect, useRef, useState } from 'react';
import type { KeyboardEvent, PointerEvent, Ref } from 'react';
import { createPortal } from 'react-dom';
import type { ModelOption, ReasoningEffort } from './api';
import { Icon } from './Icon';
import { ModelPickerList } from './ModelPicker';

const standardEfforts: EffortOption[] = [
  { id: 'default', label: '默认' },
  { id: 'off', label: '关' },
  { id: 'low', label: '低' },
  { id: 'medium', label: '中' },
  { id: 'high', label: '高' },
];
const effortCatalog: { id: ReasoningEffort; label: string; aliases: string[] }[] = [
  { id: 'off', label: '关', aliases: ['none', 'off'] },
  { id: 'minimal', label: '极低', aliases: ['minimal'] },
  { id: 'low', label: '低', aliases: ['low'] },
  { id: 'medium', label: '中', aliases: ['medium'] },
  { id: 'high', label: '高', aliases: ['high'] },
  { id: 'xhigh', label: '超高', aliases: ['xhigh'] },
  { id: 'max', label: '最高', aliases: ['max'] },
];
type EffortOption = { id: ReasoningEffort; label: string };

function getEffortState(model: ModelOption | undefined, value: ReasoningEffort | undefined) {
  const unsupported = model?.thinking === 'unsupported';
  const known = model?.thinking === 'supported';
  const toggle = known && model?.reasoning_type === 'toggle';
  const explicitEffort = known && model?.reasoning_type === 'effort';
  const values = model?.reasoning_values || [];
  let options: EffortOption[];
  if (toggle) {
    options = [{ id: 'off', label: '关' }, { id: 'default', label: '开' }];
  } else if (explicitEffort) {
    const matched = effortCatalog
      .filter((entry) => entry.aliases.some((alias) => values.includes(alias)))
      .map(({ id, label }) => ({ id, label }));
    options = [{ id: 'default', label: '默认' }, ...matched];
  } else {
    options = [...standardEfforts];
  }
  const available = (effort: ReasoningEffort) => {
    if (effort === 'default' || !explicitEffort) return true;
    const entry = effortCatalog.find((item) => item.id === effort);
    return Boolean(entry && entry.aliases.some((alias) => values.includes(alias)));
  };
  let selected = toggle ? (value === 'off' ? 'off' : 'default') : value;
  if (explicitEffort && selected === 'low' && !available('low') && available('minimal')) {
    selected = 'minimal';
  }
  const current = options.find((effort) => effort.id === selected && available(effort.id)) || options.find((effort) => effort.id === 'default')!;
  return { unsupported, options, available, current };
}

function stopCenter(index: number, count: number, width: number) {
  if (count <= 1) return width / 2;
  const last = Math.max(14, width - 14);
  if (index === 0) return 14;
  if (index === count - 1) return last;
  return 14 + (last - 14) * index / (count - 1);
}

export function ReasoningEffortSlider({ value, onChange, disabled, model }: { model?: ModelOption; value?: ReasoningEffort; onChange: (value: ReasoningEffort) => void; disabled?: boolean }) {
  const track = useRef<HTMLDivElement>(null);
  const drag = useRef<number | null>(null);
  const [trackWidth, setTrackWidth] = useState(226);
  const [preview, setPreview] = useState<{ context: string; value: ReasoningEffort; center: number; trackWidth: number; dragging: boolean } | null>(null);
  const { unsupported, options, available, current } = getEffortState(model, value);
  const unavailable = Boolean(disabled || unsupported);
  const context = JSON.stringify([unavailable, model?.id, model?.thinking, model?.reasoning_type, model?.reasoning_values, value]);
  const draft = preview?.context === context ? preview : null;
  const shown = options.find((effort) => effort.id === draft?.value && available(effort.id)) || current;
  const index = options.indexOf(shown);
  const width = trackWidth;
  const center = draft?.dragging ? draft.center : stopCenter(index, options.length, width);
  const fillWidth = Math.min(draft?.trackWidth || width, center + 14);

  const attachTrack = useCallback((node: HTMLDivElement | null) => {
    track.current = node;
    if (node) {
      const measured = node.getBoundingClientRect().width || 226;
      setTrackWidth((currentWidth) => currentWidth === measured ? currentWidth : measured);
    }
  }, []);

  useEffect(() => {
    const node = track.current;
    if (!node || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      const measured = node.getBoundingClientRect().width || 226;
      setTrackWidth((currentWidth) => currentWidth === measured ? currentWidth : measured);
    });
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  useEffect(() => {
    drag.current = null;
  }, [context]);

  const commit = (effort: ReasoningEffort) => { if (!unavailable && effort !== current.id) onChange(effort); };
  const nearest = (clientX: number) => {
    const bounds = track.current!.getBoundingClientRect();
    const trackWidth = bounds.width || 226;
    const x = Math.max(14, Math.min(trackWidth - 14, clientX - bounds.left));
    return options.reduce((best, option, i) => available(option.id) && Math.abs(stopCenter(i, options.length, trackWidth) - x) < Math.abs(stopCenter(options.indexOf(best), options.length, trackWidth) - x) ? option : best, options.find((option) => available(option.id))!);
  };
  const previewAt = (clientX: number, dragging: boolean) => {
    const bounds = track.current!.getBoundingClientRect();
    const trackWidth = bounds.width || 226;
    const x = Math.max(14, Math.min(trackWidth - 14, clientX - bounds.left));
    const next = options.reduce((best, option, i) => available(option.id) && Math.abs(stopCenter(i, options.length, trackWidth) - x) < Math.abs(stopCenter(options.indexOf(best), options.length, trackWidth) - x) ? option : best, options.find((option) => available(option.id))!);
    setPreview({ context, value: next.id, center: x, trackWidth, dragging });
  };
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (unavailable || !['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown', 'Home', 'End'].includes(event.key)) return;
    event.preventDefault();
    const enabled = options.filter((option) => available(option.id));
    const at = enabled.indexOf(current);
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? enabled.length - 1 : at + (event.key === 'ArrowLeft' || event.key === 'ArrowDown' ? -1 : 1);
    commit(enabled[Math.max(0, Math.min(enabled.length - 1, next))].id);
  };
  const begin = (event: PointerEvent<HTMLDivElement>) => {
    if (unavailable || event.button !== 0 || event.isPrimary === false) return;
    event.preventDefault(); track.current?.focus();
    drag.current = event.pointerId;
    previewAt(event.clientX, true);
    event.currentTarget.setPointerCapture(event.pointerId);
  };
  const move = (event: PointerEvent<HTMLDivElement>) => {
    if (unavailable || drag.current !== event.pointerId) return;
    previewAt(event.clientX, true);
  };
  const end = (event: PointerEvent<HTMLDivElement>) => {
    if (drag.current !== event.pointerId) return;
    const next = nearest(event.clientX);
    drag.current = null;
    setPreview(null);
    event.currentTarget.releasePointerCapture(event.pointerId);
    commit(next.id);
  };
  const cancel = (event: PointerEvent<HTMLDivElement>) => {
    if (drag.current !== event.pointerId) return;
    drag.current = null;
    setPreview(null);
  };
  const displayLabel = unsupported ? '不支持' : shown.label;

  return <div className="reasoning-slider-wrap">
    <div className="reasoning-title" data-unsupported={unsupported} aria-live="polite">{displayLabel}</div>
    <div ref={attachTrack} className="reasoning-track" role="slider" aria-label="思考强度" aria-orientation="horizontal" aria-valuemin={0} aria-valuemax={options.length - 1} aria-valuenow={index} aria-valuetext={displayLabel} aria-disabled={unavailable} title="下一轮生效" tabIndex={unavailable ? -1 : 0} data-dragging={draft?.dragging === true} onKeyDown={onKeyDown} onPointerDown={begin} onPointerMove={move} onPointerUp={end} onPointerCancel={cancel} onLostPointerCapture={cancel}>
      <span className="reasoning-fill" aria-hidden="true" style={{ width: fillWidth, transition: draft?.dragging ? 'none' : undefined }} />
      {options.map((option, i) => <span key={option.id} className="reasoning-notch" data-effort={option.id} data-available={available(option.id)} data-current={shown.id === option.id} data-filled={stopCenter(i, options.length, width) < center} style={{ left: stopCenter(i, options.length, width) }}><span className="reasoning-dot" /></span>)}
      <span className="reasoning-thumb" aria-hidden="true" style={{ left: center, transition: draft?.dragging ? 'none' : undefined }} />
    </div>
    {!unsupported && options.length > 1 && <div className="reasoning-stops" style={{ gridTemplateColumns: `repeat(${options.length}, minmax(0, 1fr))` }}>
      {options.map((option) => <button key={option.id} type="button" className="reasoning-stop-label" data-effort={option.id} data-active={shown.id === option.id} disabled={unavailable || !available(option.id)} onClick={() => commit(option.id)}>{option.label}</button>)}
    </div>}
  </div>;
}

export interface ReasoningPickerHandle { open: (view: 'slider' | 'models') => boolean }

export function ReasoningEffortPicker({ ref, models, selectedModel, modelsLoading, modelSelectionDisabled, value, onModelChange, onChange, disabled }: {
  ref?: Ref<ReasoningPickerHandle>;
  models: ModelOption[];
  selectedModel?: ModelOption;
  modelsLoading?: boolean;
  modelSelectionDisabled?: boolean;
  value?: ReasoningEffort;
  onModelChange: (id: string) => void;
  onChange: (value: ReasoningEffort) => void;
  disabled?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [view, setView] = useState<'slider' | 'models'>('slider');
  const [position, setPosition] = useState({ top: 12, left: 12 });
  const trigger = useRef<HTMLButtonElement>(null);
  const popover = useRef<HTMLDivElement>(null);
  const modelLink = useRef<HTMLButtonElement>(null);
  const returnFocus = useRef(false);
  const { current, unsupported } = getEffortState(selectedModel, value);
  const triggerDisabled = Boolean(modelSelectionDisabled || (disabled && models.length === 0));
  useImperativeHandle(ref, () => ({
    open(nextView) {
      if (triggerDisabled || (nextView === 'models' && !models.length)) return false;
      setView(nextView);
      setOpen(true);
      return true;
    },
  }), [triggerDisabled, models.length]);
  const modelName = selectedModel?.name || (modelsLoading ? '加载中…' : models.length === 0 ? '未配置模型' : '模型不可用');
  const label = selectedModel && !unsupported ? modelName + ' · ' + current.label : modelName;
  const provider = selectedModel?.id === 'default' ? '默认' : selectedModel?.provider_name || selectedModel?.provider;
  const shortName = selectedModel?.display_name || (provider && modelName.startsWith(`${provider} · `)
    ? modelName.slice(provider.length + 3) : modelName);
  const visibleLabel = selectedModel && !unsupported && (current.id !== 'default' || selectedModel.reasoning_type === 'toggle')
    ? `${shortName} · ${current.label}` : shortName;

  const placePopover = () => {
    const anchor = trigger.current?.getBoundingClientRect();
    const panel = popover.current?.getBoundingClientRect();
    if (!anchor || !panel) return;
    const viewportWidth = document.documentElement.clientWidth || window.innerWidth;
    const viewportHeight = document.documentElement.clientHeight || window.innerHeight;
    const width = Math.min(286, Math.max(0, viewportWidth - 24));
    const left = Math.max(12, Math.min(viewportWidth - width - 12, anchor.right - width));
    const below = anchor.bottom + 8;
    const top = below + panel.height <= viewportHeight - 12 ? below : Math.max(12, anchor.top - panel.height - 8);
    setPosition({ top, left });
  };
  useLayoutEffect(() => { if (open) placePopover(); }, [open, view, models.length, modelsLoading]);
  useLayoutEffect(() => {
    if (open && view === 'slider' && returnFocus.current) {
      returnFocus.current = false;
      modelLink.current?.focus();
    } else if (open && view === 'slider') {
      (popover.current?.querySelector<HTMLElement>('[role="slider"]:not([aria-disabled="true"])') ?? modelLink.current)?.focus();
    }
  }, [open, view]);
  useEffect(() => {
    if (!open) return;
    const outside = (event: globalThis.PointerEvent) => {
      const target = event.target as Node;
      if (!popover.current?.contains(target) && !trigger.current?.contains(target)) setOpen(false);
    };
    const escape = (event: globalThis.KeyboardEvent) => {
      if (event.key === 'Escape') { event.preventDefault(); setOpen(false); trigger.current?.focus(); }
    };
    const reposition = () => placePopover();
    document.addEventListener('pointerdown', outside);
    document.addEventListener('keydown', escape);
    window.addEventListener('resize', reposition);
    window.addEventListener('scroll', reposition, true);
    return () => {
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('keydown', escape);
      window.removeEventListener('resize', reposition);
      window.removeEventListener('scroll', reposition, true);
    };
  }, [open]);

  return <div className="reasoning-picker">
    <button ref={trigger} type="button" className="reasoning-trigger" data-model-id={selectedModel?.id} data-model-name={selectedModel?.name} aria-label="选择思考强度" aria-haspopup="dialog" aria-expanded={open} disabled={triggerDisabled} onClick={() => {
      if (open) setOpen(false);
      else { setView('slider'); setOpen(true); }
    }} title={label} aria-description={label}><span>{visibleLabel}</span><Icon name="down" /></button>
    {open && createPortal(<div ref={popover} className="reasoning-popover" role="dialog" aria-label={view === 'slider' ? '思考强度' : '选择模型'} style={{ top: position.top, left: position.left }}>
      {view === 'slider' ? <>
        <button type="button" className="reasoning-reset" aria-label="重置思考强度" title="重置为默认" disabled={disabled || unsupported} onClick={() => onChange('default')}><Icon name="refresh" /></button>
        <ReasoningEffortSlider model={selectedModel} value={value} disabled={disabled} onChange={onChange} />
        <button ref={modelLink} type="button" className="reasoning-model-link" disabled={modelSelectionDisabled || models.length === 0} onClick={() => setView('models')}><span>{selectedModel?.name || (modelsLoading ? '加载中…' : '未配置模型')}</span><Icon name="right" /></button>
      </> : <div className="reasoning-model-view">
        <div className="reasoning-model-heading"><button type="button" onClick={() => { returnFocus.current = true; setView('slider'); }}><Icon name="left" /> 返回</button><strong>选择模型</strong></div>
        {modelsLoading && models.length === 0 ? <p className="reasoning-model-status" role="status">加载中…</p> : models.length === 0 ? <p className="reasoning-model-status" role="status">没有已启用的模型</p> : <ModelPickerList models={models} selectedModel={selectedModel} ariaLabel="选择模型" disabled={modelSelectionDisabled} onChange={(id) => {
          if (id !== selectedModel?.id) onModelChange(id);
          returnFocus.current = true;
          setView('slider');
        }} />}
      </div>}
    </div>, document.body)}
  </div>;
}
