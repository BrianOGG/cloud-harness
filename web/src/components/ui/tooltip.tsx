import type { ComponentProps, ReactElement } from 'react';
import * as TooltipPrimitive from '@radix-ui/react-tooltip';
import { cn } from '../../lib/cn';
import { usePortalRoot } from '../../portalRoot';

export const TooltipProvider = TooltipPrimitive.Provider;
export const Tooltip = TooltipPrimitive.Root;
export const TooltipTrigger = TooltipPrimitive.Trigger;

export function ActionHint({ label, children, disabled }: { label: string; children: ReactElement; disabled?: boolean }) {
  return <TooltipProvider delayDuration={350}>
    <Tooltip>
      <TooltipTrigger asChild>{children}</TooltipTrigger>
      {!disabled && <TooltipContent>{label}</TooltipContent>}
    </Tooltip>
  </TooltipProvider>;
}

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
        collisionBoundary={portalRoot}
        collisionPadding={8}
        className={cn(
          'z-[85] max-w-[min(300px,var(--radix-tooltip-content-available-width))] rounded-md bg-primary px-2.5 py-1 text-xs font-medium text-primary-foreground shadow-popover',
          className,
        )}
        {...props}
      />
    </TooltipPrimitive.Portal>
  );
}
