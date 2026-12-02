import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { profile2 } from '@/features/chat/__tests__/profile2'
import { effectScope } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import type { WireEvent } from '@/shared/types'

vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(),
  streamSessionEvents: vi.fn(),
  cancelRunAdmission: vi.fn(async () => {}),
  fetchSessions: vi.fn(async () => ({ sessions: [] })),
  fetchSessionMessages: vi.fn(),
  fetchPendingQuestions: vi.fn(async () => []),
  queueMessage: vi.fn(),
  withdrawQueuedMessage: vi.fn(),
}))
vi.mock('@/shared/services/systemNotification', () => ({ showSystemNotification: vi.fn() }))

const api = await import('@/features/chat/api/chatApi')
const { showSystemNotification } = await import('@/shared/services/systemNotification')
const { usePreferenceStore } = await import('@/shared/stores/preferenceStore')
const { useChat } = await import('./useChat')
const streamChat = vi.mocked(api.streamChatMessage)
const streamSession = vi.mocked(api.streamSessionEvents)
const fetchMessages = vi.mocked(api.fetchSessionMessages)
const notify = vi.mocked(showSystemNotification)

// Both ways a tab follows a run, a turn it sent and a run it resumed, notify a
// question that starts waiting, for the conversation it runs in, while the page is
// in the background. A run's end is the activity feed's to report, not the stream's.
const THREAD = 'session_notify'
const RUN_STARTED: WireEvent = { type: 'RUN_STARTED', threadId: THREAD, runId: 'run_1' }
const RUN_FINISHED: WireEvent = { type: 'RUN_FINISHED', threadId: THREAD, runId: 'run_1' }
// A question notifies once per tab, so each test asks one of its own.
const question = (id: string): WireEvent[] => [
  { type: 'TOOL_CALL_START', toolCallId: id, toolCallName: 'AskUserQuestion' },
  {
    type: 'TOOL_CALL_ARGS',
    toolCallId: id,
    delta: '{"questions":[{"question":"用哪个数据库？","header":"","options":[]}]}',
  },
  { type: 'TOOL_CALL_END', toolCallId: id },
  { type: 'CUSTOM', name: 'ask_user_question', value: { tool_call_id: id, status: 'pending' } },
]

let scope: ReturnType<typeof effectScope> | undefined
const setup = () => {
  scope = effectScope()
  const chat = scope.run(() => useChat())
  if (!chat) throw new Error('chat scope was not initialized')
  chat.conversations.value.unshift({
    id: THREAD,
    sessionId: THREAD,
    title: '修复登录',
    updatedAt: 0,
    unreadCount: 0,
  })
  return chat
}

describe('a followed run hands the turn back', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    usePreferenceStore().setSystemNotifications(true)
    vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden')
    notify.mockResolvedValue(undefined)
    fetchMessages.mockResolvedValue({ messages: [] } as never)
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    scope?.stop()
    localStorage.clear()
  })

  it('a sent turn reports a question that starts waiting, and not its end', async () => {
    const chat = setup()
    chat.messages.value[THREAD] = []
    chat.activeConversationId.value = THREAD
    streamChat.mockImplementationOnce(async (_req, cbs) => {
      profile2(cbs)(RUN_STARTED)
      for (const event of question('q-sent')) profile2(cbs)(event)
      profile2(cbs)(RUN_FINISHED)
      cbs.onDone?.()
    })
    await chat.sendMessage({ text: '登录失败了' })
    expect(notify).toHaveBeenCalledTimes(1)
    expect(notify).toHaveBeenCalledWith({
      title: '修复登录',
      body: '用哪个数据库？',
      tag: 'question:q-sent',
      path: `/chat/c/${THREAD}`,
    })
  })

  it('a resumed run reports a question that starts waiting', async () => {
    const chat = setup()
    let finish = () => {}
    let ended = false
    streamSession.mockImplementationOnce(async (_id, cbs) => {
      cbs.onOpen?.()
      profile2(cbs)(RUN_STARTED)
      for (const event of question('q-resumed')) profile2(cbs)(event)
      await new Promise<void>((resolve) => (finish = resolve))
      profile2(cbs)({ type: 'RUN_ERROR', message: '渠道请求失败' })
      cbs.onDone?.()
      ended = true
    })
    await chat.selectConversation(THREAD)
    await vi.waitFor(() => expect(notify).toHaveBeenCalledTimes(1))
    expect(notify).toHaveBeenCalledWith(
      expect.objectContaining({
        title: '修复登录',
        body: '用哪个数据库？',
        tag: 'question:q-resumed',
      })
    )
    finish()
    await vi.waitFor(() => expect(ended).toBe(true))
    expect(notify).toHaveBeenCalledTimes(1)
  })
})
