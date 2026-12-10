import { onScopeDispose, watch } from 'vue'
import {
  activityCacheSignature,
  readConversationListCache,
  writeConversationListCache,
} from '@/features/chat/conversationListCache'
import {
  createLocalDemoConversations,
  createLocalDemoMessages,
} from '@/features/chat/demoConversation'
import type { useChatStore } from '@/features/chat/stores/chatStore'
import { debounce } from '@/shared/lib/debounce'

/**
 * Hydrates the chat store from v4 local cache on cold start and mirrors top-window
 * conversation and tree-version changes back to storage without deep reactive traversal.
 */
export function useConversationListCache(chatStore: ReturnType<typeof useChatStore>) {
  const cachedList = readConversationListCache()
  chatStore.hydrate(
    cachedList?.conversations.length
      ? [...cachedList.conversations, ...createLocalDemoConversations()]
      : createLocalDemoConversations(),
    createLocalDemoMessages(),
    cachedList ? { trees: cachedList.trees, windowTail: cachedList.windowTail } : undefined
  )

  const writeNow = () => {
    writeConversationListCache(
      chatStore.conversations,
      chatStore.treeActivities,
      chatStore.activityWindowTail
    )
  }
  const persistDebounced = debounce(writeNow, 300)

  watch(
    () =>
      activityCacheSignature(
        chatStore.conversations,
        chatStore.treeActivities,
        chatStore.activityWindowTail,
        chatStore.activityPageCount
      ),
    persistDebounced
  )

  // Cancel any queued write on teardown so a logout (which clears the cache) can't be
  // undone by a pending debounce firing afterwards and re-seeding the next user's list.
  // failSilently: useChat runs inside component setup in production, but several
  // unit tests call it bare (no active scope) — don't warn there.
  onScopeDispose(() => persistDebounced.cancel(), true)

  const flushConversationCache = () => {
    persistDebounced.cancel()
    writeNow()
  }

  return { flushConversationCache }
}
