import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { profile2 } from '@/features/chat/__tests__/profile2'
import { createPinia, setActivePinia } from 'pinia'
import { useChat } from '@/features/chat/composables/useChat'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type { StreamChatCallbacks } from '@/shared/api/chatApi'
import type { WireEvent, NativeMessageRow } from '@/shared/types'
import { nativeRow, nativeToolResultRow } from '@/features/chat/__tests__/nativeRowFixture'

vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(),
  streamSessionEvents: vi.fn(),
  fetchSessions: vi.fn(async () => ({ sessions: [] })),
  fetchSessionMessages: vi.fn(),
  queueMessage: vi.fn(),
  withdrawQueuedMessage: vi.fn(),
}))

const api = await import('@/features/chat/api/chatApi')
const streamChat = vi.mocked(api.streamChatMessage)
const fetchMessages = vi.mocked(api.fetchSessionMessages)

const THREAD = 'session_compaction'
const SESSION = 'sess_compaction'

// user, assistant with a tool call (split into text + tool fragments), tool result, answer.
const HISTORY: NativeMessageRow[] = [
  nativeRow({ no: 1, branch_id: SESSION, role: 'user', text: 'q1' }),
  nativeRow({
    no: 2,
    branch_id: SESSION,
    id: 'msg_read',
    role: 'assistant',
    parts: [
      { t: 'text', text: 'reading' },
      { t: 'tool_call', call: 'tc1', name: 'Read', args: '{}' },
    ],
  }),
  nativeToolResultRow('tc1', 'log', { no: 3, branch_id: SESSION }),
  nativeRow({ no: 4, branch_id: SESSION, id: 'msg_a1', role: 'assistant', text: 'a1' }),
  nativeRow({ no: 5, branch_id: SESSION, role: 'user', text: 'q2' }),
  nativeRow({ no: 6, branch_id: SESSION, id: 'msg_a2', role: 'assistant', text: 'a2' }),
]

const setup = () => {
  const chat = useChat()
  chat.conversations.value.unshift({
    id: THREAD,
    sessionId: SESSION,
    title: 'Compaction',
    updatedAt: Date.now(),
    unreadCount: 0,
  })
  chat.messages.value[THREAD] = []
  chat.activeConversationId.value = THREAD
  return chat
}

const dividers = (chat: ReturnType<typeof setup>) =>
  chat.messages.value[THREAD]!.filter((m) => m.compactedAbove).map((m) => m.id)

describe('上下文压缩：历史分隔线', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    fetchMessages.mockReset()
  })
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('未压缩的会话没有分隔线', async () => {
    const chat = setup()
    fetchMessages.mockResolvedValueOnce({ messages: HISTORY })
    await chat.loadSessionMessages(THREAD, { force: true })
    expect(dividers(chat)).toEqual([])
  })

  it('分隔线在起点消息拆出的第一段上方；刷新后随起点移动，只保留一条', async () => {
    const chat = setup()
    fetchMessages.mockResolvedValueOnce({
      messages: HISTORY,
      context_start: { no: 2, uid: 'msg_read' },
    })
    await chat.loadSessionMessages(THREAD, { force: true })
    expect(dividers(chat)).toEqual(['msg_read'])

    // A later compaction moves the boundary; the reused message objects drop the old flag.
    fetchMessages.mockResolvedValueOnce({
      messages: HISTORY,
      context_start: { no: 6, uid: 'msg_a2' },
    })
    await chat.loadSessionMessages(THREAD, { force: true })
    expect(dividers(chat)).toEqual(['msg_a2'])
  })

  it('没有公开 ID 的旧消息按 DB id 定位', async () => {
    const chat = setup()
    fetchMessages.mockResolvedValueOnce({
      messages: HISTORY,
      context_start: { no: 5 },
    })
    await chat.loadSessionMessages(THREAD, { force: true })
    expect(chat.messages.value[THREAD]!.find((m) => m.compactedAbove)?.dbId).toBe(5)
  })
})

describe('上下文压缩：实时', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    streamChat.mockReset()
    fetchMessages.mockReset()
    fetchMessages.mockRejectedValue(new Error('db down'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })
  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  const STARTED: WireEvent = { type: 'RUN_STARTED', threadId: THREAD, runId: 'run_1' }
  const step = (type: 'STEP_STARTED' | 'STEP_FINISHED'): WireEvent => ({
    type,
    stepName: 'context_compaction',
  })
  const marker = (uid: string): WireEvent => ({
    type: 'ACTIVITY_SNAPSHOT',
    messageId: 'context_compaction',
    activityType: 'context_compaction',
    content: { message_id: 0, message_uid: uid },
    replace: true,
  })

  it('压缩期间工作条进入压缩态；完成后分隔线落在保留的回复上，阶段退出', async () => {
    const chat = setup()
    const phases: (string | undefined)[] = []
    let divided: string[] = []
    streamChat.mockImplementationOnce(async (_req, cbs: StreamChatCallbacks) => {
      const phase = () => phases.push(useChatStore().runTiming(THREAD)?.phase)
      profile2(cbs)(STARTED)
      profile2(cbs)({ type: 'TEXT_MESSAGE_START', messageId: 'msg_keep', role: 'assistant' })
      profile2(cbs)({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'msg_keep', delta: '先读日志' })
      profile2(cbs)({ type: 'TEXT_MESSAGE_END', messageId: 'msg_keep' })
      phase()
      profile2(cbs)(step('STEP_STARTED'))
      phase()
      profile2(cbs)(marker('msg_keep'))
      profile2(cbs)(step('STEP_FINISHED'))
      phase()
      divided = dividers(chat)
      profile2(cbs)({ type: 'TEXT_MESSAGE_START', messageId: 'msg_next', role: 'assistant' })
      profile2(cbs)({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'msg_next', delta: '继续' })
      profile2(cbs)({ type: 'RUN_FINISHED', threadId: THREAD, runId: 'run_1' })
      cbs.onDone?.()
    })
    await chat.sendMessage({ text: 'q' })
    expect(phases).toEqual([undefined, 'compacting', undefined])
    expect(divided).toHaveLength(1)
    expect(chat.messages.value[THREAD]!.find((m) => m.compactedAbove)?.content).toBe('先读日志')
  })

  it('压缩失败（只有开始和结束）不留分隔线；运行中断时运行随之结束（压缩态只在运行中显示）', async () => {
    const chat = setup()
    streamChat.mockImplementationOnce(async (_req, cbs: StreamChatCallbacks) => {
      profile2(cbs)(STARTED)
      profile2(cbs)(step('STEP_STARTED'))
      profile2(cbs)({ type: 'RUN_ERROR', message: 'compact context: summary is empty' })
      cbs.onDone?.()
    })
    await chat.sendMessage({ text: 'q' })
    expect(dividers(chat)).toEqual([])
    expect(useChatStore().runTiming(THREAD)?.finishedAt).toBeDefined()
  })

  it('其它步骤不触发压缩态', async () => {
    const chat = setup()
    let phase: string | undefined = 'unset'
    streamChat.mockImplementationOnce(async (_req, cbs: StreamChatCallbacks) => {
      profile2(cbs)(STARTED)
      profile2(cbs)({ type: 'STEP_STARTED', stepName: 'planning' })
      phase = useChatStore().runTiming(THREAD)?.phase
      profile2(cbs)({ type: 'RUN_FINISHED', threadId: THREAD, runId: 'run_1' })
      cbs.onDone?.()
    })
    await chat.sendMessage({ text: 'q' })
    expect(phase).toBeUndefined()
  })
})
