import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useChat } from './useChat'
import { useChatStore } from '../stores/chatStore'
import { nativeRow } from '../__tests__/nativeRowFixture'

vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(async () => {}),
  streamSessionEvents: vi.fn(async () => {}),
  fetchSessions: vi.fn(async () => ({ sessions: [] })),
  fetchSessionMessages: vi.fn(),
  fetchPendingQuestions: vi.fn(async () => []),
  fetchSessionInbox: vi.fn(async () => ({ items: [] })),
  cancelRun: vi.fn(),
  cancelRunAdmission: vi.fn(async () => {}),
  queueMessage: vi.fn(),
  withdrawQueuedMessage: vi.fn(),
}))

const api = await import('@/features/chat/api/chatApi')

describe('useChat tree_id backfill for deep-linked forked branches', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.mocked(api.fetchSessionMessages).mockReset()
    vi.mocked(api.streamChatMessage).mockReset().mockResolvedValue(undefined)
  })

  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('backfills response.tree_id onto the conversation and chatStore before activity arrives', async () => {
    const branchId = 'branch_fork_deep'
    const treeId = 'tree_root_42'
    vi.mocked(api.fetchSessionMessages).mockResolvedValueOnce({
      tree_id: treeId,
      messages: [
        nativeRow({ no: 10, branch_id: branchId, role: 'user', text: 'original prompt' }),
        nativeRow({ no: 11, parent_no: 10, branch_id: branchId, role: 'assistant', text: 'reply' }),
      ],
    })

    const chat = useChat()
    const store = useChatStore()
    // Deep-link entry before activity snapshot: treeId is still missing.
    chat.conversations.value.push({
      id: branchId,
      sessionId: branchId,
      title: 'Deep-linked fork',
      updatedAt: 1,
      unreadCount: 0,
    })
    chat.activeConversationId.value = branchId

    await chat.loadSessionMessages(branchId, { force: true })

    expect(chat.conversations.value.find((c) => c.id === branchId)?.treeId).toBe(treeId)
    expect(store.treeIdOf(branchId)).toBe(treeId)

    // Forking via editMessage sends threadId = treeId (never branchId).
    const userMsg = chat.messages.value[branchId]![0]!
    await chat.editMessage(branchId, userMsg.id, 'edited prompt', {
      kind: 'temporary',
      chat: false,
      model: 'gpt-4o',
    })
    expect(api.streamChatMessage).toHaveBeenCalledTimes(1)
    expect(vi.mocked(api.streamChatMessage).mock.calls[0]![0].threadId).toBe(treeId)
  })

  it('records response.tree_id in chatStore even when the conversation entry does not exist yet', async () => {
    const branchId = 'branch_unlisted'
    const treeId = 'tree_parent_99'
    vi.mocked(api.fetchSessionMessages).mockResolvedValueOnce({
      tree_id: treeId,
      messages: [nativeRow({ no: 1, branch_id: branchId, role: 'user', text: 'hello' })],
    })

    const chat = useChat()
    const store = useChatStore()
    await chat.loadSessionMessages(branchId, { force: true })

    expect(store.treeIdOf(branchId)).toBe(treeId)
  })
})
