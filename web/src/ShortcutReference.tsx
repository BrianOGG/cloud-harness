import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogTitle } from './components/ui/dialog';
import { Icon } from './Icon';
import {
  SHORTCUT_COMMANDS,
  SHORTCUT_CONTEXT_LABELS,
  detectShortcutPlatform,
  formatShortcut,
  resolveEffectiveShortcuts,
  shortcutSearchText,
  type EffectiveShortcut,
  type EffectiveShortcutBinding,
  type ShortcutCommand,
  type ShortcutOverrides,
  type ShortcutPlatform,
} from './shortcuts';

export interface ShortcutReferenceProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** Defaults to the built-in app catalog. Additional app commands can be appended by the host. */
  commands?: readonly ShortcutCommand[];
  /** Per-command replacement bindings. An empty array disables that command's defaults. */
  overrides?: ShortcutOverrides;
  /** Defaults to the current browser platform. */
  platform?: ShortcutPlatform;
}

const PLATFORM_LABELS: Record<ShortcutPlatform, string> = {
  mac: 'macOS',
  windows: 'Windows',
  linux: 'Linux',
};

function shortcutLabel(binding: EffectiveShortcutBinding, platform: ShortcutPlatform): string {
  return formatShortcut(binding.key, platform).join(' + ');
}

function BindingKeys({ binding, platform }: { binding: EffectiveShortcutBinding; platform: ShortcutPlatform }) {
  const keys = formatShortcut(binding.key, platform);
  return (
    <span className="inline-flex flex-wrap items-center justify-end gap-1" title={binding.source === 'override' ? '自定义绑定' : '默认绑定'}>
      <span className="sr-only">{shortcutLabel(binding, platform)}</span>
      <span aria-hidden="true" className="inline-flex items-center gap-1">
        {keys.map((key, index) => (
          <kbd
            key={key + ':' + index}
            data-shortcut-key={key}
            className="inline-flex min-w-6 items-center justify-center rounded-md border border-border-strong bg-surface px-1.5 py-1 font-mono text-[11px] leading-none text-secondary-foreground shadow-[0_1px_0_var(--line-2)]"
          >
            {key}
          </kbd>
        ))}
      </span>
      {binding.source === 'override' && <span className="text-[10px] font-medium text-muted-foreground">自定义</span>}
    </span>
  );
}

function searchIndex(entry: EffectiveShortcut, platform: ShortcutPlatform): string {
  return [
    entry.command.id,
    entry.command.label,
    entry.command.description ?? '',
    entry.command.group,
    entry.command.keywords ?? '',
    entry.command.when ?? '',
    ...entry.bindings.map(binding => shortcutSearchText(binding.key, platform)),
    ...entry.defaultBindings.map(binding => shortcutSearchText(binding.key, platform)),
  ].join(' ').toLowerCase();
}

export function ShortcutReference(props: ShortcutReferenceProps) {
  return props.open ? <ShortcutReferenceDialog {...props} /> : null;
}

