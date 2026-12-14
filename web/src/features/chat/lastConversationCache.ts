import { accountStorageKey } from '@/shared/lib/storage/accountOwner'
import { readJsonCache, writeJsonCache } from '@/shared/lib/storage/jsonCache'
import { removeAppStorage } from '@/shared/lib/storage/appStorage'
import type { Message } from './types'

// The open conversation's last loaded history, so a cold start shows it at once while
// the history request revalidates it. One conversation only: the one a cold start
// reopens (lastConversationId). Per account: another account signing in on this
// device never sees it.
const CACHE_VERSION = 1
// localStorage holds about 5M UTF-16 units per origin, shared with the conversation
// list. 1M covers over 99% of conversations (prod p99 is about 600KB); a larger one
// is not cached and loads from the network as before.
const MAX_CHARS = 1_000_000

interface CachedConversation {
  account: string
  conversationId: string
  sessionId: string
  messages: Message[]
}

export const readLastConversationMessages = (
  conversationId: string,
  sessionId: string
): Message[] | null => {
  const cached = readJsonCache<CachedConversation>('lastConversationMessages', CACHE_VERSION)
  if (
    cached?.account !== accountStorageKey() ||
    cached.conversationId !== conversationId ||
    cached.sessionId !== sessionId
  )
    return null
  return cached.messages
}

export const writeLastConversationMessages = (
  conversationId: string,
  sessionId: string,
  messages: Message[]
): void => {
  const entry: CachedConversation = {
    account: accountStorageKey(),
    conversationId,
    sessionId,
    messages,
  }
  if (!writeJsonCache('lastConversationMessages', entry, CACHE_VERSION, MAX_CHARS))
    forgetLastConversationMessages()
}

export const forgetLastConversationMessages = (): void =>
  removeAppStorage('lastConversationMessages')
