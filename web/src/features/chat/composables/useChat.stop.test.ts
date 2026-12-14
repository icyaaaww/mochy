import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { profile2 } from '@/features/chat/__tests__/profile2'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { useChat } from '@/features/chat/composables/useChat'
import { useChatStore } from '@/features/chat/stores/chatStore'
import { ApiClientError } from '@/shared/api/errors'
import type { WireEvent } from '@/shared/types'
import type { NativeMessageRow } from '@/features/chat/wire'
import type { StreamChatCallbacks } from '@/features/chat/api/chatApi'
import { nativeRow } from '@/features/chat/__tests__/nativeRowFixture'

vi.mock('@/features/chat/api/chatApi', () => ({
  streamChatMessage: vi.fn(),
  streamSessionEvents: vi.fn(),
  cancelRun: vi.fn(),
  cancelRunAdmission: vi.fn(async () => {}),
  fetchSessions: vi.fn(async () => ({ sessions: [] })),
  fetchSessionMessages: vi.fn(async () => ({ messages: [] })),
  queueMessage: vi.fn(),
  withdrawQueuedMessage: vi.fn(),
  fetchPendingQuestions: vi.fn(async () => []),
}))

const api = await import('@/features/chat/api/chatApi')
const streamChat = vi.mocked(api.streamChatMessage)
const streamSession = vi.mocked(api.streamSessionEvents)
const cancelRun = vi.mocked(api.cancelRun)

const THREAD = 'session_stop'
const RUN_STARTED: WireEvent = { type: 'RUN_STARTED', threadId: THREAD, runId: 'run_1' }
const STOPPED: WireEvent = {
  type: 'RUN_ERROR',
  code: 'cancelled',
  message: 'cancelled',
}
const aborted = () => new ApiClientError({ kind: 'abort', message: 'aborted', retryable: false })

const setup = () => {
  const chat = useChat()
  chat.conversations.value.unshift({
    id: THREAD,
    sessionId: THREAD,
    title: 'Stop',
    updatedAt: Date.now(),
    unreadCount: 0,
  })
  chat.messages.value[THREAD] = []
  chat.activeConversationId.value = THREAD
  return chat
}

