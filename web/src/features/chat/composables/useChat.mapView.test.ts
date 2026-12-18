import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, type EffectScope } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { useChat } from '@/features/chat/composables/useChat'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { CONVERSATION_CACHE_VERSION } from '@/features/chat/conversationListCache'
import { writeJsonCache } from '@/shared/lib/storage/jsonCache'
import type { TurnInput, SessionMessagesResponse } from '@/features/chat/wire'
import { nativeRow } from '@/features/chat/__tests__/nativeRowFixture'

vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(async () => {}),
  streamSessionEvents: vi.fn(async () => {}),
  fetchSessionMessages: vi.fn(async () => ({ messages: [] })),
  fetchBranchLeaf: vi.fn(async (id: string) => id),
  fetchPendingQuestions: vi.fn(async () => []),
  setSessionPinned: vi.fn(async () => {}),
  deleteSession: vi.fn(async () => {}),
  cancelRun: vi.fn(async () => ({ status: 'cancelled' })),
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
const fetchLeaf = vi.mocked(api.fetchBranchLeaf)
const cancelRun = vi.mocked(api.cancelRun)

const deferred = <T>() => {
  let resolve!: (value: T) => void
  let reject!: (error: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

const rowsFor = (branchId: string, extras: Array<{ no: number; text: string }> = []) => [
  nativeRow({
    no: 101,
    branch_id: branchId,
    role: 'user',
    text: 'original question',
    created_at: '2026-10-01T00:00:01Z',
  }),
  nativeRow({
    no: 102,
    parent_no: 101,
    branch_id: branchId,
    role: 'assistant',
    text: `answer on ${branchId}`,
    created_at: '2026-10-01T00:00:02Z',
  }),
  ...extras.map((item) =>
    nativeRow({
      no: item.no,
      parent_no: item.no - 1,
      branch_id: branchId,
      role: 'assistant',
      text: item.text,
      created_at: '2026-10-01T00:00:03Z',
    })
  ),
]

describe('useChat historical map views and selection guards', () => {
  const scopes: EffectScope[] = []

  const mountChat = () => {
    const scope = effectScope()
    scopes.push(scope)
    const chat = scope.run(() => useChat())
    if (!chat) throw new Error('useChat did not initialize')
    return { chat, store: useChatStore(), scope }
  }

  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    sessionStorage.clear()
    vi.clearAllMocks()
    fetchHistory.mockResolvedValue({ messages: [] })
    fetchLeaf.mockImplementation(async (id: string) => id)
    streamChat.mockResolvedValue(undefined)
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.spyOn(console, 'warn').mockImplementation(() => {})
  })

  afterEach(() => {
    while (scopes.length) scopes.pop()?.stop()
    vi.useRealTimers()
    vi.restoreAllMocks()
    localStorage.clear()
    sessionStorage.clear()
  })

  it('keeps canonical branch A across sibling map view, list, reload, reopen, and send', async () => {
    vi.useFakeTimers()
    const sent: TurnInput[] = []
    streamChat.mockImplementation(async (request) => {
      sent.push(request)
    })

    const { chat: first, store: firstStore, scope } = mountChat()
    first.conversations.value.unshift({
      id: 'A',
      treeId: 'tree_1',
      sessionId: 'A',
      title: 'Branch A',
      updatedAt: 1000,
      unreadCount: 0,
    })
    fetchHistory.mockResolvedValueOnce({
      instructions_hash: 'hash-a',
      messages: rowsFor('A'),
    })
    await first.selectConversation('A')
    vi.advanceTimersByTime(350)

    const prefix = (first.messages.value.A ?? []).slice(0, 1)
    first.selectMapTarget('A', {
      sessionId: 'B',
      messages: prefix,
      anchor: 101,
      branch: true,
    })

    // Historical selection lives only in the overlay view; canonical state stays on A.
    expect(first.displayMessages('A')?.map((m) => m.dbId)).toEqual([101])
    expect(first.conversations.value.find((c) => c.id === 'A')?.sessionId).toBe('A')
    expect(first.messages.value.A?.map((m) => m.dbId)).toEqual([101, 102])
    expect(firstStore.contextStates.A?.instructionsHash).toBe('hash-a')

    // Go back to the list and flush cache persistence, then simulate a full page reload.
    first.activeConversationId.value = null
    vi.advanceTimersByTime(350)
    scope.stop()

    setActivePinia(createPinia())
    const { chat: reloaded } = mountChat()
    expect(reloaded.conversations.value.find((c) => c.id === 'A')?.sessionId).toBe('A')

    fetchHistory.mockClear()
    fetchHistory.mockResolvedValueOnce({
      instructions_hash: 'hash-a',
      messages: rowsFor('A'),
    })
    await reloaded.selectConversation('A')
    expect(fetchHistory).toHaveBeenCalledWith('A', { limit: 50 })

    await reloaded.sendMessage({ text: 'continue branch A' })
    expect(sent).toHaveLength(1)
    expect(sent[0]?.sessionId).toBe('A')
    expect(sent[0]?.branchParentMessageId).toBeUndefined()
    expect(sent[0]?.branchFromRoot).toBeUndefined()
  })

  it('normalizes stale cached conversationList entries whose sessionId diverged from id', async () => {
    const sent: TurnInput[] = []
    streamChat.mockImplementation(async (request) => {
      sent.push(request)
    })
    writeJsonCache(
      'conversationList',
      {
        conversations: [
          {
            id: 'A',
            treeId: 'tree_1',
            sessionId: 'B',
            title: 'Stale cache entry',
            updatedAt: 1000,
            unreadCount: 0,
          },
        ],
        trees: {},
        windowTail: null,
      },
      CONVERSATION_CACHE_VERSION
    )

    const { chat } = mountChat()
    expect(chat.conversations.value.find((c) => c.id === 'A')?.sessionId).toBe('A')

    fetchHistory.mockResolvedValueOnce({ messages: rowsFor('A') })
    await chat.selectConversation('A')
    expect(fetchHistory).toHaveBeenCalledWith('A', { limit: 50 })

    await chat.sendMessage({ text: 'canonical follow-up' })
    expect(sent[0]?.sessionId).toBe('A')
    expect(sent[0]?.branchParentMessageId).toBeUndefined()
  })

  it('preserves canonical messages and instructionsHash when restore fails, and retries on reopen and sync', async () => {
    const { chat, store } = mountChat()
    chat.conversations.value.unshift({
      id: 'A',
      treeId: 'tree_1',
      sessionId: 'A',
      title: 'Branch A',
      updatedAt: 1000,
      unreadCount: 0,
    })
    store.activities.A = {
      version: 1,
      running: false,
      has_unread: false,
      unread_runs: [],
      latest_run: {
        run_id: 'run-a',
        session_id: 'A',
        status: 'succeeded',
        final_message_id: 102,
      },
    }
    fetchHistory.mockResolvedValueOnce({
      instructions_hash: 'hash-a',
      messages: rowsFor('A'),
    })
    await chat.selectConversation('A')
    expect(chat.messages.value.A?.map((m) => m.dbId)).toEqual([101, 102])
    expect(store.contextStates.A?.instructionsHash).toBe('hash-a')

    chat.selectMapTarget('A', {
      sessionId: 'B',
      messages: (chat.messages.value.A ?? []).slice(0, 1),
      anchor: 101,
      branch: true,
    })

    // Leaving the map node while offline fails the refresh, but canonical list and hash remain.
    fetchHistory.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    await chat.switchMessageBranch('A', 'A')
    expect(store.viewOf('A')).toBeUndefined()
    expect(chat.displayMessages('A')?.map((m) => m.dbId)).toEqual([101, 102])
    expect(chat.messages.value.A?.map((m) => m.dbId)).toEqual([101, 102])
    expect(store.contextStates.A?.instructionsHash).toBe('hash-a')

    // Reopening after connectivity returns retries even though canonical messages are non-empty.
    fetchHistory.mockResolvedValueOnce({
      instructions_hash: 'hash-a2',
      messages: rowsFor('A', [{ no: 103, text: 'updated' }]),
    })
    chat.activeConversationId.value = null
    await chat.selectConversation('A')
    expect(chat.messages.value.A?.map((m) => m.dbId)).toEqual([101, 102, 103])
    expect(store.contextStates.A?.instructionsHash).toBe('hash-a2')

    // Even when activitySignature still matches the unchanged run, syncActiveActivity retries
    // after a failed map-node restore once connectivity returns.
    chat.selectMapTarget('A', {
      sessionId: 'A',
      messages: (chat.messages.value.A ?? []).slice(0, 1),
      anchor: 101,
      branch: true,
    })
    fetchHistory.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    await chat.switchMessageBranch('A', 'A')
    expect(store.contextStates.A?.instructionsHash).toBe('hash-a2')
    fetchHistory.mockResolvedValueOnce({
      instructions_hash: 'hash-a3',
      messages: rowsFor('A', [{ no: 103, text: 'synced' }]),
    })
    await expect(chat.syncActiveActivity()).resolves.toBe(false)
    expect(store.contextStates.A?.instructionsHash).toBe('hash-a3')

    // A failed cold-start open never leaves an idle entry stuck at [] once sync retries.
    chat.conversations.value.unshift({
      id: 'cold',
      treeId: 'tree_cold',
      sessionId: 'cold',
      title: 'Cold',
      updatedAt: 2000,
      unreadCount: 0,
    })
    store.activities.cold = {
      version: 1,
      running: false,
      has_unread: false,
      unread_runs: [],
      latest_run: {
        run_id: 'run-cold',
        session_id: 'cold',
        status: 'succeeded',
        final_message_id: 102,
      },
    }
    fetchHistory.mockRejectedValueOnce(new TypeError('Failed to fetch'))
    await chat.selectConversation('cold')
    expect(chat.messages.value.cold).toEqual([])

    fetchHistory.mockResolvedValueOnce({
      instructions_hash: 'hash-cold',
      messages: rowsFor('cold'),
    })
    await expect(chat.syncActiveActivity()).resolves.toBe(false)
    expect(chat.messages.value.cold?.map((m) => m.dbId)).toEqual([101, 102])
    expect(store.contextStates.cold?.instructionsHash).toBe('hash-cold')
  })

  it('ignores stale in-flight fetchBranchLeaf and keeps map anchor while canonical loadSessionMessages completes beneath it', async () => {
    const sent: TurnInput[] = []
    streamChat.mockImplementation(async (request) => {
      sent.push(request)
    })

    const { chat, store } = mountChat()
    chat.conversations.value.unshift({
      id: 'A',
      treeId: 'tree_1',
      sessionId: 'A',
      title: 'Branch A',
      updatedAt: 1000,
      unreadCount: 0,
    })
    fetchHistory.mockResolvedValueOnce({ messages: rowsFor('A') })
    await chat.selectConversation('A')

    const prefix = (chat.messages.value.A ?? []).slice(0, 1)
    const leafPending = deferred<string>()
    const historyPending = deferred<SessionMessagesResponse>()
    fetchLeaf.mockReturnValueOnce(leafPending.promise)
    fetchHistory.mockReturnValueOnce(historyPending.promise)

    // Both an earlier branch-tail switch and a history reload are in flight simultaneously.
    const leafSwitch = chat.switchMessageBranch('A', 'A')
    const historyReload = chat.loadSessionMessages('A', { force: true })

    // User selects an earlier fork node while both requests are still pending.
    chat.selectMapTarget('A', {
      sessionId: 'A',
      messages: prefix,
      anchor: 101,
      branch: true,
    })

    // The stale branch switch is ignored, while the canonical reload completes beneath
    // the map's view without clearing the anchor or replacing the selected prefix.
    leafPending.resolve('A')
    historyPending.resolve({
      instructions_hash: 'hash-tip',
      messages: rowsFor('A', [{ no: 103, text: 'tip' }]),
    })
    await leafSwitch
    await expect(historyReload).resolves.toBe('loaded')

    expect(chat.messages.value.A?.map((m) => m.dbId)).toEqual([101, 102, 103])
    expect(store.contextStates.A?.instructionsHash).toBe('hash-tip')
    expect(store.viewOf('A')?.anchor).toBe(101)
    expect(chat.displayMessages('A')?.map((m) => m.dbId)).toEqual([101])

    await chat.sendMessage({ text: 'fork from 101' })
    expect(sent).toHaveLength(1)
    expect(sent[0]).toMatchObject({
      sessionId: 'A',
      branchParentMessageId: 101,
    })
  })

  it('completes reconcileActiveActivity canonical sync beneath the map view when a map node is selected mid-flight', async () => {
    const sent: TurnInput[] = []
    streamChat.mockImplementation(async (request) => {
      sent.push(request)
    })

    const { chat, store } = mountChat()
    chat.conversations.value.unshift({
      id: 'A',
      treeId: 'tree_1',
      sessionId: 'A',
      title: 'Branch A',
      updatedAt: 1000,
      unreadCount: 0,
    })
    store.activities.A = {
      version: 1,
      running: false,
      has_unread: false,
      unread_runs: [],
      latest_run: {
        run_id: 'run-1',
        session_id: 'A',
        status: 'succeeded',
        final_message_id: 102,
      },
    }
    fetchHistory.mockResolvedValueOnce({
      instructions_hash: 'hash-a1',
      messages: rowsFor('A'),
    })
    await chat.selectConversation('A')

    const prefix = (chat.messages.value.A ?? []).slice(0, 1)
    store.activities.A = {
      version: 2,
      running: false,
      has_unread: false,
      unread_runs: [],
      latest_run: {
        run_id: 'run-2',
        session_id: 'A',
        status: 'succeeded',
        final_message_id: 103,
      },
    }
    const syncPending = deferred<SessionMessagesResponse>()
    fetchHistory.mockReturnValueOnce(syncPending.promise)

    const sync = chat.syncActiveActivity()

    // Selecting a historical node while activity sync is in flight must not cause
    // reconcileActiveActivity to drop the canonical history update.
    chat.selectMapTarget('A', {
      sessionId: 'A',
      messages: prefix,
      anchor: 101,
      branch: true,
    })

    syncPending.resolve({
      instructions_hash: 'hash-a2',
      messages: rowsFor('A', [{ no: 103, text: 'synced from another tab' }]),
    })
    await expect(sync).resolves.toBe(false)

    expect(chat.messages.value.A?.map((m) => m.dbId)).toEqual([101, 102, 103])
    expect(store.contextStates.A?.instructionsHash).toBe('hash-a2')
    expect(store.viewOf('A')?.anchor).toBe(101)
    expect(chat.displayMessages('A')?.map((m) => m.dbId)).toEqual([101])

    await chat.sendMessage({ text: 'fork from 101 after sync' })
    expect(sent).toHaveLength(1)
    expect(sent[0]).toMatchObject({
      sessionId: 'A',
      branchParentMessageId: 101,
    })
    expect(chat.messages.value.A?.map((m) => m.dbId)).toEqual([101, 102, 103])
  })

  // A node's view holds no run of its own until a send goes from it: the entry's run shows
  // and stops under it; after that, only that send does.
  it('under a node, the entry’s run shows and stops; a send from it holds its own', () => {
    const { chat, store } = mountChat()
    chat.conversations.value.unshift({
      id: 'A',
      treeId: 'tree_1',
      sessionId: 'A',
      title: 'Branch A',
      updatedAt: 1000,
      unreadCount: 0,
    })
    store.setActiveConversation('A')
    store.activities.A = {
      version: 1,
      running: true,
      has_unread: false,
      unread_runs: [],
      active_run: { run_id: 'run-live', session_id: 'A', status: 'running', final_message_id: 0 },
    }
    chat.selectMapTarget('A', { sessionId: 'B', messages: [], anchor: 101, branch: true })
    expect(chat.isConversationRunning('A')).toBe(true)
    chat.stopStreaming()
    expect(cancelRun).toHaveBeenCalledWith('A')

    streamChat.mockReturnValueOnce(deferred<undefined>().promise)
    void chat.sendMessage({ text: 'from the node' })
    expect(store.viewOf('A')?.pending).toBeDefined()
    cancelRun.mockClear()
    chat.stopStreaming()
    expect(cancelRun).not.toHaveBeenCalled()
  })

  it('a send from a node names its entry’s tree as known when sent, not when chosen', async () => {
    const sent: TurnInput[] = []
    streamChat.mockImplementation(async (request) => {
      sent.push(request)
    })
    const { chat, store } = mountChat()
    chat.conversations.value.unshift({
      id: 'A',
      sessionId: 'A',
      title: 'Branch A',
      updatedAt: 1000,
      unreadCount: 0,
    })
    store.setActiveConversation('A')
    chat.selectMapTarget('A', { sessionId: 'B', messages: [], anchor: 101, branch: true })
    // Its history, read after the node was chosen, names the tree.
    store.recordBranchTree('A', 'tree_late')
    await chat.sendMessage({ text: 'from the node' })
    expect(sent[0]).toMatchObject({
      threadId: 'tree_late',
      sessionId: 'B',
      branchParentMessageId: 101,
    })
  })
})
