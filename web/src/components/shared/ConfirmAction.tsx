import type { ReactNode } from 'react';
import {
  AlertDialog, AlertDialogTrigger, AlertDialogContent, AlertDialogTitle, AlertDialogDescription,
  AlertDialogFooter, AlertDialogCancel, AlertDialogAction,
} from '../ui/alert-dialog';
import { Button } from '../ui/button';

export function ConfirmAction({ label, children, disabled, onConfirm }: {
  label: string; children: ReactNode; disabled?: boolean; onConfirm: () => void;
}) {
  return <AlertDialog>
    <AlertDialogTrigger asChild><Button type="button" variant="ghost" disabled={disabled}>{label}</Button></AlertDialogTrigger>
    <AlertDialogContent>
      <AlertDialogTitle>{label}？</AlertDialogTitle>
      <AlertDialogDescription className="break-words">{children}</AlertDialogDescription>
      <AlertDialogFooter>
        <AlertDialogCancel asChild><Button>返回</Button></AlertDialogCancel>
        <AlertDialogAction asChild><Button variant="destructive" onClick={onConfirm}>{label}</Button></AlertDialogAction>
      </AlertDialogFooter>
    </AlertDialogContent>
  </AlertDialog>;
}
