export interface QuestionOption { value: string; label: string; recommended?: boolean }

export function parseQuestionOptions(question: string): QuestionOption[] {
  return question.split(/\r?\n/).flatMap(line => {
    const match = /^\s*(?:\d+[.)]|[-*])\s+(.+?)\s*$/.exec(line)
    if (!match) return []
    const recommended = /[（(]推荐[）)]\s*$/.test(match[1])
    const value = match[1].replace(/[（(]推荐[）)]\s*$/, '').trim()
    return value ? [{ value, label: value, recommended }] : []
  })
}
