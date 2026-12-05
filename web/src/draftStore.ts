import type { DraftContext } from './composerAttachments'

export const DRAFTS_KEY = 'cloud-harness.web-drafts'
export const DRAFT_CONTEXTS_KEY = 'cloud-harness.web-draft-contexts'

type StoredContext = Omit<DraftContext, 'images'>

export function loadDraftContexts(): Record<string, DraftContext> {
  try {
    const value = JSON.parse(localStorage.getItem(DRAFT_CONTEXTS_KEY) || '{}') as Record<string, StoredContext>
    return Object.fromEntries(Object.entries(value).map(([key, context]) => [key, {
      files: Array.isArray(context?.files) ? context.files.filter((path): path is string => typeof path === 'string') : [],
      images: [],
      plan: Boolean(context?.plan),
    }]))
  } catch {
    return {}
  }
}

export function saveDraftContexts(contexts: Record<string, DraftContext>): void {
  try {
    const value = Object.fromEntries(Object.entries(contexts).map(([key, context]) => [key, {
      files: context.files,
      plan: context.plan,
    }]))
    localStorage.setItem(DRAFT_CONTEXTS_KEY, JSON.stringify(value))
  } catch {
    // Draft persistence is best-effort; quota failures must not block typing.
  }
}
