import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { KeyboardEvent } from 'react';
import { Badge } from './components/ui/badge';
import { Button } from './components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from './components/ui/popover';
import { Icon } from './Icon';
import {
  approvalOperation, approvalRequestKey, approvalShortcut, approvalWaitReason, approvalWorkingDirectory,
  type ApprovalDecision, type ApprovalRequest,
} from './approval';

export type ApprovalDecisionHandler = (runId: string, decision: ApprovalDecision) => void | boolean | Promise<void | boolean>;

// The composer has exactly one owner while an approval is pending. The request
// key is the identity of that ownership: a stale response can never unlock a
// newer invocation, and repeated events cannot submit the same one twice.
export function ApprovalTakeover({ request, onDecision }: { request: ApprovalRequest; onDecision: ApprovalDecisionHandler }) {
  const { run, pending } = request;
  const key = approvalRequestKey(run.id, pending);
  const keyRef = useRef(key);
  const lockedKey = useRef<string | null>(null);
  const composing = useRef(false);
  const root = useRef<HTMLDivElement>(null);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [failure, setFailure] = useState<{ key: string; message: string } | null>(null);
  const [warning, setWarning] = useState<{ key: string; open: boolean } | null>(null);
  const descriptionId = useId();
  const errorId = useId();
  const warnings = pending.warnings || [];
  const args = pending.arguments && typeof pending.arguments === 'object' && !Array.isArray(pending.arguments)
    ? pending.arguments as Record<string, unknown> : {};
  const cwd = approvalWorkingDirectory(run.workspace, args.cwd);
  const busy = busyKey === key;
  const error = failure?.key === key ? failure.message : '';
  const operation = approvalOperation(pending);
  const preview = [args.content, args.patch, args.new_string].find(value => typeof value === 'string');

  useEffect(() => {
    keyRef.current = key;
    composing.current = false;
    root.current?.focus({ preventScroll: true });
  }, [key]);

  const decide = useCallback(async (decision: ApprovalDecision) => {
    if (lockedKey.current === key || busyKey === key) return;
    // Set the lock synchronously, before React renders the disabled state.
    lockedKey.current = key;
    setBusyKey(key);
    setFailure(null);
    try {
      const result = await onDecision(run.id, decision);
      if (result === false) throw new Error('审批提交失败，请重试。');
      // Keep successful requests locked until their pending snapshot changes.
    } catch (reason) {
      if (keyRef.current !== key) return;
      if (lockedKey.current === key) lockedKey.current = null;
      setBusyKey(null);
      setFailure({ key, message: reason instanceof Error && reason.message ? reason.message : '审批提交失败，请重试。' });
    }
  }, [busyKey, key, onDecision, run.id]);

  const warningOpen = warning?.key === key && warning.open;
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.defaultPrevented || composing.current || warningOpen) return;
    const decision = approvalShortcut(event.nativeEvent, event.target);
    if (!decision) return;
    event.preventDefault();
    event.stopPropagation();
    void decide(decision);
  };

  return (
    <div className="composer-shell approval-takeover-shell">
      <div
        ref={root}
        className="composer approval-takeover"
        data-approval-request={key}
        role="group"
        aria-label="待批准操作"
        aria-describedby={descriptionId}
        aria-busy={busy}
        tabIndex={-1}
        onCompositionStart={() => { composing.current = true; }}
        onCompositionEnd={() => { composing.current = false; }}
        onKeyDown={onKeyDown}
      >
        <div className="flex items-start justify-between gap-3 p-4 pb-0">
          <Badge variant="warn"><Icon name="shield" size={14} />需要你的批准</Badge>
          {warnings.length > 0 && <Popover open={warningOpen} onOpenChange={(open) => setWarning({ key, open })}>
            <PopoverTrigger asChild>
              <Button type="button" variant="ghost" className="gap-1.5 text-destructive" aria-label={`查看风险警告（${warnings.length}）`}>
                <Icon name="alert" size={14} />风险警告 · {warnings.length}
              </Button>
            </PopoverTrigger>
            <PopoverContent align="end" className="w-[min(360px,calc(100vw-24px))] space-y-3 rounded-md p-4" aria-label="风险警告">
              <h2 className="text-sm font-semibold">批准前请查看</h2>
              <ul className="space-y-2 text-sm text-secondary-foreground">
                {warnings.map((warning, index) => <li key={index} className="flex gap-2"><span className="mt-0.5 shrink-0 text-destructive"><Icon name="alert" size={14} /></span><span>{warning}</span></li>)}
              </ul>
              <p className="text-xs text-muted-foreground">这些影响可能超出本次调用。按 Escape 关闭警告，不会拒绝调用。</p>
            </PopoverContent>
          </Popover>}
        </div>
        <div className="space-y-2 px-4 py-2">
          {pending.tool === 'run_command' && <strong>运行命令</strong>}
          <code className="block max-h-40 overflow-auto whitespace-pre-wrap break-words rounded-sm bg-muted p-3 text-sm" tabIndex={0}>{operation}</code>
          {typeof preview === 'string' && <pre className="max-h-32 overflow-auto whitespace-pre-wrap text-sm">{preview}</pre>}
          {cwd && <p className="break-words text-xs text-muted-foreground">工作目录 <code>{cwd}</code></p>}
          {pending.arguments !== undefined && <details className="approval-takeover-details">
            <summary>原始参数</summary>
            <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-words rounded-sm bg-muted p-3 text-xs">{JSON.stringify(pending.arguments, null, 2)}</pre>
          </details>}
          <p id={descriptionId} className="text-xs text-muted-foreground">{approvalWaitReason()} 按 Enter 批准并继续，按 Escape 拒绝。输入法选词与按钮聚焦时快捷键不生效。</p>
          {error && <p id={errorId} role="alert" className="text-sm text-destructive">{error}</p>}
        </div>
        <div className="c-bar composer-bar">
          <span className="composer-hint" role="status" aria-live="polite">{busy ? '已提交，等待运行状态更新…' : '等待你的决定'}</span>
          <div className="composer-controls-right">
            <Button type="button" disabled={busy} onClick={() => void decide('deny')}>拒绝</Button>
            <Button type="button" variant="primary" aria-label="批准并继续" disabled={busy} onClick={() => void decide('approve')}>
              {busy && <Icon name="loading" size={14} />}{busy ? '提交中…' : '批准并继续'}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
}
