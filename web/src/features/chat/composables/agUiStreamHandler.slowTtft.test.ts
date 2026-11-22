import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  createAgUiStreamHandler,
  type StreamHandlerConfig,
} from '@/features/chat/composables/agUiStreamHandler'
import type { Message } from '@/features/chat/types'
import type { AgUiEvent } from '@/shared/types'

const T0 = new Date('2026-01-01T00:00:00Z').getTime()

function makeHandler(overrides: Partial<StreamHandlerConfig> = {}) {
  const conversationId = { current: 'conv-1' }
  const messagesMap: { value: Record<string, Message[]> } = { value: {} }
  const onRunComplete = vi.fn()
  const handler = createAgUiStreamHandler({
    getConversationId: () => conversationId.current,
    messagesMap,
    onRunComplete,
    ...overrides,
  })
  handler.handleEvent({ type: 'RUN_STARTED', threadId: 'thread-1', runId: 'run-1' })
  return { handler, messagesMap, onRunComplete }
}

const getList = (messagesMap: { value: Record<string, Message[]> }) =>
  messagesMap.value['conv-1'] ?? []

const troubled = (messagesMap: { value: Record<string, Message[]> }) =>
  getList(messagesMap).filter((m) => m.trouble)

const slowEvent = (extra: Record<string, unknown> = {}): AgUiEvent => ({
  type: 'CUSTOM',
  name: 'run_retry',
  value: {
    reason: 'slow_ttft',
    attempt: 0,
    switchable: true,
    channel: 'Channel A',
    provider_id: 'pa',
    delay_ms: 20_000,
    ...extra,
  },
})

const failedRetry = (attempt: number): AgUiEvent => ({
  type: 'CUSTOM',
  name: 'run_retry',
  value: {
    reason: 'request_failed',
    attempt,
    max_retries: 10,
    switchable: true,
    channel: 'Channel A',
    provider_id: 'pa',
    error: `错误 ${attempt}`,
    delay_ms: 2000,
  },
})

