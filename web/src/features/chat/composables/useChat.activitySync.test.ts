import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { profile2 } from '@/features/chat/__tests__/profile2'
import { effectScope, ref } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { useChat } from '@/features/chat/composables/useChat'
import { useConversationSync } from '@/features/chat/composables/useConversationSync'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type { NativeMessageRow } from '@/features/chat/wire'
import type { StreamChatCallbacks } from '@/features/chat/api/chatApi'
import { nativeRow } from '@/features/chat/__tests__/nativeRowFixture'

vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(),
  streamSessionEvents: vi.fn(async () => {}),
  fetchSessionMessages: vi.fn(async () => ({ messages: [] })),
  fetchBranchLeaf: vi.fn(async (id: string) => id),
  fetchPendingQuestions: vi.fn(async () => []),
  cancelRun: vi.fn(),
  cancelRunAdmission: vi.fn(async () => {}),
  queueMessage: vi.fn(),
  fetchSessionInbox: vi.fn(async () => ({ items: [] })),
  withdrawQueuedMessage: vi.fn(),
}))
vi.mock('@/features/chat/api/activityApi', () => ({
  fetchActivityPage: vi.fn(async () => ({ activities: {} })),
  fetchActivityTree: vi.fn(async () => ({})),
  setConversationRead: vi.fn(async () => {}),
}))

const api = await import('@/features/chat/api/chatApi')
const streamChat = vi.mocked(api.streamChatMessage)
const fetchHistory = vi.mocked(api.fetchSessionMessages)

// An edit of the first message: session_2 is the new sibling of session_1.
const firstRow = (session: string, content: string, total: number): NativeMessageRow =>
  nativeRow({
    no: session === 'session_1' ? 1 : 3,
    branch_id: session,
    role: 'user',
    text: content,
    created_at: '2026-11-07T00:00:00Z',
    ...(total > 1
      ? {
          siblings: {
            current: session === 'session_1' ? 1 : 2,
            total,
            options: [
              { no: 1, branch_id: 'session_1' },
              { no: 3, branch_id: 'session_2' },
            ],
          },
        }
      : {}),
  })

describe('catching up after a run on a sibling branch', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(console, 'warn').mockImplementation(() => {})
  })
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  // With two server instances the feed's run-end often arrives before the stream's
  // RUN_FINISHED; the stream-end reload then supersedes the catch-up load.
  it('switching back reloads the branch, even when the feed reported the run end first', async () => {
    let edited = false
    const history = (session: string) => ({
      messages:
        session === 'session_1'
          ? [firstRow('session_1', 'original', edited ? 2 : 1)]
          : [firstRow('session_2', 'edited', 2)],
    })
    fetchHistory.mockImplementation(async (session) => history(session))
    let callbacks!: StreamChatCallbacks
    let endStream!: () => void
    streamChat.mockImplementationOnce(
      (_request, cbs) =>
        new Promise<void>((resolve) => {
          callbacks = cbs
          endStream = resolve
        })
    )
    const chat = useChat()
    const store = useChatStore()
    for (const id of ['session_2', 'session_1'])
      chat.conversations.value.push({
        id,
        treeId: 'tree_edit',
        sessionId: id,
        title: 'Edit',
        updatedAt: 1,
        unreadCount: 0,
      })
    const runEnded = (session: string, version: number) => {
      store.activities[session] = {
        version,
        running: false,
        has_unread: false,
        unread_runs: [],
        latest_run: {
          run_id: `run_${session}`,
          session_id: session,
          status: 'succeeded',
          final_message_id: 0,
        },
      }
    }
    runEnded('session_1', 1)
    chat.activeConversationId.value = 'session_1'
    const scope = effectScope()
    scope.run(() => useConversationSync(chat.syncActiveActivity, ref(0)))
    await flushPromises()
    expect(chat.messages.value.session_1?.[0]?.content).toBe('original')
    expect(chat.messages.value.session_1?.[0]?.branch).toBeUndefined()

    // The edit's branch is its own entry and runs there.
    chat.messages.value.session_2 = []
    await chat.selectConversation('session_2')
    const sending = chat.sendMessage({ text: 'edited' })
    await vi.waitFor(() => expect(streamChat).toHaveBeenCalled())
    profile2(callbacks)({
      type: 'RUN_STARTED',
      threadId: 'tree_edit',
      sessionId: 'session_2',
      runId: 'run_session_2',
    })
    edited = true
    // The catch-up load the feed's run-end starts is held until the stream-end load
    // has superseded it.
    let releaseCatchUp: (() => void) | undefined
    fetchHistory.mockImplementationOnce(
      (session) => new Promise((resolve) => (releaseCatchUp = () => resolve(history(session))))
    )
    runEnded('session_2', 2)
    await flushPromises()
    profile2(callbacks)({ type: 'RUN_FINISHED', threadId: 'tree_edit', runId: 'run_session_2' })
    await flushPromises()
    expect(releaseCatchUp).toBeDefined()
    endStream()
    await sending
    await flushPromises()
    releaseCatchUp?.()
    await flushPromises()
    expect(chat.messages.value.session_2?.[0]?.content).toBe('edited')

    // Back on the original branch: memory holds its pre-edit messages, the server
    // knows the sibling now.
    await chat.selectConversation('session_1')
    await flushPromises()
    expect(chat.messages.value.session_1?.[0]?.branch).toMatchObject({ current: 1, total: 2 })
    scope.stop()
  })
})
