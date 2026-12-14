import { readJsonCache, writeJsonCache } from '@/shared/lib/storage/jsonCache'
import { isEphemeralConversationId } from '@/shared/utils/conversationId'
import type { TreeActivity } from '@/features/chat/wire'
import { branchToConversation } from './mappers/sessionMappers'
import { selectCacheableWindowTrees, type TreeSortKey } from './stores/activityWindow'
import type { Conversation } from './types'

// Stale-while-revalidate cache for the conversation list and top-window tree activity.
// Bump when the persisted shape changes so older entries are discarded instead of seeding
// partial objects. Only real backend sessions are cached — the demo is never persisted,
// and drafts are not entries.
// v4: stores top-window TreeActivity ledger (up to 200 trees with version & branches) and
// windowTail alongside conversations so the very first POST /api/activity/stream sends `known`.
export const CONVERSATION_CACHE_VERSION = 4

export interface ConversationListCache {
  conversations: Conversation[]
  trees: Record<string, TreeActivity>
  windowTail: TreeSortKey | null
}

/** Canonical backend branch entries always have sessionId aligned with id. */
export const normalizeCachedConversation = (conversation: Conversation): Conversation =>
  isEphemeralConversationId(conversation.id) ||
  !conversation.sessionId ||
  conversation.sessionId === conversation.id
    ? conversation
    : { ...conversation, sessionId: conversation.id }

const persistableConversations = (list: Conversation[]): Conversation[] =>
  list.filter((c) => !isEphemeralConversationId(c.id)).map(normalizeCachedConversation)

const isValidWindowTail = (value: unknown): value is TreeSortKey => {
  if (!value || typeof value !== 'object') return false
  const v = value as Record<string, unknown>
  return (
    typeof v.pinned === 'boolean' &&
    typeof v.maxUpdatedAt === 'string' &&
    v.maxUpdatedAt.length === 28 &&
    typeof v.treeId === 'string'
  )
}

const normalizeCachedTrees = (raw: unknown): Record<string, TreeActivity> => {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {}
  const out: Record<string, TreeActivity> = {}
  for (const [treeId, value] of Object.entries(raw as Record<string, unknown>)) {
    if (!value || typeof value !== 'object') continue
    const tree = value as Partial<TreeActivity>
    if (tree.deleted || typeof tree.version !== 'number' || !Array.isArray(tree.branches)) continue
    out[treeId] = { version: tree.version, branches: tree.branches }
  }
  return out
}

const conversationsFromTrees = (trees: Record<string, TreeActivity>): Conversation[] => {
  const list: Conversation[] = []
  for (const tree of Object.values(trees)) {
    for (const branch of tree.branches) list.push(branchToConversation(branch))
  }
  return list
}

export const readConversationListCache = (): ConversationListCache | null => {
  const cached = readJsonCache<Partial<ConversationListCache>>(
    'conversationList',
    CONVERSATION_CACHE_VERSION
  )
  if (!cached || typeof cached !== 'object' || Array.isArray(cached)) return null
  const trees = normalizeCachedTrees(cached.trees)
  const rawConversations = Array.isArray(cached.conversations)
    ? cached.conversations.map(normalizeCachedConversation)
    : []
  const conversations = rawConversations.length ? rawConversations : conversationsFromTrees(trees)
  const windowTail = isValidWindowTail(cached.windowTail) ? cached.windowTail : null
  return { conversations, trees, windowTail }
}

export const writeConversationListCache = (
  list: Conversation[],
  ledger: Record<string, TreeActivity> = {},
  windowTail: TreeSortKey | null = null
): void => {
  const { trees, windowTail: cachedTail } = selectCacheableWindowTrees(ledger, windowTail)
  writeJsonCache<ConversationListCache>(
    'conversationList',
    {
      conversations: persistableConversations(list),
      trees,
      windowTail: cachedTail,
    },
    CONVERSATION_CACHE_VERSION
  )
}

/**
 * Shallow reactive signature for persisted conversation list + top-window tree state.
 * Avoids `deep: true` traversal over hundreds of ledger trees and nested branch payloads.
 */
export const activityCacheSignature = (
  list: readonly Conversation[],
  ledger: Record<string, TreeActivity>,
  windowTail: TreeSortKey | null,
  pageCount: number
): string => {
  const tailKey = windowTail
    ? `${Number(windowTail.pinned)}:${windowTail.maxUpdatedAt}:${windowTail.treeId}`
    : ''
  let sig = `${tailKey}|${pageCount}`
  const seenTrees = new Set<string>()
  for (const c of list) {
    if (isEphemeralConversationId(c.id)) continue
    sig += `;${c.id}|${c.treeId ?? ''}|${c.title}|${Number(!!c.pinned)}|${c.updatedAt}|${c.lastMessage?.content ?? ''}|${c.avatars?.length ?? 0}`
    if (c.treeId && !seenTrees.has(c.treeId)) {
      seenTrees.add(c.treeId)
      const tree = ledger[c.treeId]
      if (tree) sig += `@${tree.version}:${tree.branches.length}`
    }
  }
  return sig
}
