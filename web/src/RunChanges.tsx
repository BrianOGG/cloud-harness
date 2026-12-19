import { useEffect, useState } from 'react';
import { runChanges } from './runChangesApi';
import { ReviewPatch } from './ReviewPatch';
import type { FilePatch, ReviewedPath, RunChangeList } from './runChangesApi';

const statuses: Record<string, string> = { A: '新增', D: '删除', M: '修改', T: '类型' };
const errorText = (err: unknown) => err instanceof Error ? err.message : '请求失败，请刷新重试';

function restoreAction(status: string) {
  if (status === 'A') return '删除新增文件';
  if (status === 'D') return '重新创建文件';
  return '还原文件';
}

export function RunChanges({ runId, onReview, reviewBlocked }: {
  runId: string; onReview?: (message: string) => Promise<void>; reviewBlocked?: string;
}) {
  const [revision, setRevision] = useState(0);
  const [list, setList] = useState<RunChangeList>();
  const [file, setFile] = useState<ReviewedPath>();
  const [patch, setPatch] = useState<FilePatch>();
  const [error, setError] = useState('');
  const [receipt, setReceipt] = useState('');
  const [confirm, setConfirm] = useState(false);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    const ctl = new AbortController();
    runChanges.list(runId, ctl.signal).then(data => {
      if (ctl.signal.aborted) return;
      setList(data);
      const first = data.batches.find(batch => batch.files.length);
      if (first) setFile({ before: first.before, after: first.after, path: first.files[0].path });
    }).catch(err => {
      if (!ctl.signal.aborted) setError(errorText(err));
    });
    return () => ctl.abort();
  }, [runId, revision]);

  useEffect(() => {
    if (!file) return;
    const ctl = new AbortController();
    runChanges.diff(runId, file, ctl.signal).then(data => {
      if (!ctl.signal.aborted) setPatch(data);
    }).catch(err => {
      if (!ctl.signal.aborted) setError(errorText(err));
    });
    return () => ctl.abort();
  }, [runId, file]);

  function refresh() {
    setList(undefined);
    setFile(undefined);
    setPatch(undefined);
    setConfirm(false);
    setError('');
    setRevision(value => value + 1);
  }

  function select(next: ReviewedPath) {
    setConfirm(false);
    setError('');
    setReceipt('');
    setPatch(undefined);
    setFile(file?.after === next.after && file?.path === next.path ? undefined : next);
  }

  async function restore(status: string) {
    if (!confirm || !file || saving) return;
    setSaving(true);
    setConfirm(false);
    setError('');
    try {
      const data = await runChanges.restore(runId, file);
      setReceipt(`已${restoreAction(status)} ${file.path}。安全快照 ${data.safety_snapshot}`);
      refresh();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setSaving(false);
    }
  }

  return <section className="run-changes" aria-label="文件更改">
    <header><h3>文件更改</h3><button type="button" disabled={saving} onClick={refresh}>刷新</button></header>
    {!list && !error && <p>正在读取快照…</p>}
    {list?.incomplete && <p>部分快照不完整或与其他运行重叠。</p>}
    {list && !list.batches.some(batch => batch.files.length) && <p>暂无可审查的文件更改</p>}
    {list?.batches.filter(batch => batch.files.length > 0).map(batch => <div key={batch.after} className="changes-batch">
      {batch.files.map(item => {
        const selected = file?.after === batch.after && file.path === item.path;
        return <div key={item.path} className="changes-row">
          <button type="button" className="changes-file" aria-expanded={selected} disabled={saving}
            onClick={() => select({ before: batch.before, after: batch.after, path: item.path })}>
            <span aria-hidden="true">{selected ? '▾' : '▸'}</span>
            <span>{statuses[item.status] || item.status}</span><code>{item.path}</code>
            {item.lines && <><span className="plus-n">+{item.lines.added}</span><span className="minus-n">−{item.lines.deleted}</span></>}
            {list.batches.length > 1 && <small>#{batch.number}</small>}
          </button>
          {selected && <div className="changes-detail">
            {!patch && !error && <p>正在读取差异…</p>}
            {patch && <>
              <ReviewPatch diff={patch.diff} file={file} runId={runId} submit={onReview} blocked={list.revision_unavailable || reviewBlocked} />
              {patch.truncated && <p>差异仅展示前 64 KiB</p>}
              {list.terminal && (confirm ? <div className="changes-confirm">
                <p>保存安全快照，并{restoreAction(item.status)} <code>{item.path}</code>{item.status === 'A' ? '' : ' 至本次工具执行前的状态'}？</p>
                <button type="button" onClick={() => setConfirm(false)}>取消</button>
                <button type="button" onClick={() => void restore(item.status)}>{item.status === 'A' ? '确认删除' : item.status === 'D' ? '确认重新创建' : '确认还原'}</button>
              </div> : <button type="button" disabled={saving} onClick={() => setConfirm(true)}>{saving ? '正在还原…' : item.status === 'M' ? '还原此文件' : restoreAction(item.status)}</button>)}
            </>}
          </div>}
        </div>;
      })}
    </div>)}
    {error && <p role="alert">{error}</p>}
    {receipt && <p role="status">{receipt}</p>}
  </section>;
}
