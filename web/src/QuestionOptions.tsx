import { useMemo } from 'react'
import { Button } from './components/ui/button'
import { parseQuestionOptions } from './questionOptionsParser'

export function QuestionOptions({ question, disabled, onAnswer }: { question: string; disabled?: boolean; onAnswer: (answer: string) => void }) {
  const options = useMemo(() => parseQuestionOptions(question), [question])
  if (options.length < 2) return null
  return <div className="question-options" role="group" aria-label="快速回答选项">
    {options.map((option, index) => <Button key={option.value + index} type="button" variant={option.recommended ? 'primary' : 'outline'} disabled={disabled} onClick={() => onAnswer(option.value)}>{option.label}{option.recommended ? ' · 推荐' : ''}</Button>)}
    <Button type="button" variant="ghost" disabled={disabled} onClick={() => onAnswer('跳过')}>跳过</Button>
  </div>
}
