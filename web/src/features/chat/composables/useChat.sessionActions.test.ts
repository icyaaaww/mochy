import { beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { useChat } from './useChat'
import { useChatStore } from '../stores/chatStore'
import { deleteSession, fetchSessionMessages, setSessionPinned } from '../api/chatApi'
import { fetchActivity, setConversationRead } from '../api/activityApi'
import type { ActivitySnapshot } from '../api/activityApi'

vi.mock('../api/activityApi', () => ({ fetchActivity: vi.fn(), setConversationRead: vi.fn() }))
vi.mock('../api/chatApi', () => ({
  setSessionPinned: vi.fn(),
  deleteSession: vi.fn(),
  fetchSessionMessages: vi.fn(),
  fetchPendingQuestions: vi.fn(async () => []),
  fetchSessionInbox: vi.fn(async () => ({ items: [] })),
  cancelRun: vi.fn(),
  streamChatMessage: vi.fn(),
  streamSessionEvents: vi.fn(),
}))
// Each entry is the one branch of its tree; a tree's version advances with it.
const entry = (id: string, title: string, updated: string) => ({
  id,
  tree: `tree_${id}`,
  branch: {
    session_id: id,
    tree_id: `tree_${id}`,
    title,
    last_message: 'hello',
    pinned: false,
    created_at: updated,
    updated_at: updated,
    running: false,
    has_unread: false,
    unread_runs: [],
  },
})
const older = entry('session_older', 'Older', '2026-09-01')
const newer = entry('session_newer', 'Newer', '2026-09-02')
let version = 1
const snapshot = (...entries: (typeof older)[]): ActivitySnapshot =>
  Object.fromEntries(
    entries.map((e) => [
      e.tree,
      { version, running: false, has_unread: false, unread_runs: [], branches: [e.branch] },
    ])
  )
beforeEach(() => {
  setActivePinia(createPinia())
  localStorage.clear()
  version = 1
  vi.mocked(fetchActivity).mockImplementation(async () => snapshot(newer, older))
})
const setup = () => {
  const scope = effectScope()
  const chat = scope.run(() => useChat())
  if (!chat) throw new Error('chat scope was not initialized')
  return { chat, scope, store: useChatStore() }
}
describe('conversation mutations', () => {
  it('reads a conversation opened by the URL once the list shows it marked unread', async () => {
    const { chat, scope } = setup()
    vi.mocked(fetchSessionMessages).mockResolvedValue({ messages: [] })
    // Opened before the activity was known (a cold start, a link): nothing to read yet.
    await chat.selectConversation(older.id)
    expect(setConversationRead).not.toHaveBeenCalled()

    const unread = { ...older, branch: { ...older.branch, marked_unread: true, read_up_to: 4 } }
    vi.mocked(fetchActivity).mockResolvedValueOnce(snapshot(newer, unread))
    vi.mocked(setConversationRead).mockResolvedValueOnce(undefined)
    await chat.loadSessions()
    expect(setConversationRead).toHaveBeenCalledTimes(1)
    expect(setConversationRead).toHaveBeenCalledWith(older.id, true, 4)
    scope.stop()
  })

  it('applies persisted read status, keeps it on refresh and preserves it after a failed save', async () => {
    const { chat, scope, store } = setup()
    await chat.loadSessions()
    const unread = {
      ...older,
      branch: { ...older.branch, marked_unread: true, has_unread: true },
    }
    vi.mocked(setConversationRead).mockResolvedValueOnce(undefined)
    await chat.markConversationRead(older.id, false)
    expect(setConversationRead).toHaveBeenCalledWith(older.id, false, 0)
    expect(store.activities[older.id]?.marked_unread).toBe(true)
    expect(store.activities[newer.id]?.has_unread).toBe(false)
    version = 2
    vi.mocked(fetchActivity).mockResolvedValueOnce(snapshot(unread, newer))
    await chat.loadSessions()
    expect(store.activities[older.id]?.has_unread).toBe(true)
    vi.mocked(setConversationRead).mockRejectedValueOnce(new Error('offline'))
    await expect(chat.markConversationRead(older.id, true)).rejects.toThrow('offline')
    expect(store.activities[older.id]?.has_unread).toBe(true)
    // A late 204 response cannot overwrite a newer feed update that landed in flight.
    let finishSave!: () => void
    vi.mocked(setConversationRead).mockReturnValueOnce(
      new Promise<void>((resolve) => (finishSave = resolve))
    )
    const marking = chat.markConversationRead(older.id, false)
    store.applyActivities({ [older.tree]: { version: 3, branches: [older.branch] } })
    finishSave()
    await marking
    expect(store.activities[older.id]?.has_unread).toBe(false)
    scope.stop()
  })

  it('clears a manual unread mark when its conversation is opened, after history loads', async () => {
    const { chat, scope, store } = setup()
    await chat.loadSessions()
    store.applyActivities({
      [older.tree]: {
        version: 2,
        branches: [{ ...older.branch, marked_unread: true, has_unread: true, read_up_to: 9 }],
      },
    })
    vi.mocked(fetchSessionMessages).mockRejectedValueOnce(new Error('offline'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    await chat.selectConversation(older.id)
    expect(setConversationRead).not.toHaveBeenCalled()
    delete store.messages[older.id]
    vi.mocked(fetchSessionMessages).mockResolvedValueOnce({ messages: [] })
    vi.mocked(setConversationRead).mockResolvedValueOnce(undefined)
    await chat.selectConversation(older.id)
    expect(setConversationRead).toHaveBeenCalledWith(older.id, true, 9)
    expect(store.activities[older.id]?.has_unread).toBe(false)
    scope.stop()
  })

  it('updates pin and unpin immediately while persistence is pending', async () => {
    const { chat, scope } = setup()
    await chat.loadSessions()
    for (const pinned of [true, false]) {
      let resolve!: () => void
      vi.mocked(setSessionPinned).mockReturnValueOnce(
        new Promise((r) => {
          resolve = r
        })
      )
      const saving = chat.pinConversation(older.id, pinned)
      expect(chat.conversations.value.find((c) => c.id === older.id)?.pinned).toBe(pinned)
      expect(setSessionPinned).toHaveBeenLastCalledWith(older.id, pinned)
      resolve()
      await saving
      expect(chat.conversations.value.find((c) => c.id === older.id)?.pinned).toBe(pinned)
    }
    scope.stop()
  })

  it.each([false, true])(
    'restores the previous pin state (%s) when saving fails',
    async (previousPinned) => {
      const { chat, scope } = setup()
      await chat.loadSessions()
      chat.conversations.value.find((c) => c.id === older.id)!.pinned = previousPinned
      let reject!: (error: Error) => void
      vi.mocked(setSessionPinned).mockReturnValueOnce(
        new Promise((_, r) => {
          reject = r
        })
      )
      const saving = chat.pinConversation(older.id, !previousPinned)
      expect(chat.conversations.value.find((c) => c.id === older.id)?.pinned).toBe(!previousPinned)
      const failed = expect(saving).rejects.toThrow('offline')
      reject(new Error('offline'))
      await failed
      expect(chat.conversations.value.find((c) => c.id === older.id)?.pinned).toBe(previousPinned)
      scope.stop()
    }
  )

  it('keeps optimistic state across refreshes and ignores stale responses after saving', async () => {
    const { chat, scope } = setup()
    await chat.loadSessions()
    let resolveSave!: () => void
    vi.mocked(setSessionPinned).mockReturnValueOnce(
      new Promise((r) => {
        resolveSave = r
      })
    )
    const saving = chat.pinConversation(older.id, true)
    await chat.loadSessions()
    expect(chat.conversations.value.find((c) => c.id === older.id)?.pinned).toBe(true)
    // A newer tree state that still has the old pin arrives while saving.
    version = 2
    let resolveList!: (value: ActivitySnapshot) => void
    vi.mocked(fetchActivity).mockReturnValueOnce(
      new Promise((r) => {
        resolveList = r
      })
    )
    const loading = chat.loadSessions()
    resolveList(snapshot(newer, older))
    await loading
    expect(chat.conversations.value.find((c) => c.id === older.id)?.pinned).toBe(true)
    resolveSave()
    await saving
    // Once settled, a fresh response can reflect changes from another client.
    version = 3
    await chat.loadSessions()
    expect(chat.conversations.value.find((c) => c.id === older.id)?.pinned).toBe(false)
    scope.stop()
  })

  it('keeps failed deletions; successful deletion clears selection, messages and draft', async () => {
    const { chat, scope, store } = setup()
    await chat.loadSessions()
    store.setActiveConversation(older.id)
    store.setDraft(older.id, 'draft')
    store.setConversationMessages(older.id, [])
    vi.mocked(deleteSession).mockRejectedValueOnce(new Error('offline'))
    await expect(chat.deleteConversation(older.id)).rejects.toThrow('offline')
    expect(store.activeConversationId).toBe(older.id)
    expect(store.conversations.some((c) => c.id === older.id)).toBe(true)
    vi.mocked(deleteSession).mockResolvedValueOnce()
    await chat.deleteConversation(older.id)
    expect(deleteSession).toHaveBeenCalledWith(older.id)
    expect(store.activeConversationId).toBeNull()
    expect(store.messages[older.id]).toBeUndefined()
    expect(store.drafts[older.id]).toBeUndefined()
    expect(store.conversations.some((c) => c.id === older.id)).toBe(false)
    scope.stop()
  })
  it('does not restore message cache from an in-flight history request after deletion', async () => {
    const { chat, scope, store } = setup()
    await chat.loadSessions()
    let resolve!: (value: { messages: [] }) => void
    vi.mocked(fetchSessionMessages).mockReturnValueOnce(
      new Promise((r) => {
        resolve = r
      })
    )
    const loading = chat.loadSessionMessages(older.id)
    vi.mocked(deleteSession).mockResolvedValueOnce()
    await chat.deleteConversation(older.id)
    resolve({ messages: [] })
    await loading
    expect(store.messages[older.id]).toBeUndefined()
    await chat.selectConversation(older.id)
    expect(store.activeConversationId).toBeNull()
    scope.stop()
  })

  it('ignores a stale list response after deletion and removes sessions deleted elsewhere', async () => {
    const { chat, scope } = setup()
    await chat.loadSessions()
    let resolve!: (value: ActivitySnapshot) => void
    vi.mocked(fetchActivity).mockReturnValueOnce(
      new Promise((r) => {
        resolve = r
      })
    )
    const loading = chat.loadSessions()
    vi.mocked(deleteSession).mockResolvedValueOnce()
    await chat.deleteConversation(older.id)
    // Taken before the deletion, though newer than what the page had.
    version = 2
    resolve(snapshot(newer, older))
    await loading
    expect(chat.conversations.value.some((c) => c.id === older.id)).toBe(false)
    vi.mocked(fetchActivity).mockResolvedValueOnce({})
    await chat.loadSessions()
    expect(chat.conversations.value.some((c) => c.id === newer.id)).toBe(false)
    scope.stop()
  })
})