function ShortcutReferenceDialog({
  open,
  onOpenChange,
  commands = SHORTCUT_COMMANDS,
  overrides,
  platform = detectShortcutPlatform(),
}: ShortcutReferenceProps) {
  const [query, setQuery] = useState('');
  const inputRef = useRef<HTMLInputElement>(null);
  const headingId = useId();
  const entries = useMemo(() => resolveEffectiveShortcuts(commands, { platform, overrides }), [commands, overrides, platform]);
  const commandLabels = useMemo(() => new Map(entries.map(entry => [entry.command.id, entry.command.label])), [entries]);
  const bindingCount = useMemo(() => entries.reduce((total, entry) => total + entry.bindings.length, 0), [entries]);

  const filtered = useMemo(() => {
    const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
    if (!terms.length) return entries;
    return entries.filter(entry => {
      const index = searchIndex(entry, platform);
      return terms.every(term => index.includes(term));
    });
  }, [entries, platform, query]);

  const groups = useMemo(() => {
    const result: { name: string; entries: EffectiveShortcut[] }[] = [];
    for (const entry of filtered) {
      const existing = result.find(group => group.name === entry.command.group);
      if (existing) existing.entries.push(entry);
      else result.push({ name: entry.command.group, entries: [entry] });
    }
    return result;
  }, [filtered]);

  useEffect(() => {
    const timer = window.setTimeout(() => inputRef.current?.focus(), 0);
    return () => window.clearTimeout(timer);
  }, [open]);

  const conflictLabel = (entry: EffectiveShortcut) => {
    const names = entry.conflicts.flatMap(conflict =>
      conflict.commandIds
        .filter(id => id !== entry.command.id)
        .map(id => commandLabels.get(id) ?? id),
    );
    return [...new Set(names)].join('、');
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        aria-label="快捷键参考"
        className="flex max-h-[88dvh] w-[min(720px,calc(100vw-24px))] flex-col gap-0 overflow-hidden p-0 sm:w-[min(720px,calc(100vw-32px))]"
      >
        <div className="flex items-start gap-3 border-b border-border px-4 py-4 sm:px-5">
          <div className="grid h-9 w-9 flex-none place-items-center rounded-xl bg-surface text-secondary-foreground">
            <Icon name="command" size={18} />
          </div>
          <div className="min-w-0 flex-1">
            <DialogTitle>快捷键参考</DialogTitle>
            <DialogDescription className="mt-1 text-[12.5px]">
              显示当前平台实际生效的组合键；未绑定命令仍可从命令中心执行。
            </DialogDescription>
          </div>
          <DialogClose asChild>
            <button
              type="button"
              aria-label="关闭快捷键参考"
              className="grid h-11 w-11 flex-none place-items-center rounded-full text-muted-foreground hover:bg-surface hover:text-foreground sm:h-8 sm:w-8"
            >
              <Icon name="close" size={16} />
            </button>
          </DialogClose>
        </div>

        <div className="border-b border-border px-4 py-3 sm:px-5">
          <div className="flex h-10 items-center gap-2 rounded-xl bg-surface px-3 ring-1 ring-inset ring-border focus-within:ring-border-strong">
            <Icon name="search" size={16} />
            <input
              ref={inputRef}
              type="search"
              value={query}
              onChange={event => setQuery(event.target.value)}
              placeholder="搜索命令、分组或按键…"
              aria-label="搜索快捷键"
              className="min-w-0 flex-1 border-0 bg-transparent text-[13.5px] text-foreground outline-none placeholder:text-muted-foreground"
            />
            {query && (
              <button
                type="button"
                aria-label="清空搜索"
                onClick={() => { setQuery(''); inputRef.current?.focus(); }}
                className="grid h-8 w-8 flex-none place-items-center rounded-full text-muted-foreground hover:bg-surface-2 hover:text-foreground"
              >
                <Icon name="close" size={14} />
              </button>
            )}
          </div>
        </div>

        <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-5 sm:px-5">
          <p className="sr-only" role="status" aria-live="polite">
            {filtered.length} 个命令，{bindingCount} 个生效绑定
          </p>
          {filtered.length === 0 ? (
            <div className="grid min-h-56 place-items-center px-4 py-10 text-center">
              <div className="grid justify-items-center gap-2">
                <div className="grid h-10 w-10 place-items-center rounded-full bg-surface text-muted-foreground">
                  <Icon name="search" size={18} />
                </div>
                <p className="text-[13.5px] font-medium text-foreground">没有匹配的快捷键</p>
                <p className="max-w-72 text-[12.5px] leading-relaxed text-muted-foreground">
                  试试命令名称、功能关键词或组合键，例如“发送”“终端”或“Ctrl K”。
                </p>
                {query && (
                  <button
                    type="button"
                    onClick={() => { setQuery(''); inputRef.current?.focus(); }}
                    className="mt-1 rounded-lg px-3 py-1.5 text-[12.5px] font-medium text-secondary-foreground hover:bg-surface hover:text-foreground"
                  >
                    清空搜索
                  </button>
                )}
              </div>
            </div>
          ) : (
            <div className="pt-2">
              {groups.map((group, groupIndex) => (
                <section key={group.name} aria-labelledby={headingId + '-' + groupIndex} className="pb-3 last:pb-0">
                  <h3
                    id={headingId + '-' + groupIndex}
                    className="flex items-center gap-2 px-1 pb-1 pt-3 text-[11px] font-semibold tracking-wide text-muted-foreground"
                  >
                    <span>{group.name}</span>
                    <span className="font-normal tabular-nums text-subtle-foreground">{group.entries.length}</span>
                  </h3>
                  <ul className="divide-y divide-border">
                    {group.entries.map(entry => {
                      const conflict = conflictLabel(entry);
                      return (
                        <li
                          key={entry.command.id}
                          data-command-id={entry.command.id}
                          className="flex flex-col gap-2 px-1 py-3 sm:flex-row sm:items-start sm:justify-between sm:gap-6"
                        >
                          <div className="min-w-0 flex-1">
                            <p className="text-[13.5px] font-medium leading-snug text-foreground">{entry.command.label}</p>
                            {entry.command.description && (
                              <p className="mt-1 text-[12.5px] leading-relaxed text-muted-foreground">{entry.command.description}</p>
                            )}
                            {entry.command.when && (
                              <p className="mt-1 text-[11px] leading-relaxed text-subtle-foreground">{entry.command.when}</p>
                            )}
                          </div>
                          <div className="flex flex-wrap items-center gap-2 sm:max-w-[48%] sm:justify-end">
                            {entry.bindings.length === 0 ? (
                              <span className="text-[11.5px] text-muted-foreground">未绑定</span>
                            ) : entry.bindings.map(binding => (
                              <span key={binding.context + ':' + binding.key} className="inline-flex flex-wrap items-center gap-1.5">
                                {binding.context !== 'global' && (
                                  <span className="text-[10px] text-muted-foreground">{SHORTCUT_CONTEXT_LABELS[binding.context]}</span>
                                )}
                                <BindingKeys binding={binding} platform={platform} />
                              </span>
                            ))}
                            {entry.conflicts.length > 0 && (
                              <span
                                className="inline-flex items-center gap-1 rounded-full bg-warning-soft px-2 py-1 text-[10px] font-medium text-warning"
                                title={'与 ' + conflict + ' 使用相同组合键'}
                                aria-label={'快捷键冲突：与 ' + conflict + ' 使用相同组合键'}
                              >
                                <Icon name="alert" size={11} />
                                冲突
                              </span>
                            )}
                          </div>
                        </li>
                      );
                    })}
                  </ul>
                </section>
              ))}
            </div>
          )}
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border bg-surface/60 px-4 py-2.5 text-[11px] text-muted-foreground sm:px-5">
          <span>{PLATFORM_LABELS[platform]} · {filtered.length} 个命令 · {bindingCount} 个生效绑定</span>
          <span className="inline-flex items-center gap-1.5"><kbd className="rounded border border-border-strong bg-sheet px-1.5 py-0.5 font-mono text-[10px]">Esc</kbd>关闭</span>
        </div>
      </DialogContent>
    </Dialog>
  );
}
