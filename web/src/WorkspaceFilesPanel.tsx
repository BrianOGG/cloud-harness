import type { WorkspaceScope } from './workspacePaths';
import { useCallback, useEffect, useRef, useState, type CSSProperties, type DragEvent, type FormEvent } from 'react';
import {
  ArrowLeft,
  ChevronRight,
  Copy,
  Download,
  ExternalLink,
  Eye,
  EyeOff,
  File,
  FileCode2,
  FileImage,
  FileText,
  Folder,
  FolderPlus,
  MoreHorizontal,
  Pencil,
  RefreshCw,
  Search,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import {
  formatFileSize,
  workspaceFileApi,
  type WorkspaceFileContentResponse,
  type WorkspaceFileEntry,
  type WorkspaceFileKind,
} from './workspaceFileApi';
import { Popover, PopoverTrigger, PopoverContent } from './components/ui/popover';
import { Close as PopoverClose } from '@radix-ui/react-popover';
import { Markdown } from './Markdown';
import { SegmentedControl } from './components/ui/segmented-control';
import { Skeleton } from './components/ui/skeleton';
import { useToast } from './components/ui/toastContext';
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

export interface WorkspaceFilesPanelProps extends WorkspaceScope {
  requestedPath?: string;
  requestNonce?: number;
  resizing?: boolean;
}

const PREVIEW_VIEW_OPTIONS = [
  { value: 'preview', label: '预览' },
  { value: 'source', label: '源码' },
] as const;

function FileKindIcon({ kind }: { kind: WorkspaceFileKind }) {
  switch (kind) {
    case 'dir':
      return <Folder size={15} strokeWidth={1.75} className="ws-icon-dir" aria-hidden="true" />;
    case 'html':
    case 'svg':
      return <FileCode2 size={15} strokeWidth={1.75} className="ws-icon-code" aria-hidden="true" />;
    case 'image':
      return <FileImage size={15} strokeWidth={1.75} className="ws-icon-media" aria-hidden="true" />;
    case 'markdown':
    case 'text':
      return <FileText size={15} strokeWidth={1.75} className="ws-icon-text" aria-hidden="true" />;
    default:
      return <File size={15} strokeWidth={1.75} className="ws-icon-bin" aria-hidden="true" />;
  }
}

function parentDirOf(path: string): string {
  const idx = path.lastIndexOf('/');
  return idx > 0 ? path.slice(0, idx) : '';
}

function baseNameOf(path: string): string {
  const parts = path.split('/').filter(Boolean);
  return parts.at(-1) || path;
}

function FileName({ name }: { name: string }) {
  const dot = name.lastIndexOf('.');
  const split = dot > 0 && name.length - dot <= 12 ? dot : name.length;
  return <span className="ws-name" title={name}>
    <span>{name.slice(0, split)}</span>{name.slice(split)}
  </span>;
}

function previewAspectRatio(content: string): number {
  const viewBox = /<svg[^>]*\bviewBox=["']([^"']+)["']/i.exec(content)?.[1]
  if (viewBox) {
    const values = viewBox.trim().split(/[\s,]+/).map(Number)
    if (values.length === 4 && values[2] > 0 && values[3] > 0) return values[2] / values[3]
  }
  const svg = /<svg[^>]*>/i.exec(content)?.[0] || ''
  const width = Number(/\bwidth=["'](\d+(?:\.\d+)?)/i.exec(svg)?.[1])
  const height = Number(/\bheight=["'](\d+(?:\.\d+)?)/i.exec(svg)?.[1])
  if (width > 0 && height > 0) return width / height
  const canvas = /<canvas[^>]*>/i.exec(content)?.[0] || ''
  const canvasWidth = Number(/\bwidth=["'](\d+)/i.exec(canvas)?.[1])
  const canvasHeight = Number(/\bheight=["'](\d+)/i.exec(canvas)?.[1])
  if (canvasWidth > 0 && canvasHeight > 0) return canvasWidth / canvasHeight
  return 16 / 9
}

function useWorkspaceRead<T>(read: ((signal: AbortSignal) => Promise<T>) | undefined, version: number, fallback: string) {
  const [result, setResult] = useState<{ read: typeof read; version: number; data?: T; error?: string }>();
  useEffect(() => {
    if (!read) return;
    const controller = new AbortController();
    const { signal } = controller;
    read(signal).then(data => {
      if (!signal.aborted) setResult({ read, version, data });
    }).catch(reason => {
      if (!signal.aborted) setResult({ read, version, error: reason instanceof Error ? reason.message : fallback });
    });
    return () => controller.abort();
  }, [read, version, fallback]);
  const current = read && result?.read === read ? result : undefined;
  const loading = Boolean(read && current?.version !== version);
  return { loading, data: current?.data, error: loading ? undefined : current?.error };
}

export function WorkspaceFilesPanel({
  sessionId,
  draftWorkspace,
  requestedPath,
  requestNonce = 0,
  resizing = false,
}: WorkspaceFilesPanelProps) {
  const toast = useToast();
  const uploadInputRef = useRef<HTMLInputElement>(null);

  const initialPath = requestNonce && requestedPath ? requestedPath : '';
  const [currentDir, setCurrentDir] = useState(() => parentDirOf(initialPath));
  const [searchText, setSearchText] = useState('');
  const [debouncedQuery, setDebouncedQuery] = useState('');
  const [showHidden, setShowHidden] = useState(false);
  const [treeNonce, setTreeNonce] = useState(0);

  const [selectedPath, setSelectedPath] = useState(initialPath);
  const [fileNonce, setFileNonce] = useState(0);
  const [previewMode, setPreviewMode] = useState<'preview' | 'source'>('preview')
  const svgImage = useRef<HTMLImageElement>(null);
  const [fitSVG, setFitSVG] = useState(true);
  const [previewZoom, setPreviewZoom] = useState(1);
  const [media, setMedia] = useState<{ file: WorkspaceFileContentResponse; url?: string; error?: string }>();

  // Management states
  const [creatingDir, setCreatingDir] = useState(false);
  const [newDirName, setNewDirName] = useState('');
  const [renamingEntry, setRenamingEntry] = useState<WorkspaceFileEntry | null>(null);
  const [renameValue, setRenameValue] = useState('');
  const [pendingDelete, setPendingDelete] = useState<WorkspaceFileEntry | null>(null);
  const [actionBusy, setActionBusy] = useState(false);
  const [uploadingLabel, setUploadingLabel] = useState('');
  const [dragOver, setDragOver] = useState(false);

  // Honor external file open requests (e.g., clicking a file link in an Agent reply).
  const [lastHandledNonce, setLastHandledNonce] = useState(initialPath ? requestNonce : 0);
  if (requestedPath && requestNonce && requestNonce !== lastHandledNonce) {
    setLastHandledNonce(requestNonce);
    setSelectedPath(requestedPath);
    setCurrentDir(parentDirOf(requestedPath));
    setSearchText('');
    setDebouncedQuery('');
    setPreviewMode('preview');
    setFitSVG(true);
    setPreviewZoom(1);
    setFileNonce(n => n + 1);
  }

  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQuery(searchText.trim()), 180);
    return () => window.clearTimeout(timer);
  }, [searchText]);

  const readTree = useCallback((signal: AbortSignal) => workspaceFileApi.listTree({
    sessionId, draftWorkspace, path: currentDir, q: debouncedQuery || undefined, showHidden, signal,
  }), [sessionId, draftWorkspace, currentDir, debouncedQuery, showHidden]);
  const readFile = useCallback((signal: AbortSignal) => workspaceFileApi.readContent({
    sessionId, draftWorkspace, path: selectedPath, signal,
  }), [sessionId, draftWorkspace, selectedPath]);
  const { data: tree, loading: treeLoading, error: treeError } = useWorkspaceRead(readTree, treeNonce, '无法加载工作区文件列表。');
  const { data: fileData, loading: fileLoading, error: readError } = useWorkspaceRead(
    selectedPath ? readFile : undefined, fileNonce, '无法读取文件内容。',
  );

  // Load authenticated blob URL fallback for image/pdf when PreviewProxy isn't enabled.
  useEffect(() => {
    if (!fileData || fileData.preview_url || (fileData.kind !== 'image' && fileData.kind !== 'pdf')) return;
    const controller = new AbortController();
    let created = '';
    workspaceFileApi.fetchBlob({ sessionId, draftWorkspace, path: fileData.path, signal: controller.signal })
      .then(blob => {
        if (controller.signal.aborted) return;
        created = URL.createObjectURL(blob);
        setMedia({ file: fileData, url: created });
      })
      .catch(reason => {
        if (!controller.signal.aborted) setMedia({ file: fileData, error: reason instanceof Error ? reason.message : '无法加载文件预览。' });
      });
    return () => {
      controller.abort();
      if (created) URL.revokeObjectURL(created);
    };
  }, [fileData, sessionId, draftWorkspace]);

  const refreshTree = useCallback(() => setTreeNonce(n => n + 1), []);

  const handleDownload = useCallback(async (path: string) => {
    try {
      await workspaceFileApi.downloadFile({ sessionId, draftWorkspace, path });
      toast.show(`开始下载 ${baseNameOf(path)}`);
    } catch (reason) {
      toast.show(reason instanceof Error ? reason.message : '下载失败');
    }
  }, [sessionId, draftWorkspace, toast]);

  const handleUploadFiles = useCallback(async (files: FileList | File[]) => {
    const list = Array.from(files);
    if (list.length === 0) return;
    setActionBusy(true);
    let uploaded = 0;
    let lastEntry: WorkspaceFileEntry | undefined;
    try {
      for (const file of list) {
        setUploadingLabel(`正在上传 ${file.name}…`);
        lastEntry = await workspaceFileApi.uploadFile({ sessionId, draftWorkspace, dir: currentDir, file });
        uploaded += 1;
      }
      refreshTree();
      if (uploaded === 1 && lastEntry) {
        toast.show(`已上传 ${lastEntry.name}`);
      } else {
        toast.show(`已上传 ${uploaded} 个文件`);
      }
    } catch (reason) {
      const failure = reason instanceof Error ? reason.message : '上传文件失败';
      const remaining = list.length - uploaded - 1;
      if (uploaded > 0) refreshTree();
      toast.show(
        `已上传 ${uploaded} 个 · ${list[uploaded].name} 失败${remaining ? ` · 未上传 ${remaining} 个` : ''}：${failure}`,
        { tone: 'error' },
      );
    } finally {
      setUploadingLabel('');
      setActionBusy(false);
      if (uploadInputRef.current) uploadInputRef.current.value = '';
    }
  }, [currentDir, refreshTree, sessionId, draftWorkspace, toast]);

  const submitNewDir = async (event: FormEvent) => {
    event.preventDefault();
    const name = newDirName.trim();
    if (!name || name.includes('/') || name.includes('\\') || name === '.' || name === '..') {
      toast.show('请输入合法的文件夹名称');
      return;
    }
    const targetPath = currentDir ? `${currentDir}/${name}` : name;
    setActionBusy(true);
    try {
      await workspaceFileApi.mkdir({ sessionId, draftWorkspace, path: targetPath });
      setNewDirName('');
      setCreatingDir(false);
      refreshTree();
      toast.show(`已新建文件夹 ${name}`);
    } catch (reason) {
      toast.show(reason instanceof Error ? reason.message : '新建文件夹失败');
    } finally {
      setActionBusy(false);
    }
  };

  const submitRename = async (event: FormEvent) => {
    event.preventDefault();
    if (!renamingEntry) return;
    const nextName = renameValue.trim();
    if (!nextName || nextName.includes('/') || nextName.includes('\\') || nextName === '.' || nextName === '..') {
      toast.show('请输入合法的名称');
      return;
    }
    const parent = parentDirOf(renamingEntry.path);
    const to = parent ? `${parent}/${nextName}` : nextName;
    if (to === renamingEntry.path) {
      setRenamingEntry(null);
      return;
    }
    setActionBusy(true);
    try {
      await workspaceFileApi.rename({ sessionId, draftWorkspace, from: renamingEntry.path, to });
      if (selectedPath === renamingEntry.path) setSelectedPath(to);
      setRenamingEntry(null);
      refreshTree();
      toast.show(`已重命名为 ${nextName}`);
    } catch (reason) {
      toast.show(reason instanceof Error ? reason.message : '重命名失败');
    } finally {
      setActionBusy(false);
    }
  };

  const confirmDelete = async () => {
    if (!pendingDelete) return;
    setActionBusy(true);
    try {
      await workspaceFileApi.remove({ sessionId, draftWorkspace, path: pendingDelete.path });
      if (selectedPath === pendingDelete.path) setSelectedPath('');
      const name = pendingDelete.name;
      setPendingDelete(null);
      refreshTree();
      toast.show(`已删除 ${name}`);
    } catch (reason) {
      toast.show(reason instanceof Error ? reason.message : '删除失败');
    } finally {
      setActionBusy(false);
    }
  };

  const handleCopyContent = async () => {
    if (!fileData?.content) return;
    try {
      await navigator.clipboard.writeText(fileData.content);
      toast.show('已复制文件内容');
    } catch {
      toast.show('复制失败，请手动选择内容');
    }
  };

  const onDrop = (event: DragEvent<HTMLDivElement>) => {
    event.preventDefault();
    setDragOver(false);
    if (event.dataTransfer?.files?.length) {
      void handleUploadFiles(event.dataTransfer.files);
    }
  };

  const rootLabel = tree?.workspace ? baseNameOf(tree.workspace) : '工作区';
  const crumbs = currentDir ? currentDir.split('/').filter(Boolean) : [];
  const entries = tree?.entries || [];

  // Preview mode for a selected file
  if (selectedPath) {
    const canToggleView = fileData && (fileData.kind === 'html' || fileData.kind === 'svg' || fileData.kind === 'markdown');
    const effectiveView = canToggleView ? previewMode : 'source';
    const svg = fileData?.kind === 'svg' && effectiveView === 'preview';
    const fitted = svg && fitSVG && previewZoom === 1;
    const zoomBy = (direction: 1 | -1) => {
      // Fit can be above or below 100%. Start the first step at the visible size.
      const image = svgImage.current;
      if (fitted && image) {
        const scale = image.getBoundingClientRect().width / (image.naturalWidth || 300);
        setFitSVG(false);
        setPreviewZoom(scale * (1 + direction * 0.25));
        return;
      }
      const step = svg ? Math.min(previewZoom, 1) * 0.25 : 0.25;
      setPreviewZoom(previewZoom + direction * step);
    };
    const currentMedia = media?.file === fileData ? media : undefined;
    const mediaSrc = fileData?.preview_url || currentMedia?.url;
    const fileError = readError || currentMedia?.error;
    const directory = parentDirOf(selectedPath);
    const previewRatio = fileData ? previewAspectRatio(fileData.content || '') : 16 / 9;

    return <div className="ws-files-shell">
      <div className="ws-preview-bar">
        <button
          type="button"
          className="icon-button"
          aria-label="返回文件列表"
          title="返回文件列表"
          onClick={() => setSelectedPath('')}
        >
          <ArrowLeft size={14} strokeWidth={1.75} aria-hidden="true" />
        </button>
        <div className="ws-preview-title" title={selectedPath}>
          <span className="ws-preview-name"><FileName name={fileData?.name || baseNameOf(selectedPath)} /></span>
          <span className="ws-preview-meta">
            {directory && <span>{directory}</span>}
            {fileData && formatFileSize(fileData.size)}
          </span>
        </div>
        <div className="ws-preview-actions">
          {canToggleView && <SegmentedControl
            label="文件视图"
            value={previewMode}
            options={PREVIEW_VIEW_OPTIONS}
            onChange={mode => {
              if (fileData.kind === 'svg') {
                setFitSVG(true);
                setPreviewZoom(1);
              }
              setPreviewMode(mode);
            }}
          />}
          {fileData && (fileData.kind === 'image' || (!fileData.binary && fileData.kind !== 'pdf')) && <>
            <button type="button" className="icon-button" aria-label="缩小文件预览" title="缩小文件预览" disabled={previewZoom <= (svg ? 0.05 : 0.5)}
              onClick={() => zoomBy(-1)}>−</button>
            <button type="button" className="button small" aria-label="重置文件缩放" title={svg && !fitted ? '适应窗口' : '重置为 100%'}
              onClick={() => {
                if (svg) setFitSVG(!fitted);
                setPreviewZoom(1);
              }}>{fitted ? '适应' : Math.round(previewZoom * 100) + '%'}</button>
            <button type="button" className="icon-button" aria-label="放大文件预览" title="放大文件预览" disabled={previewZoom >= (svg ? 10 : 3)}
              onClick={() => zoomBy(1)}>+</button>
          </>}
          <button
            type="button"
            className="icon-button"
            aria-label="重新加载文件"
            title="刷新文件内容"
            onClick={() => setFileNonce(n => n + 1)}
          >
            <RefreshCw size={13} strokeWidth={1.75} aria-hidden="true" />
          </button>
          {fileData?.preview_url && <a
            href={fileData.preview_url}
            target="_blank"
            rel="noopener noreferrer"
            className="icon-button"
            aria-label="新标签页打开文件"
            title="在新标签页中打开预览"
          >
            <ExternalLink size={13} strokeWidth={1.75} aria-hidden="true" />
          </a>}
          <button
            type="button"
            className="button small ws-download"
            aria-label="下载当前文件"
            onClick={() => void handleDownload(selectedPath)}
            title="下载当前文件"
          >
            <Download size={13} strokeWidth={1.75} aria-hidden="true" /><span>下载</span>
          </button>
        </div>
      </div>

      <div className="ws-preview-stage" data-resizing={resizing || undefined}>
        {fileLoading ? <div className="ws-preview-loading" role="status">
          <Skeleton className="h-5 w-48" />
          <Skeleton className="h-52 w-full rounded-lg" />
        </div> : fileError ? <div className="ws-empty-state" role="alert">
          <File size={22} strokeWidth={1.5} aria-hidden="true" />
          <p>{fileError}</p>
          <div className="ws-empty-actions">
            <button type="button" className="button small" onClick={() => setFileNonce(n => n + 1)}>重试</button>
            <button type="button" className="ghost-button" onClick={() => setSelectedPath('')}>返回目录</button>
          </div>
        </div> : fileData ? <>
          {(fileData.kind === 'html' || fileData.kind === 'svg') && effectiveView === 'preview' ? (
            <div className="ws-html-preview-stage">
              <div className="ws-html-preview-frame" data-actual-size={svg && !fitted || undefined} style={{ '--preview-ratio': previewRatio, '--preview-zoom': previewZoom } as CSSProperties}>
                {fileData.kind === 'svg' ? (
                  <img ref={svgImage} className="ws-svg-preview" alt={fileData.name}
                    onLoad={({ currentTarget }) => {
                      // A viewBox alone has no intrinsic CSS width. Avoid cyclic max-content sizing.
                      const width = currentTarget.naturalWidth || 300;
                      currentTarget.parentElement?.style.setProperty('--svg-width', width + 'px');
                    }}
                    src={fileData.preview_url || `data:image/svg+xml;charset=utf-8,${encodeURIComponent(fileData.content || '')}`} />
                ) : fileData.preview_url ? (
                  <iframe
                    key={`${fileData.preview_url}#${fileNonce}`}
                    src={fileData.preview_url}
                    title={`预览 ${fileData.name}`}
                    className="browser-native-iframe"
                  />
                ) : (
                  <iframe
                    key={`${fileData.path}#${fileNonce}`}
                    sandbox="allow-scripts allow-forms allow-popups"
                    srcDoc={fileData.content || ''}
                    title={`预览 ${fileData.name}`}
                    className="browser-native-iframe"
                  />
                )}
              </div>
            </div>
          ) : fileData.kind === 'image' ? (
            <div className="ws-image-stage">
              {mediaSrc ? <img src={mediaSrc} alt={fileData.name} style={{ transform: 'scale(' + previewZoom + ')', transformOrigin: 'center center' }} /> : <Skeleton className="h-48 w-64 rounded-lg" />}
            </div>
          ) : fileData.kind === 'pdf' ? (
            mediaSrc ? <iframe src={mediaSrc} title={fileData.name} className="browser-native-iframe" />
              : <div className="ws-empty-state">
                <FileText size={24} strokeWidth={1.5} aria-hidden="true" />
                <p>正在加载 PDF 预览…</p>
              </div>
          ) : fileData.kind === 'markdown' && effectiveView === 'preview' ? (
            <div className="ws-markdown-stage" style={{ zoom: previewZoom }}>
              <Markdown text={fileData.content || ''} />
            </div>
          ) : fileData.binary || fileData.kind === 'binary' ? (
            <div className="ws-empty-state">
              <File size={26} strokeWidth={1.5} aria-hidden="true" />
              <h3>{fileData.name}</h3>
              <p>二进制文件（{formatFileSize(fileData.size)} · {fileData.mime_type}），暂不支持直接文本预览。</p>
              <button type="button" className="button primary small" onClick={() => void handleDownload(fileData.path)}>
                <Download size={13} strokeWidth={1.75} aria-hidden="true" /> 下载文件
              </button>
            </div>
          ) : (
            <div className="ws-code-stage">
              <div className="ws-code-toolbar">
                <span>{fileData.truncated ? '文件较大，仅展示前 2 MB 内容' : `${(fileData.content || '').split('\n').length} 行`}</span>
                <button type="button" className="browser-source-btn" onClick={() => void handleCopyContent()}>
                  <Copy size={12} strokeWidth={1.75} aria-hidden="true" /> 复制源码
                </button>
              </div>
              <pre className="ws-code-pre" style={{ zoom: previewZoom }}><code>{(fileData.content || '').split(String.fromCharCode(10)).map((line, index) => <span className="ws-code-line" key={index}><span className="ws-code-line-number" aria-hidden="true">{index + 1}</span><span>{line || ' '}</span></span>)}</code></pre>
            </div>
          )}
        </> : null}
      </div>
    </div>;
  }

  // Directory browser mode
  return <div
    className="ws-files-shell"
    data-drag-over={dragOver || undefined}
    onDragOver={event => { event.preventDefault(); setDragOver(true); }}
    onDragLeave={event => {
      if (!event.currentTarget.contains(event.relatedTarget as Node)) setDragOver(false);
    }}
    onDrop={onDrop}
  >
    <input
      ref={uploadInputRef}
      type="file"
      multiple
      hidden
      onChange={event => {
        if (event.target.files?.length) void handleUploadFiles(event.target.files);
      }}
    />

    <div className="ws-files-toolbar">
      <label className="ws-search-box">
        <Search size={13} strokeWidth={1.75} aria-hidden="true" />
        <input
          type="search"
          aria-label="搜索工作区文件"
          placeholder="搜索工作区文件…"
          value={searchText}
          onChange={event => setSearchText(event.target.value)}
        />
        {searchText && <button type="button" className="ws-search-clear" aria-label="清除搜索" onClick={() => setSearchText('')}>
          <X size={12} strokeWidth={1.75} aria-hidden="true" />
        </button>}
      </label>
      <button
        type="button"
        className="icon-button"
        aria-label="上传文件"
        title="上传文件到当前目录（也支持拖拽文件到此）"
        disabled={actionBusy}
        onClick={() => uploadInputRef.current?.click()}
      >
        <Upload size={14} strokeWidth={1.75} aria-hidden="true" />
      </button>
      <button
        type="button"
        className="icon-button"
        aria-label="新建文件夹"
        title="在当前目录新建文件夹"
        disabled={actionBusy}
        onClick={() => { setCreatingDir(v => !v); setNewDirName(''); }}
      >
        <FolderPlus size={14} strokeWidth={1.75} aria-hidden="true" />
      </button>
      <button
        type="button"
        className="icon-button"
        aria-label={showHidden ? '隐藏点文件' : '显示隐藏文件'}
        title={showHidden ? '隐藏以 . 开头的文件' : '显示以 . 开头的文件'}
        onClick={() => setShowHidden(v => !v)}
      >
        {showHidden ? <Eye size={14} strokeWidth={1.75} aria-hidden="true" /> : <EyeOff size={14} strokeWidth={1.75} aria-hidden="true" />}
      </button>
      <button
        type="button"
        className="icon-button"
        aria-label="刷新文件列表"
        title="刷新工作区文件"
        disabled={treeLoading}
        onClick={refreshTree}
      >
        <RefreshCw size={13} strokeWidth={1.75} className={treeLoading ? 'animate-spin' : undefined} aria-hidden="true" />
      </button>
    </div>

    <div className="ws-breadcrumbs" aria-label="当前路径">
      <button
        type="button"
        className="ws-crumb"
        data-current={!currentDir || undefined}
        title={tree?.workspace || rootLabel}
        onClick={() => { setCurrentDir(''); setSearchText(''); }}
      >
        {rootLabel}
      </button>
      {crumbs.map((seg, i) => {
        const target = crumbs.slice(0, i + 1).join('/');
        const isLast = i === crumbs.length - 1;
        return <span key={target} className="ws-crumb-part">
          <ChevronRight size={12} strokeWidth={1.75} aria-hidden="true" />
          <button
            type="button"
            className="ws-crumb"
            data-current={isLast || undefined}
            onClick={() => { setCurrentDir(target); setSearchText(''); }}
          >
            {seg}
          </button>
        </span>;
      })}
      {debouncedQuery && <span className="ws-search-badge">搜索 “{debouncedQuery}” · {entries.length} 项</span>}
    </div>

    {uploadingLabel && <div className="ws-status-banner" role="status">{uploadingLabel}</div>}

    {creatingDir && <form className="ws-inline-form" onSubmit={submitNewDir}>
      <FolderPlus size={14} strokeWidth={1.75} aria-hidden="true" />
      <input
        autoFocus
        aria-label="新文件夹名称"
        placeholder="输入新文件夹名称…"
        value={newDirName}
        onChange={event => setNewDirName(event.target.value)}
        onKeyDown={event => { if (event.key === 'Escape') setCreatingDir(false); }}
      />
      <button type="submit" className="button primary small" disabled={actionBusy || !newDirName.trim()}>创建</button>
      <button type="button" className="ghost-button" onClick={() => setCreatingDir(false)}>取消</button>
    </form>}

    <div className="ws-file-list">
      {treeLoading && !tree ? <div className="ws-list-skeleton" role="status">
        <Skeleton className="h-8 w-full rounded-md" />
        <Skeleton className="h-8 w-5/6 rounded-md" />
        <Skeleton className="h-8 w-4/5 rounded-md" />
        <Skeleton className="h-8 w-11/12 rounded-md" />
      </div> : treeError ? <div className="ws-empty-state" role="alert">
        <Folder size={22} strokeWidth={1.5} aria-hidden="true" />
        <p>{treeError}</p>
        <button type="button" className="button small" onClick={refreshTree}>重试</button>
      </div> : entries.length === 0 ? <div className="ws-empty-state">
        <Folder size={24} strokeWidth={1.5} aria-hidden="true" />
        <p>{debouncedQuery ? '没有找到匹配的文件' : '当前目录为空，可点击上方上传或将文件拖拽到此'}</p>
        {!debouncedQuery && <button type="button" className="button small" onClick={() => uploadInputRef.current?.click()}>
          <Upload size={13} strokeWidth={1.75} aria-hidden="true" /> 上传文件
        </button>}
      </div> : <>
        {entries.map(entry => {
          const isRenaming = renamingEntry?.path === entry.path;
          if (isRenaming) {
            return <form key={entry.path} className="ws-inline-form ws-rename-row" onSubmit={submitRename}>
              <FileKindIcon kind={entry.kind} />
              <input
                autoFocus
                aria-label="新名称"
                value={renameValue}
                onChange={event => setRenameValue(event.target.value)}
                onKeyDown={event => { if (event.key === 'Escape') setRenamingEntry(null); }}
              />
              <button type="submit" className="button primary small" disabled={actionBusy || !renameValue.trim()}>保存</button>
              <button type="button" className="ghost-button" onClick={() => setRenamingEntry(null)}>取消</button>
            </form>;
          }
          const entryParent = debouncedQuery ? parentDirOf(entry.path) : '';
          return <div key={entry.path} className="ws-file-row">
            <button
              type="button"
              className="ws-file-main"
              onClick={() => {
                if (entry.is_dir) {
                  setCurrentDir(entry.path);
                  setSearchText('');
                } else {
                  setPreviewMode('preview');
                  setFitSVG(true);
                  setPreviewZoom(1);
                  setSelectedPath(entry.path);
                }
              }}
            >
              <FileKindIcon kind={entry.kind} />
              <span className="ws-file-name-wrap">
                <span className="ws-file-name"><FileName name={entry.name} /></span>
                {entryParent && <span className="ws-file-subpath">{entryParent}</span>}
              </span>
              {!entry.is_dir && <span className="ws-file-size">{formatFileSize(entry.size)}</span>}
            </button>
            <Popover>
              <PopoverTrigger asChild>
                <button type="button" className="icon-button ws-row-act" aria-label={`更多操作 ${entry.name}`}>
                  <MoreHorizontal size={16} aria-hidden="true" />
                </button>
              </PopoverTrigger>
              <PopoverContent align="end" className="session-menu">
                {!entry.is_dir && <PopoverClose onClick={() => void handleDownload(entry.path)}>
                  <Download size={15} />下载
                </PopoverClose>}
                <PopoverClose onClick={() => { setRenamingEntry(entry); setRenameValue(entry.name); }}>
                  <Pencil size={15} />重命名
                </PopoverClose>
                <PopoverClose className="danger" onClick={() => setPendingDelete(entry)}>
                  <Trash2 size={15} />删除
                </PopoverClose>
              </PopoverContent>
            </Popover>
          </div>;
        })}
        {tree?.truncated && <p className="ws-truncated-note">结果过多，仅展示部分条目，可使用上方搜索缩小范围。</p>}
      </>}
    </div>

    {dragOver && <div className="ws-drop-overlay" aria-hidden="true">
      <Upload size={22} strokeWidth={1.75} />
      <span>松开鼠标上传文件到 {currentDir || rootLabel}</span>
    </div>}

    <AlertDialog open={Boolean(pendingDelete)} onOpenChange={open => { if (!open && !actionBusy) setPendingDelete(null); }}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>删除{pendingDelete?.is_dir ? '文件夹' : '文件'}？</AlertDialogTitle>
          <AlertDialogDescription>
            将从工作区永久删除「{pendingDelete?.path}」{pendingDelete?.is_dir ? '及其所有子内容' : ''}，此操作无法撤销。
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel asChild>
            <button type="button" className="ghost-button" disabled={actionBusy}>取消</button>
          </AlertDialogCancel>
          <AlertDialogAction asChild>
            <button
              type="button"
              className="alert-danger-btn"
              disabled={actionBusy}
              onClick={event => {
                event.preventDefault();
                void confirmDelete();
              }}
            >
              {actionBusy ? '删除中…' : '确认删除'}
            </button>
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  </div>;
}
