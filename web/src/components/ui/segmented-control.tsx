import { useRef, type KeyboardEvent, type ReactNode } from 'react';
import * as RadioGroup from '@radix-ui/react-radio-group';

type Segment<T extends string> = { value: T; label: ReactNode };

export function SegmentedControl<T extends string>({ label, value, options, onChange }: {
  label: string;
  value: T;
  options: readonly Segment<T>[];
  onChange: (value: T) => void;
}) {
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);

  function handleKeyDownCapture(event: KeyboardEvent<HTMLDivElement>) {
    if (event.defaultPrevented || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) return;
    const rtl = event.currentTarget.dir === 'rtl';
    let direction = 0;
    if (event.key === 'ArrowRight') direction = rtl ? -1 : 1;
    else if (event.key === 'ArrowLeft') direction = rtl ? 1 : -1;
    else if (event.key === 'ArrowDown') direction = 1;
    else if (event.key === 'ArrowUp') direction = -1;
    else if (event.key !== 'Home' && event.key !== 'End') return;

    const current = (event.target as HTMLElement).closest<HTMLButtonElement>('[role="radio"]');
    if (!current || !event.currentTarget.contains(current)) return;
    const items = itemRefs.current.filter((item): item is HTMLButtonElement => Boolean(item && !item.disabled));
    const currentIndex = items.indexOf(current);
    if (currentIndex < 0 || items.length === 0) return;

    const targetIndex = event.key === 'Home' ? 0
      : event.key === 'End' ? items.length - 1
        : (currentIndex + direction + items.length) % items.length;
    const target = items[targetIndex];
    event.preventDefault();
    event.stopPropagation();
    target.focus();
    target.click();
  }

  return <RadioGroup.Root aria-label={label} orientation="horizontal" loop onKeyDownCapture={handleKeyDownCapture}
    className="segmented-control" value={value} onValueChange={next => {
      const selected = options.find(option => option.value === next);
      if (selected) onChange(selected.value);
    }}>
    {options.map((option, index) => <RadioGroup.Item ref={node => { itemRefs.current[index] = node; }} key={option.value} value={option.value} className="segment">
      <span aria-hidden="true" className="segment-thumb" data-active={value === option.value} />
      <span className="relative z-10">{option.label}</span>
    </RadioGroup.Item>)}
  </RadioGroup.Root>;
}
