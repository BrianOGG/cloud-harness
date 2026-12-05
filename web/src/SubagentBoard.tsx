import { useCallback, useEffect, useState } from 'react'
import { api, type RunView } from './api'
import { Icon } from './Icon'
import { shortId, statusName, statusTone } from './format'
import { Button } from './components/ui/button'

interface ChildItem { run: RunView }

export function SubagentBoard({ runId, onInspect, onAnswer, onChanged }: { runId: string; onInspect: (runId: string) => void; onAnswer: (runId: string) => void; onChanged: () => void }) {
  const [items, setItems] = useState<ChildItem[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [busy, setBusy] = useState<Record<string, boolean>>({})
  const load = useCallback(async (signal?: AbortSignal) => {
    try {
      const trace = await api.getTrace(runId, signal)
      const children = await Promise.all((trace.run.children || []).map(child => api.getRun(child.id)))
      if (!signal?.aborted) setItems(children.map(run => ({ run })))
    } catch (reason) {
      if (!signal?.aborted) setError(reason instanceof Error ? reason.message : '无法加载子代理')
    } finally { if (!signal?.aborted) setLoading(false) }
  }, [runId])
  // Fetching remote state is the effect boundary; updates occur after await.
  // oxlint-disable-next-line react/set-state-in-effect
  useEffect(() => { const controller = new AbortController(); void load(controller.signal); return () => controller.abort() }, [load])
  async function stop(id: string) {
    setBusy(previous => ({ ...previous, [id]: true }))
    try { await api.cancel(id); await load(); onChanged() } finally { setBusy(previous => ({ ...previous, [id]: false })) }
  }
  if (loading) return <div className="panel-message" role="status"><span className="spinner" />正在加载子代理…</div>
  if (error) return <div className="panel-message" role="alert"><strong>子代理加载失败</strong><span>{error}</span><Button type="button" onClick={() => { setLoading(true); setError(''); void load(); }}>重试</Button></div>
  if (!items.length) return <div className="panel-message"><Icon name="branch" size={22} /><strong>暂无子代理</strong><span>委派任务后，可在这里查看状态、继续提问或停止运行。</span></div>
  const groups = [
    { label: '进行中', items: items.filter(item => item.run.status === 'RUNNING') },
    { label: '等待中', items: items.filter(item => item.run.status === 'WAITING') },
    { label: '已结束', items: items.filter(item => !['RUNNING', 'WAITING'].includes(item.run.status)) },
  ]
  return <div className="subagent-board">
    {groups.filter(group => group.items.length > 0).map(group => <section key={group.label} aria-label={group.label}>
      <h3>{group.label} · {group.items.length}</h3>
      <div className="subagent-grid">{group.items.map(({ run }) => <article key={run.id} className="subagent-card" data-status={run.status}>
        <div className="subagent-card-head"><code title={run.id}>{shortId(run.id)}</code><span className={`chip tone-${statusTone(run.status)}`}>{statusName(run.status)}</span></div>
        {run.wait_reason && <p className="subagent-wait">等待：{run.wait_reason}</p>}
        <p className="subagent-meta">模型调用 {run.budget.used_model_calls}/{run.budget.max_model_calls} · 工具 {run.budget.used_tool_calls}/{run.budget.max_tool_calls}</p>
        <div className="subagent-actions">
          <Button type="button" variant="outline" onClick={() => onInspect(run.id)}>查看详情</Button>
          {run.status === 'WAITING' && run.wait_reason === 'USER' && <Button type="button" onClick={() => onAnswer(run.id)}>继续提问</Button>}
          {run.status === 'RUNNING' && <Button type="button" variant="destructive" disabled={busy[run.id]} onClick={() => void stop(run.id)}>停止</Button>}
        </div>
      </article>)}</div>
    </section>)}
  </div>
}
