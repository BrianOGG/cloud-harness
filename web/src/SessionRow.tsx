import { Popover, PopoverContent, PopoverTrigger } from './components/ui/popover';
import { Close as PopoverClose } from '@radix-ui/react-popover';
import type { SessionView } from './api';
import { Icon } from './Icon';
import { SecretText } from './SecretText';
import { MiddleEllipsis } from './MiddleEllipsis';
import { maskUserText } from './secretFormats';

export interface SessionMeta { title?: string; pinned?: boolean; readAt?: string }

type Props = {
  session: SessionView;
  title: string;
  meta?: SessionMeta;
  isCurrent: boolean;
  sidebarOpen: boolean;
  busy: boolean;
  /** The unsaved name while this row is being renamed. The parent holds it so it survives the row moving between groups. */
  renameDraft?: string;
  onRenameDraft: (draft: string | undefined) => void;
  onOpen: () => void;
  onRename: (title: string) => void;
  onTogglePin: () => void;
  onArchive: (archived: boolean) => void;
  onDelete: () => void;
};

function sessionTime(timestamp: string) {
  const date = new Date(timestamp);
  const minutes = Math.floor((Date.now() - date.getTime()) / 60000);
  if (!Number.isFinite(minutes)) return '';
  if (minutes < 1) return '刚刚';
  if (minutes < 60) return `${minutes}分前`;
  if (minutes < 1440) return `${Math.floor(minutes / 60)}小时前`;
  if (minutes < 10080) return `${Math.floor(minutes / 1440)}天前`;
  return date.toLocaleDateString(undefined, { month: 'numeric', day: 'numeric' });
}

export function SessionRow({ session, title, meta, isCurrent, sidebarOpen, busy: rowBusy, renameDraft, onRenameDraft, onOpen, onRename, onTogglePin, onArchive, onDelete }: Props) {
  const isSessionActive = session.latest_run_status === 'RUNNING' || session.latest_run_status === 'WAITING';
  const archived = Boolean(session.archived_at);
  const unread = !isCurrent && !isSessionActive && session.latest_run_status !== 'FAILED'
    && meta?.readAt === '';
  // Titles can quote credentials; tooltips and accessible names get the same masking as the visible text.
  const label = maskUserText(title);
  return (
    <div className="session-row" data-archived={archived} data-context-menu-target="session" data-context-session-id={session.id} data-context-menu-label={label}>
      {renameDraft !== undefined ? <form className="session-rename" onSubmit={event => { event.preventDefault(); if (renameDraft.trim()) onRename(renameDraft.trim()); onRenameDraft(undefined); }}>
        <input autoFocus aria-label="对话名称" value={renameDraft} onChange={event => onRenameDraft(event.target.value)} onKeyDown={event => { if (event.key === 'Escape') onRenameDraft(undefined); }} />
        <button type="submit" className="session-action" aria-label="保存对话名称" disabled={!renameDraft.trim()}><Icon name="check" size={14} /></button>
      </form> : <button
        type="button"
        data-session-id={session.id}
        aria-current={isCurrent ? 'page' : undefined}
        className={`row task session-item ${isCurrent ? 'current' : ''}`}
        onClick={() => onOpen()}
        title={label}
      >
        {session.latest_run_status === 'RUNNING' && <Icon name="loading" size={14} label="运行中" />}
        {session.latest_run_status === 'WAITING' && <span className="dot tone-wait" aria-label="等待处理" />}
        {session.latest_run_status === 'FAILED' && <span className="dot tone-fail" aria-label="失败" />}
        {unread && <span className="dot tone-run session-unread" aria-label="未读" />}
        {session.isolated && <Icon name="branch" size={14} label="隔离工作树" />}
        <span className="label session-title">
          {label === title ? <MiddleEllipsis text={title} /> : <SecretText text={title} />}
        </span>
        <time dateTime={session.updated_at}>{sessionTime(session.latest_run_at || session.updated_at)}</time>
      </button>}
      {sidebarOpen && renameDraft === undefined && <Popover>
        <PopoverTrigger asChild>
          <button type="button" className="session-more" aria-label={`更多操作 ${label}`}><Icon name="more" size={16} /></button>
        </PopoverTrigger>
        <PopoverContent align="end" className="session-menu">
          <PopoverClose onClick={onTogglePin}>{meta?.pinned ? '取消置顶' : '置顶'}</PopoverClose>
          <PopoverClose onClick={() => onRenameDraft(title)}>重命名</PopoverClose>
          <PopoverClose disabled={rowBusy} onClick={() => onArchive(!archived)}>{archived ? '取消归档' : '归档'}</PopoverClose>
          <PopoverClose className="danger" disabled={rowBusy || isSessionActive} onClick={onDelete}>删除对话</PopoverClose>
        </PopoverContent>
      </Popover>}
    </div>
  )
}
