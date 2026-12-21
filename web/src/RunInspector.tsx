import { useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { PortalScope } from './portalRoot';

// A modeless side pane on a wide window, a native modal on a narrow one.
// Keeping the same dialog preserves scroll, file selection and confirmation on resize.
export function RunInspector({ children, onClose, trigger, width }: {
  width?: number; children: ReactNode; onClose: () => void; trigger: RefObject<HTMLElement | null>;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  const [portal, setPortal] = useState<HTMLDialogElement | null>(null);
  useLayoutEffect(() => {
    const dialog = ref.current!;
    const returnTarget = trigger.current;
    const media = window.matchMedia('(max-width: 1279px)');
    const update = () => {
      const focus = document.activeElement;
      const inside = focus instanceof HTMLElement && dialog.contains(focus);
      if (dialog.open) dialog.close();
      if (media.matches) dialog.showModal();
      else dialog.show();
      setPortal(media.matches ? dialog : null);
      if (inside) focus.focus();
      else (dialog.querySelector<HTMLButtonElement>('[aria-label="关闭运行详情"]') ?? dialog.querySelector('button'))?.focus();
    };
    update();
    media.addEventListener('change', update);
    return () => {
      media.removeEventListener('change', update);
      dialog.close();
      queueMicrotask(() => {
        // The originating dashboard can still be hidden until this commit ends.
        if (!dialog.open && returnTarget?.isConnected) returnTarget.focus();
      });
    };
  }, [trigger]);
  return <dialog ref={ref} className="inspector" style={{ '--inspector-width': width ? `${width}px` : undefined } as React.CSSProperties} aria-label="运行详情"
    onCancel={event => { event.preventDefault(); onClose(); }}
    onKeyDown={event => {
      if (event.key === 'Escape' && !event.defaultPrevented) { event.preventDefault(); onClose(); }
    }}>
    <PortalScope value={portal}>{children}</PortalScope>
  </dialog>;
}
