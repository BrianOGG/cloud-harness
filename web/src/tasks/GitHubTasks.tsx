import { useState } from 'react';
import { statusName } from '../format';
import { type Issue, type Publication, type Pull, runLink, tasks, type Work } from './api';
import { useRows, useTaskAction } from './hooks';

const githubStatus: Record<string, string> = {
  queued: '排队中', in_progress: '进行中', success: '通过', failure: '失败', skipped: '已跳过',
  cancelled: '已取消', timed_out: '超时', action_required: '需要处理', neutral: '已结束',
  APPROVED: '已批准', CHANGES_REQUESTED: '请求修改', COMMENTED: '已评论', DISMISSED: '已撤销', PENDING: '待提交',
};

function FollowUp({ pull }: { pull: Pull }) {
  return <div className="task-followup"><strong>{pull.title}</strong>
    <p>{pull.merged ? '已合并' : pull.state === 'closed' ? '已关闭' : pull.draft ? '草稿' : '已打开'}</p>
    <h4>检查</h4>
    {pull.checks_unavailable ? <p>无法读取检查，请在 GitHub 查看。</p> : <>
      {!pull.check_count && <p>暂无检查。</p>}
      {pull.check_count > pull.checks.length && <p>显示 {pull.checks.length} / {pull.check_count} 项</p>}
      {pull.checks.map((c, i) => <div key={i}>{c.name} · {githubStatus[c.conclusion || c.status] || c.conclusion || c.status}</div>)}</>}
    <h4>最近一页评审</h4>
    {pull.reviews_unavailable ? <p>无法读取评审，请在 GitHub 查看。</p> : pull.reviews?.length
      ? pull.reviews.map((r, i) => <div key={i}>{r.user?.login || 'GitHub 用户'} · {githubStatus[r.state] || r.state}</div>) : <p>暂无评审。</p>}
  </div>;
}

function WorkItem({ work, publish, refresh }: { work: Work; publish: boolean; refresh: () => void }) {
  const action = useTaskAction();
  const [message, setMessage] = useState('');
  const [number, setNumber] = useState('');
  const [relink, setRelink] = useState(false);
  const [pull, setPull] = useState<Pull>();
  const [draft, setDraft] = useState<Publication>({ title: '', head: '', base: '' });
  const [review, setReview] = useState(false);
  const root = 'https://github.com/' + work.repo;
  return <section>
    <h3><a href={root + '/issues/' + work.issue} target="_blank" rel="noreferrer">{work.repo} #{work.issue}</a></h3>
    {!work.run_id ? <form onSubmit={e => { e.preventDefault(); void action.act(async () => { await tasks.run(work.id, message); refresh(); }); }}>
      <label>已核对的工作要求<textarea required maxLength={4000} placeholder="用自己的话说明目标与验收条件" value={message} onChange={e => setMessage(e.target.value)} /></label>
      <button className="button primary" disabled={action.busy || !message.trim()}>确认要求并启动隔离会话</button>
    </form> : work.run_status ? <p><a href={runLink(work.run_id)}>查看工作会话</a> · {statusName(work.run_status)}</p> : <p>未找到运行记录，可能已清理或启动中断。</p>}
    {work.pr ? <>
      <div className="task-actions"><a href={root + '/pull/' + work.pr} target="_blank" rel="noreferrer">打开 PR #{work.pr}</a>
        <button className="link-button" disabled={action.busy} onClick={() => void action.act(async () => setPull(await tasks.pull(work.id)))}>读取检查与评审</button></div>
      {pull && <><FollowUp pull={pull} />{work.session_id && <a href={'?session=' + encodeURIComponent(work.session_id)}>在工作会话中跟进</a>}</>}
    </> : <>
      {work.publishing && <p role="status">发布结果待核对，请先在 GitHub 查找对应 PR，一分钟后可手动关联。</p>}
      {publish && work.run_status && !work.publishing && <details><summary>发布草稿 PR</summary>
        <form onSubmit={e => { e.preventDefault(); if (!review) { setReview(true); return; } void action.act(async () => {
          try { await tasks.publish(work.id, draft); } finally { refresh(); }
        }); }}>
          <p>将已推送到 {work.repo} 的分支发布为草稿。</p>
          <fieldset disabled={review || action.busy}><label>标题<input required maxLength={200} value={draft.title} onChange={e => setDraft({ ...draft, title: e.target.value })} /></label>
            <div className="task-fields">{(['head', 'base'] as const).map(k => <label key={k}>{k === 'head' ? '来源分支' : '目标分支'}<input required value={draft[k]} onChange={e => setDraft({ ...draft, [k]: e.target.value })} /></label>)}</div>
          </fieldset>
          <div className="task-actions"><button className="button" disabled={action.busy}>{review ? '确认发布到 GitHub' : '核对发布内容'}</button>
            {review && <button type="button" className="link-button" onClick={() => setReview(false)}>返回编辑</button>}</div>
        </form>
      </details>}
      {!publish && <p>手动发布模式 · 在 GitHub 登录并<a href={root + '/compare'} target="_blank" rel="noreferrer">创建 PR</a>，再关联编号。</p>}
    </>}
    {Boolean(work.pr) && <button className="link-button" onClick={() => setRelink(!relink)}>{relink ? '取消更正' : '更正 PR 编号'}</button>}
    {(!work.pr || relink) && <form className="task-inline" onSubmit={e => { e.preventDefault(); void action.act(async () => { await tasks.link(work.id, Number(number), work.pr || 0); setRelink(false); setPull(undefined); refresh(); }); }}>
        <label>已有 PR 编号<input type="number" required min="1" value={number} onChange={e => setNumber(e.target.value)} /></label>
        <button className="button" disabled={action.busy}>关联 PR</button>
      </form>}
    {action.error && <p role="alert">{action.error}</p>}
  </section>;
}

