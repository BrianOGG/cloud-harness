import type { ComponentProps } from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '../../lib/cn';

const badgeVariants = cva(
  'inline-flex flex-none items-center gap-1.5 rounded-full px-2 py-0.5 text-[11px] font-semibold leading-4 whitespace-nowrap',
  {
    variants: {
      variant: {
        default: 'bg-surface text-secondary-foreground',
        ok: 'bg-success-soft text-success',
        warn: 'bg-warning-soft text-warning',
        blue: 'bg-info-soft text-info',
        red: 'bg-destructive-soft text-destructive',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  },
);

export type BadgeProps = ComponentProps<'span'> & VariantProps<typeof badgeVariants>;

export function Badge({ className, variant, ...props }: BadgeProps) {
  return <span data-slot="badge" className={cn(badgeVariants({ variant }), className)} {...props} />;
}
