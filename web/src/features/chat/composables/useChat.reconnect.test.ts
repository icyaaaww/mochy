import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { toRaw, watch } from 'vue'
import { useChat } from '@/features/chat/composables/useChat'
import { extractConversationAvatars } from '@/features/chat/utils/responders'
import { ApiClientError } from '@/shared/api/errors'
import type { AgUiEvent, SessionMessagesResponse } from '@/shared/types'
import type { StreamChatCallbacks } from '@/shared/api/chatApi'
import type { Message } from '@/features/chat/types'
import { useChatStore } from '@/features/chat/stores/chatStore'

vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(),
  streamSessionEvents: vi.fn(),
  cancelRunAdmission: vi.fn(async () => {}),
  fetchSessions: vi.fn(async () => ({ sessions: [] })),
  fetchSessionMessages: vi.fn(),
  queueMessage: vi.fn(),
  withdrawQueuedMessage: vi.fn(),
}))

const api = await import('@/features/chat/api/chatApi')
const streamChat = vi.mocked(api.streamChatMessage)
const streamSession = vi.mocked(api.streamSessionEvents)
const fetchMessages = vi.mocked(api.fetchSessionMessages)

const THREAD = 'session_reconnect'

// One server run: every event tagged with the stream offset (SSE id) of the chunk
// that produced it. Round 1 = offsets 0..4 (text, tool call streamed over two
// chunks, END); round 2 starts at 5 (tool result, then the final text).
type Tagged = [AgUiEvent, string]
const LOG: Tagged[] = [
  [{ type: 'TEXT_MESSAGE_START', messageId: 'msg_a', role: 'assistant' }, '0'],
  [{ type: 'TEXT_MESSAGE_CONTENT', messageId: 'msg_a', delta: 'Hel' }, '0'],
  [{ type: 'TEXT_MESSAGE_CONTENT', messageId: 'msg_a', delta: 'lo' }, '1'],
  [{ type: 'TEXT_MESSAGE_END', messageId: 'msg_a' }, '2'],
  [{ type: 'TOOL_CALL_START', toolCallId: 'tc1', toolCallName: 'search' }, '2'],
  [{ type: 'TOOL_CALL_ARGS', toolCallId: 'tc1', delta: '{"q":' }, '2'],
  [{ type: 'TOOL_CALL_ARGS', toolCallId: 'tc1', delta: '"x"}' }, '3'],
  [{ type: 'TOOL_CALL_END', toolCallId: 'tc1' }, '4'],
  [{ type: 'TOOL_CALL_RESULT', toolCallId: 'tc1', content: 'found' }, '5'],
  [{ type: 'TEXT_MESSAGE_START', messageId: 'msg_b', role: 'assistant' }, '6'],
  [{ type: 'TEXT_MESSAGE_CONTENT', messageId: 'msg_b', delta: 'Done' }, '6'],
]
const ROUND2_START = 5
const RUN_STARTED: AgUiEvent = { type: 'RUN_STARTED', threadId: THREAD, runId: 'run_1' }
const RUN_FINISHED: AgUiEvent = { type: 'RUN_FINISHED', threadId: THREAD, runId: 'run_1' }

const netDown = () => new ApiClientError({ kind: 'network', message: 'net down', retryable: true })
const aborted = () => new ApiClientError({ kind: 'abort', message: 'aborted', retryable: false })
// The run finished during the outage and left the server's registry.
const runGone = () =>
  new ApiClientError({ kind: 'http', status: 404, message: 'run not found', retryable: false })

/** POST /chat delivers RUN_STARTED + the first `cut` log events, then the connection drops. */
const postDropsAfter = (cut: number, onDrop?: () => void) =>
  streamChat.mockImplementationOnce(async (_req, cbs: StreamChatCallbacks) => {
    cbs.onEvent?.(RUN_STARTED)
    for (const [e, id] of LOG.slice(0, cut)) cbs.onEvent?.(e, id)
    cbs.onError?.('net down')
    onDrop?.()
    throw netDown()
  })

interface ServerOpts {
  base?: number // oldest retained offset (earlier chunks were checkpointed away)
  live?: number // stream head when the resume began (RUN_STARTED.liveOffset)
  dropAfter?: number // drop the connection after this many content events
  idle?: boolean // nothing live follows the backlog: the run stays open until aborted
  onOpen?: () => void
  onEvent?: (id: string) => void // after each content event is applied
  onReplayEnd?: () => void // after the replay_end marker is applied
}

const REPLAY_END: AgUiEvent = { type: 'CUSTOM', name: 'replay_end' }

/** GET /sessions/:id/events following the backend resume contract. */
const serverResume = (opts: ServerOpts = {}) =>
  streamSession.mockImplementationOnce(async (_id, cbs, signal, from = 0) => {
    const base = opts.base ?? 0
    const start = from === 'round' ? ROUND2_START : Math.max(from, base)
    cbs.onOpen?.()
    opts.onOpen?.()
    cbs.onEvent?.({
      ...RUN_STARTED,
      resumeOffset: start,
      ...(opts.live === undefined ? {} : { liveOffset: opts.live }),
    })
    if (signal?.aborted) throw aborted()
    // Sent once every chunk below the live offset is written (no id: it is no chunk).
    let backlog = opts.live !== undefined
    const endBacklog = (next: number) => {
      if (!backlog || next < opts.live!) return
      backlog = false
      cbs.onEvent?.(REPLAY_END)
      opts.onReplayEnd?.()
    }
    endBacklog(start)
    let sent = 0
    for (const [e, id] of LOG) {
      if (Number(id) < start) continue
      if (opts.idle && Number(id) >= opts.live!) break
      endBacklog(Number(id))
      if (sent++ === opts.dropAfter) throw netDown()
      cbs.onEvent?.(e, id)
      opts.onEvent?.(id)
    }
    endBacklog(Number(LOG.at(-1)![1]) + 1)
    if (opts.idle) {
      await new Promise((_, reject) => signal?.addEventListener('abort', () => reject(aborted())))
    }
    cbs.onEvent?.(RUN_FINISHED)
    cbs.onDone?.()
  })

/** What the user sees, minus volatile ids/timestamps. */
const view = (list: Message[]) =>
  list.map((m) => ({
    role: m.role,
    content: m.content,
    status: m.status,
    retryHint: m.retryHint,
    tools: m.tool_calls?.map((tc) => ({ id: tc.id, args: tc.args, result: tc.result })),
  }))

const setup = () => {
  const chat = useChat()
  chat.conversations.value.unshift({
    id: THREAD,
    sessionId: 'sess_reconnect',
    title: 'Reconnect',
    updatedAt: Date.now(),
    unreadCount: 0,
  })
  chat.messages.value[THREAD] = []
  chat.activeConversationId.value = THREAD
  return chat
}

// The authoritative end-of-run DB refresh is out of scope here; failing it keeps the
// streamed list on screen (and exercises the "failed refresh never blanks" rule).
const dbUnavailable = () => fetchMessages.mockRejectedValue(new Error('db down'))

