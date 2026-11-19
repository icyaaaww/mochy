import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'

vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(),
  // The resume probe stays open, so it never closes (cancels) the restored card.
  streamSessionEvents: vi.fn(() => new Promise(() => {})),
  fetchSessions: vi.fn(async () => ({ sessions: [] })),
  fetchSessionMessages: vi.fn(),
  fetchPendingQuestions: vi.fn(),
}))

const api = await import('@/features/chat/api/chatApi')
const fetchMessages = vi.mocked(api.fetchSessionMessages)
const fetchQuestions = vi.mocked(api.fetchPendingQuestions)

import { useChat } from './useChat'
import { questionRecovery } from '../questionRecoveryStorage'

const THREAD = 'session_q'
const history = (withResult = false) => ({
  messages: [
    { id: 1, role: 'user', content: 'pick a db' },
    {
      id: 2,
      role: 'assistant',
      content: '',
      tool_calls: [
        {
          id: 'q1',
          type: 'function',
          function: { name: 'AskUserQuestion', arguments: '{"questions":[]}' },
        },
      ],
    },
    ...(withResult ? [{ id: 3, role: 'tool', content: 'answered', tool_call_id: 'q1' }] : []),
  ],
})

const setup = () => {
  const scope = effectScope()
  const chat = scope.run(() => useChat())
  if (!chat) throw new Error('chat scope was not initialized')
  chat.conversations.value.push({ id: THREAD, title: 't', updatedAt: 0, unreadCount: 0 })
  return { chat, scope }
}
const card = (chat: ReturnType<typeof useChat>, id = 'q1') =>
  chat.messages.value[THREAD]?.flatMap((m) => m.tool_calls ?? []).find((tc) => tc.id === id)

describe('restoring pending AskUserQuestion cards', () => {
  let scope: ReturnType<typeof effectScope> | undefined
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    fetchMessages.mockResolvedValue(history() as never)
    fetchQuestions.mockResolvedValue([])
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    scope?.stop()
    vi.restoreAllMocks()
  })

  it('asks the server for pending questions when a conversation opens, and shows them', async () => {
    fetchQuestions.mockResolvedValue([
      { tool_call_id: 'q1', status: 'pending', expires_in_ms: 20000, timeout_ms: 30000 },
    ])
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(fetchQuestions).toHaveBeenCalledWith(THREAD)
    expect(card(s.chat)?.meta?.askUser).toMatchObject({ status: 'pending', timeoutMs: 30000 })
  })

  it('carries the server prompt so the card renders the gate', async () => {
    const prompt = {
      kind: 'mount_machine',
      question: '是否允许本会话使用你的电脑？',
      detail: 'd',
      header: '使用电脑',
      options: [
        { label: '允许', description: 'a' },
        { label: '拒绝', description: 'b' },
      ],
      default: '拒绝',
    }
    fetchQuestions.mockResolvedValue([{ tool_call_id: 'q1', status: 'pending', prompt }])
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(card(s.chat)?.meta?.askUser).toEqual({ status: 'pending', prompt })
  })

  it('applies a superseded state from the server', async () => {
    fetchQuestions.mockResolvedValue([{ tool_call_id: 'q1', status: 'superseded' }])
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(card(s.chat)?.meta?.askUser).toEqual({ status: 'superseded' })
  })

  it('leaves cards untouched when nothing is pending', async () => {
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(card(s.chat)).toBeDefined()
    expect(card(s.chat)?.meta?.askUser).toBeUndefined()
  })

  it('ignores questions for tool calls it does not show, and malformed entries', async () => {
    fetchQuestions.mockResolvedValue([
      { tool_call_id: 'elsewhere', status: 'pending' },
      { tool_call_id: 'q1', status: 'weird' },
    ])
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(card(s.chat)?.meta?.askUser).toBeUndefined()
  })

  it('does not reopen a question whose result is already in history', async () => {
    fetchMessages.mockResolvedValue(history(true) as never)
    fetchQuestions.mockResolvedValue([{ tool_call_id: 'q1', status: 'pending' }])
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(card(s.chat)?.result).toBe('answered')
    expect(card(s.chat)?.meta?.askUser).toBeUndefined()
  })

  it('keeps a newer stream update that landed while the request was in flight', async () => {
    let resolve!: (v: Awaited<ReturnType<typeof api.fetchPendingQuestions>>) => void
    fetchQuestions.mockReturnValueOnce(new Promise((r) => (resolve = r)))
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    const tc = card(s.chat)
    if (!tc) throw new Error('card missing')
    tc.meta = { ...tc.meta, askUser: { status: 'timed_out' } }
    resolve([{ tool_call_id: 'q1', status: 'pending', expires_in_ms: 1000 }])
    await flushPromises()
    expect(card(s.chat)?.meta?.askUser).toEqual({ status: 'timed_out' })
  })

  it('tolerates a failed request', async () => {
    fetchQuestions.mockRejectedValue(new Error('down'))
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(console.warn).toHaveBeenCalled()
    expect(card(s.chat)?.meta?.askUser).toBeUndefined()
  })

  it('asks again when an already loaded conversation is reselected', async () => {
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    fetchQuestions.mockResolvedValue([{ tool_call_id: 'q1', status: 'pending' }])
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(fetchQuestions).toHaveBeenCalledTimes(2)
    expect(card(s.chat)?.meta?.askUser).toEqual({ status: 'pending' })
  })

  it('never asks for an unsaved local conversation', async () => {
    const s = setup()
    scope = s.scope
    s.chat.createConversation()
    await s.chat.selectConversation(s.chat.activeConversationId.value as string)
    await flushPromises()
    expect(fetchQuestions).not.toHaveBeenCalled()
  })
})

