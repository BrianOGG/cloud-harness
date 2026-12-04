import { useEffect, useRef, useState } from 'react';
import { useToast } from './components/ui/toastContext';
import { Icon } from './Icon';
import { pathBaseName } from './workspacePaths';

async function copyText(text: string) {
  if (navigator.clipboard?.writeText) {
    await navigator.clipboard.writeText(text);
    return;
  }
  const area = document.createElement('textarea');
  area.value = text;
  area.style.position = 'fixed';
  area.style.opacity = '0';
  document.body.appendChild(area);
  area.select();
  try {
    if (!document.execCommand('copy')) throw new Error('copy failed');
  } finally {
    area.remove();
  }
}

export function SessionDirectory({ path, missing, open, onOpenFiles }: { path: string; missing?: boolean; open?: boolean; onOpenFiles?: () => void }) {
  const toast = useToast();
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle');
  const timer = useRef(0);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const copy = async () => {
    try {
      await copyText(path);
      setState('copied');
      toast.show('已复制工作区路径');
    } catch {
      setState('failed');
    }
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setState('idle'), 1600);
  };
  return <div className={`session-directory${missing ? ' missing' : ''}`} data-open={open || undefined} title={path} aria-label={`工作区：${path}`}>
    {onOpenFiles && !missing ? (
      <button
        type="button"
        className="session-directory-open"
        aria-label="浏览工作区文件"
        aria-pressed={open}
        title={`浏览工作区文件 · ${path}`}
        onClick={onOpenFiles}
      >
        <Icon name="folder" size={15} />
        <span className="session-directory-name">{pathBaseName(path)}</span>
      </button>
    ) : <>
      <Icon name="folder" size={15} />
      <span className="session-directory-name">{pathBaseName(path)}</span>
    </>}
    {missing && <span className="session-directory-warning"><Icon name="alert" size={13} />工作区目录不存在</span>}
    <button type="button" className="icon-button session-directory-copy" aria-label={`复制工作区路径 ${path}`} title="复制路径" onClick={() => void copy()}>
      <Icon name={state === 'copied' ? 'check' : state === 'failed' ? 'alert' : 'copy'} size={14} />
    </button>
    <span className="sr-only" aria-live="polite">{state === 'copied' ? '已复制工作区路径' : state === 'failed' ? '复制失败' : ''}</span>
  </div>;
}
