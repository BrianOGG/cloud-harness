import { Fragment, useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import type { CSSProperties, KeyboardEvent as ReactKeyboardEvent } from 'react';
import { createPortal } from 'react-dom';
import { ApiError, api } from './api';
import type { WorkspaceDirEntry, WorkspaceDirsResponse, WorkspaceRoot, WorkspaceRootsResponse } from './api';
import { errorText } from './format';
import { Icon } from './Icon';
import { Button } from './components/ui/button';
import { ActionHint } from './components/ui/tooltip';
import { containingRoot, pathBaseName, preferredWorkspace, workspaceDisplay } from './workspacePaths';

type MenuDirectory = { path: string; exists: boolean; kind: 'recent' | 'default' };

function browseFailure(reason: unknown) {
  const message = errorText(reason);
  if (reason instanceof ApiError) {
    if (reason.status === 400) return message.includes('路径') ? message : `路径无效：${message}`;
    if (reason.status === 403) {
      const hint = window.__cloudHarnessDesktopToken
        ? '如需切换项目，请从 Mac 菜单「文件 → 打开工作区…」选择文件夹。'
        : '请选择允许的根目录下的项目，或联系管理员检查 --workspace-root 配置。';
      return `目录不在允许范围内。${hint}`;
    }
    if (reason.status === 404) return message.includes('不存在') ? message : `目录不存在或不是目录：${message}`;
  }
  return `目录加载失败：${message}`;
}

function editableTarget(target: EventTarget | null) {
  return target instanceof window.HTMLElement && (target instanceof window.HTMLInputElement || target instanceof window.HTMLTextAreaElement || target.isContentEditable);
}

export function WorkspaceBrowseDialog({ initialPath = '', roots, onSelect, onClose }: {
  initialPath?: string;
  roots: WorkspaceRoot[];
  onSelect: (path: string) => void;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const pathField = useRef<HTMLInputElement>(null);
  const initial = useRef(initialPath);
  const request = useRef(0);
  const finished = useRef(false);
  const titleId = useId();
  const [listing, setListing] = useState<WorkspaceDirsResponse>();
  const [pathInput, setPathInput] = useState(initialPath);
  const [editingPath, setEditingPath] = useState(false);
  const [selected, setSelected] = useState('');
  const [filter, setFilter] = useState('');
  const [showHidden, setShowHidden] = useState(false);
  const [loading, setLoading] = useState(true);
  const [creating, setCreating] = useState(false);
  const [newName, setNewName] = useState('');
  const [error, setError] = useState('');

  const close = useCallback((path?: string) => {
    if (finished.current) return;
    finished.current = true;
    if (path) onSelect(path);
    else onClose();
  }, [onClose, onSelect]);

  const navigate = useCallback(async (path?: string) => {
    const identity = ++request.current;
    setCreating(false);
    setNewName('');
    if (path) setPathInput(path);
    setLoading(true);
    setError('');
    setSelected('');
    setFilter('');
    try {
      const next = await api.workspaceDirs(path);
      if (request.current !== identity) return;
      setListing(next);
      setPathInput(next.path);
      setEditingPath(false);
      return next;
    } catch (reason) {
      if (request.current === identity) {
        setEditingPath(true);
        setError(browseFailure(reason));
      }
    } finally {
      if (request.current === identity) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const modal = dialog.current;
    if (!modal) return;
    modal.showModal();
    void navigate(initial.current || undefined);
    return () => {
      request.current += 1;
      if (modal.open) modal.close();
    };
  }, [navigate]);

  const entries = useMemo(() => {
    const prefix = filter.trim().toLowerCase();
    return (listing?.entries ?? []).filter((entry) => (showHidden || !entry.hidden) && (!prefix || entry.name.toLowerCase().startsWith(prefix)));
  }, [listing, filter, showHidden]);
  const currentRoot = listing ? containingRoot(listing.path, roots) : undefined;
  const selectedEntry = entries.find((entry) => entry.path === selected);
  const typedPath = pathInput.trim();
  const target = selectedEntry ?? (pathInput === listing?.path ? listing : undefined);
  const canCreate = !!listing && pathInput === listing.path && !loading && (!error || creating);
  const hiddenCount = (listing?.entries ?? []).filter((entry) => entry.hidden).length;

  const editPath = (value: string) => {
    // A late directory response must not replace or confirm a newer edit.
    request.current += 1;
    setLoading(false);
    setError('');
    setSelected('');
    setCreating(false);
    setPathInput(value);
  };

  const selectRow = (path: string) => {
    if (!listing) return;
    editPath(listing.path);
    setSelected(path);
  };

  const confirm = async () => {
    const directory = target ?? await navigate(typedPath);
    if (directory?.selectable) close(directory.path);
  };

  const createFolder = async () => {
    const parent = listing?.path;
    const trimmed = newName.trim();
    if (!canCreate || !parent || !trimmed) return;
    const identity = ++request.current;
    setLoading(true);
    setError('');
    try {
      const created = await api.createWorkspaceDir(parent, trimmed);
      if (identity !== request.current) return;
      setCreating(false);
      setNewName('');
      await navigate(created.path);
    } catch (reason) {
      if (identity !== request.current) return;
      setError(browseFailure(reason));
      setLoading(false);
    }
  };

  const moveFocus = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const items = [...event.currentTarget.querySelectorAll<HTMLElement>('[role="option"]')];
    if (!items.length) return;
    event.preventDefault();
    const at = items.indexOf(document.activeElement as HTMLElement);
    const next = event.key === 'Home' ? 0
      : event.key === 'End' ? items.length - 1
      : event.key === 'ArrowDown' ? Math.min(items.length - 1, at + 1)
      : at <= 0 ? items.length - 1 : at - 1;
    items[next].focus();
  };

  const rowKeyDown = (entry: WorkspaceDirEntry) => (event: ReactKeyboardEvent<HTMLButtonElement>) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      void navigate(entry.path);
    } else if (event.key === ' ') {
      event.preventDefault();
      selectRow(entry.path);
    }
  };

  return <dialog ref={dialog} className="workspace-browser" aria-modal="true" aria-labelledby={titleId}
    onCancel={(event) => { event.preventDefault(); close(); }}
    onClick={(event) => { if (event.target === event.currentTarget) close(); }}
    onKeyDown={(event) => {
      if (event.key === 'Backspace' && listing?.parent && !editableTarget(event.target)) {
        event.preventDefault();
        void navigate(listing.parent);
      }
    }}>
    <div className="workspace-browser-head">
      <div className="workspace-browser-title-row">
        <h2 id={titleId}>选择工作区目录</h2>
        <button type="button" className="icon-button" aria-label="关闭目录选择" title="关闭" onClick={() => close()}><Icon name="close" /></button>
      </div>
      {roots.length > 1 && <div className="workspace-roots" role="group" aria-label="允许的根目录">
        {roots.map((root) => <button type="button" key={root.path} aria-pressed={currentRoot?.path === root.path} title={root.path} disabled={loading && currentRoot?.path === root.path} onClick={() => void navigate(root.path)}>{root.label || pathBaseName(root.path)}</button>)}
      </div>}
      <div className="workspace-location-row">
        <button type="button" className="button small" disabled={!listing?.parent || loading} onClick={() => listing?.parent && void navigate(listing.parent)}>
          <Icon name="left" />上一级
        </button>
        <nav className="workspace-crumbs" aria-label="当前路径">
          {listing?.crumbs.map((crumb, index) => <Fragment key={crumb.path}>
            {index > 0 && <Icon name="right" size={12} />}
            <button type="button" aria-current={index === (listing.crumbs.length - 1) ? 'location' : undefined} title={crumb.path} onClick={() => void navigate(crumb.path)}>{crumb.name}</button>
          </Fragment>)}
        </nav>
        <button type="button" className="icon-button workspace-edit-path" aria-label="编辑路径" onClick={() => {
          setEditingPath(true);
          window.requestAnimationFrame(() => { pathField.current?.focus(); pathField.current?.select(); });
        }}><Icon name="folder-edit" size={16} /></button>
      </div>
      <form className="workspace-path-form" data-editing={editingPath} onSubmit={(event) => { event.preventDefault(); if (typedPath) void navigate(typedPath); }}>
        <input ref={pathField} value={pathInput} placeholder="输入工作区绝对路径" aria-label="工作区路径" aria-invalid={Boolean(error) || undefined} spellCheck={false} onChange={(event) => editPath(event.target.value)} />
        <button type="submit" className="icon-button" aria-label="转到路径" title="转到路径" disabled={loading || !typedPath}><Icon name="arrow-right" /></button>
      </form>
      {error && <div className="workspace-inline-error" role="alert">{error}</div>}
    </div>

    <div className="workspace-browser-tools">
      <label className="workspace-filter"><Icon name="search" size={14} /><input value={filter} aria-label="按名称前缀筛选" placeholder="筛选文件夹" onChange={(event) => {
        const next = event.target.value;
        if (!selectedEntry?.name.toLowerCase().startsWith(next.trim().toLowerCase())) setSelected('');
        setFilter(next);
      }} /></label>
      <button type="button" className="icon-button" aria-label="新建文件夹" title="新建文件夹" disabled={!canCreate} onClick={() => { setSelected(''); setCreating((value) => !value); setNewName(''); setError(''); }}>
        <Icon name="folder-plus" size={17} />
      </button>
      <button type="button" className="workspace-switch" role="switch" aria-label="显示隐藏文件夹" title="显示隐藏文件夹" aria-checked={showHidden} onClick={() => {
        if (showHidden && selectedEntry?.hidden) setSelected('');
        setShowHidden(!showHidden);
      }}>
        <span className="workspace-switch-track" aria-hidden="true"><span /></span><span>显示隐藏文件夹</span>
      </button>
    </div>
    {creating && listing && <form className="workspace-path-form workspace-create" onSubmit={(event) => { event.preventDefault(); void createFolder(); }}>
      <span title={listing.path}>{pathBaseName(listing.path)} /</span>
      <input value={newName} placeholder="输入新工作区文件夹名称" aria-label="新工作区名称" autoFocus onChange={(event) => setNewName(event.target.value)} />
      <Button type="submit" variant="primary" disabled={!canCreate || !newName.trim()}>创建</Button>
      <Button type="button" disabled={loading} onClick={() => { setCreating(false); setNewName(''); setError(''); }}>取消</Button>
    </form>}

    <div className="workspace-list-wrap">
      {loading && <div className="workspace-list-status" role="status"><Icon name="loading" />正在加载文件夹…</div>}
      {!loading && error && !listing && <div className="workspace-list-status" role="alert">{error}</div>}
      {listing && <div className="workspace-list" role="listbox" aria-label="子文件夹" onKeyDown={moveFocus}>
        {entries.map((entry) => <div className="workspace-entry" key={`${entry.name}\0${entry.path}`}>
          <button type="button" role="option" aria-selected={selected === entry.path} data-selectable={entry.selectable || undefined} title={entry.path}
          className={`workspace-row${entry.hidden ? ' hidden-entry' : ''}`} onClick={() => selectRow(entry.path)} onDoubleClick={() => void navigate(entry.path)} onKeyDown={rowKeyDown(entry)}>
          <Icon name="folder" size={16} />
          <span className="workspace-row-name">{entry.name}</span>
          {entry.git && <span className="workspace-badge">Git</span>}
          {entry.symlink && <span className="workspace-badge" title="符号链接">链接</span>}
          </button>
          <button type="button" className="icon-button" aria-label={`进入 ${entry.name}`} onClick={() => void navigate(entry.path)}><Icon name="right" /></button>
        </div>)}
        {!entries.length && <div className="workspace-empty" role="status">{filter ? '没有匹配前缀的文件夹。' : hiddenCount && !showHidden ? '没有可见文件夹；可开启显示隐藏文件夹。' : '此目录没有子文件夹。'}</div>}
      </div>}
      {listing?.truncated && <p className="workspace-truncated">仅显示前 1000 项，请输入路径缩小范围</p>}
    </div>

    <div className="workspace-browser-foot">
      <span className="workspace-select-reason" role={target && !target.selectable ? 'status' : undefined}>{target && !target.selectable ? '此目录不能作为工作区' : ''}</span>
      <div className="workspace-browser-actions">
        <Button type="button" onClick={() => close()}>取消</Button>
        <Button type="button" variant="primary" title={target?.path || typedPath} disabled={loading || creating || !typedPath || target?.selectable === false || Boolean(error)} onClick={() => void confirm()}>
          <span className="truncate">{target ? `选择「${pathBaseName(target.path)}」` : '选择此文件夹'}</span>
        </Button>
      </div>
    </div>
  </dialog>;
}