// An answer submitted while the server was unreachable is kept for a refresh until
// the server's outcome is known. No card is mounted in these tests: the outcome in
// history is enough, whichever row is on screen.
describe('an answer kept for refresh', () => {
  let scope: ReturnType<typeof effectScope> | undefined
  const submitted = [{ selected: ['Continue'] }]
  const keep = (call = 'q1') =>
    questionRecovery(THREAD, call).write({
      drafts: [{ selected: ['Continue'], otherChosen: false, other: '' }],
      submitted,
    })
  const kept = (call = 'q1') => questionRecovery(THREAD, call).read()?.submitted
  const settled = (askUser: Record<string, unknown>) => ({
    messages: [
      ...history().messages,
      {
        id: 3,
        role: 'tool',
        content: 'done',
        tool_call_id: 'q1',
        extra: { _display: { ask_user_question: askUser } },
      },
    ],
  })
  const answered = settled({ status: 'answered', answers: submitted })
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    sessionStorage.clear()
    fetchQuestions.mockResolvedValue([])
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    scope?.stop()
    vi.restoreAllMocks()
  })

  it('is kept while the server is down, and dropped once it took the answer', async () => {
    keep()
    fetchMessages.mockRejectedValue(new Error('down'))
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(kept()).toEqual(submitted)
    // Back up: the answer this tab sent before the refresh was taken, so the page
    // never sees the question open.
    fetchMessages.mockResolvedValue(answered as never)
    await s.chat.loadSessionMessages(THREAD, { force: true })
    expect(card(s.chat)?.meta?.askUser).toEqual({ status: 'answered', answers: submitted })
    expect(kept()).toBeUndefined()
  })

  it('is dropped by a reload equal to what is shown', async () => {
    fetchMessages.mockResolvedValue(answered as never)
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    const shown = card(s.chat)
    keep()
    await s.chat.loadSessionMessages(THREAD, { force: true })
    // The reload is a no-op for the view, and still settles the kept answer.
    expect(card(s.chat)).toBe(shown)
    expect(card(s.chat)?.meta?.askUser).toBe(shown?.meta?.askUser)
    expect(kept()).toBeUndefined()
  })

  it('is kept while history still shows the question open', async () => {
    keep()
    fetchMessages.mockResolvedValue(history() as never)
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(kept()).toEqual(submitted)
  })

  it.each(['cancelled', 'timed_out', 'superseded'])(
    'is dropped when history shows the question %s',
    async (status) => {
      keep()
      fetchMessages.mockResolvedValue(settled({ status }) as never)
      const s = setup()
      scope = s.scope
      await s.chat.selectConversation(THREAD)
      await flushPromises()
      expect(kept()).toBeUndefined()
    }
  )

  it("keeps another question's answer", async () => {
    keep()
    keep('q2')
    fetchMessages.mockResolvedValue(answered as never)
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(kept()).toBeUndefined()
    expect(kept('q2')).toEqual(submitted)
  })
})

