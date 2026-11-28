import { readJsonCache } from '@/shared/lib/storage/jsonCache'

// The new-conversation drafts holding unsent text, kept across a reload for the
// same user. Their text is the composer's own (composerDraftStorage).
const PREFIX = 'eino_flow_ui:v1:new_chat_drafts:'
const key = () => `${PREFIX}${readJsonCache<{ sub: string }>('authUser')?.sub ?? 'anonymous'}`

export interface StoredDraft {
  key: string
  listedAt: number
}

const isStoredDraft = (value: unknown): value is StoredDraft =>
  !!value &&
  typeof (value as StoredDraft).key === 'string' &&
  typeof (value as StoredDraft).listedAt === 'number'

export const readStoredDrafts = (): StoredDraft[] => {
  try {
    const value: unknown = JSON.parse(sessionStorage.getItem(key()) ?? 'null')
    return Array.isArray(value) ? value.filter(isStoredDraft) : []
  } catch {
    return []
  }
}

export const writeStoredDrafts = (drafts: StoredDraft[]) => {
  try {
    sessionStorage.setItem(key(), JSON.stringify(drafts))
  } catch {
    // The store still holds the drafts for this page.
  }
}

export const clearStoredDrafts = () => {
  try {
    for (const storageKey of Object.keys(sessionStorage)) {
      if (storageKey.startsWith(PREFIX)) sessionStorage.removeItem(storageKey)
    }
  } catch {
    return
  }
}
