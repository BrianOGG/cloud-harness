import { CodeTokens } from './CodeTokens';
import { useMemo, useRef, useState } from 'react';
import type { ReviewedPath } from './runChangesApi';
import { Select } from './components/ui/select';

type Row = { text: string; old?: number; next?: number; hunk: number };

function parsePatch(diff: string): Row[] {
  let old = 0, next = 0, hunk = 0;
  return (diff.match(/[^\n]*\n|[^\n]+$/g) || []).map(text => {
    const header = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(text);
    if (header) {
      old = Number(header[1]);
      next = Number(header[2]);
      hunk++;
    } else if (hunk && /^[ +-]/.test(text)) {
      return { text, hunk, old: text[0] === '+' ? undefined : old++, next: text[0] === '-' ? undefined : next++ };
    }
    return { text, hunk };
  });
}

function lineLabel(row: Row) {
  return [row.old != null && '原 ' + row.old, row.next != null && '新 ' + row.next].filter(Boolean).join(' / ');
}

function coordinates(numbers: (number | undefined)[]) {
  const lines = numbers.filter((n): n is number => n != null);
  if (!lines.length) return '';
  return lines.length === 1 ? String(lines[0]) : lines[0] + '–' + lines.at(-1);
}

function reviewMessage(runId: string, file: ReviewedPath, rows: Row[], comment: string) {
  const before = coordinates(rows.map(row => row.old));
  const after = coordinates(rows.map(row => row.next));
  const lines = [before && '原文件第 ' + before + ' 行', after && '新文件第 ' + after + ' 行'].filter(Boolean).join('，');
  const excerpt = rows.map(row => row.text).join('').replace(/\n$/, '');
  const fence = '`'.repeat(Math.max(2, ...(excerpt.match(/`+/g) || []).map(match => match.length)) + 1);
  return [
    '请按这条代码审阅意见修改，并检查修改后的差异。',
    comment.trim(),
    '文件：' + file.path + '（' + lines + '）',
    '运行：' + runId + '\n快照：' + file.before + ' → ' + file.after,
    fence + 'diff\n' + excerpt + '\n' + fence,
  ].join('\n\n');
}

export function ReviewPatch({ diff, file, runId, submit, blocked }: {
  diff: string; file: ReviewedPath; runId: string;
  submit?: (message: string) => Promise<void>; blocked?: string;
}) {
  const rows = useMemo(() => parsePatch(diff), [diff]);
  const numbered = useMemo(() => rows.map((row, index) => ({ row, index }))
    .filter(({ row }) => row.old != null || row.next != null), [rows]);
  const pre = useRef<HTMLPreElement>(null);
  const [range, setRange] = useState<[number, number]>();
  const [invalidSelection, setInvalidSelection] = useState(false);
  const [editing, setEditing] = useState(false);
  const [comment, setComment] = useState('');
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const selection = range ?? [numbered[0]?.index, numbered[0]?.index];

  function selectText() {
    const selected = window.getSelection();
    if (!selected?.rangeCount || selected.isCollapsed || saving) return;
    const range = selected.getRangeAt(0);
    const line = (node: Node) => {
      if (!pre.current?.contains(node)) return undefined;
      const element = node.nodeType === 1 ? node as Element : node.parentElement;
      const index = element?.closest<HTMLElement>('[data-line]')?.dataset.line;
      return index === undefined ? undefined : Number(index);
    };
    const start = line(range.startContainer);
    const end = line(range.endContainer);
    if (start == null || end == null || rows[start].hunk !== rows[end].hunk) {
      setRange(undefined);
      setInvalidSelection(true);
    } else {
      setRange([start, end]);
      setInvalidSelection(false);
    }
  }

  async function send() {
    if (!submit || blocked || invalidSelection || !comment.trim() || saving) return;
    setSaving(true);
    setError('');
    try {
      let end = selection[1] + 1;
      // Git's final-newline marker belongs to the preceding source line.
      if (rows[end]?.text.startsWith('\\ ')) end++;
      await submit(reviewMessage(runId, file, rows.slice(selection[0], end), comment));
      setComment('');
      setEditing(false);
      setRange(undefined);
    } catch (err) {
      setError(err instanceof Error ? err.message : '无法发起返修，请重试');
    } finally {
      setSaving(false);
    }
  }

  return <>
    <pre aria-label="文件差异" tabIndex={0} ref={pre} onPointerUp={selectText} onKeyUp={selectText}>
      {rows.map((row, i) => {
        if (row.text.startsWith('@@ ')) return null;
        if (!row.hunk && /^(diff --git |index |--- |\+\+\+ |new file mode |deleted file mode )/.test(row.text)) return null;
        const code = row.old != null || row.next != null;
        const kind = code && (row.old == null ? 'diff-add' : row.next == null ? 'diff-remove' : undefined);
        return <span key={i} data-line={code ? i : undefined} className={kind || undefined}
          data-numbers={code ? String(row.old ?? '').padStart(4) + ' ' + String(row.next ?? '').padStart(4) : undefined}
          data-reviewed={editing && code && i >= selection[0] && i <= selection[1] || undefined}>{code ? <CodeTokens source={row.text} /> : row.text}</span>;
      })}
    </pre>
    {submit && numbered.length > 0 && (editing
      ? <form className="line-review" onSubmit={event => { event.preventDefault(); void send(); }}>
        <fieldset disabled={saving}>
          <legend>差异行评</legend>
          <div className="line-review-range">
            <label>起始行<Select menuLabel="起始行" popoverClassName="line-review-popover" value={String(selection[0])} onChange={value => {
              const start = Number(value);
              setInvalidSelection(false);
              setRange([start, rows[start].hunk === rows[selection[1]].hunk ? Math.max(start, selection[1]) : start]);
            }} options={numbered.map(({ row, index }) => ({ value: String(index), label: lineLabel(row) }))} /></label>
            <label>结束行<Select menuLabel="结束行" popoverClassName="line-review-popover" value={String(selection[1])} onChange={value => {
              setInvalidSelection(false);
              setRange([selection[0], Number(value)]);
            }} options={numbered.filter(({ row, index }) => index >= selection[0] && row.hunk === rows[selection[0]].hunk)
              .map(({ row, index }) => ({ value: String(index), label: lineLabel(row) }))} /></label>
          </div>
          <label>修改意见<textarea autoFocus rows={3} required maxLength={4000} value={comment} onChange={event => setComment(event.target.value)} /></label>
          {blocked && <p>{blocked}</p>}
          {invalidSelection && <p role="alert">请选择同一段差异内的代码行，或在上方指定行号。</p>}
          {error && <p role="alert">{error}</p>}
          <div className="line-review-actions"><button type="submit" disabled={!!blocked || invalidSelection || !comment.trim()}>{saving ? '正在发送…' : '请 Agent 修改'}</button>
            <button type="button" onClick={() => setEditing(false)}>收起</button></div>
        </fieldset>
      </form>
      : <button type="button" onClick={() => setEditing(true)}>{range ? '批注所选行' : '添加行评'}</button>)}
  </>;
}
