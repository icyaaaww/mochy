import { markContextStart } from '@/features/chat/mappers/sessionMappers'
import type { Message } from '@/features/chat/types'
import { reconcileMessageList } from '@/features/chat/utils/reconcileMessages'
import type { ContextStart } from '@/features/chat/wire'

export const MESSAGE_PAGE_LIMIT = 50

const POSITIVE_INT_RE = /^[1-9]\d*$/

/**
 * Returns the oldest numeric message number (`dbId`, falling back to a purely numeric
 * `sourceMessageId`) in `list`, used as the `before` cursor for loading older pages.
 */
export const oldestMessageNo = (list: readonly Message[]): number | undefined => {
  let oldestDbId: number | undefined
  for (const message of list) {
    if (typeof message.dbId === 'number' && Number.isInteger(message.dbId) && message.dbId > 0) {
      if (oldestDbId === undefined || message.dbId < oldestDbId) oldestDbId = message.dbId
    }
  }
  if (oldestDbId !== undefined) return oldestDbId
  let oldestSource: number | undefined
  for (const message of list) {
    if (message.sourceMessageId && POSITIVE_INT_RE.test(message.sourceMessageId)) {
      const value = Number(message.sourceMessageId)
      if (oldestSource === undefined || value < oldestSource) oldestSource = value
    }
  }
  return oldestSource
}

const findAnchorIndex = (existing: readonly Message[], anchor: Message): number => {
  const byId = existing.findIndex((m) => m.id === anchor.id)
  if (byId >= 0) return byId
  if (anchor.sourceMessageId) {
    const bySource = existing.findIndex((m) => m.sourceMessageId === anchor.sourceMessageId)
    if (bySource >= 0) return bySource
  }
  return -1
}

export interface TailMergeResult {
  messages: Message[]
  replacedAll: boolean
  anchorIndex: number
}

/**
 * Merges a tail page (`!before`) into the already-loaded messages:
 * - When `!hasMore` (complete history returned), reconciles the full list so stale local
 *   prefix rows (optimistic bubbles or rows deleted elsewhere) are dropped.
 * - When `hasMore` and `loaded[0]` exists in `existing`, reconciles only the suffix from
 *   that index so already-loaded older pages stay intact.
 * - Otherwise (fresh load or gap larger than one page), replaces the whole list.
 */
export const mergeTailMessages = (
  existing: Message[],
  loaded: Message[],
  sessionId: string,
  hasMore: boolean,
  contextStart?: ContextStart | null
): TailMergeResult => {
  if (existing.length === 0) {
    return { messages: loaded, replacedAll: true, anchorIndex: -1 }
  }
  if (!hasMore) {
    return {
      messages: reconcileMessageList(existing, loaded, sessionId),
      replacedAll: true,
      anchorIndex: -1,
    }
  }
  const anchor = loaded[0]
  if (!anchor) {
    return {
      messages: reconcileMessageList(existing, loaded, sessionId),
      replacedAll: true,
      anchorIndex: -1,
    }
  }
  const anchorIndex = findAnchorIndex(existing, anchor)
  if (anchorIndex < 0) {
    return {
      messages: reconcileMessageList(existing, loaded, sessionId),
      replacedAll: true,
      anchorIndex: -1,
    }
  }
  const prefix = existing.slice(0, anchorIndex)
  const suffix = reconcileMessageList(existing.slice(anchorIndex), loaded, sessionId)
  const merged = [...prefix, ...suffix]
  markContextStart(merged, contextStart)
  return { messages: merged, replacedAll: false, anchorIndex }
}

/**
 * Prepends an older page ahead of `existing`, deduplicating by `id` / `sourceMessageId`
 * and re-marking the compaction boundary across the combined list.
 */
export const prependOlderMessages = (
  existing: Message[],
  older: Message[],
  contextStart?: ContextStart | null
): { messages: Message[]; added: number } => {
  const existingIds = new Set(existing.map((m) => m.id))
  const existingSourceIds = new Set<string>()
  for (const message of existing) {
    if (message.sourceMessageId) existingSourceIds.add(message.sourceMessageId)
  }
  const deduped = older.filter(
    (m) =>
      !existingIds.has(m.id) && (!m.sourceMessageId || !existingSourceIds.has(m.sourceMessageId))
  )
  const merged = [...deduped, ...existing]
  markContextStart(merged, contextStart)
  return { messages: merged, added: deduped.length }
}
