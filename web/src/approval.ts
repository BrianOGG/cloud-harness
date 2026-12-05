import type { PendingInvocation, RunView } from './api';

export const approvalModes = [
  {
    id: 'ask',
    label: '按策略确认',
    description: '按已有规则询问或拒绝。',
  },
  {
    id: 'safe',
    label: '读取自动',
    description: '读文件和查看 Git 自动执行，写入和命令仍需确认。',
  },
  {
    id: 'workspace-write',
    label: '工作区自动',
    description: '工作区内读写自动执行，命令仍需确认。',
  },
  {
    id: 'full-auto',
    label: '完全自主',
    description: '自动执行本会询问的调用；拒绝规则仍生效。仅在你信任当前任务时使用。',
  },
];

// Missing snapshot data must never be replaced by the next-turn preference.
export function approvalModeLabel(mode?: string): string {
  return approvalModes.find((item) => item.id === mode)?.label || mode || '未记录审批模式';
}

export function approvalModeDescription(mode?: string): string {
  return approvalModes.find((item) => item.id === mode)?.description || '该轮未记录可识别的审批模式，请以实际待办与后端策略为准。';
}

export function approvalWaitReason(): string {
  return '此调用需要你确认。';
}

export function approvalOperation(pending: PendingInvocation): string {
  const tool = pending.tool || pending.name || '工具调用';
  const args = pending.arguments && typeof pending.arguments === 'object' && !Array.isArray(pending.arguments)
    ? pending.arguments as Record<string, unknown> : {};
  if (tool === 'run_command' && typeof args.command === 'string' && args.command.trim()) return args.command;
  const path = [args.path, args.file_path, args.directory, args.url, pending.resources?.[0]]
    .find((value): value is string => typeof value === 'string' && Boolean(value.trim()));
  return path ? tool + ' · ' + path : tool;
}

export interface ApprovalRequest {
  run: RunView;
  pending: PendingInvocation;
}

export type ApprovalDecision = 'approve' | 'deny';

// A run can wait more than once. Invocation identity, not run identity alone,
// owns the submission lock and focus lifecycle.
export function approvalRequestKey(runId: string, pending: PendingInvocation): string {
  const invocation = pending.invocation_id || pending.id || (pending.ordinal !== undefined ? 'ordinal:' + pending.ordinal : '') || pending.args_summary || pending.tool || pending.name || '';
  return JSON.stringify([runId, invocation]);
}

export interface ApprovalKeyEvent {
  key: string;
  isComposing?: boolean;
  keyCode?: number;
  repeat?: boolean;
  shiftKey?: boolean;
  altKey?: boolean;
  ctrlKey?: boolean;
  metaKey?: boolean;
  defaultPrevented?: boolean;
}

// Keep shortcuts inert while typing into an IME or operating a button/control.
// The takeover handles composition state separately for browsers that clear
// isComposing before the Enter that commits a candidate.
export function approvalShortcut(event: ApprovalKeyEvent, target?: EventTarget | null): ApprovalDecision | undefined {
  if (event.defaultPrevented || event.isComposing || event.keyCode === 229 || event.repeat
    || event.shiftKey || event.altKey || event.ctrlKey || event.metaKey) return undefined;
  const element = target instanceof Element ? target : target instanceof Node ? target.parentElement : null;
  if (element?.closest('button, a, input, textarea, select, [contenteditable="true"], [role="button"], [data-slot="popover-content"]')) return undefined;
  if (event.key === 'Enter') return 'approve';
  if (event.key === 'Escape') return 'deny';
  return undefined;
}

// Prefer the newest root wait, then a child wait. Only one request takes over
// the composer; other waiting runs remain visible in their transcript cards.
export function findPendingApproval(runs: readonly RunView[]): ApprovalRequest | undefined {
  const waiting = runs.filter(run => run.status === 'WAITING' && run.wait_reason === 'APPROVAL' && run.pending_invocation);
  const roots = waiting.filter(run => !run.parent_id);
  const run = roots.at(-1) || waiting.at(-1);
  return run?.pending_invocation ? { run, pending: run.pending_invocation } : undefined;
}

// Compare lexical paths without claiming to resolve backend symlinks.
export function approvalWorkingDirectory(workspace: string | undefined, cwd: unknown): string | undefined {
  if (typeof cwd !== 'string' || !cwd.trim()) return undefined;
  const normalize = (path: string) => {
    const absolute = path.startsWith('/');
    const parts: string[] = [];
    for (const part of path.split('/')) {
      if (!part || part === '.') continue;
      if (part === '..' && parts.length && parts.at(-1) !== '..') parts.pop();
      else if (part !== '..' || !absolute) parts.push(part);
    }
    return (absolute ? '/' : '') + parts.join('/') || '.';
  };
  const resolved = normalize(cwd.startsWith('/') || !workspace ? cwd : workspace + '/' + cwd);
  return resolved === normalize(workspace || '.') ? undefined : resolved;
}
