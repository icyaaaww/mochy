import { fetchActivityPage, fetchActivityTree } from '@/features/chat/api/activityApi'
import { fetchSessionMessages } from '@/features/chat/api/chatApi'
import { mapBranchHistoryMessages } from '@/features/chat/mappers/sessionMappers'
import { ACTIVITY_PAGE_LIMIT } from '@/features/chat/stores/activityWindow'
import type { useChatStore } from '@/features/chat/stores/chatStore'
import {
  MESSAGE_PAGE_LIMIT,
  oldestMessageNo,
  prependOlderMessages,
} from '@/features/chat/utils/messagePagination'
import { isEphemeralConversationId } from '@/shared/utils/conversationId'

export function createChatPagination(
  chatStore: ReturnType<typeof useChatStore>,
  isDisposed: () => boolean
) {
  let loadingMorePromise: Promise<void> | null = null
  const inFlightTrees = new Map<string, Promise<void>>()

  const loadMoreSessions = (): Promise<void> => {
    if (loadingMorePromise) return loadingMorePromise
    const cursor = chatStore.activityNextCursor
    if (!chatStore.hasMoreActivities || !cursor) {
      return Promise.resolve()
    }
    const base = chatStore.treeVersions()
    chatStore.isLoadingMoreActivities = true
    const task = fetchActivityPage({ limit: ACTIVITY_PAGE_LIMIT, after: cursor })
      .then((page) => {
        if (isDisposed() || chatStore.activityNextCursor !== cursor) return
        chatStore.applyActivityPage(
          page.activities,
          { nextCursor: page.nextCursor, isHead: false },
          base
        )
      })
      .catch((error) => {
        console.warn('Failed to load more sessions:', error)
      })
      .finally(() => {
        chatStore.isLoadingMoreActivities = false
        if (loadingMorePromise === task) loadingMorePromise = null
      })
    loadingMorePromise = task
    return task
  }

  const loadOlderMessages = async (conversationId: string): Promise<boolean> => {
    if (!conversationId || isEphemeralConversationId(conversationId)) return false
    if (!chatStore.hasMoreMessages[conversationId]) return false
    if (chatStore.loadingOlderMessages[conversationId]) return false
    const existing = chatStore.messages[conversationId] ?? []
    const before = oldestMessageNo(existing)
    if (!before) {
      chatStore.hasMoreMessages[conversationId] = false
      return false
    }
    const anchor = existing[0]
    const anchorId = anchor?.id
    const anchorDbId = anchor?.dbId
    const conv = chatStore.conversations.find((c) => c.id === conversationId)
    const sessionId = conv?.sessionId || conversationId
    const selectedSession = conv?.sessionId
    chatStore.loadingOlderMessages[conversationId] = true
    try {
      const response = await fetchSessionMessages(sessionId, {
        limit: MESSAGE_PAGE_LIMIT,
        before,
      })
      if (
        isDisposed() ||
        chatStore.deletedConversationIds.has(conversationId) ||
        conv?.sessionId !== selectedSession
      ) {
        return false
      }
      const current = chatStore.messages[conversationId] ?? []
      const currentFirst = current[0]
      if (!currentFirst || currentFirst.id !== anchorId || currentFirst.dbId !== anchorDbId) {
        return false
      }
      const older = mapBranchHistoryMessages(response, conversationId)
      const { messages: merged, added } = prependOlderMessages(
        current,
        older,
        response.context_start
      )
      chatStore.messages[conversationId] = merged
      chatStore.hasMoreMessages[conversationId] = Boolean(response.more)
      return added > 0
    } catch (error) {
      console.warn(`Failed to load older messages for session ${sessionId}:`, error)
      return false
    } finally {
      chatStore.loadingOlderMessages[conversationId] = false
    }
  }

  const hydrateTree = (treeId: string | undefined): Promise<void> => {
    if (!treeId) return Promise.resolve()
    const existing = inFlightTrees.get(treeId)
    if (existing) return existing
    const task = fetchActivityTree(treeId)
      .then((snapshot) => {
        if (!isDisposed()) chatStore.applyActivities(snapshot)
      })
      .catch((error) => {
        console.warn(`Failed to hydrate activity tree ${treeId}:`, error)
      })
      .finally(() => {
        if (inFlightTrees.get(treeId) === task) inFlightTrees.delete(treeId)
      })
    inFlightTrees.set(treeId, task)
    return task
  }

  return { loadMoreSessions, loadOlderMessages, hydrateTree }
}
