import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { profile2 } from '@/features/chat/__tests__/profile2'
import { createPinia, setActivePinia } from 'pinia'
import type { StreamChatCallbacks } from '@/features/chat/api/chatApi'
import type { TurnInput } from '@/features/chat/wire'

vi.mock('@/features/chat/api/chatApi', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/chat/api/chatApi')>()),
  streamChatMessage: vi.fn(),
  streamSessionEvents: vi.fn(),
  fetchSessionMessages: vi.fn(),
  fetchPendingQuestions: vi.fn(),
  fetchSessionInbox: vi.fn(),
  queueMessage: vi.fn(),
  withdrawQueuedMessage: vi.fn(),
}))

import { useChat } from './useChat'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { nativeRow } from '@/features/chat/__tests__/nativeRowFixture'

const api = await import('@/features/chat/api/chatApi')
const streamChat = vi.mocked(api.streamChatMessage)
const fetchMessages = vi.mocked(api.fetchSessionMessages)
const fetchPendingQuestions = vi.mocked(api.fetchPendingQuestions)
const fetchSessionInbox = vi.mocked(api.fetchSessionInbox)

const HASH_A = 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa'
const HASH_B = 'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb'

describe('useChat instructions_hash tracking', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchPendingQuestions.mockResolvedValue([])
    fetchSessionInbox.mockResolvedValue({ items: [] })
    fetchMessages.mockResolvedValue({ messages: [] })
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('stores instructions_hash from GET /api/branches/{id}/messages and clears it when absent', async () => {
    const store = useChatStore()
    const { conversations, loadSessionMessages } = useChat()
    conversations.value.push({ id: 'sess_1', title: 'Test', updatedAt: 0, unreadCount: 0 })

    fetchMessages.mockResolvedValueOnce({
      messages: [nativeRow({ no: 1, role: 'user', text: 'hi', branch_id: 'sess_1' })],
      instructions_hash: HASH_A,
      epoch_has_memory: true,
    })
    await loadSessionMessages('sess_1', { force: true })
    expect(store.contextStates['sess_1']).toEqual({
      instructionsHash: HASH_A,
      epochHasMemory: true,
    })

    fetchMessages.mockResolvedValueOnce({
      messages: [nativeRow({ no: 1, role: 'user', text: 'hi', branch_id: 'sess_1' })],
      instructions_hash: HASH_A,
    })
    await loadSessionMessages('sess_1', { force: true })
    expect(store.contextStates['sess_1']).toEqual({
      instructionsHash: HASH_A,
      epochHasMemory: false,
    })

    fetchMessages.mockResolvedValueOnce({
      messages: [nativeRow({ no: 1, role: 'user', text: 'hi', branch_id: 'sess_1' })],
    })
    await loadSessionMessages('sess_1', { force: true })
    expect(store.contextStates['sess_1']).toBeUndefined()
  })

  it('updates instructions_hash live on CUSTOM context_state stream event before run completes', async () => {
    const store = useChatStore()
    const { conversations, activeConversationId, sendMessage } = useChat()
    conversations.value.push({ id: 'sess_live', title: 'Live', updatedAt: 0, unreadCount: 0 })
    activeConversationId.value = 'sess_live'
    store.setContextState('sess_live', { instructionsHash: HASH_A, epochHasMemory: false })

    let markEmitted!: () => void
    const emitted = new Promise<void>((resolve) => {
      markEmitted = resolve
    })
    let releaseStream!: () => void
    const streamHold = new Promise<void>((resolve) => {
      releaseStream = resolve
    })

    streamChat.mockImplementationOnce(
      async (_request: TurnInput, callbacks: StreamChatCallbacks) => {
        profile2(callbacks)({
          type: 'RUN_STARTED',
          threadId: 'tree_live',
          sessionId: 'sess_live',
          runId: 'run_1',
        })
        profile2(callbacks)({
          type: 'CUSTOM',
          name: 'context_state',
          value: { instructions_hash: HASH_B, epoch_has_memory: true },
        })
        markEmitted()
        await streamHold
        profile2(callbacks)({ type: 'RUN_FINISHED', threadId: 'sess_live', runId: 'run_1' })
        callbacks.onDone?.()
      }
    )

    fetchMessages.mockResolvedValue({
      messages: [nativeRow({ no: 1, role: 'user', text: 'next', branch_id: 'sess_live' })],
      instructions_hash: HASH_B,
      epoch_has_memory: true,
    })

    const sendPromise = sendMessage({ text: 'next' })
    await emitted
    expect(store.contextStates['sess_live']).toEqual({
      instructionsHash: HASH_B,
      epochHasMemory: true,
    })

    releaseStream()
    await sendPromise
    expect(store.contextStates['sess_live']).toEqual({
      instructionsHash: HASH_B,
      epochHasMemory: true,
    })
  })
})
