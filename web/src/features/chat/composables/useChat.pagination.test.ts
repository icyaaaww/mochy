import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { summarizeUsage } from '../usage'
import { useChat } from './useChat'
import { useChatStore } from '../stores/chatStore'
import { sessionTimeKey } from '../stores/activityWindow'
import { writeConversationListCache } from '../conversationListCache'
import { fetchSessionMessages } from '../api/chatApi'
import { fetchActivityPage, fetchActivityTree, setConversationRead } from '../api/activityApi'
import { nativeRow } from '../__tests__/nativeRowFixture'
import type { BranchActivity, TreeActivity } from '@/features/chat/wire'

vi.mock('../api/activityApi', () => ({
  fetchActivityPage: vi.fn(async () => ({ activities: {} })),
  fetchActivityTree: vi.fn(async () => ({})),
  setConversationRead: vi.fn(async () => {}),
}))

vi.mock('../api/chatApi', () => ({
  streamChatMessage: vi.fn(),
  streamSessionEvents: vi.fn(async () => {}),
  fetchBranchLeaf: vi.fn(async (id: string) => id),
  setSessionPinned: vi.fn(async () => {}),
  deleteSession: vi.fn(async () => {}),
  fetchSessionMessages: vi.fn(async () => ({ messages: [] })),
  fetchPendingQuestions: vi.fn(async () => []),
  fetchSessionInbox: vi.fn(async () => ({ items: [] })),
  cancelRun: vi.fn(async () => ({ status: 'cancelled' })),
  cancelRunAdmission: vi.fn(async () => {}),
  queueMessage: vi.fn(),
  withdrawQueuedMessage: vi.fn(),
}))

const makeBranch = (
  id: string,
  treeId: string,
  updatedAt: string,
  extra: Partial<BranchActivity> = {}
): BranchActivity => ({
  session_id: id,
  tree_id: treeId,
  title: `Title ${id}`,
  last_message: `Preview ${id}`,
  pinned: false,
  updated_at: updatedAt,
  running: false,
  has_unread: false,
  unread_runs: [],
  ...extra,
})

const makeTree = (
  treeId: string,
  version: number,
  branch: BranchActivity
): Record<string, TreeActivity> => ({
  [treeId]: { version, branches: [branch] },
})

const setup = () => {
  const scope = effectScope()
  const chat = scope.run(() => useChat())
  if (!chat) throw new Error('chat scope not initialized')
  return { chat, scope, store: useChatStore() }
}

