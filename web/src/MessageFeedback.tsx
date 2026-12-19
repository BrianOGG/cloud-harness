import { useState } from 'react'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from './components/ui/dialog'
import { Button } from './components/ui/button'
import { Icon } from './Icon'
import { useToast } from './components/ui/toastContext'

const KEY = 'cloud-harness.web-message-feedback'
type Rating = 'up' | 'down'
interface FeedbackRecord { rating: Rating; category: string; note: string; at: string }

function readSaved(runId: string, messageId?: string): FeedbackRecord | null {
  try { const all = JSON.parse(localStorage.getItem(KEY) || '{}') as Record<string, FeedbackRecord>; return all[runId + ':' + (messageId || '')] || null } catch { return null }
}

export function MessageFeedback({ runId, messageId }: { runId: string; messageId?: string }) {
  const toast = useToast()
  const [open, setOpen] = useState(false)
  const [rating, setRating] = useState<Rating>('up')
  const [category, setCategory] = useState('不准确')
  const [note, setNote] = useState('')
  const [saved, setSaved] = useState<FeedbackRecord | null>(() => readSaved(runId, messageId))
  function choose(next: Rating) {
    setRating(next)
    setCategory(next === 'up' ? '有帮助' : '不准确')
    setNote('')
    setOpen(true)
  }
  function submit() {
    const record: FeedbackRecord = { rating, category, note: note.trim(), at: new Date().toISOString() }
    try {
      const all = JSON.parse(localStorage.getItem(KEY) || '{}') as Record<string, FeedbackRecord>
      all[runId + ':' + (messageId || '')] = record
      const recent = Object.entries(all).sort(([, a], [, b]) => b.at.localeCompare(a.at)).slice(0, 500)
      localStorage.setItem(KEY, JSON.stringify(Object.fromEntries(recent)))
      setSaved(record)
      setOpen(false)
      toast.show('感谢反馈，已记录')
    } catch { toast.show('反馈保存失败，请稍后重试', { tone: 'error' }) }
  }
  return <>
    <button type="button" className="icon-button" aria-label="回答有帮助" aria-pressed={saved?.rating === 'up'} title="回答有帮助" onClick={() => choose('up')}><Icon name="thumb-up" size={15} /></button>
    <button type="button" className="icon-button" aria-label="回答需要改进" aria-pressed={saved?.rating === 'down'} title="回答需要改进" onClick={() => choose('down')}><Icon name="thumb-down" size={15} /></button>
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogContent className="feedback-dialog">
        <DialogHeader><DialogTitle>回答反馈</DialogTitle><DialogDescription>反馈仅保存在当前浏览器，不会改变模型输入或运行记录。</DialogDescription></DialogHeader>
        <div className="feedback-categories" role="group" aria-label="反馈分类">
          {(rating === 'up' ? ['有帮助', '清晰易读', '细节完整'] : ['不准确', '不完整', '风格不佳', '其他']).map(item => <Button key={item} type="button" variant={category === item ? 'primary' : 'outline'} onClick={() => setCategory(item)}>{item}</Button>)}
        </div>
        <textarea aria-label="补充说明" value={note} onChange={event => setNote(event.target.value)} rows={4} placeholder="可选：描述具体问题或建议" />
        <DialogFooter><Button type="button" variant="outline" onClick={() => setOpen(false)}>取消</Button><Button type="button" onClick={submit}>提交反馈</Button></DialogFooter>
      </DialogContent>
    </Dialog>
  </>
}
