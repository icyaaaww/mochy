import { describe, expect, it, vi } from 'vitest'
import { createAgUiStreamHandler } from './agUiStreamHandler'
import { mapSessionMessages } from '../mappers/sessionMappers'
import { conversationDisplayMessages } from '../utils/conversationDisplayMessages'
import { buildConversationTree } from '../utils/conversationTree'
import type { Message } from '../types'
import type { AgUiEvent, SessionMessage } from '@/shared/types'

const UID = 'msg_35fd2e59-0dbd-4099-ab71-87b95d68e16c'
const tc = (id: string) => ({ id, type: 'function', function: { name: 'search', arguments: '{}' } })
const image = 'https://example.test/image.png'
const view = (list: Message[]) =>
  list.map((m) => ({
    id: m.id,
    source: m.sourceMessageId,
    mode: m.mode,
    agent: m.agent,
    content: m.content,
    reasoning: m.reasoning_content || '',
    images: m.images || [],
    tools:
      m.tool_calls?.map((t) => ({ id: t.id, args: t.args, result: t.result, status: t.status })) ||
      [],
  }))

describe('live and persisted message identity', () => {
  it.each([
    'text',
    'reasoning',
    'tools',
    'reasoning-tools',
    'text-tools',
    'tools-text',
    'image-tools',
  ])('%s has the same projection after persistence', (scenario) => {
    const map: { value: Record<string, Message[]> } = { value: { c: [] } }
    const handler = createAgUiStreamHandler({
      getConversationId: () => 'c',
      messagesMap: map,
      onRunComplete: vi.fn(),
    })
    const send = (e: AgUiEvent) => handler.handleEvent(e)
    const persisted: SessionMessage = {
      id: 77,
      role: 'assistant',
      mode: 'agent',
      agent_id: 'common',
      content: '',
      extra: { _message_uid: UID },
    }
    send({ type: 'RUN_STARTED', threadId: 'c', mode: 'agent', agentId: 'common' })
    if (scenario.includes('reasoning')) {
      send({ type: 'REASONING_START', messageId: UID })
      send({ type: 'REASONING_MESSAGE_CONTENT', messageId: UID + ':reasoning', delta: 'think' })
      send({ type: 'REASONING_END', messageId: UID })
      persisted.reasoning_content = 'think'
    }
    const text = () => {
      send({ type: 'TEXT_MESSAGE_START', messageId: UID, role: 'assistant' })
      send({ type: 'TEXT_MESSAGE_CONTENT', messageId: UID, delta: 'answer' })
      persisted.content = 'answer'
    }
    if (scenario.includes('text') && scenario !== 'tools-text') text()
    if (scenario.includes('image')) {
      send({ type: 'CUSTOM', name: 'image_content', value: { messageId: UID, url: image } })
      persisted.assistant_output_multi_content = [{ type: 'image_url', image: { url: image } }]
    }
    if (scenario.includes('tools')) {
      persisted.tool_calls = [tc('a'), tc('b')]
      for (const t of persisted.tool_calls) {
        send({
          type: 'TOOL_CALL_START',
          parentMessageId: UID,
          toolCallId: t.id,
          toolCallName: 'search',
        })
        send({ type: 'TOOL_CALL_ARGS', toolCallId: t.id, delta: '{}' })
        send({ type: 'TOOL_CALL_END', toolCallId: t.id })
        send({ type: 'TOOL_CALL_RESULT', toolCallId: t.id, content: 'found' })
      }
    }
    if (scenario === 'tools-text') text()
    send({ type: 'RUN_FINISHED', threadId: 'c' })
    const loaded = mapSessionMessages(
      [
        persisted,
        ...(persisted.tool_calls || []).map((t) => ({
          role: 'tool' as const,
          content: 'found',
          tool_call_id: t.id,
        })),
      ],
      'c'
    )
    expect(view(map.value.c!)).toEqual(view(loaded))
    for (const mergeTools of [false, true]) {
      expect(view(conversationDisplayMessages(map.value.c!, mergeTools))).toEqual(
        view(conversationDisplayMessages(loaded, mergeTools))
      )
    }
    expect(new Set(loaded.map((m) => m.id)).size).toBe(loaded.length)
  })

  it('ignores assistant replay already covered by a DB snapshot but applies later tool results', () => {
    const map = {
      value: {
        c: mapSessionMessages(
          [
            {
              id: 77,
              role: 'assistant',
              content: 'answer',
              reasoning_content: 'think',
              extra: { _message_uid: UID },
              tool_calls: [tc('a'), tc('b')],
            },
          ],
          'c'
        ),
      },
    }
    const before = [...map.value.c]
    const handler = createAgUiStreamHandler({
      getConversationId: () => 'c',
      messagesMap: map,
      onRunComplete: vi.fn(),
    })
    const events: AgUiEvent[] = [
      { type: 'REASONING_START', messageId: UID },
      { type: 'REASONING_MESSAGE_CONTENT', messageId: UID + ':reasoning', delta: 'think' },
      { type: 'TEXT_MESSAGE_START', messageId: UID, role: 'assistant' },
      { type: 'TEXT_MESSAGE_CONTENT', messageId: UID, delta: 'answer' },
      { type: 'TOOL_CALL_START', toolCallId: 'b', parentMessageId: UID, toolCallName: 'search' },
      { type: 'TOOL_CALL_ARGS', toolCallId: 'b', delta: '{}' },
      { type: 'TOOL_CALL_RESULT', toolCallId: 'b', content: 'late result' },
    ]
    events.forEach(handler.handleEvent)
    expect(map.value.c).toHaveLength(3)
    before.forEach((m, i) => expect(map.value.c[i]).toBe(m))
    expect(map.value.c[0]?.content).toBe('answer')
    expect(map.value.c[0]?.reasoning_content).toBe('think')
    expect(map.value.c[2]?.tool_calls?.[0]?.args).toBe('{}')
    expect(map.value.c[2]?.tool_calls?.[0]?.result).toBe('late result')
  })

  it('keeps reasoning on its original message when the next message starts with a tool', () => {
    const map: { value: Record<string, Message[]> } = { value: { c: [] } }
    const handler = createAgUiStreamHandler({
      getConversationId: () => 'c',
      messagesMap: map,
      onRunComplete: vi.fn(),
    })
    handler.handleEvent({ type: 'REASONING_START', messageId: UID })
    handler.handleEvent({
      type: 'REASONING_MESSAGE_CONTENT',
      messageId: UID + ':reasoning',
      delta: 'first thought',
    })
    handler.handleEvent({ type: 'REASONING_END', messageId: UID })
    const original = map.value.c?.[0]
    handler.handleEvent({
      type: 'TOOL_CALL_START',
      parentMessageId: 'msg_next',
      toolCallId: 'a',
      toolCallName: 'search',
    })
    expect(map.value.c).toHaveLength(2)
    expect(map.value.c?.[0]).toBe(original)
    expect(original?.reasoning_content).toBe('first thought')
    expect(map.value.c?.[1]?.reasoning_content).toBeUndefined()
  })

  it('returns to an existing body across interleaved tool events without changing its identity', () => {
    const map: { value: Record<string, Message[]> } = { value: { c: [] } }
    const handler = createAgUiStreamHandler({
      getConversationId: () => 'c',
      messagesMap: map,
      onRunComplete: vi.fn(),
    })
    handler.handleEvent({ type: 'TEXT_MESSAGE_START', messageId: UID, role: 'assistant' })
    handler.handleEvent({ type: 'TEXT_MESSAGE_CONTENT', messageId: UID, delta: 'before' })
    const body = map.value.c![0]
    handler.handleEvent({ type: 'TOOL_CALL_START', parentMessageId: UID, toolCallId: 'a' })
    handler.handleEvent({ type: 'TEXT_MESSAGE_CONTENT', messageId: UID, delta: ' after' })
    expect(map.value.c).toHaveLength(2)
    expect(map.value.c![0]).toBe(body)
    expect(body?.content).toBe('before after')
  })
})