describe('agUiStreamHandler slow-TTFT trouble handling', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(T0)
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('records slowTtftSec, switchable, and dock retryHint without a retry countdown', () => {
    const { handler, messagesMap } = makeHandler()
    handler.handleEvent(slowEvent())

    const rows = troubled(messagesMap)
    expect(rows).toHaveLength(1)
    expect(rows[0]!.retryHint).toBe('等待首字响应较慢')
    expect(rows[0]!.trouble).toEqual({
      state: 'retrying',
      channel: 'Channel A',
      channelId: 'pa',
      slowTtftSec: 20,
      switchable: true,
      above: true,
      attempts: [],
    })
    expect(rows[0]!.trouble).not.toHaveProperty('nextAt')
  })

  it.each([
    [
      'text output',
      [
        { type: 'TEXT_MESSAGE_START', messageId: 'm1', role: 'assistant' },
        { type: 'TEXT_MESSAGE_CONTENT', messageId: 'm1', delta: '你好' },
      ] as AgUiEvent[],
    ],
    [
      'reasoning output',
      [
        { type: 'REASONING_START', messageId: 'm1' },
        { type: 'REASONING_MESSAGE_CONTENT', messageId: 'm1:reasoning', delta: '思考中' },
      ] as AgUiEvent[],
    ],
    [
      'tool call start',
      [{ type: 'TOOL_CALL_START', toolCallId: 'c1', toolCallName: 'Read' }] as AgUiEvent[],
    ],
  ])(
    'clears a pure slow-TTFT notice on %s instead of turning into 0-retry recovery',
    (_, events) => {
      const { handler, messagesMap } = makeHandler()
      handler.handleEvent(slowEvent())
      for (const ev of events) handler.handleEvent(ev)

      expect(troubled(messagesMap)).toEqual([])
      expect(getList(messagesMap).filter((m) => m.retryHint)).toEqual([])
    }
  )

  it.each([
    [
      'RUN_ERROR cancelled',
      (h: ReturnType<typeof makeHandler>['handler']) =>
        h.handleEvent({ type: 'RUN_ERROR', code: 'cancelled', message: '' }),
    ],
    ['closeStopped', (h: ReturnType<typeof makeHandler>['handler']) => h.closeStopped()],
    [
      'settleTrouble(false)',
      (h: ReturnType<typeof makeHandler>['handler']) => h.settleTrouble(false),
    ],
    [
      'RUN_FINISHED',
      (h: ReturnType<typeof makeHandler>['handler']) =>
        h.handleEvent({ type: 'RUN_FINISHED', threadId: 'thread-1' }),
    ],
    [
      'settleTrouble(true)',
      (h: ReturnType<typeof makeHandler>['handler']) => h.settleTrouble(true),
    ],
  ])('clears a pure slow-TTFT notice on %s without leaving a stopped-error bubble', (_, finish) => {
    const { handler, messagesMap } = makeHandler()
    handler.handleEvent(slowEvent())
    finish(handler)

    expect(troubled(messagesMap)).toEqual([])
  })

  it('drops the empty placeholder when user stops during a pure slow-TTFT wait', () => {
    const { handler, messagesMap } = makeHandler()
    handler.handleEvent(slowEvent())
    handler.handleEvent({ type: 'RUN_ERROR', code: 'cancelled', message: '' })

    expect(getList(messagesMap)).toEqual([])
  })

  it('keeps prior failed attempts and transitions to recovered or stopped when slow-TTFT follows retries', () => {
    const { handler, messagesMap } = makeHandler()
    handler.handleEvent(failedRetry(1))
    handler.handleEvent(slowEvent({ delay_ms: 15_000 }))
    expect(troubled(messagesMap)[0]!.trouble).toMatchObject({
      state: 'retrying',
      slowTtftSec: 15,
      attempts: [{ at: T0, channel: 'Channel A', error: '错误 1' }],
    })

    handler.handleEvent({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm1', delta: '恢复了' })
    const recovered = troubled(messagesMap)[0]!.trouble!
    expect(recovered.state).toBe('recovered')
    expect(recovered.attempts).toHaveLength(1)
    expect(recovered).not.toHaveProperty('slowTtftSec')

    // Stopping during a slow wait that already had failed attempts keeps the stopped trouble.
    const ctx2 = makeHandler()
    ctx2.handler.handleEvent(failedRetry(1))
    ctx2.handler.handleEvent(slowEvent())
    ctx2.handler.handleEvent({ type: 'RUN_ERROR', code: 'cancelled', message: '' })
    expect(troubled(ctx2.messagesMap)[0]!.trouble).toMatchObject({
      state: 'stopped',
      attempts: [{ at: T0, channel: 'Channel A', error: '错误 1' }],
    })
  })

  it('preserves computer reconnect record across a slow-TTFT notice until first output', () => {
    const { handler, messagesMap } = makeHandler()
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'run_retry',
      value: {
        reason: 'machine_disconnected',
        attempt: 1,
        phase: 'waiting',
        channel: 'My Mac',
        provider_id: 'pm',
        switchable: true,
      },
    })
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'run_retry',
      value: {
        reason: 'machine_disconnected',
        attempt: 1,
        phase: 'retrying',
        channel: 'My Mac',
        provider_id: 'pm',
        switchable: true,
      },
    })
    handler.handleEvent(slowEvent({ channel: 'My Mac', provider_id: 'pm', delay_ms: 20_000 }))

    expect(troubled(messagesMap)[0]!.trouble).toMatchObject({
      state: 'retrying',
      channel: 'My Mac',
      channelId: 'pm',
      machine: 'reconnected',
      slowTtftSec: 20,
      switchable: true,
      attempts: [],
    })

    handler.handleEvent({ type: 'TEXT_MESSAGE_CONTENT', messageId: 'm1', delta: '恢复输出' })
    const recovered = troubled(messagesMap)[0]!.trouble!
    expect(recovered).toMatchObject({
      state: 'recovered',
      channel: 'My Mac',
      channelId: 'pm',
      machine: 'reconnected',
      attempts: [],
    })
    expect(recovered).not.toHaveProperty('slowTtftSec')
  })

  it('still shows a real RUN_ERROR that ends a pure slow-TTFT wait', () => {
    const { handler, messagesMap } = makeHandler()
    handler.handleEvent(slowEvent())
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'run_stopped',
      value: {
        kind: 'all_channels_failed',
        channel: 'Channel A',
        provider_id: 'pa',
        error: '首字超时',
        at: '2026-01-01T00:02:00Z',
      },
    })
    handler.handleEvent({ type: 'RUN_ERROR', message: '首字超时' })

    const rows = troubled(messagesMap)
    expect(rows).toHaveLength(1)
    expect(rows[0]!.trouble).toMatchObject({
      state: 'stopped',
      stop: 'all_channels_failed',
      channel: 'Channel A',
    })
    expect(rows[0]!.trouble!.attempts.map((a) => a.error)).toEqual(['首字超时'])
  })

  it.each(['slow_ttft', 'first_frame_timeout'] as const)(
    'preserves switchReason=%s on provider_fallback',
    (reason) => {
      const { handler, messagesMap } = makeHandler()
      handler.handleEvent(slowEvent())
      handler.handleEvent({
        type: 'CUSTOM',
        name: 'provider_fallback',
        value: {
          from_provider_id: 'pa',
          from_provider_name: 'Channel A',
          to_provider_id: 'pb',
          to_provider_name: 'Channel B',
          reason,
        },
      })

      expect(troubled(messagesMap)[0]!.trouble).toMatchObject({
        state: 'switched',
        from: 'Channel A',
        channel: 'Channel B',
        channelId: 'pb',
        switchReason: reason,
      })
    }
  )

  it('omits switchReason for ordinary fallback reasons', () => {
    const { handler, messagesMap } = makeHandler()
    handler.handleEvent({
      type: 'CUSTOM',
      name: 'provider_fallback',
      value: {
        from_provider_id: 'pa',
        from_provider_name: 'Channel A',
        to_provider_id: 'pb',
        to_provider_name: 'Channel B',
        reason: 'retries_exhausted',
      },
    })

    expect(troubled(messagesMap)[0]!.trouble).not.toHaveProperty('switchReason')
  })
})