// The question round of a run that started meanwhile (a queued turn's wake) can end
// between the history read and the round resume: the stream then starts after a
// round the page has not shown, and its question would find no card to land on.
describe('a question asked by a round the history load missed', () => {
  let scope: ReturnType<typeof effectScope> | undefined
  const asked = {
    messages: [
      { id: 1, role: 'user', content: 'pick a db' },
      {
        id: 2,
        role: 'assistant',
        content: '',
        extra: { _message_uid: 'msg_ask' },
        tool_calls: [
          {
            id: 'q1',
            type: 'function',
            function: { name: 'AskUserQuestion', arguments: '{"questions":[]}' },
          },
        ],
      },
    ],
  }
  // A resume stream: it opens, sends its events and stays open until aborted (a
  // stream aborted by its own events ends at once, as fetch does).
  const resume = (events: Array<Record<string, unknown>>) =>
    vi.mocked(api.streamSessionEvents).mockImplementationOnce(async (_id, cbs, signal) => {
      const aborted = () => new DOMException('aborted', 'AbortError')
      cbs.onOpen?.()
      for (const event of events) cbs.onEvent?.(event as never)
      if (signal?.aborted) throw aborted()
      await new Promise((_, reject) => signal?.addEventListener('abort', () => reject(aborted())))
    })
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    fetchMessages.mockReset()
    vi.mocked(api.streamSessionEvents).mockReset()
    fetchQuestions.mockResolvedValue([])
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    scope?.stop()
    vi.restoreAllMocks()
    vi.mocked(api.streamSessionEvents)
      .mockReset()
      .mockImplementation(() => new Promise(() => {}))
  })

  it('reloads the history before streaming that round, so the card is shown and pending', async () => {
    // Read before the question round ended; read again once it has.
    fetchMessages
      .mockResolvedValueOnce({ messages: [asked.messages[0]] } as never)
      .mockResolvedValue(asked as never)
    const started = { type: 'RUN_STARTED', threadId: THREAD, runId: 'run_w', roundAfter: 'msg_ask' }
    const question = {
      type: 'CUSTOM',
      name: 'ask_user_question',
      value: { tool_call_id: 'q1', status: 'pending', expires_in_ms: 30000, timeout_ms: 30000 },
    }
    resume([started, question])
    resume([started, question])
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(card(s.chat)?.meta?.askUser).toMatchObject({ status: 'pending' })
    expect(api.streamSessionEvents).toHaveBeenCalledTimes(2)
  })

  it('streams at once when the history already holds that round', async () => {
    fetchMessages.mockResolvedValue(asked as never)
    resume([
      { type: 'RUN_STARTED', threadId: THREAD, runId: 'run_w', roundAfter: 'msg_ask' },
      {
        type: 'CUSTOM',
        name: 'ask_user_question',
        value: { tool_call_id: 'q1', status: 'pending', expires_in_ms: 30000, timeout_ms: 30000 },
      },
    ])
    const s = setup()
    scope = s.scope
    await s.chat.selectConversation(THREAD)
    await flushPromises()
    expect(card(s.chat)?.meta?.askUser).toMatchObject({ status: 'pending' })
    expect(api.streamSessionEvents).toHaveBeenCalledTimes(1)
    expect(fetchMessages).toHaveBeenCalledTimes(1)
  })
})
