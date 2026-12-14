import { accountStorageKey } from '@/shared/lib/storage/accountOwner'

// The entries this tab follows a run of, so a reload follows them again: per tab
// (sessionStorage) and per account, like the inbox recovery.
const PREFIX = 'eino_flow_ui:v1:followed_entries:'
const key = () => `${PREFIX}${accountStorageKey()}`

export const clearFollowedEntries = (): void => {
  try {
    for (const storageKey of Object.keys(sessionStorage)) {
      if (storageKey.startsWith(PREFIX)) sessionStorage.removeItem(storageKey)
    }
  } catch {
    return
  }
}

export const readFollowedEntries = (): string[] => {
  try {
    const value = JSON.parse(sessionStorage.getItem(key()) ?? '[]')
    return Array.isArray(value) ? value.filter((id) => typeof id === 'string') : []
  } catch {
    return []
  }
}

export const writeFollowedEntries = (ids: string[]): void => {
  try {
    if (ids.length) sessionStorage.setItem(key(), JSON.stringify(ids))
    else sessionStorage.removeItem(key())
  } catch {
    return
  }
}
