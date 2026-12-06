import { useState } from 'react';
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
  renaming: boolean;
  onRenaming: (renaming: boolean) => void;
  onOpen: () => void;
  onRename: (title: string) => void;
  onTogglePin: () => void;
  onArchive: (archived: boolean) => void;
  onDelete: () => void;
};

export function SessionRow({ session, title, meta, isCurrent, busy: rowBusy, renaming, onRenaming, onOpen, onRename, onTogglePin, onArchive, onDelete }: Props) {
  const isSessionActive = session.latest_run_status === 'RUNNING' || session.latest_run_status === 'WAITING';
  const archived = Boolean(session.archived_at);
  const unread = !isCurrent && Boolean(session.latest_run_at && (!meta?.readAt || session.latest_run_at > meta.readAt));
  return (
    <div className="session-row" data-archived={archived} data-context-menu-target="session" data-context-session-id={session.id} data-context-menu-label={maskUserText(title)}>
      {renaming ? <RenameForm title={title} onSave={onRename} onClose={() => onRenaming(false)} /> : <button
        type="button"
        data-session-id={session.id}
        aria-current={isCurrent ? 'page' : undefined}
        className={`row task session-item ${isCurrent ? 'current' : ''}`}
        onClick={() => onOpen()}
        title={title}
      >
        {session.latest_run_status === 'RUNNING' && <Icon name="loading" size={14} label="运行中" />}
        {session.latest_run_status === 'WAITING' && <span className="dot tone-wait" aria-label="等待处理" />}
        {session.latest_run_status === 'FAILED' && <span className="dot tone-fail" aria-label="失败" />}
        {unread && <span className="dot tone-run session-unread" aria-label="未读" />}
        <span className="label session-title"><SecretText text={title} /></span>
      </button>}
      <div className="session-row-actions">
        <button type="button" className="session-action" data-active={meta?.pinned || undefined} aria-label={meta?.pinned ? `取消置顶对话 ${title}` : `置顶对话 ${title}`} title={meta?.pinned ? '取消置顶' : '置顶'} onClick={() => onTogglePin()}><Icon name="bookmark" size={14} /></button>
        <button type="button" className="session-action" aria-label={`重命名对话 ${title}`} title="重命名" onClick={() => onRenaming(true)}><Icon name="compose" size={14} /></button>
        <button
          type="button"
          className="session-action"
          aria-label={archived ? `取消归档对话 ${title}` : `归档对话 ${title}`}
          title={archived ? '取消归档' : '归档'}
          disabled={rowBusy}
          onClick={() => onArchive(!archived)}
        >
          <Icon name={archived ? 'archive-restore' : 'archive'} size={14} />
        </button>
        <button
          type="button"
          className="session-action danger"
          aria-label={`删除对话 ${title}`}
          title={isSessionActive ? '请先停止当前运行后再删除' : '删除对话'}
          disabled={rowBusy || isSessionActive}
          onClick={() => onDelete()}
        >
          <Icon name="trash" size={14} />
        </button>
      </div>
    </div>
  )
}

function RenameForm({ title, onSave, onClose }: { title: string; onSave: (title: string) => void; onClose: () => void }) {
  const [draft, setDraft] = useState(title);
  return (
    <form className="session-rename" onSubmit={event => { event.preventDefault(); if (draft.trim()) onSave(draft.trim()); onClose(); }}>
      <input autoFocus aria-label="对话名称" value={draft} onChange={event => setDraft(event.target.value)} onKeyDown={event => { if (event.key === 'Escape') onClose(); }} />
      <button type="submit" className="session-action" aria-label="保存对话名称" disabled={!draft.trim()}><Icon name="check" size={14} /></button>
    </form>
  );
}
