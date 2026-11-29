import { useEffect, useId, useRef, useState, type ClipboardEvent, type ComponentProps } from 'react';
import { mcpTrigger } from './mcpDraft';
import { Icon } from './Icon';
import { SkillInput } from './SkillInput';
import { checkImages, findProjectFiles, imageAccept, type DraftContext } from './composerAttachments';
import { errorText } from './format';

type Props = {
  context: DraftContext;
  onContext: (context: DraftContext) => void;
  imagesAllowed: boolean;
  disabled: boolean;
};

export function ContextInput({ session, context, onContext, imagesAllowed, disabled, ...input }: Props & { session?: string } & ComponentProps<typeof SkillInput>) {
  const [cursor, setCursor] = useState(input.value.length);
  const [focused, setFocused] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  const [active, setActive] = useState(0);
  const [notice, setNotice] = useState('');
  const listId = useId();
  const row = useRef<HTMLButtonElement>(null);
  const match = /(?:^|\s)@([^@\s:]*)$/.exec(input.value.slice(0, cursor));
  const query = !disabled && !mcpTrigger(input.value) && focused && !dismissed && match && match[1] !== 'diff' ? match[1] : null;
  const [result, setResult] = useState<{ query: string; files: string[]; truncated?: boolean; error?: string } | null>(null);
  const visible = result?.query === query ? result : null;
  const files = visible?.files.filter(path => !context.files.includes(path)) ?? [];
  const selected = files[active];
  useEffect(() => {
    if (query === null) return;
    const controller = new AbortController();
    const timer = window.setTimeout(() => {
      findProjectFiles(query, controller.signal, session).then(data => {
        if (!controller.signal.aborted) setResult({ query, ...data });
      }).catch(reason => {
        if (!controller.signal.aborted) setResult({ query, files: [], error: errorText(reason) });
      });
    }, 100);
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [query, session]);
  useEffect(() => { row.current?.scrollIntoView?.({ block: 'nearest' }); }, [selected]);

  const select = (path: string) => {
    if (query === null) return;
    if (context.files.length >= 10) { setNotice('每轮最多可引用 10 个文件'); return; }
    const start = cursor - query.length - 1;
    onContext({ ...context, files: [...context.files, path] });
    input.onChange(input.value.slice(0, start) + input.value.slice(cursor));
    setDismissed(true);
    setCursor(start);
    window.requestAnimationFrame(() => input.inputRef.current?.setSelectionRange(start, start));
  };
  const paste = (event: ClipboardEvent) => {
    const items = Array.from(event.clipboardData.items ?? []).filter(item => item.kind === 'file' && item.type.startsWith('image/'))
      .map(item => item.getAsFile()).filter((file): file is File => file !== null);
    const files = items.length ? items : Array.from(event.clipboardData.files ?? []).filter(file => file.type.startsWith('image/'));
    if (!files.length) return;
    event.preventDefault();
    if (disabled) return;
    const images = [...context.images, ...files];
    const error = imagesAllowed ? checkImages(images) : '当前模型不支持图片';
    setNotice(error);
    if (!error) {
      onContext({ ...context, images });
      const text = event.clipboardData.getData('text/plain');
      const node = input.inputRef.current;
      if (text && node) input.onChange(input.value.slice(0,node.selectionStart) + text + input.value.slice(node.selectionEnd));
    }
  };

  return <div onPaste={paste} onFocus={() => setFocused(true)} onBlur={event => {
    if (!event.currentTarget.contains(event.relatedTarget)) setFocused(false);
  }} onSelect={() => setCursor(input.inputRef.current?.selectionStart ?? 0)}>
    <SkillInput {...input} completion={query !== null ? { listId, activeId: selected ? `${listId}-${active}` : undefined } : undefined}
      onChange={value => { setDismissed(false); setNotice(''); setActive(0); setCursor(input.inputRef.current?.selectionStart ?? value.length); input.onChange(value); }}
      onKeyDown={event => {
        if (query !== null && !event.shiftKey && !event.metaKey && !event.ctrlKey && !event.altKey) {
          if (event.key === 'Escape') { event.preventDefault(); setDismissed(true); return; }
          if (files.length && ['ArrowDown', 'ArrowUp'].includes(event.key)) {
            event.preventDefault(); setActive((active + files.length + (event.key === 'ArrowDown' ? 1 : -1)) % files.length); return;
          }
          if (selected && ['Enter', 'Tab'].includes(event.key)) { event.preventDefault(); select(selected); return; }
          if (!visible && event.key === 'Enter') { event.preventDefault(); return; }
        }
        input.onKeyDown(event);
      }} />
    {query !== null && <div className="skill-popover">
      <div role="listbox" id={listId} aria-label="选择项目文件" aria-busy={!visible}>
        {files.map((path, i) => <button key={path} id={`${listId}-${i}`} type="button" role="option" aria-selected={i === active}
          ref={i === active ? row : undefined} tabIndex={-1} onMouseDown={event => event.preventDefault()} onClick={() => select(path)}>{path}</button>)}
      </div>
      {(!files.length || visible?.truncated) && <p role="status">{!visible ? '正在查找文件…' : visible.error || (visible.truncated ? '继续输入可缩小范围' : '没有匹配的项目文件')}</p>}
    </div>}
    {notice && <p className="context-notice" role="alert">{notice}</p>}
  </div>;
}

export function ReferenceChips({ context, onContext, disabled }: Pick<Props, 'context' | 'onContext' | 'disabled'>) {
  return <div className="reference-chips">
    {context.files.map(path => <button type="button" disabled={disabled} key={path} aria-label={`移除文件 ${path}`} title={path}
      onClick={() => onContext({ ...context, files: context.files.filter(file => file !== path) })}><Icon name="skill" /><span>{path}</span><Icon name="close" /></button>)}
    {context.images.map((image,index) => <button type="button" disabled={disabled} key={`${index}-${image.name}`} aria-label={`移除图片 ${image.name}`}
      onClick={() => onContext({ ...context, images: context.images.filter((_,i) => i !== index) })}><Icon name="image" /><span>{image.name || '粘贴的图片'}</span><Icon name="close" /></button>)}
  </div>;
}

export function ContextMenu({ context, onContext, imagesAllowed, disabled, mention }: Props & { mention: () => void }) {
  const input = useRef<HTMLInputElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const [error, setError] = useState('');
  const choose = (action: () => void) => { setOpen(false); toggle.current?.focus(); action(); };
  return <div className="context-menu" onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false); }}
    onKeyDown={event => { if (event.key === 'Escape' && open) { event.preventDefault(); choose(() => {}); } }}>
    <button type="button" className="ghost-button" ref={toggle} disabled={disabled} aria-expanded={open} aria-label="添加上下文或设置计划" title="添加上下文或设置计划"
      onClick={() => setOpen(!open)}>{context.plan ? <><Icon name="plan" />计划</> : <Icon name="attach" />}</button>
    {open && <div className="context-options">
      <button type="button" disabled={!imagesAllowed} title={imagesAllowed ? '上传截图或照片' : '当前模型不支持图片'} onClick={() => choose(() => input.current?.click())}><Icon name="image" />上传图片</button>
      <button type="button" onClick={() => choose(mention)}><Icon name="skill" />引用项目文件</button>
      <button type="button" aria-pressed={context.plan} onClick={() => choose(() => onContext({ ...context, plan: !context.plan }))}><Icon name="plan" />{context.plan ? '退出只读计划' : '只读计划'}</button>
    </div>}
    <input type="file" ref={input} multiple accept={imageAccept} hidden aria-label="上传截图或照片" onChange={event => {
      const images = [...context.images, ...Array.from(event.target.files ?? [])];
      event.target.value = '';
      const reason = checkImages(images);
      setError(reason);
      if (!reason && !disabled && imagesAllowed) onContext({ ...context, images });
    }}/>
    {error && <p role="alert" className="context-notice">{error}</p>}
  </div>;
}
