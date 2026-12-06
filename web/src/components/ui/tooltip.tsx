import type { ComponentProps } from 'react';
import * as TooltipPrimitive from '@radix-ui/react-tooltip';
import { cn } from '../../lib/cn';
import { usePortalRoot } from '../../portalRoot';

export const TooltipProvider = TooltipPrimitive.Provider;
export const Tooltip = TooltipPrimitive.Root;
export const TooltipTrigger = TooltipPrimitive.Trigger;

export function TooltipContent({
  className,
  sideOffset = 6,
  ...props
}: ComponentProps<typeof TooltipPrimitive.Content>) {
  const portalRoot = usePortalRoot();
  return (
    <TooltipPrimitive.Portal container={portalRoot}>
      <TooltipPrimitive.Content
        data-slot="tooltip-content"
        sideOffset={sideOffset}
        className={cn(
          'z-[85] max-w-[300px] rounded-md bg-primary px-2.5 py-1 text-xs font-medium text-primary-foreground shadow-popover',
          className,
        )}
        {...props}
      />
    </TooltipPrimitive.Portal>
  );
}