export function WorkspacePicker({ value, onChange, disabled, perRun, isolated = false }: {
  value: string;
  onChange: (path: string, isolated?: boolean) => void;
  isolated?: boolean;
  disabled?: boolean;
  perRun?: boolean;
}) {
  const chip = useRef<HTMLButtonElement>(null);
  const popover = useRef<HTMLDivElement>(null);
  const valueRef = useRef(value);
  const onChangeRef = useRef(onChange);
  const [state, setState] = useState<{ data?: WorkspaceRootsResponse; loading: boolean; error: string }>({ loading: true, error: '' });
  const [reload, setReload] = useState(0);
  const [open, setOpen] = useState(false);
  const [browseOpen, setBrowseOpen] = useState(false);
  const [position, setPosition] = useState<CSSProperties>({});

  useEffect(() => {
    valueRef.current = value;
    onChangeRef.current = onChange;
  }, [value, onChange]);

  useEffect(() => {
    const controller = new AbortController();
    api.workspaceRoots(controller.signal).then((data) => {
      if (controller.signal.aborted) return;
      setState({ data, loading: false, error: '' });
      if (perRun) {
        if (data.default && valueRef.current !== data.default) onChangeRef.current(data.default);
      } else if (!valueRef.current) {
        const preferred = preferredWorkspace(data);
        if (preferred) onChangeRef.current(preferred);
      }
    }).catch((reason: unknown) => {
      if (!controller.signal.aborted) setState((previous) => ({ ...previous, loading: false, error: errorText(reason) }));
    });
    return () => controller.abort();
  }, [reload, perRun]);

  const effective = perRun ? state.data?.default || '' : value || (state.data ? preferredWorkspace(state.data) : '');
  const label = effective ? pathBaseName(effective) : state.loading ? '加载中…' : '选择文件夹';

  const place = useCallback(() => {
    const rect = chip.current?.getBoundingClientRect();
    if (!rect) return;
    const width = Math.min(380, Math.max(240, window.innerWidth - 16));
    const left = Math.max(8, Math.min(rect.left, window.innerWidth - width - 8));
    const belowSpace = window.innerHeight - rect.bottom - 8;
    const aboveSpace = rect.top - 8;
    const above = belowSpace < 240 && aboveSpace > belowSpace;
    const maxHeight = Math.max(170, Math.min(430, (above ? aboveSpace : belowSpace) - 6));
    setPosition(above
      ? { left, bottom: window.innerHeight - rect.top + 6, width, maxHeight }
      : { left, top: rect.bottom + 6, width, maxHeight });
  }, []);

  const closeMenu = useCallback((restoreFocus = true) => {
    setOpen(false);
    if (restoreFocus) window.setTimeout(() => chip.current?.focus(), 0);
  }, []);

  useLayoutEffect(() => {
    if (open) place();
  }, [open, place]);

  useEffect(() => {
    if (!open) return;
    const update = () => place();
    window.addEventListener('resize', update);
    window.addEventListener('scroll', update, true);
    return () => {
      window.removeEventListener('resize', update);
      window.removeEventListener('scroll', update, true);
    };
  }, [open, place]);

  useEffect(() => {
    if (!open) return;
    const outside = (event: Event) => {
      const target = event.target as Node | null;
      if (target && (popover.current?.contains(target) || chip.current?.contains(target))) return;
      closeMenu(false);
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault();
      closeMenu(true);
    };
    document.addEventListener('pointerdown', outside);
    document.addEventListener('keydown', escape);
    return () => {
      document.removeEventListener('pointerdown', outside);
      document.removeEventListener('keydown', escape);
    };
  }, [open, closeMenu]);

  const menuDirectories = useMemo<MenuDirectory[]>(() => {
    const data = state.data;
    if (!data) return [];
    const recent: MenuDirectory[] = data.recent.slice(0, 8).map((item) => ({ path: item.path, exists: item.exists, kind: 'recent' }));
    if (!recent.some((item) => item.path === data.default)) recent.push({ path: data.default, exists: true, kind: 'default' });
    return recent;
  }, [state.data]);
  const recentRows = menuDirectories.filter((item) => item.kind === 'recent');
  const defaultRows = menuDirectories.filter((item) => item.kind === 'default');
  const menuPaths = menuDirectories.map((item) => item.path);

  useEffect(() => {
    if (!open) return;
    const timer = window.setTimeout(() => {
      const items = [...(popover.current?.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]:not(:disabled), [role="menuitem"]:not(:disabled)') ?? [])];
      (items.find((item) => item.getAttribute('aria-checked') === 'true') ?? items[0])?.focus();
    }, 0);
    return () => window.clearTimeout(timer);
  }, [open, state.loading, state.data]);

  const choose = (path: string) => {
    onChange(path);
    closeMenu(true);
  };

  const closeDialog = (path?: string) => {
    setBrowseOpen(false);
    if (path) onChange(path);
    window.setTimeout(() => chip.current?.focus(), 0);
  };

  const menuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if ((event.key === 'Enter' || event.key === ' ') && event.target instanceof window.HTMLButtonElement && event.target.getAttribute('role')?.startsWith('menuitem')) {
      event.preventDefault();
      event.target.click();
      return;
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return;
    const items = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="menuitemradio"]:not(:disabled), [role="menuitem"]:not(:disabled)')];
    if (!items.length) return;
    event.preventDefault();
    const at = items.indexOf(document.activeElement as HTMLButtonElement);
    const next = event.key === 'Home' ? 0
      : event.key === 'End' ? items.length - 1
      : event.key === 'ArrowDown' ? (at + 1) % items.length
      : at < 0 ? items.length - 1 : (at - 1 + items.length) % items.length;
    items[next].focus();
  };

  const renderDirectory = (item: MenuDirectory) => {
    const display = workspaceDisplay(item.path, menuPaths);
    const selected = !isolated && effective === item.path;
    return <button type="button" key={`${item.kind}:${item.path}`} role="menuitemradio" aria-checked={selected} disabled={!item.exists} title={item.path} className="workspace-menu-item" onClick={() => choose(item.path)}>
      <Icon name="folder" size={16} />
      <span className="workspace-menu-text">
        <span className="workspace-menu-name">{display.name}</span>
      </span>
      {!item.exists && <span className="workspace-missing-hint">已不存在</span>}
      <span className="workspace-menu-check">{selected && <Icon name="check" size={17} />}</span>
    </button>;
  };

  const menu = open && createPortal(<div ref={popover} className="workspace-popover" role="menu" aria-label="选择工作区目录" style={position} onKeyDown={menuKeyDown}>
    {state.loading && <div className="workspace-menu-status" role="status"><Icon name="loading" />正在加载工作区…</div>}
    {state.error && <div className="workspace-menu-error" role="alert">
      <span>工作区列表加载失败：{state.error}</span>
      <button type="button" role="menuitem" onClick={() => { setState((previous) => ({ ...previous, loading: true, error: '' })); setReload((value) => value + 1); }}>重试</button>
    </div>}
    {!state.loading && !state.error && <>
      {[...recentRows, ...defaultRows].map(renderDirectory)}
    </>}
    <div className="workspace-menu-separator" />
    <button type="button" role="menuitem" className="workspace-menu-item workspace-browse-item" onClick={() => { setOpen(false); setBrowseOpen(true); }}>
      <Icon name="folder-open" size={16} /><span>选择文件夹…</span><span className="workspace-menu-check" />
    </button>
  </div>, document.body);

  return <>
    <button ref={chip} type="button" className="workspace-chip" disabled={disabled || perRun} aria-haspopup="menu" aria-expanded={open} title={effective || '选择工作区目录'}
      aria-label={effective ? `${isolated ? '隔离工作树' : '工作区'}：${effective}` : '选择工作区目录'} onClick={() => open ? closeMenu(true) : setOpen(true)}>
      <Icon name="folder" size={16} />
      <span className="workspace-chip-name">{isolated && '隔离工作树 · '}{label}</span>
      <Icon name="down" size={14} />
    </button>
    {perRun && <span className="workspace-mode-note" title="此服务每次运行都会使用独立工作树，不能选择其他目录">每次运行独立工作树</span>}
    {!perRun && state.data?.default === effective && effective &&
      <ActionHint label={isolated ? '已开启隔离工作树，点击关闭' : '新建隔离工作树，在独立分支中修改'}>
        <button type="button" className="composer-icon-btn isolation-option" aria-label="新建隔离工作树"
          aria-pressed={isolated} disabled={disabled} onClick={() => onChange(effective, !isolated)}>
          <Icon name="branch" size={16} />
        </button>
      </ActionHint>}
    {menu}
    {browseOpen && <WorkspaceBrowseDialog initialPath={effective} roots={state.data?.roots ?? []} onSelect={(path) => closeDialog(path)} onClose={() => closeDialog()} />}
  </>;
}
