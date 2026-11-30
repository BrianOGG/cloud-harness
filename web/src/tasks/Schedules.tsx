import { useRef, useState } from 'react';
import { api } from '../api';
import { statusName } from '../format';
import { runLink, tasks } from './api';
import { useRows, useTaskAction } from './hooks';
import { Select } from '../components/ui/select';

const clock = (millis: number) => new Date(millis).toLocaleString('zh-CN', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' });
const startStates: Record<string, string> = { RESERVED: '启动待核对；若已中断，暂停后恢复计划', START_FAILED: '未能启动，请检查技能与会话设置', INTERRUPTED: '启动已中断' };

export function Schedules() {
  const schedules = useRows(tasks.schedules, true);
  const inbox = useRows(tasks.inbox, true);
  const skills = useRows(api.listSkills);
  const action = useTaskAction();
  const [skill, setSkill] = useState('');
  const [prompt, setPrompt] = useState('');
  const [interval, setInterval] = useState('60');
  const [editing, setEditing] = useState('');
  const skillField = useRef<HTMLButtonElement>(null);
  const resetForm = () => { setEditing(''); setSkill(''); setPrompt(''); setInterval('60'); };
  const [remove, setRemove] = useState('');
  const refresh = () => { schedules.refresh(); inbox.refresh(); };
  return <>
    <section>
      <h2>{editing ? '编辑周期任务' : '新建周期任务'}</h2>
      <p>每项任务使用独立会话，沿用会话模型与审批设置。工作区服务在线时按普通运行预算执行。</p>
      <form onSubmit={event => { event.preventDefault(); void action.act(async () => {
        if (editing) await tasks.configure(editing, skill, prompt, Number(interval));
        else await tasks.schedule(skill, prompt, Number(interval));
        resetForm(); refresh();
      }); }}>
        <div className="task-fields"><label>技能<Select ref={skillField} required menuLabel="技能" placeholder="选择技能" value={skill} onChange={setSkill} options={skills.rows?.map(item => ({ value: item.name, label: item.name })) ?? []} /></label>
        <label>间隔（分钟）<input required type="number" min="1" max="525600" value={interval} onChange={e => setInterval(e.target.value)} /></label></div>
        <label>任务要求（可选）<textarea rows={2} maxLength={4000} value={prompt} onChange={e => setPrompt(e.target.value)} /></label>
        {skills.rows?.length === 0 && <p>请先在「扩展」中添加技能。</p>}
        <div className="task-actions"><button className="button primary" disabled={!skill || action.busy}>{editing ? '保存修改' : '创建周期任务'}</button>
          {editing && <button type="button" className="link-button" onClick={resetForm}>取消编辑</button>}</div>
      </form>
    </section>
    <section><div className="task-heading"><h2>运行计划</h2><button className="link-button" onClick={() => { refresh(); skills.refresh(); }}>刷新</button></div>
      {schedules.rows?.length === 0 && <p>暂无运行计划。</p>}
      {schedules.rows?.map(s => <article className="task-row" key={s.id}>
        <div><strong>{s.skill}</strong><span>每 {s.minutes} 分钟{s.paused && ' · 已暂停'}</span>
          {s.prompt && <p>{s.prompt}</p>}
          <small>上次 {s.last_at ? clock(s.last_at) : '尚未运行'}{!s.paused && ' · 下次 ' + clock(s.next_at)}</small>
        </div>
        <div className="task-actions"><a href={'?session=' + encodeURIComponent(s.session_id)}>会话</a>
          <button className="link-button" disabled={action.busy} onClick={() => void action.act(async () => { await tasks.pause(s.id, !s.paused); refresh(); })}>{s.paused ? '恢复' : '暂停'}</button>
          <button className="link-button" disabled={action.busy} onClick={() => { setEditing(s.id); setSkill(s.skill); setPrompt(s.prompt); setInterval(String(s.minutes)); skillField.current?.focus(); }}>编辑</button>
          {remove !== s.id ? <button className="link-button" onClick={() => setRemove(s.id)}>删除</button> : <>
            <button className="link-button" disabled={action.busy} onClick={() => void action.act(async () => { await tasks.remove(s.id); setRemove(''); if (editing === s.id) resetForm(); refresh(); })}>确认删除</button>
            <button className="link-button" onClick={() => setRemove('')}>取消</button></>}
        </div>
      </article>)}
    </section>
    <section><h2>结果收件箱</h2>{inbox.rows?.length === 0 && <p>任务运行后可在这里查看结果与审批。</p>}
      {inbox.rows?.map(o => <article className="task-row" key={o.schedule_id + ':' + o.started_at}><div><strong>{o.skill}</strong>
        <span>{startStates[o.status] || statusName(o.status)}</span><small>{clock(o.started_at)}</small></div>
        {o.run_id && <a href={runLink(o.run_id)}>查看运行</a>}
      </article>)}
    </section>
    {(action.error || schedules.error || skills.error || inbox.error) && <p role="alert">{action.error || schedules.error || skills.error || inbox.error}</p>}
  </>;
}
