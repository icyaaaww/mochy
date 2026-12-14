import { describe, expect, it } from 'vitest'
import { createWireStreamHandler } from '@/features/chat/composables/wireStreamHandler'
import { mapSessionMessages } from '../mappers/sessionMappers'
import { conversationLabels } from '../utils/conversationLabels'
import { conversationDisplayMessages } from '../utils/conversationDisplayMessages'
import type { Message } from '../types'
import type { WireEvent } from '@/shared/types'
import type { NativeMessageRow } from '@/features/chat/wire'
import { nativeRow, nativeToolResultRow } from '../__tests__/nativeRowFixture'

const base = new Date('2026-11-16T10:00:00').getTime()
const minute = 60_000
const run = { type: 'RUN_STARTED', threadId: 'c', runId: 'r', model: 'model' } as const
const live = (events: WireEvent[]) => {
  const messagesMap = { value: {} as Record<string, Message[]> }
  const handler = createWireStreamHandler({
    getConversationId: () => 'c',
    messagesMap,
    onRunComplete: () => {},
  })
  handler.handleEvent(run)
  for (const event of events) handler.handleEvent(event)
  return { rows: messagesMap.value.c!, handler }
}
const view = (rows: Message[]) => {
  const grouped = conversationDisplayMessages(rows, false)
  return grouped.map((m, i) => ({
    text: m.content,
    time: m.timestamp,
    end: m.contentEnd,
    ...conversationLabels(grouped)[i],
  }))
}