describe('useChat 断线重连：从游标精确续接', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    streamChat.mockReset()
    streamSession.mockReset()
    vi.mocked(api.cancelRunAdmission).mockReset().mockResolvedValue(undefined)
    fetchMessages.mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
    localStorage.clear()
  })

  const runUninterrupted = async () => {
    streamChat.mockImplementationOnce(async (_req, cbs: StreamChatCallbacks) => {
      cbs.onEvent?.(RUN_STARTED)
      for (const [e, id] of LOG) cbs.onEvent?.(e, id)
      cbs.onEvent?.(RUN_FINISHED)
      cbs.onDone?.()
    })
    dbUnavailable()
    const chat = setup()
    await chat.sendMessage('q')
    return view(chat.messages.value[THREAD]!)
  }

  it('continue admission waits visibly and clears waiting on RUN_STARTED', async () => {
    const chat = setup()
    const store = useChatStore()
    streamChat.mockImplementationOnce(async (_request, callbacks) => {
      callbacks.onRetry?.()
      expect(store.runTiming(THREAD)?.reconnecting).toBe(true)
      callbacks.onEvent?.(RUN_STARTED)
      expect(store.runTiming(THREAD)?.reconnecting).toBeFalsy()
      callbacks.onEvent?.(RUN_FINISHED)
      callbacks.onDone?.()
    })
    dbUnavailable()
    await chat.continueRun(THREAD, { model: 'model-1' })
    expect(chat.isStreaming.value).toBe(false)
  })

  it('stopping an unconfirmed continue waits for the exact run cancellation receipt', async () => {
    const chat = setup()
    let confirm = () => {}
    let retry = () => {}
    vi.mocked(api.cancelRunAdmission).mockImplementationOnce(
      (_runId, onRetry) =>
        new Promise<void>((resolve) => {
          confirm = resolve
          retry = () => onRetry?.()
        })
    )
    let signal: AbortSignal | undefined
    streamChat.mockImplementationOnce(async (_request, callbacks, abortSignal) => {
      signal = abortSignal
      callbacks.onRetry?.()
      await new Promise<void>((_resolve, reject) => {
        abortSignal?.addEventListener('abort', () => reject(aborted()), { once: true })
      })
    })
    dbUnavailable()
    const store = useChatStore()
    const waiting = chat.continueRun(THREAD, { model: 'model-1' })
    expect(store.runTiming(THREAD)?.reconnecting).toBe(true)
    chat.stopStreaming(THREAD)
    expect(signal?.aborted).toBe(true)
    expect(api.cancelRunAdmission).toHaveBeenCalledWith(
      streamChat.mock.calls[0]![0].runId,
      expect.any(Function)
    )
    expect(chat.isStreaming.value).toBe(true)
    // Stopping at once; held up by an outage only once the receipt is retried.
    expect(store.runTiming(THREAD)).toMatchObject({ stopping: true })
    expect(store.runTiming(THREAD)?.reconnecting).toBeFalsy()
    retry()
    expect(store.runTiming(THREAD)?.reconnecting).toBe(true)
    chat.stopStreaming(THREAD)
    expect(api.cancelRunAdmission).toHaveBeenCalledTimes(1)
    confirm()
    await waiting
    expect(chat.isStreaming.value).toBe(false)
    // The receipt arrived: nothing waits for the stop any more (the banner leaves).
    expect(store.runTiming(THREAD)?.stopping).toBeUndefined()
    expect(streamSession).not.toHaveBeenCalled()
  })

  it('a delayed cancellation receipt never closes the newer stream on the entry', async () => {
    const chat = setup()
    let confirm = () => {}
    let finish = () => {}
    vi.mocked(api.cancelRunAdmission).mockImplementationOnce(
      () =>
        new Promise<void>((resolve) => {
          confirm = resolve
        })
    )
    streamChat
      .mockImplementationOnce(async (_request, _callbacks, signal) => {
        await new Promise<void>((_resolve, reject) => {
          signal?.addEventListener('abort', () => reject(aborted()), { once: true })
        })
      })
      .mockImplementationOnce(async (_request, callbacks) => {
        callbacks.onEvent?.(RUN_STARTED)
        await new Promise<void>((resolve) => {
          finish = resolve
        })
        callbacks.onEvent?.(RUN_FINISHED)
        callbacks.onDone?.()
      })
    dbUnavailable()
    const original = chat.continueRun(THREAD, { model: 'model-1' })
    chat.stopStreaming(THREAD)
    const replacement = chat.continueRun(THREAD, { model: 'model-1' })
    confirm()
    await original
    expect(chat.isStreaming.value).toBe(true)
    expect(useChatStore().runTiming(THREAD)?.finishedAt).toBeUndefined()
    finish()
    await replacement
  })

  it('a rejected cancellation reports uncertainty instead of claiming stopped', async () => {
    const chat = setup()
    vi.mocked(api.cancelRunAdmission).mockRejectedValueOnce(
      new ApiClientError({ kind: 'http', status: 409, message: 'conflict' })
    )
    streamChat.mockImplementationOnce(async (_request, _callbacks, signal) => {
      await new Promise<void>((_resolve, reject) => {
        signal?.addEventListener('abort', () => reject(aborted()), { once: true })
      })
    })
    const waiting = chat.continueRun(THREAD, { model: 'model-1' })
    chat.stopStreaming(THREAD)
    await waiting
    expect(chat.messages.value[THREAD]!.at(-1)?.errorText).toContain('停止尚未确认')
    expect(streamSession).not.toHaveBeenCalled()
  })

  it('页面重开续流保留默认 agent 的模型图标，等待和后续回复使用同一模型', async () => {
    const chat = setup()
    delete chat.messages.value[THREAD]
    fetchMessages
      .mockResolvedValueOnce({
        messages: [
          { id: 1, role: 'user', content: 'q' },
          { id: 2, role: 'assistant', content: '上一轮回复', mode: 'agent', model: 'old-model' },
        ],
      })
      .mockRejectedValue(new Error('db down'))
    let finish = () => {}
    streamSession.mockImplementationOnce(async (_id, cbs) => {
      cbs.onOpen?.()
      cbs.onEvent?.({ ...RUN_STARTED, mode: 'agent', model: 'gpt-4o' })
      await new Promise<void>((resolve) => (finish = resolve))
      cbs.onEvent?.({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm2', delta: '任务完成' })
      cbs.onEvent?.(RUN_FINISHED)
      cbs.onDone?.()
    })

    await chat.selectConversation(THREAD)
    await vi.waitFor(() => expect(chat.isStreaming.value).toBe(true))
    const list = chat.messages.value[THREAD]!
    expect(list.at(-1)).toMatchObject({ mode: 'agent', model: 'gpt-4o', status: 'streaming' })
    expect(extractConversationAvatars(list)).toEqual([
      { type: 'agent', id: 'mode:agent:old-model', modelId: 'old-model' },
      { type: 'agent', id: 'mode:agent:gpt-4o', modelId: 'gpt-4o' },
    ])
    finish()
    await vi.waitFor(() => expect(chat.isStreaming.value).toBe(false))
    expect(list.at(-1)).toMatchObject({ content: '任务完成', mode: 'agent', model: 'gpt-4o' })
  })

  it('新发送采用服务端开始时间，断线重连后保持不变', async () => {
    const startedAt = new Date(Date.now() - 75000).toISOString()
    const chat = setup()
    const store = useChatStore()
    streamChat.mockImplementationOnce(async (_req, cbs) => {
      cbs.onEvent?.({ ...RUN_STARTED, startedAt })
      expect(store.runTiming(THREAD)?.startedAt).toBe(Date.parse(startedAt))
      throw netDown()
    })
    serverResume()
    dbUnavailable()

    await chat.sendMessage('q')

    expect(streamSession).toHaveBeenCalledTimes(1)
    expect(store.runTiming(THREAD)?.startedAt).toBe(Date.parse(startedAt))
  })

  it.each(Array.from({ length: LOG.length + 1 }, (_, cut) => cut))(
    '在第 %i 个事件后断线：续接结果与未断线完全一致，已显示的消息不被清空或重建',
    async (cut) => {
      const expected = await runUninterrupted()
      setActivePinia(createPinia())

      let atDrop: Message[] = []
      let listAtReopen: Message[] = []
      const chat = setup()
      postDropsAfter(cut, () => {
        atDrop = [...chat.messages.value[THREAD]!]
      })
      serverResume({
        onOpen: () => {
          listAtReopen = [...chat.messages.value[THREAD]!]
        },
      })
      dbUnavailable()

      await chat.sendMessage('q')

      // Requested exactly the last applied chunk (0 when nothing was applied).
      const lastId = cut > 0 ? Number(LOG[cut - 1]![1]) : 0
      expect(streamSession).toHaveBeenCalledTimes(1)
      expect(streamSession.mock.calls[0]![3]).toBe(lastId)

      // Nothing cleared on reconnect: every bubble present at the drop is the same object.
      expect(listAtReopen).toHaveLength(atDrop.length)
      atDrop.forEach((m, i) => expect(listAtReopen[i]).toBe(m))
      expect(chat.messages.value[THREAD]!.some((m) => m.id.startsWith('replay-'))).toBe(false)

      // Nothing replayed, nothing lost.
      expect(view(chat.messages.value[THREAD]!)).toEqual(expected)
    }
  )

  // A branch runs one run after another (an inbox wake follows the run that ended).
  // A reconnect that reaches another run means the followed one ended during the
  // outage: the screen settles from the DB and shows nothing of the other run's stream.
  it('续接到同一条枝上的下一个 run：视为原 run 已结束，从 DB 收敛，不串流', async () => {
    const chat = setup()
    postDropsAfter(2)
    streamSession.mockImplementationOnce(async (_id, cbs) => {
      cbs.onOpen?.()
      cbs.onEvent?.({ ...RUN_STARTED, runId: 'run_next', resumeOffset: 0 })
      cbs.onEvent?.({ type: 'TEXT_MESSAGE_START', messageId: 'msg_next', role: 'assistant' }, '0')
      cbs.onEvent?.({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'msg_next', delta: 'other' }, '0')
      cbs.onEvent?.({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'msg_next', delta: 'other' }, '1')
      cbs.onDone?.()
    })
    fetchMessages.mockResolvedValue({
      messages: [
        { id: 1, role: 'user', content: 'q', created_at: '2025-01-01T00:00:00Z' },
        { id: 2, role: 'assistant', content: 'Hello, settled', created_at: '2025-01-01T00:00:01Z' },
      ],
    })

    // Never on screen, not even before the DB settles the list.
    let leaked = false
    const stop = watch(
      () => chat.messages.value[THREAD]?.some((m) => m.content.includes('other')),
      (seen) => (leaked ||= !!seen),
      { flush: 'sync', deep: true }
    )

    await chat.sendMessage('q')
    stop()

    const shown = chat.messages.value[THREAD]!
    expect(leaked).toBe(false)
    expect(shown.map((m) => m.content)).toEqual(['q', 'Hello, settled'])
    expect(chat.isConversationStreaming(THREAD)).toBe(false)
  })

  it('正常结束和断网期间结束的 DB 同步均保留正文、工具对象与稳定 ID', async () => {
    for (const disconnected of [false, true]) {
      setActivePinia(createPinia())
      const chat = setup()
      let rows: Message[] = []
      let tool: Message['tool_calls']
      fetchMessages.mockResolvedValue({
        messages: [
          {
            id: 2,
            role: 'assistant',
            content: 'Hello',
            extra: { _message_uid: 'msg_a' },
            tool_calls: [
              { id: 'tc1', type: 'function', function: { name: 'search', arguments: '{"q":"x"}' } },
            ],
          },
          { id: 3, role: 'tool', content: 'found', tool_call_id: 'tc1' },
          { id: 4, role: 'assistant', content: 'Done', extra: { _message_uid: 'msg_b' } },
        ],
      })
      streamChat.mockImplementationOnce(async (_req, cbs) => {
        cbs.onEvent?.(RUN_STARTED)
        for (const [original, id] of LOG) {
          const event =
            original.type === 'TOOL_CALL_START'
              ? { ...original, parentMessageId: 'msg_a' }
              : original
          cbs.onEvent?.(event, id)
        }
        rows = chat.messages.value[THREAD]!.filter((m) => m.role === 'assistant')
        tool = rows.find((m) => m.tool_calls)?.tool_calls
        if (disconnected) {
          cbs.onError?.('net down')
          throw netDown()
        }
        cbs.onEvent?.(RUN_FINISHED)
      })
      if (disconnected) streamSession.mockRejectedValueOnce(runGone())
      await chat.sendMessage('q')
      const loaded = chat.messages.value[THREAD]!.filter((m) => m.role === 'assistant')
      expect(loaded).toHaveLength(rows.length)
      rows.forEach((row, i) => expect(loaded[i]).toBe(row))
      expect(loaded.find((m) => m.tool_calls)?.tool_calls?.[0]).toBe(tool?.[0])
      expect(loaded.every((m) => !m.retryHint)).toBe(true)
      expect(loaded[0]?.dbId).toBe(2)
    }
  })

  it('重试撤回前后断线，刷新仍保留同一份半截输出和工具对象', async () => {
    for (const preservedBeforeDisconnect of [false, true]) {
      setActivePinia(createPinia())
      const chat = setup()
      let rows: Message[] = []
      let oldTool: Message['tool_calls']
      const preserved: AgUiEvent = {
        type: 'CUSTOM',
        name: 'round_discard',
        value: { message_id: 'old', preserved: true },
      }
      fetchMessages.mockResolvedValue({
        messages: [
          {
            id: 2,
            role: 'assistant',
            content: 'half',
            extra: { _message_uid: 'old', _incomplete: true, _superseded: true },
            tool_calls: [
              { id: 'call', type: 'function', function: { name: 'Read', arguments: '{"pa' } },
            ],
          },
          { id: 3, role: 'assistant', content: 'fresh', extra: { _message_uid: 'new' } },
        ],
      })
      streamChat.mockImplementationOnce(async (_req, cbs) => {
        cbs.onEvent?.(RUN_STARTED)
        cbs.onEvent?.({ type: 'TEXT_MESSAGE_START', messageId: 'old', role: 'assistant' }, '0')
        cbs.onEvent?.({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'old', delta: 'half' }, '0')
        cbs.onEvent?.(
          {
            type: 'TOOL_CALL_START',
            toolCallId: 'call',
            toolCallName: 'Read',
            parentMessageId: 'old',
          },
          '1'
        )
        cbs.onEvent?.({ type: 'TOOL_CALL_ARGS', toolCallId: 'call', delta: '{"pa' }, '1')
        if (preservedBeforeDisconnect) cbs.onEvent?.(preserved, '2')
        rows = chat.messages.value[THREAD]!.filter((m) => m.sourceMessageId === 'old')
        oldTool = rows.find((m) => m.tool_calls)?.tool_calls
        throw netDown()
      })
      streamSession.mockImplementationOnce(async (_id, cbs) => {
        cbs.onEvent?.(RUN_STARTED)
        if (preservedBeforeDisconnect) cbs.onEvent?.(preserved, '2')
        else {
          cbs.onEvent?.(
            {
              type: 'TOOL_CALL_START',
              toolCallId: 'call',
              toolCallName: 'Read',
              parentMessageId: 'old',
            },
            '1'
          )
          cbs.onEvent?.({ type: 'TOOL_CALL_ARGS', toolCallId: 'call', delta: '{"pa' }, '1')
          cbs.onEvent?.(preserved, '2')
        }
        cbs.onEvent?.({ type: 'TEXT_MESSAGE_START', messageId: 'new', role: 'assistant' }, '3')
        cbs.onEvent?.({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'new', delta: 'fresh' }, '3')
        cbs.onEvent?.(RUN_FINISHED)
      })
      await chat.sendMessage('q')
      const loaded = chat.messages.value[THREAD]!
      expect(loaded.filter((m) => m.sourceMessageId === 'old')).toHaveLength(2)
      rows.forEach((row, i) => expect(loaded[i]).toBe(row))
      expect(rows.every((m) => m.superseded && m.incomplete)).toBe(true)
      expect(rows.find((m) => m.tool_calls)?.tool_calls?.[0]).toBe(oldTool?.[0])
      expect(oldTool?.[0]).toMatchObject({ notExecuted: true, args: '{"pa', status: 'done' })
      expect(loaded.at(-1)?.content).toBe('fresh')
    }
  })

  // Reconnecting is the run's state: the drop can come while no message is being
  // written (here: right after a tool call ended, the tool running on the server).
  it.each([
    ['正在出字时断线', 3, true],
    ['工具在服务端运行、没有消息在写时断线', 8, false],
  ])('%s：运行显示为重连中，重连建立后即清除，不写进任何消息', async (_name, cut, writing) => {
    const chat = setup()
    const store = useChatStore()
    const assistant = () => chat.messages.value[THREAD]!.find((m) => m.role === 'assistant')
    const reconnecting = () => !!store.runTiming(THREAD)?.reconnecting
    let duringRetry: boolean | undefined
    let atReopen: boolean | undefined
    let connectedAtReopen: boolean | undefined
    postDropsAfter(cut)
    streamSession.mockImplementationOnce(async () => {
      duringRetry = reconnecting()
      throw netDown()
    })
    serverResume({
      onOpen: () => {
        atReopen = reconnecting()
        connectedAtReopen = assistant()?.streamConnected
      },
    })
    dbUnavailable()

    await chat.sendMessage('q')

    expect(duringRetry).toBe(true)
    expect(atReopen).toBe(false)
    // The message being written shows as connected again as soon as the stream reopens.
    if (writing) expect(connectedAtReopen).toBe(true)
    expect(reconnecting()).toBe(false)
    expect(chat.messages.value[THREAD]!.every((m) => m.retryHint === undefined)).toBe(true)
    expect(chat.messages.value[THREAD]!.some((m) => m.content.includes('连接中断'))).toBe(false)
  })

  it('发现游标缺口后丢弃同批次已读到的事件和结束回调，先补 DB 再续接', async () => {
    const chat = setup()
    let duringResync: { leaked: boolean; streaming: boolean } | undefined
    postDropsAfter(2)
    streamSession.mockImplementationOnce(async (_id, cbs) => {
      cbs.onOpen?.()
      cbs.onEvent?.({ ...RUN_STARTED, resumeOffset: ROUND2_START })
      // Aborting fetch cannot retract callbacks already queued from its last read.
      cbs.onEvent?.({ type: 'TEXT_MESSAGE_START', messageId: 'msg_future', role: 'assistant' }, '8')
      cbs.onEvent?.(
        {
          type: 'TEXT_MESSAGE_CONTENT',
          messageId: 'msg_future',
          delta: 'must not appear before DB resync',
        },
        '8'
      )
      cbs.onDone?.()
    })
    serverResume()
    fetchMessages
      .mockImplementationOnce(async () => {
        duringResync = {
          leaked: !!chat.messages.value[THREAD]?.some((m) => m.id === 'msg_future'),
          streaming: chat.isStreaming.value,
        }
        return {
          messages: [
            { id: 2, role: 'assistant', content: 'Hello', extra: { _message_uid: 'msg_a' } },
          ],
        }
      })
      .mockRejectedValue(new Error('end refresh unavailable'))
    await chat.sendMessage('q')
    expect(chat.messages.value[THREAD]?.some((m) => m.content.includes('must not appear'))).toBe(
      false
    )
    expect(chat.messages.value[THREAD]?.find((m) => m.id === 'msg_b')?.content).toBe('Done')
    expect(streamSession.mock.calls[1]?.[3]).toBe('round')
    expect(duringResync).toEqual({ leaked: false, streaming: true })
  })

  it('服务端已不再保留游标所在 chunk（gap）：先以 DB 就地收敛已落库轮次，再从进行中轮次起点续接', async () => {
    postDropsAfter(2) // cursor at chunk 0, but the server only retains from 5 on
    const chat = setup()
    serverResume({ base: ROUND2_START }) // → resumeOffset 5 > 1: gap
    serverResume() // from=round
    // The resync is the run catching up, not a history load: its new rows enter as
    // the run's (with the replay batch), so the view never treats them as hydration.
    let loadingDuringResync: boolean | undefined
    const gapHistory: SessionMessagesResponse = {
      messages: [
        { id: 1, role: 'user', content: 'q', created_at: '2025-01-01T00:00:00Z' },
        {
          id: 2,
          role: 'assistant',
          content: 'Hello',
          created_at: '2025-01-01T00:00:01Z',
          tool_calls: [
            { id: 'tc1', type: 'function', function: { name: 'search', arguments: '{"q":"x"}' } },
          ],
        },
        {
          id: 3,
          role: 'tool',
          content: 'found',
          tool_call_id: 'tc1',
          created_at: '2025-01-01T00:00:02Z',
        },
      ],
    }
    fetchMessages
      .mockImplementationOnce(async () => {
        loadingDuringResync = chat.isLoadingMessages.value
        return gapHistory
      })
      .mockRejectedValue(new Error('db down'))

    await chat.sendMessage('q')

    expect(loadingDuringResync).toBe(false)
    expect(streamSession.mock.calls.map((c) => c[3])).toEqual([0, 'round'])
    expect(view(chat.messages.value[THREAD]!)).toEqual([
      expect.objectContaining({ role: 'user', content: 'q' }),
      expect.objectContaining({ role: 'assistant', content: 'Hello' }),
      expect.objectContaining({
        tools: [{ id: 'tc1', args: '{"q":"x"}', result: 'found' }],
      }),
      expect.objectContaining({ role: 'assistant', content: 'Done', status: 'sent' }),
    ])
  })

  it('续接中途再次断线：从新游标继续，有进展后退避重新计时', async () => {
    vi.useFakeTimers()
    postDropsAfter(1)
    const chat = setup()
    streamSession
      .mockRejectedValueOnce(netDown()) // failure 1
      .mockRejectedValueOnce(netDown()) // failure 2
    serverResume({ dropAfter: 3 }) // progress, then drop → backoff restarts
    streamSession.mockRejectedValueOnce(netDown()) // failure 1 of the new outage
    serverResume() // succeeds
    dbUnavailable()

    const sending = chat.sendMessage('q')
    await vi.advanceTimersByTimeAsync(5000)
    await sending

    const froms = streamSession.mock.calls.map((c) => c[3])
    // The third attempt applied "Hel" (chunk 0) and "lo" (chunk 1) before dropping.
    expect(froms).toEqual([0, 0, 0, 1, 1])
    expect(view(chat.messages.value[THREAD]!)).toEqual(
      await (async () => {
        vi.useRealTimers()
        setActivePinia(createPinia())
        return runUninterrupted()
      })()
    )
  })

  it('网络持续中断：一直重连（退避封顶 4s），提示与已显示内容保持，恢复后精确续接', async () => {
    const expected = await runUninterrupted()
    setActivePinia(createPinia())
    vi.useFakeTimers()
    postDropsAfter(3)
    const chat = setup()
    streamSession.mockRejectedValue(netDown())
    dbUnavailable()

    const sending = chat.sendMessage('q')
    await vi.advanceTimersByTimeAsync(30_000)
    const before = streamSession.mock.calls.length
    await vi.advanceTimersByTimeAsync(20_000)
    // Never gives up on a live run; the capped backoff retries every 4s.
    expect(streamSession.mock.calls.length - before).toBe(5)
    const shown = chat.messages.value[THREAD]!
    expect(shown.find((m) => m.role === 'assistant')?.content).toBe('Hello')
    expect(useChatStore().runTiming(THREAD)?.reconnecting).toBe(true)
    expect(shown.find((m) => m.role === 'assistant')?.streamConnected).toBe(false)

    serverResume() // network back
    await vi.advanceTimersByTimeAsync(5_000)
    await sending

    expect(streamSession.mock.calls.at(-1)![3]).toBe(1)
    expect(view(chat.messages.value[THREAD]!)).toEqual(expected)
  })

  it('重连上之后又断：再次显示为重连中，直到再次接上', async () => {
    const chat = setup()
    const reconnecting = () => !!useChatStore().runTiming(THREAD)?.reconnecting
    let duringSecondOutage: boolean | undefined
    let atSecondReopen: boolean | undefined
    postDropsAfter(3)
    serverResume({ dropAfter: 1 }) // reopens, then drops again
    streamSession.mockImplementationOnce(async () => {
      duringSecondOutage = reconnecting()
      throw netDown()
    })
    serverResume({ onOpen: () => (atSecondReopen = reconnecting()) })
    dbUnavailable()

    await chat.sendMessage('q')

    expect(duringSecondOutage).toBe(true)
    expect(atSecondReopen).toBe(false)
    expect(reconnecting()).toBe(false)
  })

  it('网络恢复（online）时立即重连，不等退避走完', async () => {
    vi.useFakeTimers()
    postDropsAfter(3)
    const chat = setup()
    streamSession.mockRejectedValue(netDown())
    dbUnavailable()

    const sending = chat.sendMessage('q')
    // Into the capped 4s wait.
    await vi.advanceTimersByTimeAsync(8_000)
    const before = streamSession.mock.calls.length
    serverResume()
    window.dispatchEvent(new Event('online'))
    await vi.advanceTimersByTimeAsync(50)
    expect(streamSession.mock.calls.length).toBe(before + 1)
    await vi.advanceTimersByTimeAsync(1_000)
    await sending
    expect(useChatStore().runTiming(THREAD)?.reconnecting).toBeFalsy()
  })

  it('断线期间 run 已结束（404）：立即以 DB 收敛，不做无谓的退避重试', async () => {
    vi.useFakeTimers()
    postDropsAfter(3)
    const chat = setup()
    streamSession.mockRejectedValueOnce(runGone())
    fetchMessages.mockResolvedValueOnce({
      messages: [
        { id: 1, role: 'user', content: 'q' },
        { id: 2, role: 'assistant', content: 'Hello, full answer' },
      ],
    })

    await chat.sendMessage('q') // no timers advanced: settles without any backoff wait

    expect(streamSession).toHaveBeenCalledTimes(1)
    const list = chat.messages.value[THREAD]!
    expect(list.map((m) => [m.role, m.content])).toEqual([
      ['user', 'q'],
      ['assistant', 'Hello, full answer'],
    ])
  })

  // A drop while it retried, the run gone when the stream reconnects: the line
  // never keeps retrying on a run that ended.
  const dropsWhileRetrying = (extra: Partial<Message> = {}) =>
    streamChat.mockImplementationOnce(async (_req, cbs: StreamChatCallbacks) => {
      cbs.onEvent?.(RUN_STARTED)
      for (const [e, id] of LOG.slice(0, 4)) cbs.onEvent?.(e, id)
      cbs.onEvent?.({
        type: 'CUSTOM',
        name: 'run_retry',
        value: {
          reason: 'request_failed',
          attempt: 1,
          max_retries: 10,
          switchable: true,
          channel: 'A',
          provider_id: 'pa',
          error: '上游 503',
          delay_ms: 2000,
          ...extra,
        },
      })
      cbs.onError?.('net down')
      throw netDown()
    })
  const lineOf = (chat: ReturnType<typeof setup>) =>
    chat.messages.value[THREAD]!.find((m) => m.trouble)?.trouble

  it.each([
    ['finished', 'succeeded', 'recovered'],
    ['failed', 'failed', 'stopped'],
  ] as const)(
    '断线时正在重试、run 已结束（%s）：读回 DB 后不再显示重试中',
    async (_, status, state) => {
      dropsWhileRetrying()
      const chat = setup()
      useChatStore().activities[THREAD] = {
        version: 2,
        running: false,
        has_unread: false,
        unread_runs: [],
        latest_run: { run_id: 'run_1', session_id: 'sess_reconnect', status, final_message_id: 2 },
      }
      streamSession.mockRejectedValueOnce(runGone())
      fetchMessages.mockResolvedValue({
        messages: [
          { id: 1, role: 'user', content: 'q' },
          { id: 2, role: 'assistant', content: 'Hello', extra: { _message_uid: 'msg_a' } },
        ],
      })

      await chat.sendMessage('q')

      expect(lineOf(chat)?.state).toBe(state)
      expect(lineOf(chat)?.nextAt).toBeUndefined()
    }
  )

  it('断线时正在重试、run 已结束且 DB 也不可用：重试行停在那里', async () => {
    dropsWhileRetrying()
    const chat = setup()
    streamSession.mockRejectedValueOnce(runGone())
    dbUnavailable()

    await chat.sendMessage('q')

    expect(lineOf(chat)?.state).toBe('stopped')
  })

  it('断线期间 run 已结束且 DB 也不可用：不清空已显示的会话', async () => {
    postDropsAfter(3)
    const chat = setup()
    streamSession.mockRejectedValueOnce(runGone())
    dbUnavailable()

    await chat.sendMessage('q')

    const list = chat.messages.value[THREAD]!
    expect(list.find((m) => m.role === 'user')?.content).toBe('q')
    expect(list.some((m) => m.role === 'assistant')).toBe(true)
  })

  it('页面加载续接在收到任何内容前断线：仍从进行中轮次起点续接，不重播 DB 已有轮次', async () => {
    const chat = setup()
    delete chat.messages.value[THREAD]
    fetchMessages
      .mockResolvedValueOnce({ messages: [{ id: 1, role: 'user', content: 'q' }] })
      .mockRejectedValue(new Error('db down'))
    serverResume({ dropAfter: 0 }) // RUN_STARTED only, then drop
    serverResume()

    await chat.selectConversation(THREAD)
    await vi.waitFor(() => expect(streamSession).toHaveBeenCalledTimes(2))
    await vi.waitFor(() => expect(chat.isStreaming.value).toBe(false))

    expect(streamSession.mock.calls.map((c) => c[3])).toEqual(['round', 'round'])
    const assistants = chat.messages.value[THREAD]!.filter((m) => m.role === 'assistant')
    expect(assistants.map((m) => m.content)).toEqual(['Done'])
  })

  it.each([
    ['已知空闲：不探测（探测只会得到 404）', false, 0],
    ['已知运行中：探测进行中轮次', true, 1],
    ['活动未知：照常探测', undefined, 1],
  ] as const)('页面加载打开会话，%s', async (_, running, probes) => {
    const chat = setup()
    delete chat.messages.value[THREAD]
    if (running !== undefined)
      useChatStore().activities[THREAD] = {
        version: 1,
        running,
        has_unread: false,
        unread_runs: [],
      }
    fetchMessages.mockResolvedValue({ messages: [{ id: 1, role: 'user', content: 'q' }] })
    streamSession.mockRejectedValue(runGone())

    await chat.selectConversation(THREAD)
    // The probe, when made, starts right after the history load: a macrotask covers it.
    await new Promise((resolve) => setTimeout(resolve, 0))

    expect(streamSession).toHaveBeenCalledTimes(probes)
    expect(chat.messages.value[THREAD]?.map((m) => m.content)).toEqual(['q'])
  })

  it('页面加载续接的流中途断线：同样从游标续接，不丢不重、不中止跟随', async () => {
    const chat = setup()
    delete chat.messages.value[THREAD]
    fetchMessages
      .mockResolvedValueOnce({ messages: [{ id: 1, role: 'user', content: 'q' }] })
      .mockRejectedValue(new Error('db down')) // end-of-run refresh keeps the stream view
    serverResume({ dropAfter: 2 }) // 'round' → offsets 5 (result) and 6 (start), then drop
    serverResume()

    await chat.selectConversation(THREAD)
    await vi.waitFor(() => expect(streamSession).toHaveBeenCalledTimes(2))
    await vi.waitFor(() => expect(chat.isStreaming.value).toBe(false))

    expect(streamSession.mock.calls.map((c) => c[3])).toEqual(['round', 6])
    const assistants = chat.messages.value[THREAD]!.filter((m) => m.role === 'assistant')
    expect(assistants.map((m) => [m.content, m.status, m.retryHint])).toEqual([
      ['Done', 'sent', undefined],
    ])
  })
})

