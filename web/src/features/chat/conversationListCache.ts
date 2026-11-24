import { readJsonCache, writeJsonCache } from '@/shared/lib/storage/jsonCache'
import { DEMO_CONVERSATION_ID, isEphemeralConversationId } from '@/shared/utils/conversationId'
import type { Conversation } from './types'

// Stale-while-revalidate cache for the conversation list. Bump when the persisted
// Conversation shape changes so older entries are discarded instead of seeding
// partial objects. Only real backend sessions are cached — demo/local-draft convos
// are never persisted (they are recreated/transient on every load).
// v3: entries are branches (id = session id, with treeId), no longer trees.
export const CONVERSATION_CACHE_VERSION = 3

/** Canonical backend branch entries always have sessionId aligned with id. */
export const normalizeCachedConversation = (conversation: Conversation): Conversation =>
  isEphemeralConversationId(conversation.id) ||
  !conversation.sessionId ||
  conversation.sessionId === conversation.id
    ? conversation
    : { ...conversation, sessionId: conversation.id }

const persistableConversations = (list: Conversation[]): Conversation[] =>
  list
    .filter((c) => !c.id.startsWith('local_') && c.id !== DEMO_CONVERSATION_ID)
    .map(normalizeCachedConversation)

export const readConversationListCache = (): Conversation[] | null => {
  const cached = readJsonCache<Conversation[]>('conversationList', CONVERSATION_CACHE_VERSION)
  return cached ? cached.map(normalizeCachedConversation) : null
}

export const writeConversationListCache = (list: Conversation[]): void => {
  writeJsonCache('conversationList', persistableConversations(list), CONVERSATION_CACHE_VERSION)
}
