import { useContext } from 'react';
import type { RunView } from './api';
import { isActive } from './format';
import { EventReads } from './eventReads';

export function RunEventStatus({ run, count, retry }: { run: RunView; count: number; retry: () => void }) {
  const read = useContext(EventReads)[run.id];
  if (read?.phase === 'failed') {
    return <div className="audit-notice" role="alert">
      {count ? `已读取 ${count} 条，日志可能不完整。` : '事件读取失败。'}{read.error}
      {isActive(run) ? ' 正在自动重连…' : <button type="button" className="ghost-button" onClick={retry}>重试读取事件</button>}
    </div>;
  }
  if (read?.phase === 'complete') return count ? null : <p className="panel-empty">还没有事件。</p>;
  if (read?.phase === 'live' && count) return null;
  return <p className="audit-notice" role="status">{isActive(run) ? '正在接收运行事件…' : '正在读取事件…'}</p>;
}
