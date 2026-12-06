import * as SelectPrimitive from '@radix-ui/react-select';
import { useEffect, useRef, useState } from 'react';
import type { KeyboardEvent, ReactNode, Ref } from 'react';
import { Icon } from '../../Icon';
import { usePortalRoot } from '../../portalRoot';

export interface SelectOption {
  value: string;
  label: string;
  disabled?: boolean;
  title?: string;
}

// Radix reserves an empty Item value for "no selection". Map the optional
// clear choice to an internal sentinel so callers can keep using '' for empty.
const EMPTY_OPTION_VALUE = '__cloud_harness_select_empty__';

export function Select({ value, options, onChange, disabled, required, id, name, ariaLabel, ariaLabelledby, menuLabel, title, placeholder, compact, triggerContent, hideChevron, triggerClassName, popoverClassName, emptyOption, side = 'bottom', align = 'start', ref }: {
  value: string;
  options: SelectOption[];
  onChange: (value: string) => void;
  disabled?: boolean;
  required?: boolean;
  id?: string;
  name?: string;
  ariaLabel?: string;
  ariaLabelledby?: string;
  menuLabel?: string;
  title?: string;
  placeholder?: string;
  compact?: boolean;
  triggerContent?: ReactNode;
  hideChevron?: boolean;
  triggerClassName?: string;
  popoverClassName?: string;
  emptyOption?: SelectOption;
  side?: 'top' | 'bottom';
  align?: 'start' | 'center' | 'end';
  ref?: Ref<HTMLButtonElement>;
}) {
  const portalRoot = usePortalRoot();
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const [invalid, setInvalid] = useState(false);
  const showInvalid = invalid && value === '' && !disabled;
  useEffect(() => {
    if (!required) return;
    const form = triggerRef.current?.closest('form');
    if (!form) return;
    const validate = (event: Event) => {
      if (value !== '' || triggerRef.current?.matches(':disabled')) return;
      event.preventDefault();
      event.stopPropagation();
      setInvalid(true);
      triggerRef.current?.focus();
    };
    form.addEventListener('submit', validate, true);
    return () => form.removeEventListener('submit', validate, true);
  }, [required, value]);
  const enabledOptions = () => [...(document.querySelectorAll<HTMLElement>('.select-popover [data-select-option]:not([data-disabled])'))];

  const navigate = (event: KeyboardEvent<HTMLDivElement>) => {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const items = enabledOptions().filter((item) => event.currentTarget.contains(item));
    if (!items.length) return;
    event.preventDefault();
    const at = items.indexOf(document.activeElement as HTMLElement);
    const next = event.key === 'Home' ? 0
      : event.key === 'End' ? items.length - 1
      : event.key === 'ArrowDown' ? (at + 1) % items.length
      : at < 0 ? items.length - 1 : (at - 1 + items.length) % items.length;
    items[next].scrollIntoView({ block: 'nearest' });
    items[next].focus({ preventScroll: true });
  };

  return <SelectPrimitive.Root value={emptyOption && value === '' ? EMPTY_OPTION_VALUE : value} disabled={disabled} required={required} name={name}
    onValueChange={(next) => {
      const normalized = emptyOption && next === EMPTY_OPTION_VALUE ? '' : next;
      if (normalized !== value) onChange(normalized);
    }}>
    <SelectPrimitive.Trigger ref={(node) => { triggerRef.current = node; if (typeof ref === 'function') ref(node); else if (ref) ref.current = node; }} id={id} aria-label={ariaLabel} aria-labelledby={ariaLabelledby} aria-invalid={showInvalid || undefined} title={title}
      className={`select-trigger${compact ? ' select-trigger-compact' : ''}${triggerContent ? ' select-trigger-icon' : ''}${triggerClassName ? ' ' + triggerClassName : ''}`}
      data-value={value} data-empty={value === '' || undefined}>
      {triggerContent ?? <SelectPrimitive.Value placeholder={placeholder} className="select-trigger-label" />}
      {triggerContent && <span className="sr-only"><SelectPrimitive.Value placeholder={placeholder} /></span>}
      {!hideChevron && <SelectPrimitive.Icon className="select-chevron"><Icon name="down" /></SelectPrimitive.Icon>}
    </SelectPrimitive.Trigger>
    <SelectPrimitive.Portal container={portalRoot}>
      <SelectPrimitive.Content position="popper" side={side} align={align} sideOffset={6} collisionPadding={8} avoidCollisions
        className={`select-popover${popoverClassName ? ' ' + popoverClassName : ''}`} aria-label={menuLabel || ariaLabel || title || '选项列表'}
        onKeyDown={navigate} onEscapeKeyDown={(event) => event.stopPropagation()}>
        <SelectPrimitive.Viewport className="select-viewport">
          {emptyOption && <SelectPrimitive.Item value={EMPTY_OPTION_VALUE} disabled={emptyOption.disabled} textValue={emptyOption.label} className="select-option" data-select-option="" data-value="" title={emptyOption.title}>
            <SelectPrimitive.ItemText className="select-option-label">{emptyOption.label}</SelectPrimitive.ItemText>
            <SelectPrimitive.ItemIndicator className="select-check"><Icon name="check" size={17} /></SelectPrimitive.ItemIndicator>
          </SelectPrimitive.Item>}
          {options.filter((option) => option.value !== '').map((option) => <SelectPrimitive.Item key={option.value} value={option.value}
            disabled={option.disabled} textValue={option.label} className="select-option" data-select-option="" data-value={option.value} title={option.title}>
            <SelectPrimitive.ItemText className="select-option-label">{option.label}</SelectPrimitive.ItemText>
            <SelectPrimitive.ItemIndicator className="select-check"><Icon name="check" size={17} /></SelectPrimitive.ItemIndicator>
          </SelectPrimitive.Item>)}
        </SelectPrimitive.Viewport>
      </SelectPrimitive.Content>
    </SelectPrimitive.Portal>
    {showInvalid && <span className="select-error" role="alert">请选择一个选项</span>}
  </SelectPrimitive.Root>;
}
