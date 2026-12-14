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

const resolveBranchAttachments = vi.fn()
vi.mock('@/features/chat/api/chatApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/chat/api/chatApi')>()),
  resolveBranchAttachments: (...args: unknown[]) => resolveBranchAttachments(...args),
}))

import { useChatShell } from '@/features/chat/composables/useChatShell'
import {
  injectSessionImageRefresh,
  type SessionImageRefreshHost,
} from '@/features/chat/composables/imageRefreshContext'
import { readAppStorage } from '@/shared/lib/storage/appStorage'
import { useChatStore } from '@/features/chat/stores/chatStore'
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

describe('useChatShell — attachment resolution', () => {
  // The shell provides the host; a descendant injects it as the message views do.
  function mountWithChild() {
    let host: SessionImageRefreshHost | undefined
    const Child = defineComponent({
      setup() {
        host = injectSessionImageRefresh()
        return () => h('span')
      },
    })
    const Host = defineComponent({
      setup() {
        useChatShell()
        return () => h(Child)
      },
    })
    mount(Host)
    return () => host!
  }

  beforeEach(() => {
    setActivePinia(createPinia())
    activeConversationId.value = null
    resolveBranchAttachments.mockReset()
  })

  it('resolves references on the named branch, else the open one', async () => {
    const resolved = { 'attachment:/n1/0': { key: 'k', mime: 'image/png', origin_key: 'o' } }
    resolveBranchAttachments.mockResolvedValue(resolved)
    const host = mountWithChild()
    activeConversationId.value = 'branch-open'

    await expect(host().resolveAttachments('branch-1', ['attachment:/n1/0'])).resolves.toEqual(
      resolved
    )
    expect(resolveBranchAttachments).toHaveBeenLastCalledWith('branch-1', ['attachment:/n1/0'])
    await host().resolveAttachments(undefined, ['attachment:/n1/0'])
    expect(resolveBranchAttachments).toHaveBeenLastCalledWith('branch-open', ['attachment:/n1/0'])
  })

  it("resolves a map node's references on the branch it shows, not the entry's", async () => {
    resolveBranchAttachments.mockResolvedValue({})
    const host = mountWithChild()
    useChatStore().showView({ sourceId: 'entry-a', session: 'branch-b', path: [], messages: [] })

    await host().resolveAttachments('entry-a', ['attachment:/n1/0'])
    expect(resolveBranchAttachments).toHaveBeenLastCalledWith('branch-b', ['attachment:/n1/0'])
    await host().resolveAttachments('entry-c', ['attachment:/n1/0'])
    expect(resolveBranchAttachments).toHaveBeenLastCalledWith('entry-c', ['attachment:/n1/0'])
  })

  it('asks the server nothing for no references or a conversation it does not hold', async () => {
    const host = mountWithChild()
    await expect(host().resolveAttachments('branch-1', [])).resolves.toEqual({})
    await expect(
      host().resolveAttachments('capability-demo', ['attachment:/n/0'])
    ).resolves.toEqual({})
    await expect(host().resolveAttachments(null, ['attachment:/n/0'])).resolves.toEqual({})
    expect(resolveBranchAttachments).not.toHaveBeenCalled()
  })

  it('lets a failed request reach the caller', async () => {
    resolveBranchAttachments.mockRejectedValue(new Error('offline'))
    const host = mountWithChild()
    await expect(host().resolveAttachments('branch-1', ['attachment:/n/0'])).rejects.toThrow(
      'offline'
    )
  })
})
