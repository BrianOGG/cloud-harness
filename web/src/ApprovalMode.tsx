import { Button } from './components/ui/button';
import { useEffect, useId, useRef, useState } from 'react';
import { Icon, type IconName } from './Icon';
import { approvalModeLabel, approvalModes } from './approval';
import { ActionHint } from './components/ui/tooltip';

const modeIcons: Record<string, IconName> = {
  ask: 'shield',
  safe: 'eye',
  'workspace-write': 'folder-edit',
  'full-auto': 'bolt',
};

export function ApprovalModeMenu({ value, onChange, disabled }: { value: string; onChange: (value: string) => void; disabled?: boolean }) {
  const [openedBy, setOpenedBy] = useState<'pointer' | 'keyboard' | null>(null);
  const open = openedBy !== null;
  const [confirming, setConfirming] = useState(false);
  const [acknowledged, setAcknowledged] = useState(false);
  const ref = useRef<HTMLDivElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const dialog = useRef<HTMLDialogElement>(null);
  const titleId = useId();
  const descriptionId = useId();
  useEffect(() => {
    if (openedBy === 'keyboard') ref.current?.querySelector<HTMLButtonElement>('[aria-pressed="true"]')?.focus();
  }, [openedBy]);
  useEffect(() => {
    if (!confirming) return;
    const modal = dialog.current!;
    const trigger = button.current;
    modal.showModal();
    return () => { modal.close(); trigger?.focus(); };
  }, [confirming]);
  useEffect(() => {
    if (!open) return;
    const outside = (event: PointerEvent) => { if (!ref.current?.contains(event.target as Node)) setOpenedBy(null); };
    const escape = (event: globalThis.KeyboardEvent) => { if (event.key === 'Escape') { setOpenedBy(null); button.current?.focus(); } };
    document.addEventListener('pointerdown', outside);
    document.addEventListener('keydown', escape);
    return () => { document.removeEventListener('pointerdown', outside); document.removeEventListener('keydown', escape); };
  }, [open]);
  const hint = `${approvalModeLabel(value)} · 下一轮生效`;
  return <div className="approval-mode" ref={ref}>
    <ActionHint label={hint}>
      <button ref={button} type="button" className="composer-icon-btn approval-mode-trigger" data-mode={value} aria-label="审批模式" aria-description={hint} aria-expanded={open} disabled={disabled} onClick={event => {
        setOpenedBy(open ? null : event.detail > 0 ? 'pointer' : 'keyboard');
      }}>
        <Icon name={modeIcons[value] || 'shield'} size={16} />
      </button>
    </ActionHint>
    {open && <div className="approval-mode-popover" data-opened-by={openedBy} role="group" aria-label="选择下一轮审批模式" onKeyDown={event => {
      if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
      event.preventDefault();
      const items = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('.mode-option:not(:disabled)')];
      const at = items.indexOf(document.activeElement as HTMLButtonElement);
      items[(at + (event.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length]?.focus();
    }}>
      {approvalModes.map((mode) => <button type="button" key={mode.id} className="mode-option" data-mode={mode.id} aria-pressed={value === mode.id} disabled={disabled} onClick={() => {
        setOpenedBy(null);
        if (mode.id === value) { button.current?.focus(); return; }
        if (mode.id === 'full-auto') { setAcknowledged(false); setConfirming(true); return; }
        onChange(mode.id); button.current?.focus();
      }}><Icon name={modeIcons[mode.id]} /><strong>{mode.label}</strong>{value === mode.id && <Icon name="check" />}</button>)}
    </div>}
    {confirming && <dialog ref={dialog} className="full-auto-confirmation" aria-modal="true" aria-labelledby={titleId} aria-describedby={descriptionId} onCancel={() => setConfirming(false)} onClose={() => setConfirming(false)}>
      <h2 id={titleId}>确认启用完全自主？</h2>
      <p id={descriptionId}>启用后，下一轮将自动执行命令（可读写工作区外文件）和工作区内文件写入，不再逐次询问；误操作或提示注入可能导致修改文件、执行命令或对外发送数据；既有拒绝规则仍生效，但这不是安全保障。仅在你信任当前任务和环境时使用。</p>
      <label><input type="checkbox" checked={acknowledged} onChange={(event) => setAcknowledged(event.target.checked)} />我已了解风险，并愿意继续</label>
      <div className="full-auto-actions">
        <Button type="button" autoFocus onClick={() => setConfirming(false)}>取消</Button>
        <Button type="button" variant="primary" disabled={disabled || !acknowledged} onClick={() => {
          if (!acknowledged || disabled) return;
          onChange('full-auto'); setConfirming(false);
        }}>启用完全自主</Button>
      </div>
    </dialog>}
  </div>;
}
