export interface QuestionOption { value: string; label: string; recommended?: boolean }

const OPTION_LINE = /^\s*(?:[-*•]\s+)?(?:\*\*)?(?:[（(](?:[A-Za-z]|\d+)[）)](?:\*\*)?\s*|(?:[A-Za-z]|\d+)(?:[、：](?:\*\*)?\s*|[.):](?:\*\*)?\s+))(.+?)\s*$/
const BULLET_LINE = /^\s*[-*•]\s+(.+?)\s*$/

function optionLines(raw: string): string[] {
  const parts = raw.replace(/(?:^|[\s,，;；]+|(?<=[:：?？]))(?=(?:[（(][A-Za-z0-9][）)]|[A-Za-z0-9](?:[.)]\s+|、))\s*\S)/g, '\n').split('\n')
  if (parts.length < 3) return [raw]
  return parts.map(part => part.replace(/[.。]\s*(?:Please (?:reply|choose|select)|请(?:选择|回答|回复)).*$/i, '').replace(/[,，;；。]+$/, ''))
}

export function parseQuestionOptions(question: string): QuestionOption[] {
  return question.split(/\r?\n/).flatMap(optionLines).flatMap(line => {
    const match = OPTION_LINE.exec(line) ?? BULLET_LINE.exec(line)
    if (!match) return []
    const recommended = /[（(]推荐[）)]\s*$/.test(match[1])
    const value = match[1].replace(/[（(]推荐[）)]\s*$/, '').trim()
    return value ? [{ value, label: value, recommended }] : []
  })
}
