import type { RunView, SessionRewindPreview } from './api';
import { Icon } from './Icon';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from './components/ui/alert-dialog';

export interface RewindModalState {
  sessionId: string;
  run: RunView;
  intent: 'rewind' | 'retry';
  preview: SessionRewindPreview;
  mode: 'chat' | 'all';
  busy: boolean;
  error: string;
}

function fileStatusMeta(status: string): { badge: string; tone: string } {
  const code = status.trim().toLowerCase();
  if (code === 'added' || code === 'a' || code === 'untracked') return { badge: 'A', tone: 'add' };
  if (code === 'deleted' || code === 'd') return { badge: 'D', tone: 'del' };
  if (code === 'renamed' || code === 'r') return { badge: 'R', tone: 'mod' };
  return { badge: 'M', tone: 'mod' };
}

export function RewindDialog({ state, onModeChange, onClose, onConfirm }: {
  state: RewindModalState | null;
  onModeChange: (mode: 'chat' | 'all') => void;
  onClose: () => void;
  onConfirm: () => void;
}) {
  const preview = state?.preview;
  const isRetry = state?.intent === 'retry';
  const hasCode = Boolean(preview?.has_code_changes);
  const restoresCode = Boolean(hasCode && state?.mode === 'all');
  const turns = preview?.truncated_turns ?? 1;
  const files = preview?.changed_files ?? [];
  const totalFiles = preview?.changed_files_total ?? files.length;
  const hiddenFiles = Math.max(0, totalFiles - files.length);

  const title = isRetry ? '回滚并重试本轮？' : '回滚到此轮？';
  const description = (() => {
    const scope = turns > 1 ? `将移除本轮及之后的 ${turns} 轮对话记录。` : '将移除本轮回复记录。';
    return isRetry
      ? `${scope}随后按当前模型与配置重新生成。`
      : `${scope}原消息会放回输入框，方便修改后重新发送。`;
  })();

  const confirmLabel = (() => {
    if (state?.busy) return isRetry ? '正在重置并重试…' : '回滚中…';
    if (preview?.code_unavailable) return isRetry ? '仅回滚对话并重试' : '仅回滚对话';
    if (isRetry) return restoresCode ? '还原代码并重试' : '确认重试';
    return restoresCode ? '还原代码并回滚' : '确认回滚';
  })();

  return (
    <AlertDialog open={Boolean(state)} onOpenChange={(open) => { if (!open && !state?.busy) onClose(); }}>
      <AlertDialogContent className="rewind-dialog">
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          <AlertDialogDescription>{description}</AlertDialogDescription>
        </AlertDialogHeader>

        {preview?.prompt && (
          <div className="rewind-prompt-preview" title={preview.prompt}>
            <span className="rewind-prompt-label">目标消息</span>
            <p className="rewind-prompt-text">{preview.prompt}</p>
          </div>
        )}

        {preview?.code_unavailable && <p role="status">暂时无法核对工作区快照。继续只会回滚对话，不会更改工作区文件。</p>}

        {hasCode && state && (
          <div className="rewind-code-section">
            <div className="rewind-mode-cards" role="radiogroup" aria-label="选择回滚范围">
              <button
                type="button"
                role="radio"
                aria-checked={state.mode === 'all'}
                disabled={state.busy}
                className={`rewind-mode-card${state.mode === 'all' ? ' selected' : ''}`}
                onClick={() => onModeChange('all')}
              >
                <span className="rewind-mode-radio" aria-hidden="true" />
                <span className="rewind-mode-copy">
                  <strong>回滚对话与代码变更</strong>
                  <span>还原此轮及之后修改的 {totalFiles} 个文件（自动备份安全快照）</span>
                </span>
              </button>
              <button
                type="button"
                role="radio"
                aria-checked={state.mode === 'chat'}
                disabled={state.busy}
                className={`rewind-mode-card${state.mode === 'chat' ? ' selected' : ''}`}
                onClick={() => onModeChange('chat')}
              >
                <span className="rewind-mode-radio" aria-hidden="true" />
                <span className="rewind-mode-copy">
                  <strong>仅回滚对话记录</strong>
                  <span>保留工作区里的当前文件状态，只重置对话上下文</span>
                </span>
              </button>
            </div>

            {restoresCode && files.length > 0 && (
              <div className="rewind-files">
                <div className="rewind-files-head">
                  <Icon name="file" size={13} />
                  <span>变更文件（{totalFiles}）</span>
                </div>
                <ul className="rewind-files-list">
                  {files.map((file) => {
                    const meta = fileStatusMeta(file.status);
                    return (
                      <li key={file.path} className="rewind-file-row">
                        <span className={`rewind-file-badge tone-${meta.tone}`}>{meta.badge}</span>
                        <code title={file.path}>{file.path}</code>
                      </li>
                    );
                  })}
                  {hiddenFiles > 0 && (
                    <li className="rewind-file-more">其余 {hiddenFiles} 个文件…</li>
                  )}
                </ul>
              </div>
            )}
          </div>
        )}

        {state?.error && (
          <p className="rewind-dialog-error" role="alert">
            <Icon name="alert" size={14} />
            <span>{state.error}</span>
          </p>
        )}

        <AlertDialogFooter>
          <AlertDialogCancel asChild>
            <button type="button" className="ghost-button" disabled={Boolean(state?.busy)}>取消</button>
          </AlertDialogCancel>
          <AlertDialogAction asChild>
            <button
              type="button"
              className={restoresCode ? 'alert-danger-btn' : 'rewind-primary-btn'}
              disabled={Boolean(state?.busy)}
              onClick={(event) => {
                event.preventDefault();
                onConfirm();
              }}
            >
              {confirmLabel}
            </button>
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
