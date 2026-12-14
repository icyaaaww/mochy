import { recordChatActions } from '@/features/experience/actions'
import { provideChatActions } from './chatActions'
import { useConversationSync } from './useConversationSync'
import { useConversationActivity } from './useConversationActivity'
import { provideSessionImageRefresh } from './imageRefreshContext'
import { provideChatPagination } from './chatPaginationContext'
import { computed, onMounted, ref, watch } from 'vue'
import { useNavButton } from '@/shared/composables/useNavButton'
import { useChat, isEphemeralConversationId } from '@/features/chat/composables/useChat'
import { writeAppStorage, removeAppStorage } from '@/shared/lib/storage/appStorage'
import { resolveBranchAttachments } from '@/features/chat/api/chatApi'
import { useChatStore } from '@/features/chat/stores/chatStore'

export function useChatShell() {
  const chat = useChat()
  // The UI and the replayer share this one recorded instance; the shell's
  // descendants (queue controls, question cards) inject it.
  const actions = recordChatActions(chat)
  provideChatActions(actions)
  const {
    sendMessage,
    regenerateMessage,
    continueRun,
    editMessage,
    switchMessageBranch,
    selectMapTarget,
    stopStreaming,
  } = actions
  const {
    conversations,
    activities,
    messages,
    displayMessages,
    activeConversationId,
    pinConversation,
    markConversationRead,
    deleteConversation,
    selectConversation,
    loadSessions,
    loadMoreSessions,
    loadOlderMessages,
    syncActiveActivity,
    isLoadingMessages,
    isStreaming,
    isConversationStreaming,
    isConversationRunning,
  } = chat

  const chatStore = useChatStore()
  const activityFeed = useConversationActivity()
  useConversationSync(syncActiveActivity, activityFeed.snapshots)
  const onServer = (id?: string | null) => {
    const target = id ?? activeConversationId.value
    return target && !isEphemeralConversationId(target) ? target : undefined
  }
  const refreshes = ref(0)
  const refreshSessionImages = async (id?: string | null) => {
    refreshes.value++
    const target = onServer(id)
    if (target) await chat.loadSessionMessages(target, { force: true })
  }
  // On the branch the entry shows: a map node's view shows a path on another branch of
  // its tree, whose replies may name only what that branch holds, never a sibling's.
  const resolveAttachments = async (id: string | null | undefined, refs: readonly string[]) => {
    const target = onServer(id)
    const branch = target && (chatStore.viewOf(target)?.session ?? target)
    return branch && refs.length > 0 ? resolveBranchAttachments(branch, refs) : {}
  }
  provideSessionImageRefresh({ refreshSessionImages, refreshes, resolveAttachments })
  provideChatPagination({ loadMoreSessions, loadOlderMessages })

  const { isExpanded, handleMouseEnter, handleMouseLeave } = useNavButton()
  const showChatSidebar = ref(true)
  const sidebarView = ref<'conversations' | 'cloud-space' | 'containers'>('conversations')

  const setSidebarView = (view: 'conversations' | 'cloud-space' | 'containers') => {
    sidebarView.value = view
  }

  // Persist the open conversation: a cold start reopens it (router/restoreLastConversation)
  // instead of dropping the user on the list. A draft, or the demo, is not reopened.
  // The history cache is independent: leaving for the list keeps it until another
  // conversation replaces it.
  watch(activeConversationId, (id) => {
    if (id && !isEphemeralConversationId(id)) {
      writeAppStorage('lastConversationId', id)
    } else {
      removeAppStorage('lastConversationId')
    }
  })

  onMounted(() => void loadSessions())

  const activeConversation = computed(() =>
    conversations.value.find((conversation) => conversation.id === activeConversationId.value)
  )

  const currentMessages = computed(() => {
    if (!activeConversationId.value) return []
    return displayMessages(activeConversationId.value) ?? []
  })

  const toggleSidebar = () => {
    showChatSidebar.value = !showChatSidebar.value
  }

  return {
    conversations,
    activities,
    messages,
    displayMessages,
    activeConversationId,
    sendMessage,
    regenerateMessage,
    continueRun,
    editMessage,
    switchMessageBranch,
    selectMapTarget,
    pinConversation,
    markConversationRead,
    deleteConversation,
    // Exposed so ChatLayout's useConversationRoute can drive route → store sync.
    selectConversation,
    isLoadingMessages,
    isStreaming,
    isConversationStreaming,
    isConversationRunning,
    stopStreaming,
    isExpanded,
    handleMouseEnter,
    handleMouseLeave,
    showChatSidebar,
    sidebarView,
    setSidebarView,
    activityFeed,
    activeConversation,
    currentMessages,
    toggleSidebar,
  }
}
