import { CodeTokens } from './CodeTokens';
import { isValidElement, memo, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Download, FileText, Globe, Monitor } from 'lucide-react';
import ReactMarkdown from 'react-markdown';
import remarkGfm from 'remark-gfm';
import { extractLocalPortTarget } from './browserInput';
import { useToast } from './components/ui/toastContext';
import { Icon } from './Icon';
import { resolveWorkspaceFileHref, useWorkspaceLinks } from './workspaceLinkContext';
import { updateIncrementalMarkdown } from './markdownIncremental'
import { remarkWorkspaceLinks } from './remarkWorkspaceLinks';
import type { IncrementalMarkdownState, RenderedMarkdownBlock } from './markdownIncremental';

function plainText(node: ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node);
  if (Array.isArray(node)) return node.map(plainText).join('');
  if (isValidElement<{ children?: ReactNode }>(node)) return plainText(node.props.children);
  return '';
}

interface CopyChoice { label: string; text: string }

function CopyAction({ label, choices }: { label: string; choices: () => CopyChoice[] }) {
  const toast = useToast();
  const [options, setOptions] = useState<CopyChoice[]>([]);
  const [feedback, setFeedback] = useState('');
  const group = useRef<HTMLSpanElement>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  useEffect(() => {
    if (!options.length) return;
    const dismissOutside = (event: Event) => {
      if (!group.current?.contains(event.target as Node)) setOptions([]);
    };
    document.addEventListener('pointerdown', dismissOutside);
    document.addEventListener('focusin', dismissOutside);
    return () => {
      document.removeEventListener('pointerdown', dismissOutside);
      document.removeEventListener('focusin', dismissOutside);
    };
  }, [options]);

  const copy = async (value: string) => {
    trigger.current?.focus();
    setOptions([]);
    try {
      await navigator.clipboard.writeText(value);
      setFeedback('已复制');
      toast.show(label === '复制代码' ? '代码已复制' : '已复制到剪贴板');
    } catch {
      setFeedback('复制失败，请手动选择文本');
    }
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setFeedback(''), 2200);
  };

  return <span className="copy-action" ref={group} onKeyDown={event => {
    if (options.length && event.key === 'Escape') {
      event.stopPropagation();
      setOptions([]);
      trigger.current?.focus();
    }
  }}>
    <button type="button" className="icon-button" ref={trigger} title={feedback || label} aria-label={label}
      aria-expanded={options.length ? true : undefined} onClick={() => {
        if (options.length) { setOptions([]); return; }
        const targets = choices();
        if (targets.length === 1) void copy(targets[0].text);
        else {
          trigger.current?.focus();
          setFeedback('');
          setOptions(targets);
        }
      }}><Icon name={feedback === '已复制' ? 'check' : 'copy'} size={14} /></button>
    <span className="copy-feedback" role="status">{feedback}</span>
    {options.length > 0 && <span className="copy-options" role="group" aria-label="选择复制内容">
      {options.map(option => <button type="button" key={option.label} onClick={() => void copy(option.text)}>{option.label}</button>)}
    </span>}
  </span>;
}

function VerifiedFile({ path, children, fallback }: { path: string; children: ReactNode; fallback: ReactNode }) {
  const lookup = useWorkspaceLinks()?.fileExists;
  const [verified, setVerified] = useState<{ path: string; lookup: typeof lookup }>();
  useEffect(() => {
    if (!lookup) return;
    let current = true;
    void lookup(path).then(exists => {
      if (current && exists) setVerified({ path, lookup });
    });
    return () => { current = false; };
  }, [path, lookup]);
  return !lookup || (verified?.path === path && verified.lookup === lookup) ? children : fallback;
}

function ReplyLink({ href, children }: { href?: string; children?: ReactNode }) {
  const links = useWorkspaceLinks();
  if (!href) return <>{children}</>;
  // The desktop host loads same-origin links in the current workspace window.
  // Only external web/mail links should navigate. Keep file references copyable.
  const url = document.createElement('a');
  url.href = href;
  if (url.protocol === 'mailto:') {
    return <a href={href} target="_blank" rel="noreferrer noopener">{children}</a>;
  }
  if (['https:', 'http:'].includes(url.protocol) && url.origin !== window.location.origin) {
    const openUrl = links?.openUrl;
    if (!openUrl) {
      return <a href={href} target="_blank" rel="noreferrer noopener">{children}</a>;
    }
    const localTarget = extractLocalPortTarget(url.href);
    if (localTarget) {
      return <span className="reply-url-group">
        <a
          href={href}
          className="reply-local-url"
          title={`在右侧实时预览中打开 :${localTarget.port}${localTarget.path}`}
          onClick={event => {
            event.preventDefault();
            openUrl(url.href);
          }}
        >
          <Monitor size={12} strokeWidth={1.75} aria-hidden="true" />
          <span>{children}</span>
        </a>
      </span>;
    }
    return <span className="reply-url-group">
      <a href={href} target="_blank" rel="noreferrer noopener">{children}</a>
      <button
        type="button"
        className="reply-inline-act"
        aria-label="在内置浏览器中打开"
        title="在右侧内置浏览器中打开"
        onClick={() => openUrl(url.href)}
      >
        <Globe size={12} strokeWidth={1.75} aria-hidden="true" />
      </button>
    </span>;
  }
  if (links) {
    const filePath = resolveWorkspaceFileHref(href, links.workspace);
    if (filePath) {
      return <VerifiedFile path={filePath} fallback={<span data-copy-path={href}>{children}</span>}>
        <span className="reply-file-chip" data-copy-path={href} data-context-menu-target="file" data-context-file-id={filePath} data-context-menu-label={`文件 ${filePath}`}>
        <button
          type="button"
          className="reply-file-open"
          title={`在右侧预览 ${filePath}`}
          onClick={() => links.openFile(filePath)}
        >
          <FileText size={12} strokeWidth={1.75} aria-hidden="true" />
          <span>{children}</span>
        </button>
        <button
          type="button"
          className="reply-file-dl"
          aria-label={`下载 ${filePath}`}
          title={`下载 ${filePath}`}
          onClick={() => links.downloadFile(filePath)}
        >
          <Download size={12} strokeWidth={1.75} aria-hidden="true" />
        </button>
        </span>
      </VerifiedFile>;
    }
  }
  return <span data-copy-path={href}>{children}
    {plainText(children) !== href && <> <code>{href}</code></>}
  </span>;
}

