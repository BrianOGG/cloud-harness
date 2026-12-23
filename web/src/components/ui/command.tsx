import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from 'react';
import { Dialog, DialogContent, DialogDescription, DialogTitle } from './dialog';
import { Icon, type IconName } from '../../Icon';
import { cn } from '../../lib/cn';

export interface CommandItem {
  id: string;
  label: string;
  group: string;
  hint?: string;
  keywords?: string;
  icon?: IconName;
  onSelect: () => void;
}

export function CommandDialog({
  open,
  onOpenChange,
  items,
  placeholder = '搜索会话、工作台、设置或操作…',
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  items: readonly CommandItem[];
  placeholder?: string;
}) {
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);
  const listId = useId();
  const optionId = (index: number) => listId + '-option-' + index;

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return items;
    return items.filter((item) =>
      `${item.label} ${item.group} ${item.hint || ''} ${item.keywords || ''}`.toLowerCase().includes(q),
    );
  }, [items, query]);

  const safeIndex = filtered.length ? Math.min(activeIndex, filtered.length - 1) : -1;

  useEffect(() => {
    if (!open) return;
    const timer = window.setTimeout(() => inputRef.current?.focus(), 10);
    return () => window.clearTimeout(timer);
  }, [open]);

  const handleOpenChange = (next: boolean) => {
    if (!next) {
      setQuery('');
      setActiveIndex(0);
    }
    onOpenChange(next);
  };

  const run = (item: CommandItem) => {
    handleOpenChange(false);
    item.onSelect();
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.defaultPrevented || event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229 || !filtered.length) return;
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      setActiveIndex((current) => (current + 1) % filtered.length);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      setActiveIndex((current) => (current - 1 + filtered.length) % filtered.length);
    } else if (event.key === 'Enter' && safeIndex >= 0) {
      event.preventDefault();
      run(filtered[safeIndex]);
    }
  };

  const grouped = useMemo(() => {
    const map: { group: string; entries: { item: CommandItem; index: number }[] }[] = [];
    filtered.forEach((item, index) => {
      const existing = map.find((g) => g.group === item.group);
      if (existing) existing.entries.push({ item, index });
      else map.push({ group: item.group, entries: [{ item, index }] });
    });
    return map;
  }, [filtered]);

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        aria-label="全局命令中心"
        className="top-[14vh] translate-y-0 w-[min(560px,calc(100vw-32px))] p-0"
      >
        <DialogTitle className="sr-only">全局命令中心</DialogTitle>
        <DialogDescription className="sr-only">搜索并快速切换会话、视图和工作区操作</DialogDescription>
        <div className="flex h-[50px] items-center gap-2.5 border-b border-border px-4 text-muted-foreground">
          <Icon name="search" size={16} />
          <input
            ref={inputRef}
            type="text"
            role="combobox"
            aria-expanded={open}
            aria-autocomplete="list"
            aria-controls={listId}
            aria-activedescendant={safeIndex >= 0 ? optionId(safeIndex) : undefined}
            onKeyDown={onKeyDown}
            value={query}
            onChange={(event) => {
              setQuery(event.target.value);
              setActiveIndex(0);
            }}
            placeholder={placeholder}
            aria-label="搜索命令"
            className="flex-1 min-w-0 border-0 bg-transparent text-base text-foreground outline-none placeholder:text-muted-foreground"
          />
          <kbd className="rounded-sm bg-surface px-1.5 py-0.5 font-mono text-2xs text-muted-foreground">ESC</kbd>
        </div>
        <div className="max-h-[360px] overflow-y-auto p-2" id={listId} role="listbox" aria-label="命令列表">
          {filtered.length === 0 ? (
            <p className="py-8 text-center text-sm text-muted-foreground" role="status">
              没有匹配的命令或会话
            </p>
          ) : (
            grouped.map(({ group, entries }) => (
              <div key={group} className="mb-1 last:mb-0">
                <div className="px-3 pb-1 pt-2 text-2xs font-semibold tracking-wide text-muted-foreground">
                  {group}
                </div>
                {entries.map(({ item, index }) => (
                  <button
                    key={item.id}
                    type="button"
                    role="option"
                    id={optionId(index)}
                    onFocus={() => setActiveIndex(index)}
                    aria-selected={index === safeIndex}
                    onMouseEnter={() => setActiveIndex(index)}
                    onClick={() => run(item)}
                    className={cn(
                      'flex w-full items-center justify-between gap-3 rounded-md px-3 py-2 text-left text-sm text-foreground transition-colors',
                      index === safeIndex ? 'bg-surface' : 'hover:bg-hover',
                    )}
                  >
                    <span className="flex min-w-0 items-center gap-2.5">
                      {item.icon && <Icon name={item.icon} size={15} />}
                      <span className="truncate">{item.label}</span>
                    </span>
                    {item.hint && (
                      <small className="shrink-0 font-mono text-xs text-muted-foreground">
                        {item.hint}
                      </small>
                    )}
                  </button>
                ))}
              </div>
            ))
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
