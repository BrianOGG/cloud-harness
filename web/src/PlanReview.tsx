import { useState } from 'react'
import type { RunView } from './api'
import { Markdown } from './Markdown'
import { Button } from './components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './components/ui/dialog'
import { Icon } from './Icon'

export function PlanReviewCard({ run, canReview, canRevise, onApprove, onRevise }: {
  run: RunView
  canReview: boolean
  canRevise: boolean
  onApprove: () => void
  onRevise: (feedback: string) => void | Promise<void>
}) {
  const [open, setOpen] = useState(false)
  const [feedback, setFeedback] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const plan = run.final_answer || ''

  async function revise() {
    const text = feedback.trim()
    if (!text || busy) return
    setBusy(true)
    setError('')
    try {
      await onRevise(text)
      setOpen(false)
      setFeedback('')
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '提交计划修改失败')
    } finally {
      setBusy(false)
    }
  }

  return <>
    <section className="plan-review-card" aria-label="计划待评审">
      <div className="plan-review-head">
        <span className="badge"><Icon name="plan" size={13} />计划待评审</span>
        <span className="plan-review-hint">{plan ? '批准后按上方计划实施' : '计划尚未生成'}</span>
      </div>
      <div className="plan-review-actions">
        <Button type="button" variant="ghost" disabled={!plan} onClick={() => setOpen(true)}>查看完整计划</Button>
        <Button type="button" variant="primary" disabled={!canReview || busy} onClick={onApprove}>批准并实施</Button>
      </div>
    </section>
    <Dialog open={open} onOpenChange={next => { if (!busy) setOpen(next) }}>
      <DialogContent className="plan-review-dialog">
        <DialogHeader>
          <div className="flex items-center justify-between gap-2">
            <DialogTitle>评审实施计划</DialogTitle>
            <DialogClose asChild>
              <Button type="button" variant="ghost" size="icon" aria-label="关闭计划评审" title="关闭计划评审" disabled={busy}>
                <Icon name="close" size={16} />
              </Button>
            </DialogClose>
          </div>
          <DialogDescription>批准后将按当前计划实施；提出修改会生成一份新的只读计划，当前草稿不会被消耗。</DialogDescription>
        </DialogHeader>
        <div className="plan-review-document"><Markdown text={plan || '计划尚未生成。'} copyReply /></div>
        <label className="plan-review-feedback">
          <span>修改意见</span>
          <textarea value={feedback} onChange={event => setFeedback(event.target.value)} placeholder="指出需要调整的步骤、风险或验收标准…" rows={5} disabled={busy} />
        </label>
        {error && <p className="text-xs text-destructive" role="alert">{error}</p>}
        <DialogFooter>
          <Button type="button" variant="outline" disabled={busy || !canRevise || !feedback.trim()} onClick={() => void revise()}>{busy ? '提交中…' : '请求修改'}</Button>
          <Button type="button" variant="primary" disabled={busy || !canReview} onClick={() => { setOpen(false); onApprove() }}>批准并实施</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </>
}