describe('live, replay and history label parity', () => {
  it('keeps tool waits out of content time and matches durable history', () => {
    const events: WireEvent[] = [
      { type: 'TEXT_MESSAGE_CONTENT', messageId: 'a', delta: 'checking', contentAt: base },
      {
        type: 'TOOL_CALL_START',
        parentMessageId: 'a',
        toolCallId: 'call',
        toolCallName: 'read',
        contentAt: base + minute,
        previousContentAt: base,
      },
      { type: 'TOOL_CALL_ARGS', toolCallId: 'call', delta: '{}', contentAt: base + 10 * minute },
      {
        type: 'TOOL_CALL_RESULT',
        toolCallId: 'call',
        content: 'done',
        contentAt: base + 20 * minute,
      },
      {
        type: 'TEXT_MESSAGE_CONTENT',
        messageId: 'b',
        delta: 'finished',
        contentAt: base + 20 * minute,
        previousContentAt: base + minute,
      },
    ]
    const history: NativeMessageRow[] = [
      nativeRow({
        no: 1,
        role: 'assistant',
        id: 'a',
        origin: { run: 'r', model: 'model' },
        parts: [
          { t: 'text', text: 'checking' },
          { t: 'tool_call', call: 'call', name: 'read', args: '{}' },
        ],
        timing: {
          body: { start: base, end: base },
          tools: { call: { start: base + minute, end: base + minute, previous: base } },
        },
      }),
      nativeToolResultRow('call', 'done', { no: 2, parent_no: 1 }),
      nativeRow({
        no: 3,
        parent_no: 2,
        role: 'assistant',
        id: 'b',
        text: 'finished',
        origin: { run: 'r', model: 'model' },
        timing: {
          body: { start: base + 20 * minute, end: base + 20 * minute, previous: base + minute },
        },
      }),
    ]
    const first = live(events)
    expect(view(first.rows)).toEqual(view(mapSessionMessages(history, 'c')))
    expect(view(live(events).rows)).toEqual(view(first.rows))
    expect(conversationLabels(first.rows).at(-1)).toEqual({ showTime: true, hideLabel: true })
  })

  it('keeps a long thinking-to-tool gap before and after body content arrives', () => {
    const events: WireEvent[] = [
      { type: 'REASONING_START', messageId: 'a' },
      {
        type: 'REASONING_MESSAGE_CONTENT',
        messageId: 'a:reasoning',
        delta: 'thinking',
        contentAt: base,
      },
      {
        type: 'TOOL_CALL_START',
        parentMessageId: 'a',
        toolCallId: 'call',
        toolCallName: 'read',
        contentAt: base + 20 * minute,
        previousContentAt: base,
      },
    ]
    const stored = (content: string, end: number): NativeMessageRow[] => [
      nativeRow({
        no: 1,
        role: 'assistant',
        id: 'a',
        origin: { run: 'r', model: 'model' },
        parts: [
          { t: 'reasoning', text: 'thinking' },
          ...(content ? [{ t: 'text' as const, text: content }] : []),
          { t: 'tool_call', call: 'call', name: 'read', args: '' },
        ],
        timing: {
          body: { start: base, end },
          tools: { call: { start: base + 20 * minute, end: base + 20 * minute, previous: base } },
        },
      }),
    ]
    const first = live(events)
    expect(first.rows).toHaveLength(2)
    expect(view(first.rows)).toEqual(view(mapSessionMessages(stored('', base), 'c')))
    expect(conversationLabels(first.rows).map((l) => l.showTime)).toEqual([true, true])
    const text: WireEvent = {
      type: 'TEXT_MESSAGE_CONTENT',
      messageId: 'a',
      delta: 'answer',
      contentAt: base + 21 * minute,
    }
    first.handler.handleEvent(text)
    expect(view(first.rows)).toEqual(
      view(mapSessionMessages(stored('answer', base + 21 * minute), 'c'))
    )
    expect(view(live([...events, text]).rows)).toEqual(view(first.rows))
    expect(conversationLabels(first.rows).map((l) => l.showTime)).toEqual([true, true])
  })

  it('does not timestamp a waiting placeholder or divide continuous streaming', () => {
    const { rows, handler } = live([])
    expect(conversationLabels(rows)[0]?.showTime).toBe(false)
    handler.handleEvent({
      type: 'TEXT_MESSAGE_CONTENT',
      messageId: 'a',
      delta: 'one',
      contentAt: base,
    })
    handler.handleEvent({
      type: 'TEXT_MESSAGE_CONTENT',
      messageId: 'a',
      delta: 'two',
      contentAt: base + 8 * minute,
    })
    handler.handleEvent({
      type: 'TEXT_MESSAGE_CONTENT',
      messageId: 'b',
      delta: 'three',
      contentAt: base + 8 * minute + 1,
    })
    expect(conversationLabels(rows).map((l) => l.showTime)).toEqual([true, false])
  })

  it('keeps notice delivery time on replay and renews the sender only on wake', () => {
    for (const continues of [true, false]) {
      const { rows } = live([
        { type: 'TEXT_MESSAGE_CONTENT', messageId: 'a', delta: 'checking', contentAt: base },
        {
          type: 'CUSTOM',
          name: 'inbox_delivered',
          value: {
            seq: 1,
            kind: 'task_notification',
            message_id: 'notice',
            content_at: base + 20 * minute,
            message: {
              role: 'user',
              content: 'done',
              extra: { _continues_run: continues, _display: { system_reminder: true } },
            },
          },
        },
        {
          type: 'TEXT_MESSAGE_CONTENT',
          messageId: 'b',
          delta: 'finished',
          contentAt: base + 20 * minute + 1,
          previousContentAt: base,
        },
      ])
      expect(conversationLabels(rows).map((l) => l.showTime)).toEqual([true, true, false])
      expect(conversationLabels(rows).at(-1)?.hideLabel).toBe(continues)
    }
  })

  it('attributes resumed stream rows to execId so they merge with persisted tool rows without splitting speakers', () => {
    const historyRows = mapSessionMessages(
      [
        nativeRow({
          no: 1,
          role: 'assistant',
          id: 'step-1',
          origin: { run: 'x9a0b1c', model: 'mdl_1' },
          parts: [{ t: 'tool_call', call: 'c1', name: 'Read', args: '{}' }],
          timing: { tools: { c1: { start: base, end: base } } },
        }),
        nativeToolResultRow('c1', 'ok', { no: 2, parent_no: 1 }),
      ],
      'c'
    )
    const messagesMap = { value: { c: [...historyRows] } as Record<string, Message[]> }
    const handler = createWireStreamHandler({
      getConversationId: () => 'c',
      messagesMap,
      onRunComplete: () => {},
    })
    handler.handleEvent({
      type: 'RUN_STARTED',
      threadId: 'c',
      runId: 'run_client_uuid',
      execId: 'x9a0b1c',
      model: 'sonnet',
    })
    handler.handleEvent({ type: 'TEXT_MESSAGE_START', messageId: 'step-2', role: 'assistant' })
    handler.handleEvent({
      type: 'TEXT_MESSAGE_CONTENT',
      messageId: 'step-2',
      delta: 'done',
      contentAt: base + 1000,
    })

    const rows = messagesMap.value.c ?? []
    expect(rows).toHaveLength(2)
    expect(rows[1]?.replyRun).toBe('x9a0b1c')

    const resolveModel = (id: string | undefined) => (id === 'mdl_1' ? 'sonnet' : id)
    expect(conversationLabels(rows, undefined, resolveModel).map((l) => l.hideLabel)).toEqual([
      false,
      true,
    ])
    const merged = conversationDisplayMessages(rows, true, undefined, resolveModel)
    expect(merged).toHaveLength(1)
    expect(merged[0]?.content).toBe('done')

    // Falls back to runId when execId is absent.
    const fallback = live([
      { type: 'TEXT_MESSAGE_CONTENT', messageId: 'f1', delta: 'hi', contentAt: base },
    ])
    expect(fallback.rows[0]?.replyRun).toBe('r')
  })
})