/** A sent turn whose run started on the server and streams until the test ends it. */
const startRun = async (chat: ReturnType<typeof useChat>) => {
  let callbacks!: StreamChatCallbacks
  let end!: () => void
  streamChat.mockImplementationOnce(
    (_request, cbs, signal) =>
      new Promise<void>((resolve, reject) => {
        callbacks = cbs
        end = resolve
        signal?.addEventListener('abort', () => reject(aborted()), { once: true })
      })
  )
  const sending = chat.sendMessage({ text: 'long task' })
  await vi.waitFor(() => expect(streamChat).toHaveBeenCalled())
  profile2(callbacks)(RUN_STARTED)
  profile2(callbacks)({ type: 'TEXT_MESSAGE_START', messageId: 'm1', role: 'assistant' })
  profile2(callbacks)({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm1', delta: 'working' })
  // The server's end of the run: its terminal event, then the stream closes.
  const serverStops = () => {
    profile2(callbacks)(STOPPED)
    end()
  }
  return { sending, serverStops }
}

describe('stopping a run', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    streamChat.mockReset()
    streamSession.mockReset()
    cancelRun.mockReset().mockResolvedValue({ status: 'cancelled' } as never)
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps a failed replacement’s stop outside the folded output after reload', async () => {
    const chat = setup()
    const messages: NativeMessageRow[] = [
      nativeRow({ no: 1, branch_id: THREAD, role: 'user', text: 'question' }),
      nativeRow({
        no: 2,
        branch_id: THREAD,
        id: 'old',
        role: 'assistant',
        text: 'half',
        incomplete: true,
        superseded: true,
      }),
    ]
    useChatStore().activities[THREAD] = {
      version: 1,
      running: false,
      has_unread: false,
      unread_runs: [],
      latest_run: {
        run_id: 'run_1',
        session_id: THREAD,
        status: 'failed',
        final_message_id: 2,
        stop: {
          kind: 'channel_failed',
          channel: 'A',
          provider_id: 'a',
          error: 'unavailable',
          at: '2026-01-01T00:00:05Z',
        },
      },
    }
    for (let reload = 0; reload < 2; reload++) {
      vi.mocked(api.fetchSessionMessages).mockResolvedValueOnce({ messages })
      await chat.loadSessionMessages(THREAD, { force: true })
      const list = chat.messages.value[THREAD]!
      expect(list).toHaveLength(3)
      expect(list[1]).toMatchObject({ content: 'half', superseded: true })
      expect(list[1]?.trouble).toBeUndefined()
      expect(list[2]).toMatchObject({
        status: 'error',
        trouble: { state: 'stopped', stop: 'channel_failed' },
      })
      expect(list[2]?.superseded).toBeUndefined()
    }
  })

  it('shows the stop at once and keeps showing it until the server ends the run', async () => {
    const chat = setup()
    const store = useChatStore()
    const { sending, serverStops } = await startRun(chat)

    chat.stopStreaming(THREAD)
    expect(cancelRun).toHaveBeenCalledWith(THREAD)
    expect(store.runTiming(THREAD)?.stopping).toBe(true)
    expect(store.runTiming(THREAD)?.finishedAt).toBeUndefined()
    // Server-authoritative: the stream stays open for the run's end.
    expect(store.isConversationStreaming(THREAD)).toBe(true)

    serverStops()
    await sending
    expect(store.isConversationStreaming(THREAD)).toBe(false)
    expect(store.runTiming(THREAD)?.finishedAt).toBeDefined()
    expect(store.runTiming(THREAD)?.stopping).toBeUndefined()
  })

  it('a second stop neither resends the cancel nor pushes its 5s fallback back', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const chat = setup()
    const store = useChatStore()
    const { sending } = await startRun(chat)

    chat.stopStreaming(THREAD)
    await vi.advanceTimersByTimeAsync(4000)
    chat.stopStreaming(THREAD)
    expect(cancelRun).toHaveBeenCalledTimes(1)
    // 5s after the first stop the stream is cut here, whatever the server does.
    await vi.advanceTimersByTimeAsync(1000)
    await sending
    expect(store.isConversationStreaming(THREAD)).toBe(false)
  })

  it('a failed cancel ends the stream it stopped here at once', async () => {
    cancelRun.mockRejectedValueOnce(new Error('offline'))
    const chat = setup()
    const store = useChatStore()
    const { sending } = await startRun(chat)

    chat.stopStreaming(THREAD)
    await sending
    expect(store.isConversationStreaming(THREAD)).toBe(false)
  })

  it('stops a run streaming elsewhere: shows it stopping, a failed cancel gives it back', async () => {
    const chat = setup()
    const store = useChatStore()
    // A page-load probe shows the run as working before any stream is owned here.
    store.beginRunProbe(THREAD)

    chat.stopStreaming(THREAD)
    expect(cancelRun).toHaveBeenCalledWith(THREAD)
    expect(store.runTiming(THREAD)?.stopping).toBe(true)
    chat.stopStreaming(THREAD)
    expect(cancelRun).toHaveBeenCalledTimes(1)

    cancelRun.mockRejectedValueOnce(new Error('offline'))
    store.setRunStopping(THREAD, false)
    chat.stopStreaming(THREAD)
    await flushPromises()
    expect(cancelRun).toHaveBeenCalledTimes(2)
    expect(store.runTiming(THREAD)?.stopping).toBeUndefined()
    expect(store.runTiming(THREAD)?.finishedAt).toBeUndefined()
  })

  it('the stopped run followed again after the client fallback still shows stopping', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const chat = setup()
    const store = useChatStore()
    const { sending } = await startRun(chat)
    chat.stopStreaming(THREAD)
    // The server has the stop but has not ended the run within 5s: cut here.
    await vi.advanceTimersByTimeAsync(5000)
    await sending
    expect(store.isConversationStreaming(THREAD)).toBe(false)

    // The feed still says it runs: the run is followed again, still stopping.
    store.activities[THREAD] = {
      version: 2,
      running: true,
      has_unread: false,
      unread_runs: [],
      active_run: { run_id: 'run_1', session_id: THREAD, status: 'running', final_message_id: 0 },
    }
    streamSession.mockImplementationOnce(async (_id, cbs, signal) => {
      cbs.onOpen?.()
      profile2(cbs)({ ...RUN_STARTED, resumeCursor: '1.0', liveCursor: '1.0' })
      await new Promise((_, reject) => signal?.addEventListener('abort', () => reject(aborted())))
    })
    delete chat.messages.value[THREAD]
    await chat.selectConversation(THREAD)
    await vi.waitFor(() => expect(store.isConversationStreaming(THREAD)).toBe(true))
    expect(store.runTiming(THREAD)?.stopping).toBe(true)
    // Pressing again sends nothing more: the stop already stands.
    chat.stopStreaming(THREAD)
    expect(cancelRun).toHaveBeenCalledTimes(1)
  })

  it('a newer run on the entry does not inherit an earlier stop', () => {
    const store = useChatStore()
    const first = store.beginStreamingRequest(THREAD)
    store.bindRunId(first.requestId, 'run_1')
    store.setRunStopping(THREAD, true)
    const next = store.beginStreamingRequest(THREAD)
    store.bindRunId(next.requestId, 'run_2')
    expect(store.runTiming(THREAD)?.stopping).toBeUndefined()
  })

  it('stopping a run another device started after an ended one here keeps the new run', () => {
    const store = useChatStore()
    const earlier = store.beginStreamingRequest(THREAD)
    store.bindRunId(earlier.requestId, 'run_1')
    store.completeStreamingRequest(earlier.requestId)
    store.activities[THREAD] = {
      version: 3,
      running: true,
      has_unread: false,
      unread_runs: [],
      active_run: { run_id: 'run_2', session_id: THREAD, status: 'running', final_message_id: 0 },
    }
    store.setRunStopping(THREAD, true)
    const followed = store.beginStreamingRequest(THREAD)
    store.bindRunId(followed.requestId, 'run_2')
    expect(store.runTiming(THREAD)?.stopping).toBe(true)
  })

  it('a run known only from the feed is still cancelled, with no fallback left armed', async () => {
    vi.useFakeTimers()
    const chat = setup()
    const store = useChatStore()
    store.activities[THREAD] = { version: 1, running: true, has_unread: false, unread_runs: [] }

    chat.stopStreaming(THREAD)
    expect(cancelRun).toHaveBeenCalledWith(THREAD)
    expect(store.runTiming(THREAD)).toBeUndefined()
    // Nothing streams here to cut: no client fallback waits.
    expect(vi.getTimerCount()).toBe(0)
  })
})
