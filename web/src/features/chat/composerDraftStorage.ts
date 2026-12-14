import { accountStorageKey } from '@/shared/lib/storage/accountOwner'

// Unsent composer text by conversation, kept across a reload for the same user.
const PREFIX = 'eino_flow_ui:v1:composer_drafts:'
const key = () => `${PREFIX}${accountStorageKey()}`

export const readComposerDrafts = (): Record<string, string> => {
  try {
    const value = JSON.parse(sessionStorage.getItem(key()) ?? 'null')
    return value && typeof value === 'object' && !Array.isArray(value) ? value : {}
  } catch {
    return {}
  }
}

export const writeComposerDrafts = (drafts: Record<string, string>) => {
  try {
    sessionStorage.setItem(key(), JSON.stringify(drafts))
  } catch {
    // The store still holds the drafts for this page.
  }
}

export const clearComposerDrafts = () => {
  try {
    for (const storageKey of Object.keys(sessionStorage)) {
      if (storageKey.startsWith(PREFIX)) sessionStorage.removeItem(storageKey)
    }
  } catch {
    return
  }
}