describe('useChat anchored window and pagination', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.clearAllMocks()
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('does not issue redundant cold-start activity fetches in loadSessions', async () => {
    const { chat, scope } = setup()
    await chat.loadSessions()
    expect(fetchActivityPage).not.toHaveBeenCalled()
    expect(fetchActivityTree).not.toHaveBeenCalled()
    expect(chat.conversations.value.some((c) => c.id === 'capability-demo')).toBe(true)
    scope.stop()
  })

  it('pages older sessions with loadMoreSessions and deduplicates concurrent calls', async () => {
    const { chat, scope, store } = setup()
    store.applyActivityPage(makeTree('t2', 1, makeBranch('b2', 't2', '2026-10-12T00:00:00Z')), {
      nextCursor: 'cursor-1',
      isHead: true,
    })

    let resolvePage!: (value: {
      activities: Record<string, TreeActivity>
      nextCursor?: string
    }) => void
    vi.mocked(fetchActivityPage).mockReturnValueOnce(
      new Promise((resolve) => {
        resolvePage = resolve
      })
    )

    const first = chat.loadMoreSessions()
    const second = chat.loadMoreSessions()
    expect(fetchActivityPage).toHaveBeenCalledTimes(1)
    expect(fetchActivityPage).toHaveBeenCalledWith({ limit: 50, after: 'cursor-1' })
    expect(store.isLoadingMoreActivities).toBe(true)

    resolvePage({
      activities: makeTree('t1', 1, makeBranch('b1', 't1', '2026-10-11T00:00:00Z')),
    })
    await Promise.all([first, second])

    expect(store.isLoadingMoreActivities).toBe(false)
    expect(store.hasMoreActivities).toBe(false)
    expect(store.conversations.map((c) => c.id)).toEqual(expect.arrayContaining(['b2', 'b1']))
    scope.stop()
  })

  it('hydrates an out-of-window conversation via fetchActivityTree when opened by deep link', async () => {
    const { chat, scope, store } = setup()
    store.applyActivityPage(
      makeTree('t_new', 1, makeBranch('b_new', 't_new', '2026-10-12T00:00:00Z')),
      { nextCursor: 'cursor-1', isHead: true }
    )
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: 'b_old',
      tree_id: 't_old',
      messages: [nativeRow({ no: 1, branch_id: 'b_old', role: 'user', text: 'old hi' })],
    })
    vi.mocked(fetchActivityTree).mockResolvedValueOnce(
      makeTree(
        't_old',
        4,
        makeBranch('b_old', 't_old', '2026-09-01T00:00:00Z', {
          title: 'Archived Deep Link',
          marked_unread: true,
          read_up_to: 1,
        })
      )
    )

    await chat.selectConversation('b_old')

    expect(fetchActivityTree).toHaveBeenCalledWith('t_old')
    expect(store.conversations.find((c) => c.id === 'b_old')?.title).toBe('Archived Deep Link')
    expect(setConversationRead).toHaveBeenCalledWith('b_old', true, 1)
    scope.stop()
  })

  it('counts the inherited prefix exactly once across paging, streaming and tail reload', async () => {
    const { chat, scope, store } = setup()
    const id = 'child'
    store.applySnapshot(makeTree('tree', 1, makeBranch(id, 'tree', '2026-10-12T00:00:00Z')))
    const rows = Array.from({ length: 101 }, (_, i) =>
      nativeRow({
        no: i + 1,
        id: 'a' + i,
        branch_id: i < 80 ? 'parent' : id,
        role: 'assistant',
        text: 'reply',
        usage: { input: 10, output: 2, cache_read: 4 },
      })
    )
    const summary = () => summarizeUsage(store.messages[id]!, 100, 80, store.usageBefore[id])
    const prefix = { before_no: 51, input: 500, output: 100, cache_read: 200, rounds: 50 }
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      more: true,
      usage_before: prefix,
      messages: rows.slice(50, 100),
    })
    await chat.loadSessionMessages(id, { force: true })
    expect(fetchSessionMessages).toHaveBeenCalledTimes(1)
    expect(fetchSessionMessages).toHaveBeenCalledWith(id, { limit: 50 })
    const full = {
      rounds: 100,
      input: 1000,
      output: 200,
      cached: 400,
      cacheRate: 0.4,
      context: 12,
      limit: 80,
      warn: false,
    }
    expect(summary()).toMatchObject(full)
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      messages: rows.slice(0, 50),
    })
    expect(await chat.loadOlderMessages(id)).toBe(true)
    expect(store.messages[id]).toHaveLength(100)
    expect(summary()).toMatchObject(full)
    store.messages[id]!.push({ ...store.messages[id]![99]!, id: 'a100', dbId: undefined })
    expect(summary()?.rounds).toBe(101)
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      more: true,
      messages: rows.slice(51),
      usage_before: { before_no: 52, input: 510, output: 102, cache_read: 204, rounds: 51 },
    })
    await chat.loadSessionMessages(id, { force: true })
    expect(summary()).toMatchObject({ rounds: 101, input: 1010, output: 202, cached: 404 })
    expect(store.usageBefore[id]?.before_no).toBe(52)
    scope.stop()
  })

  it('tail reload replaces only the suffix when loaded[0] exists, preserving loaded older pages', async () => {
    const { chat, scope, store } = setup()
    const id = 'branch_paged'
    store.applySnapshot(
      makeTree(
        't_paged',
        1,
        makeBranch(id, 't_paged', '2026-10-12T00:00:00Z', {
          responders: [
            { mode: 'chat', model: 'model-old' },
            { mode: 'chat', model: 'model-new' },
          ],
        })
      )
    )

    // Initial load returns tail page (rows 3..4) with more=true.
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      tree_id: 't_paged',
      more: true,
      messages: [
        nativeRow({ no: 3, branch_id: id, role: 'user', text: 'turn 2', client_id: 'u2' }),
        nativeRow({
          no: 4,
          branch_id: id,
          role: 'assistant',
          text: 'reply 2',
          id: 'a2',
          origin: { mode: 'chat', model: 'model-new' },
        }),
      ],
    })
    await chat.loadSessionMessages(id, { force: true })
    expect(fetchSessionMessages).toHaveBeenLastCalledWith(id, { limit: 50 })
    expect(store.hasMoreMessages[id]).toBe(true)
    expect(store.messages[id]?.map((m) => m.dbId)).toEqual([3, 4])

    // Partial history load MUST NOT overwrite conv.avatars derived from activity responders.
    expect(store.conversations.find((c) => c.id === id)?.avatars).toEqual([
      { type: 'model', id: 'model-old' },
      { type: 'model', id: 'model-new' },
    ])

    // User scrolls up to load older page (rows 1..2) with more=false and a compaction boundary.
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      tree_id: 't_paged',
      more: false,
      context_start: { no: 3, uid: 'u2', summary: 'Earlier summary' },
      messages: [
        nativeRow({ no: 1, branch_id: id, role: 'user', text: 'turn 1', client_id: 'u1' }),
        nativeRow({
          no: 2,
          branch_id: id,
          role: 'assistant',
          text: 'reply 1',
          id: 'a1',
          origin: { mode: 'chat', model: 'model-old' },
        }),
      ],
    })
    const loadedOlder = await chat.loadOlderMessages(id)
    expect(loadedOlder).toBe(true)
    expect(fetchSessionMessages).toHaveBeenLastCalledWith(id, { limit: 50, before: 3 })
    expect(store.hasMoreMessages[id]).toBe(false)
    expect(store.messages[id]?.map((m) => m.dbId)).toEqual([1, 2, 3, 4])
    expect(store.messages[id]?.find((m) => m.dbId === 3)?.compactedAbove).toBe(true)

    // Subsequent tail reload returns rows 3..5 with more=true: suffix merges cleanly while
    // keeping rows 1..2 intact AND keeping hasMoreMessages[id] === false!
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      tree_id: 't_paged',
      more: true,
      context_start: { no: 3, uid: 'u2', summary: 'Earlier summary' },
      messages: [
        nativeRow({ no: 3, branch_id: id, role: 'user', text: 'turn 2', client_id: 'u2' }),
        nativeRow({ no: 4, branch_id: id, role: 'assistant', text: 'reply 2', id: 'a2' }),
        nativeRow({ no: 5, branch_id: id, role: 'user', text: 'turn 3', client_id: 'u3' }),
      ],
    })
    await chat.loadSessionMessages(id, { force: true })
    expect(store.messages[id]?.map((m) => m.dbId)).toEqual([1, 2, 3, 4, 5])
    expect(store.hasMoreMessages[id]).toBe(false)

    // A tail reload whose first message is not in existing (huge gap) replaces the full list.
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      tree_id: 't_paged',
      more: true,
      messages: [
        nativeRow({ no: 80, branch_id: id, role: 'user', text: 'far later', client_id: 'u80' }),
      ],
    })
    await chat.loadSessionMessages(id, { force: true })
    expect(store.messages[id]?.map((m) => m.dbId)).toEqual([80])
    expect(store.hasMoreMessages[id]).toBe(true)
    scope.stop()
  })

  it('drops stale local prefix rows when a complete history response (!more) arrives', async () => {
    const { chat, scope, store } = setup()
    const id = 'branch_complete'
    store.applySnapshot(
      makeTree('t_complete', 1, makeBranch(id, 't_complete', '2026-10-12T00:00:00Z'))
    )
    store.messages[id] = [
      {
        id: 'stale-optimistic',
        conversationId: id,
        role: 'user',
        content: 'deleted elsewhere',
        timestamp: 1,
        status: 'sent',
      },
      {
        id: 'u1',
        dbId: 1,
        conversationId: id,
        role: 'user',
        content: 'real turn 1',
        timestamp: 2,
        status: 'sent',
      },
    ]

    // Server returns complete history (more: false) starting at u1: stale prefix must drop.
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      tree_id: 't_complete',
      more: false,
      messages: [
        nativeRow({ no: 1, branch_id: id, role: 'user', text: 'real turn 1', client_id: 'u1' }),
        nativeRow({ no: 2, branch_id: id, role: 'assistant', text: 'reply 1', id: 'a1' }),
      ],
    })
    await chat.loadSessionMessages(id, { force: true })
    expect(store.messages[id]?.map((m) => m.id)).toEqual(['u1', 'a1'])
    expect(store.hasMoreMessages[id]).toBe(false)
    scope.stop()
  })

  it('discards an in-flight older page when a concurrent tail reload replaced the list', async () => {
    const { chat, scope, store } = setup()
    const id = 'branch_race'
    store.applySnapshot(makeTree('t_race', 1, makeBranch(id, 't_race', '2026-10-12T00:00:00Z')))

    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      tree_id: 't_race',
      more: true,
      messages: [
        nativeRow({ no: 3, branch_id: id, role: 'user', text: 'turn 2', client_id: 'u2' }),
        nativeRow({ no: 4, branch_id: id, role: 'assistant', text: 'reply 2', id: 'a2' }),
      ],
    })
    await chat.loadSessionMessages(id, { force: true })

    // Start loading older messages (before: 3), hold the response in flight.
    let resolveOlder!: (value: {
      branch_id: string
      tree_id: string
      more: boolean
      messages: ReturnType<typeof nativeRow>[]
    }) => void
    vi.mocked(fetchSessionMessages).mockReturnValueOnce(
      new Promise((resolve) => {
        resolveOlder = resolve
      })
    )
    const olderPromise = chat.loadOlderMessages(id)

    // Meanwhile a tail reload replaces the whole list with [80] (gap > page size).
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: id,
      tree_id: 't_race',
      more: true,
      messages: [
        nativeRow({ no: 80, branch_id: id, role: 'user', text: 'far later', client_id: 'u80' }),
      ],
    })
    await chat.loadSessionMessages(id, { force: true })
    expect(store.messages[id]?.map((m) => m.dbId)).toEqual([80])

    // Now the stale older page [1, 2] resolves: must be discarded so no gap [1, 2, 80] forms.
    resolveOlder({
      branch_id: id,
      tree_id: 't_race',
      more: false,
      messages: [
        nativeRow({ no: 1, branch_id: id, role: 'user', text: 'turn 1', client_id: 'u1' }),
        nativeRow({ no: 2, branch_id: id, role: 'assistant', text: 'reply 1', id: 'a1' }),
      ],
    })
    expect(await olderPromise).toBe(false)
    expect(store.messages[id]?.map((m) => m.dbId)).toEqual([80])
    expect(store.hasMoreMessages[id]).toBe(true)
    scope.stop()
  })

  it('hydrates a search-selected out-of-window tree once in selectConversation using pre-recorded treeId', async () => {
    const { chat, scope, store } = setup()
    store.applyActivityPage(
      makeTree('t_new', 1, makeBranch('b_new', 't_new', '2026-10-12T00:00:00Z')),
      { nextCursor: 'cursor-1', isHead: true }
    )
    // Sidebar search records branch -> treeId before emitting select.
    store.recordBranchTree('b_search', 't_search')
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({
      branch_id: 'b_search',
      tree_id: 't_search',
      messages: [nativeRow({ no: 1, branch_id: 'b_search', role: 'user', text: 'found me' })],
    })
    vi.mocked(fetchActivityTree).mockResolvedValueOnce(
      makeTree(
        't_search',
        3,
        makeBranch('b_search', 't_search', '2026-08-01T00:00:00Z', { title: 'Found via search' })
      )
    )

    await chat.selectConversation('b_search')
    expect(fetchActivityTree).toHaveBeenCalledTimes(1)
    expect(fetchActivityTree).toHaveBeenCalledWith('t_search')
    expect(store.conversations.find((c) => c.id === 'b_search')?.title).toBe('Found via search')
    scope.stop()
  })

  it('hydrates v4 cached TreeActivity versions on cold start so first stream sends known and preserves unchanged trees', () => {
    const cachedBranch = makeBranch('b_cached', 't_cached', '2026-10-12T00:00:00Z', {
      title: 'Cached Title',
    })
    writeConversationListCache([], makeTree('t_cached', 7, cachedBranch), {
      pinned: false,
      maxUpdatedAt: sessionTimeKey('2026-10-12T00:00:00Z'),
      treeId: 't_cached',
    })

    const { scope, store } = setup()
    expect(store.conversations.find((c) => c.id === 'b_cached')?.title).toBe('Cached Title')
    expect(store.activityStreamParams()).toEqual({ limit: 50, known: { t_cached: 7 } })

    store.applyActivityPage(
      { t_cached: { version: 7, unchanged: true, branches: [] } },
      { nextCursor: 'cursor-1', isHead: true }
    )
    expect(store.treeActivities.t_cached?.branches[0]?.title).toBe('Cached Title')
    expect(store.conversations.find((c) => c.id === 'b_cached')?.title).toBe('Cached Title')
    scope.stop()
  })

  it('keeps manual mark-unread on the active conversation across SSE reconnects', async () => {
    const { chat, scope, store } = setup()
    const id = 'b_active'
    const branch = makeBranch(id, 't_active', '2026-10-12T00:00:00Z', { read_up_to: 5 })
    store.applyActivityPage(makeTree('t_active', 1, branch), { isHead: true })
    store.setActiveConversation(id)
    vi.mocked(setConversationRead).mockClear()

    await chat.markConversationRead(id, false)
    expect(setConversationRead).toHaveBeenCalledTimes(1)
    expect(setConversationRead).toHaveBeenCalledWith(id, false, 5)
    expect(store.activities[id]?.marked_unread).toBe(true)

    // Subsequent SSE reconnect head snapshot must not clear the manual unread mark.
    store.applyActivityPage(
      makeTree('t_active', 2, { ...branch, marked_unread: true, has_unread: true }),
      { isHead: true }
    )
    await Promise.resolve()
    expect(setConversationRead).toHaveBeenCalledTimes(1)
    expect(store.activities[id]?.marked_unread).toBe(true)
    scope.stop()
  })
})
