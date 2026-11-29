import { useId, type ReactNode } from 'react';
import * as RadioGroup from '@radix-ui/react-radio-group';
import { LayoutGroup, MotionConfig, motion } from 'motion/react';

type Segment<T extends string> = { value: T; label: ReactNode };

export function SegmentedControl<T extends string>({ label, value, options, onChange }: {
  label: string;
  value: T;
  options: readonly Segment<T>[];
  onChange: (value: T) => void;
}) {
  const groupId = useId();
  return <RadioGroup.Root aria-label={label} orientation="horizontal"
    className="segmented-control" value={value} onValueChange={next => {
      const selected = options.find(option => option.value === next);
      if (selected) onChange(selected.value);
    }}>
    <MotionConfig reducedMotion="user">
      <LayoutGroup id={groupId}>
        {options.map(option => <RadioGroup.Item key={option.value} value={option.value} className="segment">
          {value === option.value && <motion.span aria-hidden="true" className="segment-thumb" layoutId="selection"
            initial={false} transition={{ type: 'spring', stiffness: 640, damping: 42, mass: 0.55 }} />}
          <span className="relative z-10">{option.label}</span>
        </RadioGroup.Item>)}
      </LayoutGroup>
    </MotionConfig>
  </RadioGroup.Root>;
}
