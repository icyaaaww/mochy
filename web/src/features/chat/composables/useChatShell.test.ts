import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import type { Conversation } from '@/features/chat/types'

// useChatShell delegates all chat behavior to useChat; we mock it so the tests
// exercise ONLY the shell's contract for the open conversation: it is persisted, with
// its cached history, for a cold start to reopen (router/restoreLastConversation).
const activeConversationId = ref<string | null>(null)
const conversations = ref<Conversation[]>([])
const selectConversation = vi.fn(async (id: string) => {
  activeConversationId.value = id
})
const loadSessions = vi.fn(async () => {})

vi.mock('./useConversationActivity', () => ({
  useConversationActivity: () => ({ state: ref('syncing'), snapshots: ref(0), sync: vi.fn() }),
}))

vi.mock('@/features/chat/composables/useChat', () => ({
  useChat: () => ({
    conversations,
    messages: ref({}),
    displayMessages: () => undefined,
    activeConversationId,
    sendMessage: vi.fn(),
    selectConversation,
    loadSessions,
    syncActiveActivity: vi.fn().mockResolvedValue(false),
    isStreaming: ref(false),
    stopStreaming: vi.fn(),
  }),
  // useChatShell imports this helper from the same module; keep the real logic.
  isEphemeralConversationId: (id: string) => id === 'capability-demo',
}))

import { useChatShell } from '@/features/chat/composables/useChatShell'
import { readAppStorage } from '@/shared/lib/storage/appStorage'
import {
  readLastConversationMessages,
  writeLastConversationMessages,
} from '@/features/chat/lastConversationCache'

// Mount a throwaway host so onMounted (where the list loads) fires, and expose the API.
function mountShell() {
  let api!: ReturnType<typeof useChatShell>
  const Host = defineComponent({
    setup() {
      api = useChatShell()
      return () => h('div')
    },
  })
  const wrapper = mount(Host)
  return { wrapper, getApi: () => api }
}

describe('useChatShell — open conversation', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    activeConversationId.value = null
    conversations.value = []
    selectConversation.mockClear()
    loadSessions.mockClear()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('persists the active conversation id when a real session is opened', async () => {
    mountShell()
    await flushPromises()

    activeConversationId.value = 'session-123'
    await nextTick()

    expect(readAppStorage('lastConversationId')).toBe('session-123')
  })

  it('does not persist a draft (no conversation is active) or the demo', async () => {
    mountShell()
    await flushPromises()

    activeConversationId.value = 'session-123'
    await nextTick()
    // A draft opening clears the active conversation.
    activeConversationId.value = null
    await nextTick()
    expect(readAppStorage('lastConversationId')).toBeNull()

    activeConversationId.value = 'capability-demo'
    await nextTick()
    expect(readAppStorage('lastConversationId')).toBeNull()
  })

  it('remembers the list destination without clearing the last conversation history', async () => {
    mountShell()
    await flushPromises()

    activeConversationId.value = 'session-123'
    await nextTick()
    writeLastConversationMessages('session-123', 'session-123', [])
    expect(readAppStorage('lastConversationId')).toBe('session-123')

    activeConversationId.value = null
    await nextTick()
    expect(readAppStorage('lastConversationId')).toBeNull()
    expect(readLastConversationMessages('session-123', 'session-123')).toEqual([])
  })

  it('loads the list on mount and opens nothing itself', async () => {
    mountShell()
    await flushPromises()

    expect(loadSessions).toHaveBeenCalledTimes(1)
    expect(selectConversation).not.toHaveBeenCalled()
    expect(activeConversationId.value).toBeNull()
  })
})
