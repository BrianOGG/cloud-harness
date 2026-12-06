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

type Props = {
  archiveOpen: boolean;
  activeRunCount: number;
  onArchiveClose: () => void;
  onArchiveConfirm: () => void;
  deleteOpen: boolean;
  deleteTitle: string;
  deleting: boolean;
  onDeleteClose: () => void;
  onDeleteConfirm: () => void;
};

export function SessionDialogs({ archiveOpen, activeRunCount, onArchiveClose, onArchiveConfirm, deleteOpen, deleteTitle, deleting, onDeleteClose, onDeleteConfirm }: Props) {
  return (
    <>
      <AlertDialog open={archiveOpen} onOpenChange={(open) => { if (!open) onArchiveClose(); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>停止运行并归档？</AlertDialogTitle>
            <AlertDialogDescription>
              该对话仍有 {activeRunCount} 个运行中的任务。归档前会请求停止这些任务；已经完成的历史记录会保留。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction onClick={() => onArchiveConfirm()}>停止并归档</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog open={deleteOpen} onOpenChange={(open) => { if (!open && !deleting) onDeleteClose(); }}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>删除对话？</AlertDialogTitle>
            <AlertDialogDescription>
              将永久删除「{deleteTitle}」及其全部消息、运行记录和上下文，此操作无法撤销。如果只是想整理列表，建议先归档。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel asChild>
              <button type="button" className="ghost-button" disabled={deleting}>取消</button>
            </AlertDialogCancel>
            <AlertDialogAction asChild>
              <button
                type="button"
                className="alert-danger-btn"
                disabled={deleting}
                onClick={(event) => {
                  event.preventDefault();
                  onDeleteConfirm();
                }}
              >
                {deleting ? '删除中…' : '永久删除'}
              </button>
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
