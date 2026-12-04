import type { ComponentProps } from 'react';
import { Slot } from '@radix-ui/react-slot';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from '../../lib/cn';

const buttonVariants = cva('select-none whitespace-nowrap font-medium tracking-tight', {
  variants: {
    variant: {
      primary: 'button primary',
      secondary: 'button',
      outline: 'button',
      ghost: 'ghost-button',
      destructive: 'button destructive',
    },
    size: { default: '', small: 'small', icon: 'icon-button' },
  },
  defaultVariants: { variant: 'secondary', size: 'default' },
});

type ButtonProps = ComponentProps<'button'> & VariantProps<typeof buttonVariants> & { asChild?: boolean };

// shadcn's composable Button. Slot lets a Radix trigger retain its native
// handlers, ref and accessible role while using the shared button styling.
export function Button({ className, variant, size, asChild, ...props }: ButtonProps) {
  const Component = asChild ? Slot : 'button';
  return <Component data-slot="button" className={cn(buttonVariants({ variant, size }), className)} {...props} />;
}