describe('loadSessionMessages 强制刷新失败', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(console, 'error').mockImplementation(() => {})
    fetchMessages.mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
    localStorage.clear()
  })

  it('保留当前列表并返回 unreachable；成功时返回 loaded', async () => {
    const chat = setup()
    const shown: Message = {
      id: 'x',
      conversationId: THREAD,
      role: 'user',
      content: '已显示',
      timestamp: 1,
      status: 'sent',
    }
    chat.messages.value[THREAD] = [shown]

    fetchMessages.mockRejectedValueOnce(new Error('db down'))
    await expect(chat.loadSessionMessages(THREAD, { force: true })).resolves.toBe('unreachable')
    expect(chat.messages.value[THREAD]!.map((m) => m.content)).toEqual(['已显示'])

    fetchMessages.mockResolvedValueOnce({ messages: [] })
    await expect(chat.loadSessionMessages(THREAD, { force: true })).resolves.toBe('loaded')
  })
})

// A resume first re-sends content that was already produced; the display holds it
// (docs/design/stream-display-sequencing.md) until the backlog is in, then shows it
// as one batch. The server marks the backlog's end with a replay_end event.
describe('useChat 本轮补发保持', () => {
  const held = () => (useChatStore().isReplayHeld(THREAD) ? THREAD : null)
  const DB_ROUND1: SessionMessagesResponse = {
    messages: [
      { id: 1, role: 'user', content: 'q', created_at: '2025-01-01T00:00:00Z' },
      {
        id: 2,
        role: 'assistant',
        content: 'Hello',
        created_at: '2025-01-01T00:00:01Z',
        tool_calls: [
          { id: 'tc1', type: 'function', function: { name: 'search', arguments: '{"q":"x"}' } },
        ],
      },
    ],
  }
  const RUNNING = {
    version: 1,
    running: true,
    has_unread: false,
    unread_runs: [],
  }

  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(console, 'error').mockImplementation(() => {})
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    streamChat.mockReset()
    streamSession.mockReset()
    fetchMessages.mockReset()
  })

  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
    localStorage.clear()
  })

  /** Each event id applied, paired with whether the hold was still on right after. */
  const trackHold = () => {
    const seen: { id: string; held: string | null }[] = []
    return {
      seen,
      onEvent: (id: string) => seen.push({ id, held: held() }),
    }
  }

  /** Page-load resume: history from the DB, then the in-progress round from its start. */
  const pageLoad = async (chat: ReturnType<typeof setup>) => {
    delete chat.messages.value[THREAD]
    await chat.selectConversation(THREAD)
  }

  it('新发送不保持；按游标续接同样保持补发，补发结束标记即撤销', async () => {
    const sending: (string | null)[] = []
    const chat = setup()
    const track = trackHold()
    postDropsAfter(3, () => sending.push(held()))
    // The cursor sits in chunk 1; chunks 1..3 were produced during the outage.
    serverResume({ live: 4, onEvent: track.onEvent })
    dbUnavailable()

    await chat.sendMessage('q')

    expect(streamSession.mock.calls.map((c) => c[3])).toEqual([1])
    expect(sending).toEqual([null])
    expect(track.seen.filter((s) => Number(s.id) < 4).every((s) => s.held === THREAD)).toBe(true)
    expect(track.seen.filter((s) => Number(s.id) >= 4).every((s) => s.held === null)).toBe(true)
    expect(held()).toBeNull()
  })

  it('页面加载续接：补发期间保持，第一个实时块到达前撤销', async () => {
    const chat = setup()
    fetchMessages.mockResolvedValueOnce(DB_ROUND1).mockRejectedValue(new Error('db down'))
    const track = trackHold()
    // Backlog = offset 5 (tool result); offset 6 onwards is produced live.
    serverResume({ live: 6, onEvent: track.onEvent })

    await pageLoad(chat)
    await vi.waitFor(() => expect(streamSession).toHaveBeenCalledTimes(1))
    await vi.waitFor(() => expect(track.seen.length).toBe(3))

    expect(streamSession.mock.calls[0]?.[3]).toBe('round')
    // The backlog applies held …
    expect(track.seen[0]).toEqual({ id: '5', held: THREAD })
    // … and the hold is gone by the time the first live chunk has applied.
    expect(track.seen.slice(1).every((s) => s.held === null)).toBe(true)
    expect(held()).toBeNull()
  })

  it('撤销恰在补发全部应用之后、首个实时事件应用之前', async () => {
    const chat = setup()
    fetchMessages.mockResolvedValueOnce(DB_ROUND1).mockRejectedValue(new Error('db down'))
    let atRelease: Message[] | undefined
    const store = useChatStore()
    serverResume({ live: 6 })
    const stop = watch(
      () => store.isReplayHeld(THREAD),
      (hold, previous) => {
        if (previous && !hold) atRelease = structuredClone(toRaw(chat.messages.value[THREAD]!))
      },
      { flush: 'sync' }
    )

    await pageLoad(chat)
    await vi.waitFor(() => expect(atRelease).toBeDefined())
    stop()

    const tools = atRelease!.flatMap((m) => m.tool_calls ?? [])
    expect(tools.some((tc) => tc.result === 'found')).toBe(true)
    expect(atRelease!.some((m) => m.content === 'Done')).toBe(false)
  })

  it('补发之后运行空闲（长工具、等待作答）：补发结束即撤销，不等实时内容', async () => {
    const chat = setup()
    fetchMessages.mockResolvedValueOnce(DB_ROUND1).mockRejectedValue(new Error('db down'))
    const track = trackHold()
    let afterMarker: string | null | undefined
    serverResume({
      live: 7,
      idle: true,
      onEvent: track.onEvent,
      onReplayEnd: () => (afterMarker = held()),
    })

    await pageLoad(chat)
    await vi.waitFor(() => expect(afterMarker).toBeNull())
    expect(track.seen.length).toBe(3)
    expect(track.seen.every((s) => s.held === THREAD)).toBe(true)
    // The run is still open: nothing else ended the hold.
    expect(useChatStore().isStreaming).toBe(true)
    useChatStore().abortStreamingRequest(THREAD)
  })

  it.each([
    ['旧后端不带 liveOffset', undefined],
    ['没有补发 (liveOffset == 起点)', ROUND2_START],
  ])('%s：RUN_STARTED 后即撤销', async (_name, live) => {
    const chat = setup()
    fetchMessages.mockResolvedValueOnce(DB_ROUND1).mockRejectedValue(new Error('db down'))
    const track = trackHold()
    serverResume({ live, onEvent: track.onEvent })

    await pageLoad(chat)
    await vi.waitFor(() => expect(track.seen.length).toBe(3))
    expect(track.seen.every((s) => s.held === null)).toBe(true)
  })

  it('游标缺口：从 DB 重同步起保持，补发到达后撤销', async () => {
    const atResync: (string | null)[] = []
    postDropsAfter(2)
    const chat = setup()
    const track = trackHold()
    serverResume({ base: ROUND2_START }) // gap
    serverResume({ live: 6, onEvent: track.onEvent }) // from=round
    fetchMessages
      .mockImplementationOnce(async () => {
        atResync.push(held())
        return DB_ROUND1
      })
      .mockRejectedValue(new Error('db down'))

    await chat.sendMessage('q')

    expect(streamSession.mock.calls.map((c) => c[3])).toEqual([0, 'round'])
    expect(atResync).toEqual([THREAD])
    expect(track.seen[0]).toEqual({ id: '5', held: THREAD })
    expect(track.seen.slice(1).every((s) => s.held === null)).toBe(true)
    expect(held()).toBeNull()
  })

  it('游标缺口：从缺口到补发结束保持不中断', async () => {
    const store = useChatStore()
    const drops: number[] = []
    const stop = watch(
      () => store.isReplayHeld(THREAD),
      (hold, previous) => {
        if (previous && !hold) drops.push(streamSession.mock.calls.length)
      },
      { flush: 'sync' }
    )
    postDropsAfter(2)
    const chat = setup()
    serverResume({ base: ROUND2_START, live: 6 }) // gap, on a server that sends replay_end
    serverResume({ live: 6 }) // from=round
    fetchMessages.mockResolvedValueOnce(DB_ROUND1).mockRejectedValue(new Error('db down'))

    await chat.sendMessage('q')
    stop()

    // Released once, during the round replay (its replay_end); never between attempts.
    expect(drops).toEqual([2])
  })

  it('缺口后 DB 重同步途中中止：撤销保持', async () => {
    const chat = setup()
    postDropsAfter(2)
    serverResume({ base: ROUND2_START }) // gap
    let answer: ((value: SessionMessagesResponse) => void) | undefined
    fetchMessages.mockImplementation(() => new Promise((resolve) => (answer = resolve)))

    const sending = chat.sendMessage('q')
    await vi.waitFor(() => expect(answer).toBeDefined())
    expect(held()).toBe(THREAD)
    useChatStore().abortStreamingRequest(THREAD)
    answer!(DB_ROUND1)
    await sending
    expect(held()).toBeNull()
  })

  it('缺口后 DB 重同步失败：立即撤销，退避期间不保持', async () => {
    vi.useFakeTimers()
    const chat = setup()
    postDropsAfter(2)
    serverResume({ base: ROUND2_START }) // gap
    fetchMessages.mockRejectedValue(new Error('db down'))
    streamSession.mockRejectedValue(netDown())

    const sending = chat.sendMessage('q')
    await vi.advanceTimersByTimeAsync(10)
    expect(fetchMessages).toHaveBeenCalled()
    expect(held()).toBeNull()

    useChatStore().abortStreamingRequest(THREAD)
    await vi.advanceTimersByTimeAsync(10_000)
    await sending
  })

  it('页面加载探测到无活跃运行：探测期间保持，失败即撤销', async () => {
    const chat = setup()
    fetchMessages.mockResolvedValueOnce(DB_ROUND1)
    let duringProbe: string | null = null
    streamSession.mockImplementationOnce(async () => {
      duringProbe = held()
      throw runGone()
    })

    await pageLoad(chat)
    await vi.waitFor(() => expect(streamSession).toHaveBeenCalledTimes(1))
    await vi.waitFor(() => expect(duringProbe).toBe(THREAD))
    await vi.waitFor(() => expect(held()).toBeNull())
  })

  it('补发中途断线：撤销保持，退避期间不保持；按游标续接重新保持剩余补发', async () => {
    vi.useFakeTimers()
    const chat = setup()
    fetchMessages.mockResolvedValueOnce(DB_ROUND1).mockRejectedValue(new Error('db down'))
    const track = trackHold()
    const atRetry: (string | null)[] = []
    // Backlog = 5..6; drop after the first backlog event, then resume at the cursor
    // with the head grown to 7 meanwhile.
    serverResume({ live: 7, dropAfter: 1 })
    streamSession.mockImplementationOnce(async () => {
      atRetry.push(held())
      throw netDown()
    })
    serverResume({ live: 7, onEvent: track.onEvent })

    await pageLoad(chat)
    await vi.advanceTimersByTimeAsync(2000)

    expect(streamSession.mock.calls.map((c) => c[3])).toEqual(['round', 5, 5])
    expect(held()).toBeNull()
    // Backoff between attempts holds nothing (only an attempt in flight does).
    expect(atRetry).toEqual([THREAD])
    expect(track.seen.map((s) => s.held)).toEqual([THREAD, THREAD, THREAD])
  })

  it('旧续接的收尾不撤销同一会话新续接的保持', async () => {
    const chat = setup()
    fetchMessages.mockResolvedValue(DB_ROUND1)
    let releaseFirst!: () => void
    // The first resume hangs until aborted by the reopen.
    streamSession.mockImplementationOnce(
      (_id, _cbs, signal) =>
        new Promise((_, reject) => {
          releaseFirst = () => reject(aborted())
          signal?.addEventListener('abort', () => releaseFirst())
        })
    )
    let secondHeld: string | null = null
    let finishSecond!: () => void
    streamSession.mockImplementationOnce(async (_id, cbs) => {
      cbs.onOpen?.()
      cbs.onEvent?.({ ...RUN_STARTED, resumeOffset: ROUND2_START, liveOffset: 100 })
      await new Promise<void>((resolve) => (finishSecond = resolve))
      secondHeld = held()
      cbs.onDone?.()
    })

    await pageLoad(chat)
    await vi.waitFor(() => expect(streamSession).toHaveBeenCalledTimes(1))
    await pageLoad(chat) // reopened: aborts the first, starts a second round replay
    await vi.waitFor(() => expect(streamSession).toHaveBeenCalledTimes(2))
    await vi.waitFor(() => expect(finishSecond).toBeDefined())
    await Promise.resolve()
    expect(held()).toBe(THREAD)
    finishSecond()
    await vi.waitFor(() => expect(secondHeld).toBe(THREAD))
    await vi.waitFor(() => expect(held()).toBeNull())
  })

  describe('等待指示', () => {
    it.each([true, false])('重开前端恢复已有运行的开始时间（探测计时：%s）', async (probing) => {
      const startedAt = new Date(Date.now() - 75000).toISOString()
      const chat = setup()
      const store = useChatStore()
      if (probing) store.activities[THREAD] = { ...RUNNING }
      fetchMessages.mockResolvedValueOnce(DB_ROUND1).mockRejectedValue(new Error('db down'))
      let restored: number | undefined
      streamSession.mockImplementationOnce(async (_id, cbs) => {
        cbs.onOpen?.()
        cbs.onEvent?.({ ...RUN_STARTED, startedAt, resumeOffset: ROUND2_START })
        restored = store.runTiming(THREAD)?.startedAt
        cbs.onEvent?.(RUN_FINISHED)
        cbs.onDone?.()
      })

      await pageLoad(chat)

      await vi.waitFor(() => expect(restored).toBe(Date.parse(startedAt)))
      expect(store.runTiming(THREAD)?.startedAt).toBe(Date.parse(startedAt))
    })

    it('运行中会话探测期间即显示运行中；接管流沿用同一计时', async () => {
      const chat = setup()
      const store = useChatStore()
      store.activities[THREAD] = { ...RUNNING }
      fetchMessages.mockResolvedValueOnce(DB_ROUND1).mockRejectedValue(new Error('db down'))
      let probing: unknown
      let probingFinished: number | undefined
      let atOpen: unknown
      let adopted = false
      streamSession.mockImplementationOnce(async (_id, cbs) => {
        probing = store.runTiming(THREAD) ?? null
        probingFinished = store.runTiming(THREAD)?.finishedAt
        cbs.onOpen?.()
        atOpen = store.runTiming(THREAD)
        adopted = store.isConversationStreaming(THREAD)
        cbs.onEvent?.({ ...RUN_STARTED, resumeOffset: ROUND2_START, liveOffset: ROUND2_START })
        cbs.onEvent?.(REPLAY_END)
        cbs.onEvent?.(RUN_FINISHED)
        cbs.onDone?.()
      })

      await pageLoad(chat)
      await vi.waitFor(() => expect(atOpen).toBeDefined())

      expect(probing).toMatchObject({ conversationId: THREAD })
      expect(probingFinished).toBeUndefined()
      // Adopting the stream keeps the timing: same object, same request id.
      expect(atOpen).toBe(probing)
      expect(adopted).toBe(true)
    })

    it('探测失败：撤回探测计时，恢复之前的显示', async () => {
      const chat = setup()
      const store = useChatStore()
      store.activities[THREAD] = { ...RUNNING }
      fetchMessages.mockResolvedValueOnce(DB_ROUND1)
      let probing: unknown
      streamSession.mockImplementationOnce(async () => {
        probing = store.runTiming(THREAD) ?? null
        throw runGone()
      })

      await pageLoad(chat)
      await vi.waitFor(() => expect(probing).toBeTruthy())
      await vi.waitFor(() => expect(store.runTiming(THREAD)).toBeUndefined())
    })

    it('未在运行的会话不显示探测计时', async () => {
      const chat = setup()
      const store = useChatStore()
      fetchMessages.mockResolvedValueOnce(DB_ROUND1)
      let probing: unknown = 'unset'
      streamSession.mockImplementationOnce(async () => {
        probing = store.runTiming(THREAD) ?? null
        throw runGone()
      })

      await pageLoad(chat)
      await vi.waitFor(() => expect(probing).not.toBe('unset'))
      expect(probing).toBeNull()
    })
  })
})
