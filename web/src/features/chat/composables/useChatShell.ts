import { recordChatActions } from '@/features/experience/actions'
import { provideChatActions } from './chatActions'
import { useConversationSync } from './useConversationSync'
import { useConversationActivity } from './useConversationActivity'
import { computed, onMounted, ref, watch } from 'vue'
import { useNavButton } from '@/shared/composables/useNavButton'
import { useChat, isEphemeralConversationId } from '@/features/chat/composables/useChat'
import { writeAppStorage, removeAppStorage } from '@/shared/lib/storage/appStorage'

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
  // Opening an empty conversation starts no turn: not a recorded action.
  const {
    createConversation,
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
    syncActiveActivity,
    isLoadingMessages,
    isStreaming,
    isConversationStreaming,
    isConversationRunning,
  } = chat

  const activityFeed = useConversationActivity()
  useConversationSync(syncActiveActivity, activityFeed.snapshots)

  const { isExpanded, handleMouseEnter, handleMouseLeave } = useNavButton()
  const showChatSidebar = ref(true)
  const sidebarView = ref<'conversations' | 'cloud-space' | 'containers'>('conversations')

  const setSidebarView = (view: 'conversations' | 'cloud-space' | 'containers') => {
    sidebarView.value = view
  }

  // Persist the open conversation: a cold start reopens it (router/restoreLastConversation)
  // instead of dropping the user on the list. The history cache is independent:
  // leaving for the list keeps it until another conversation replaces it.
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
    createConversation,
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