export function GitHubTasks() {
  const work = useRows(tasks.work);
  const action = useTaskAction();
  const [repo, setRepo] = useState('');
  const [issue, setIssue] = useState('');
  const [preview, setPreview] = useState<Issue>();
  const valid = Boolean(repo.trim() && Number.isSafeInteger(Number(issue)) && Number(issue) > 0);
  return <>
    <section><h2>从 GitHub Issue 创建工作请求</h2>
      <form onSubmit={e => { e.preventDefault(); void action.act(async () => setPreview(await tasks.preview(repo.trim(), Number(issue)))); }}>
        <fieldset disabled={action.busy}><div className="task-fields">
          <label>仓库<input required placeholder="owner/repo" value={repo} onChange={e => { setRepo(e.target.value); setPreview(undefined); }} /></label>
          <label>Issue 编号<input required type="number" min="1" value={issue} onChange={e => { setIssue(e.target.value); setPreview(undefined); }} /></label>
        </div></fieldset>
        <div className="task-actions"><button className="button" disabled={!valid || action.busy}>读取 Issue</button>
          <button type="button" className="link-button" disabled={!valid || action.busy} onClick={() => void action.act(async () => {
            await tasks.import(repo.trim(), Number(issue)); setPreview(undefined); setIssue(''); work.refresh();
          })}>{preview ? '添加工作请求' : '手动关联 Issue'}</button></div>
      </form>
      {preview && <div className="task-issue"><strong>{preview.title}</strong><pre>{preview.body || '没有描述。'}</pre><small>外部内容仅供核对。启动前需自行填写工作要求。</small></div>}
      {action.error && <p role="alert">{action.error}</p>}
    </section>
    <div className="task-heading"><h2>工作请求</h2><button className="link-button" onClick={work.refresh}>刷新</button></div>
    {work.error && <p role="alert">{work.error}</p>}
    {work.rows?.items.length === 0 && <p>尚未关联 Issue。</p>}
    {work.rows?.items.map(item => <WorkItem key={item.id} work={item} publish={Boolean(work.rows?.can_publish)} refresh={work.refresh} />)}
  </>;
}
