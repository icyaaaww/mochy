import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { useChatStore } from './chatStore'
import { useDraftStore } from './draftStore'

// Requirements under test:
// - several new-conversation drafts can be open, each with its own unsent text
// - "new conversation" goes back to an empty draft instead of opening another one
// - a draft is listed only once it has text (有字才进列表): composer text, or its exchange;
//   images alone neither list it nor stop it being the empty draft "new conversation" returns to
// - its row is placed by when it got its text, kept while it has text
// - a draft with text survives a reload; an empty one does not, and an unknown key is a
//   new empty draft under that key
// - a draft the server named a branch for is spent: its key leads to that branch
// - typing in a composer rebuilds the draft rows, and rewrites the kept drafts, only when a
//   listed (or kept) draft changed

const image = { id: 'i', size: 1, mimeType: 'image/png', data: '' }
const userMessage = (content: string) => ({
  id: content,
  conversationId: '',
  role: 'user' as const,
  content,
  timestamp: 1,
})

describe('new-conversation drafts', () => {
  beforeEach(() => {
    sessionStorage.clear()
    setActivePinia(createPinia())
  })
  afterEach(() => sessionStorage.clear())

  it('keep their own unsent text, each listed under it', () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    const first = drafts.create()
    const second = drafts.create()
    chat.setDraft(first.key, 'first idea')
    chat.setDraft(second.key, 'second idea')
    expect(drafts.rows.map((row) => [row.id, row.lastMessage?.content])).toEqual([
      [first.key, 'first idea'],
      [second.key, 'second idea'],
    ])
  })

  it('"new conversation" returns to the empty draft on screen, else any empty one', () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    const shown = drafts.ensureEmptyDraft()
    drafts.open(shown.key)
    expect(drafts.ensureEmptyDraft()).toBe(shown)
    chat.setDraft(shown.key, 'now it holds text')
    const next = drafts.ensureEmptyDraft()
    expect(next.key).not.toBe(shown.key)
    drafts.open(shown.key)
    expect(drafts.ensureEmptyDraft()).toBe(next)
  })

  it('a new empty draft clears the other empty ones, never one that holds something', () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    const emptyA = drafts.create()
    const emptyB = drafts.create()
    const typed = drafts.create()
    chat.setDraft(typed.key, 'keep me')
    const kept = drafts.ensureEmptyDraft()
    expect(kept).toBe(emptyA)
    expect(drafts.get(emptyB.key)).toBeUndefined()
    expect(drafts.get(typed.key)).toBeDefined()
  })

  it('is listed only once it has text: in its composer, or its exchange; an image alone is not', () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    const draft = drafts.create()
    expect(drafts.rows).toEqual([])
    chat.composerImageDrafts.set(draft.key, [image])
    expect(drafts.rows).toEqual([])
    chat.setDraft(draft.key, 'typed')
    expect(drafts.rows.map((row) => row.id)).toEqual([draft.key])
    chat.setDraft(draft.key, '')
    expect(drafts.rows).toEqual([])
    draft.messages.push(userMessage('sent, not answered'))
    expect(drafts.rows).toMatchObject([
      {
        id: draft.key,
        draft: true,
        title: 'New Chat',
        updatedAt: draft.listedAt,
        lastMessage: { content: 'sent, not answered' },
      },
    ])
  })

  it('with only an image is still the empty draft "new conversation" returns to, image kept', () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    const pictured = drafts.ensureEmptyDraft()
    drafts.open(pictured.key)
    chat.composerImageDrafts.set(pictured.key, [image])
    expect(drafts.ensureEmptyDraft()).toBe(pictured)
    expect(chat.composerImageDrafts.get(pictured.key)).toEqual([image])
    // One not on screen is an empty one too: another empty draft clears it, image and all.
    drafts.close()
    const other = drafts.create()
    expect(drafts.ensureEmptyDraft()).toBe(pictured)
    expect(drafts.get(other.key)).toBeUndefined()
  })

  describe('its row time', () => {
    beforeEach(() => vi.useFakeTimers({ now: 1_000 }))
    afterEach(() => vi.useRealTimers())

    it('is when it got its text, however long it waited empty, and typing never moves it', () => {
      const drafts = useDraftStore()
      const chat = useChatStore()
      const draft = drafts.ensureEmptyDraft()
      drafts.open(draft.key)
      vi.setSystemTime(5_000_000)
      // Reused empty, by "new conversation", it is still the empty one it was.
      expect(drafts.ensureEmptyDraft()).toBe(draft)
      vi.setSystemTime(9_000_000)
      chat.setDraft(draft.key, 'a')
      expect(drafts.rows[0]?.updatedAt).toBe(9_000_000)
      vi.setSystemTime(9_500_000)
      chat.setDraft(draft.key, 'ab')
      expect(drafts.rows[0]?.updatedAt).toBe(9_000_000)
      expect(drafts.rows[0]?.lastMessage?.content).toBe('ab')
    })

    it('is when its first send gave it an exchange, for one sent without text', () => {
      const drafts = useDraftStore()
      const draft = drafts.create()
      vi.setSystemTime(7_000_000)
      draft.messages.push(userMessage(''))
      expect(drafts.rows[0]?.updatedAt).toBe(7_000_000)
    })
  })

  it('typing rebuilds the rows only when a listed draft changed', () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    const listed = drafts.create()
    chat.setDraft(listed.key, 'a')
    const rows = drafts.rows
    // Text typed into a conversation's composer, or a draft not listed, changes no row.
    chat.setDraft('session_1', 'typed into a conversation')
    drafts.create()
    expect(drafts.rows).toBe(rows)
    chat.setDraft(listed.key, 'ab')
    expect(drafts.rows).not.toBe(rows)
    expect(drafts.rows.map((row) => row.lastMessage?.content)).toEqual(['ab'])
  })

  it('writes the kept drafts once one comes or goes, not on every keystroke', async () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    const setItem = vi.spyOn(Storage.prototype, 'setItem')
    const writes = () => setItem.mock.calls.filter(([key]) => key.includes('new_chat_drafts'))
    const draft = drafts.create()
    chat.setDraft(draft.key, 'a')
    await nextTick()
    expect(writes()).toHaveLength(1)
    chat.setDraft(draft.key, 'ab')
    chat.setDraft('session_1', 'typed into a conversation')
    await nextTick()
    expect(writes()).toHaveLength(1)
    chat.setDraft(draft.key, '')
    await nextTick()
    expect(writes()).toHaveLength(2)
    setItem.mockRestore()
  })

  it('one with text is back after a reload; an empty one is not', async () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    const typed = drafts.create()
    drafts.create()
    chat.setDraft(typed.key, 'survives')
    await nextTick()

    setActivePinia(createPinia())
    const reloaded = useDraftStore()
    expect(Object.keys(reloaded.drafts)).toEqual([typed.key])
    expect(reloaded.get(typed.key)?.listedAt).toBe(typed.listedAt)
    expect(reloaded.rows.map((row) => row.lastMessage?.content)).toEqual(['survives'])
  })

  it('an unknown key opens as a new empty draft under that key', () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    chat.setActiveConversation('session_1')
    drafts.open('from-another-tab')
    expect(drafts.openKey).toBe('from-another-tab')
    expect(drafts.get('from-another-tab')?.messages).toEqual([])
    expect(chat.activeConversationId).toBeNull()
    expect(drafts.rows).toEqual([])
  })

  it('spent at its 202: gone, its key leading to the branch', () => {
    const drafts = useDraftStore()
    const draft = drafts.create()
    drafts.open(draft.key)
    draft.messages.push(userMessage('first'))
    drafts.adopt(draft.key, 'session_1')
    expect(drafts.get(draft.key)).toBeUndefined()
    expect(drafts.adopted[draft.key]).toBe('session_1')
    expect(drafts.openKey).toBeNull()
    expect(drafts.rows).toEqual([])
  })

  it('an account reset clears every draft and what was kept of them', async () => {
    const drafts = useDraftStore()
    const chat = useChatStore()
    const typed = drafts.create()
    chat.setDraft(typed.key, 'private')
    await nextTick()
    drafts.reset()
    chat.reset()
    expect(drafts.drafts).toEqual({})
    setActivePinia(createPinia())
    expect(useDraftStore().drafts).toEqual({})
  })
})
