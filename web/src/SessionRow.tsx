import { Popover, PopoverContent, PopoverTrigger } from './components/ui/popover';
import type { SessionView } from './api';
import { Icon } from './Icon';
import { SecretText } from './SecretText';
import { maskUserText } from './secretFormats';

export interface SessionMeta { title?: string; pinned?: boolean; readAt?: string }

type Props = {
  session: SessionView;
  title: string;
  meta?: SessionMeta;
  isCurrent: boolean;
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

export function SessionRow({ session, title, meta, isCurrent, busy: rowBusy, renameDraft, onRenameDraft, onOpen, onRename, onTogglePin, onArchive, onDelete }: Props) {
  const isSessionActive = session.latest_run_status === 'RUNNING' || session.latest_run_status === 'WAITING';
  const archived = Boolean(session.archived_at);
  const unread = !isCurrent && Boolean(session.latest_run_at && (!meta?.readAt || session.latest_run_at > meta.readAt));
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
        <span className="label session-title"><SecretText text={title} /></span>
        <time dateTime={session.updated_at}>{sessionTime(session.latest_run_at || session.updated_at)}</time>
      </button>}
      {renameDraft === undefined && <Popover>
        <PopoverTrigger asChild>
          <button type="button" className="session-more" aria-label={`更多操作 ${label}`}>•••</button>
        </PopoverTrigger>
        <PopoverContent align="end" className="session-menu">
          <button type="button" onClick={onTogglePin}>{meta?.pinned ? '取消置顶' : '置顶'}</button>
          <button type="button" onClick={() => onRenameDraft(title)}>重命名</button>
          <button type="button" disabled={rowBusy} onClick={() => onArchive(!archived)}>{archived ? '取消归档' : '归档'}</button>
          <button type="button" className="danger" disabled={rowBusy || isSessionActive} onClick={onDelete}>删除对话</button>
        </PopoverContent>
      </Popover>}
      {renameDraft === undefined && <div className="session-row-actions">
        <button type="button" className="session-action" data-active={meta?.pinned || undefined} aria-label={meta?.pinned ? `取消置顶对话 ${label}` : `置顶对话 ${label}`} title={meta?.pinned ? '取消置顶' : '置顶'} onClick={() => onTogglePin()}><Icon name="bookmark" size={14} /></button>
        <button type="button" className="session-action" aria-label={`重命名对话 ${label}`} title="重命名" onClick={() => onRenameDraft(title)}><Icon name="compose" size={14} /></button>
        <button
          type="button"
          className="session-action"
          aria-label={archived ? `取消归档对话 ${label}` : `归档对话 ${label}`}
          title={archived ? '取消归档' : '归档'}
          disabled={rowBusy}
          onClick={() => onArchive(!archived)}
        >
          <Icon name={archived ? 'archive-restore' : 'archive'} size={14} />
        </button>
        <button
          type="button"
          className="session-action danger"
          aria-label={`删除对话 ${label}`}
          title={isSessionActive ? '请先停止当前运行后再删除' : '删除对话'}
          disabled={rowBusy || isSessionActive}
          onClick={() => onDelete()}
        >
          <Icon name="trash" size={14} />
        </button>
      </div>}
    </div>
  )
}
