import { readJsonCache } from '@/shared/lib/storage/jsonCache'
import type { ImageAttachment, QueuedInput } from '@/features/chat/types'

interface InboxRecovery {
  queued: Record<string, QueuedInput[]>
  restores: Record<string, { text: string; attachments?: ImageAttachment[] }[]>
  settled: [string, [number, 'delivered' | 'withdrawn'][]][]
  drafts?: Record<string, { text: string; attachments?: ImageAttachment[] }>
}

const PREFIX = 'eino_flow_ui:v1:inbox_recovery:'
const key = () => `${PREFIX}${readJsonCache<{ sub: string }>('authUser')?.sub ?? 'anonymous'}`

export const clearInboxRecovery = () => {
  try {
    for (const storageKey of Object.keys(sessionStorage)) {
      if (storageKey.startsWith(PREFIX)) sessionStorage.removeItem(storageKey)
    }
  } catch {
    return
  }
}

export const readInboxRecovery = (): InboxRecovery | undefined => {
  try {
    const raw = sessionStorage.getItem(key())
    if (!raw) return undefined
    const value = JSON.parse(raw) as InboxRecovery
    if (!value.queued || !value.restores || !Array.isArray(value.settled)) return undefined
    for (const items of Object.values(value.queued)) {
      for (const item of items) {
        if (item.status !== 'queued' && item.status !== 'delivered') item.status = 'uncertain'
        item.changing = undefined
      }
    }
    return value
  } catch {
    return undefined
  }
}

export const writeInboxRecovery = (value: InboxRecovery): boolean => {
  try {
    sessionStorage.setItem(
      key(),
      JSON.stringify(value, (field, item) =>
        field === 'url' && typeof item === 'string' && item.startsWith('blob:') ? undefined : item
      )
    )
    return true
  } catch {
    return false
  }
}