it.each([false, true])(
  'UUID identity keeps conversation map branch anchors with mergeTools=%s',
  (mergeTools) => {
    const rows: SessionMessage[] = [
      { id: 1, role: 'user', content: 'request', session: 'left' },
      {
        id: 2,
        parent_id: 1,
        role: 'assistant',
        content: '',
        mode: 'agent',
        extra: { _message_uid: UID },
        tool_calls: [tc('call')],
        session: 'left',
      },
      {
        id: 3,
        parent_id: 2,
        role: 'tool',
        content: 'result',
        tool_call_id: 'call',
        session: 'left',
      },
      {
        id: 4,
        parent_id: 3,
        role: 'assistant',
        content: 'answer',
        extra: { _message_uid: 'msg_answer' },
        session: 'left',
      },
      { id: 5, parent_id: 3, role: 'user', content: 'fork', starts_branch: true, session: 'right' },
      {
        id: 6,
        parent_id: 5,
        role: 'assistant',
        content: 'fork answer',
        extra: { _message_uid: 'msg_fork' },
        session: 'right',
      },
    ]
    const tree = buildConversationTree('tree', 'right', rows, { mergeTools })
    const toolId = UID + ':tc:call'
    expect(tree.targets[toolId]).toMatchObject({ anchor: 3 })
    expect(tree.targets.msg_fork).toMatchObject({ anchor: 6, sessionId: 'right', branch: false })
    expect(tree.targets.msg_fork?.messages.map((m) => m.id)).toEqual([
      'tree-1',
      toolId,
      'tree-5',
      'msg_fork',
    ])
    expect(tree.targets.msg_fork?.messages[1]?.tool_calls?.[0]?.result).toBe('result')
    expect(tree.nodes.some((n) => n.id === 'msg_fork')).toBe(true)
  }
)
