import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import type { CSSProperties, KeyboardEvent as ReactKeyboardEvent } from 'react';
import { createPortal } from 'react-dom';
import { Icon, type IconName } from './Icon';
import type { WorkMode } from './goalUtils';
import { ActionHint } from './components/ui/tooltip';

const modes: { value: WorkMode; label: string; icon: IconName; hint: string }[] = [
  { value: 'normal', label: '普通', icon: 'chat', hint: '发送一次消息' },
  { value: 'plan', label: '计划', icon: 'plan', hint: '先形成只读计划' },
  { value: 'goal', label: '目标', icon: 'goal', hint: '持续工作直到完成' },
];

export function WorkModeSelector({ value, onChange, disabled, planDisabledReason }: {
  value: WorkMode;
  onChange: (mode: WorkMode) => void;
  disabled?: boolean;
  planDisabledReason?: string;
}) {
  const trigger = useRef<HTMLButtonElement>(null);
  const popover = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);
  const [position, setPosition] = useState<CSSProperties>({});
  const current = modes.find((mode) => mode.value === value) ?? modes[0];
  const hint = value === 'plan' && planDisabledReason ? planDisabledReason : `工作模式：${current.label} · ${current.hint}`;

  const place = useCallback(() => {
    const rect = trigger.current?.getBoundingClientRect();
    if (!rect) return;
    const width = Math.min(280, window.innerWidth - 16);
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
    const below = window.innerHeight - rect.bottom - 8;
    const above = below < 210 && rect.top > below;
    setPosition(above
      ? { left, bottom: window.innerHeight - rect.top + 6, width, maxHeight: Math.max(170, rect.top - 14) }
      : { left, top: rect.bottom + 6, width, maxHeight: Math.max(170, below) });
  }, []);
  const close = useCallback((restore = true) => {
    setOpen(false);
    if (restore) window.setTimeout(() => trigger.current?.focus(), 0);
  }, []);
  useLayoutEffect(() => { if (open) place(); }, [open, place]);
  useEffect(() => {
    if (!open) return;
    const update = () => place();
    const outside = (event: Event) => {
      const target = event.target as Node | null;
      if (target && (popover.current?.contains(target) || trigger.current?.contains(target))) return;
      close(false);
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key === 'Escape') { event.preventDefault(); close(true); }
    };
    window.addEventListener('resize', update);
    window.addEventListener('scroll', update, true);
    document.addEventListener('pointerdown', outside);
    document.addEventListener('keydown', escape);
    const timer = window.setTimeout(() => {
      const items = [...(popover.current?.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]:not(:disabled)') ?? [])];
      (items.find((item) => item.getAttribute('aria-checked') === 'true') ?? items[0])?.focus();
    }, 0);
    return () => {
      window.removeEventListener('resize', update);
      window.removeEventListener('scroll', update, true);
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('keydown', escape);
      window.clearTimeout(timer);
    };
  }, [open, close, place]);

  const keyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if ((event.key === 'Enter' || event.key === ' ') && event.target instanceof HTMLButtonElement && event.target.getAttribute('role') === 'menuitemradio') {
      event.preventDefault();
      event.target.click();
      return;
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const items = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]:not(:disabled)')];
    if (!items.length) return;
    event.preventDefault();
    const at = items.indexOf(document.activeElement as HTMLButtonElement);
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1
      : event.key === 'ArrowDown' ? (at + 1) % items.length : at < 0 ? items.length - 1 : (at - 1 + items.length) % items.length;
    items[next].focus();
  };
  const choose = (mode: WorkMode) => {
    onChange(mode);
    close(true);
  };
  const menu = open && createPortal(<div ref={popover} className="workspace-popover work-mode-popover" role="menu" aria-label="选择工作模式" style={position} onKeyDown={keyDown}>
    {modes.map((mode) => {
      const blocked = mode.value === 'plan' && Boolean(planDisabledReason);
      return <button type="button" key={mode.value} role="menuitemradio" aria-checked={value === mode.value} disabled={blocked} title={blocked ? planDisabledReason : mode.hint}
        className="workspace-menu-item work-mode-item" onClick={() => choose(mode.value)}>
        <Icon name={mode.icon} size={16} />
        <span className="workspace-menu-text"><span className="workspace-menu-name">{mode.label}</span><span className="workspace-menu-path">{blocked ? planDisabledReason : mode.hint}</span></span>
        <span className="workspace-menu-check">{value === mode.value && <Icon name="check" size={16} />}</span>
      </button>;
    })}
  </div>, document.body);

  return <>
    <ActionHint label={hint}>
      <button ref={trigger} type="button" className="composer-icon-btn work-mode-chip" data-mode={value} disabled={disabled} aria-haspopup="menu" aria-expanded={open}
        aria-label={`工作模式：${current.label}`} aria-description={hint} onClick={() => open ? close(true) : setOpen(true)}>
        <Icon name={current.icon} size={16} />
      </button>
    </ActionHint>
    {menu}
  </>;
}