function CodeBlock({ children, copy = true }: { children?: ReactNode; copy?: boolean }) {
  const child = Array.isArray(children) ? children[0] : children;
  const className = isValidElement<{ className?: string }>(child) ? child.props.className || '' : '';
  const language = /language-([\w+-]+)/.exec(className)?.[1] || '';
  return (
    <div className="code-block">
      {(language || copy) && <div className="code-block-bar"><span>{language}</span>{copy && <CopyAction label="复制代码" choices={() => [{ label: '代码', text: plainText(children).replace(/\n$/, '') }]} />}</div>}
      <pre><code className={className}><CodeTokens source={plainText(children)} /></code></pre>
    </div>
  );
}

function ReplyCodeBlock({ children }: { children?: ReactNode }) {
  return <CodeBlock copy={false}>{children}</CodeBlock>;
}

function TableWrapper({ children }: { children?: ReactNode }) {
  const container = useRef<HTMLDivElement>(null);
  const [overflow, setOverflow] = useState(false);
  useEffect(() => {
    const node = container.current;
    if (!node || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => setOverflow(node.scrollWidth > node.clientWidth));
    observer.observe(node);
    observer.observe(node.querySelector('table')!);
    return () => observer.disconnect();
  }, []);
  return <>
    <div className="table-scroll" ref={container} tabIndex={overflow ? 0 : undefined}><table>{children}</table></div>
    {overflow && <small className="table-scroll-hint">可横向滚动查看其余列</small>}
  </>;
}

// react-markdown rebuilds its processor from these props on every render. Keep
// both variants stable so memoized historical messages are not reparsed while a
// different response is streaming.
const REMARK_PLUGINS = [remarkGfm, remarkWorkspaceLinks];
const MARKDOWN_COMPONENTS = { pre: CodeBlock, a: ReplyLink, table: TableWrapper };
const REPLY_MARKDOWN_COMPONENTS = { ...MARKDOWN_COMPONENTS, pre: ReplyCodeBlock };

const CachedMarkdownBlock = memo(function CachedMarkdownBlock({ content, separated }: { content: ReactNode; separated: boolean }) {
  return <>{separated ? '\n' : null}{content}</>;
});

// Model output is rendered as Markdown. Raw HTML in it stays text. There is no
// syntax highlighter in this pipeline, so code blocks have no tokenizer state
// that needs a separate resume path.
export const Markdown = memo(function Markdown({ text, copyReply = false, beforeActions, actions }: { text: string; copyReply?: boolean; beforeActions?: ReactNode; actions?: ReactNode }) {
  const body = useRef<HTMLDivElement>(null);
  const [cache, setCache] = useState<IncrementalMarkdownState<ReactNode> | undefined>(undefined);
  const variant = copyReply ? 'reply' : 'default';
  const rendered = updateIncrementalMarkdown(cache, text, variant, source => ReactMarkdown({
    remarkPlugins: REMARK_PLUGINS,
    components: copyReply ? REPLY_MARKDOWN_COMPONENTS : MARKDOWN_COMPONENTS,
    children: source,
  }));
  if (rendered !== cache) setCache(rendered);
  // Read exactly the blocks rendered by the Markdown parser, including indented code.
  const choices = () => {
    const markdown = body.current!;
    const blocks = Array.from(markdown.querySelectorAll('.code-block pre > code'), (code, i) => ({
      label: [`代码 ${i + 1}`, code.className.replace(/^language-/, '')].filter(Boolean).join(' · '),
      text: (code.textContent || '').replace(/\n$/, ''),
    }));
    const standalone = markdown.querySelector(':scope > .code-block:only-child');
    if (standalone && Array.from(markdown.childNodes).every(node => node === standalone || !node.textContent?.trim())) return blocks;
    const paths = new Set(Array.from(markdown.querySelectorAll<HTMLElement>('[data-copy-path]'), el => el.dataset.copyPath!));
    return [{ label: '完整回复', text }, ...blocks, ...Array.from(paths, path => ({ label: '路径 · ' + path, text: path }))];
  };
  return (
    <><div className="markdown" ref={body}>
      {rendered.blocks.map((block: RenderedMarkdownBlock<ReactNode>, index) => <CachedMarkdownBlock key={block.key} content={block.content} separated={index > 0} />)}
    </div>{beforeActions}{copyReply && <div className="actions"><CopyAction label="复制回复" choices={choices} />{actions}</div>}</>
  );
});
