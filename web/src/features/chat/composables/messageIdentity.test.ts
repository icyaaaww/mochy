import { describe, expect, it, vi } from 'vitest'
import { createWireStreamHandler } from '@/features/chat/composables/wireStreamHandler'
import { mapSessionMessages } from '../mappers/sessionMappers'
import { conversationDisplayMessages } from '../utils/conversationDisplayMessages'
import { buildConversationTree } from '../utils/conversationTree'
import { systemNoticeLabel } from '../utils/systemNotice'
import type { Message } from '../types'
import type { WireEvent } from '@/shared/types'
import type { NativeMessagePart, NativeMessageRow } from '@/features/chat/wire'
import { nativeRow, nativeToolResultRow } from '../__tests__/nativeRowFixture'

const UID = 'msg_35fd2e59-0dbd-4099-ab71-87b95d68e16c'
const tcPart = (id: string): NativeMessagePart => ({
  t: 'tool_call',
  call: id,
  name: 'search',
  args: '{}',
})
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
    const handler = createWireStreamHandler({
      getConversationId: () => 'c',
      messagesMap: map,
      onRunComplete: vi.fn(),
    })
    const send = (e: WireEvent) => handler.handleEvent(e)
    const parts: NativeMessagePart[] = []
    const toolIds: string[] = []
    send({ type: 'RUN_STARTED', threadId: 'c', mode: 'agent', agentId: 'common' })
    if (scenario.includes('reasoning')) {
      send({ type: 'REASONING_START', messageId: UID })
      send({ type: 'REASONING_MESSAGE_CONTENT', messageId: UID + ':reasoning', delta: 'think' })
      send({ type: 'REASONING_END', messageId: UID })
      parts.push({ t: 'reasoning', text: 'think' })
    }
    const text = () => {
      send({ type: 'TEXT_MESSAGE_START', messageId: UID, role: 'assistant' })
      send({ type: 'TEXT_MESSAGE_CONTENT', messageId: UID, delta: 'answer' })
      parts.push({ t: 'text', text: 'answer' })
    }
    if (scenario.includes('text') && scenario !== 'tools-text') text()
    if (scenario.includes('image')) {
      send({ type: 'CUSTOM', name: 'image_content', value: { messageId: UID, url: image } })
      parts.push({ t: 'image', url: image })
    }
    if (scenario.includes('tools')) {
      for (const id of ['a', 'b']) {
        toolIds.push(id)
        parts.push(tcPart(id))
        send({
          type: 'TOOL_CALL_START',
          parentMessageId: UID,
          toolCallId: id,
          toolCallName: 'search',
        })
        send({ type: 'TOOL_CALL_ARGS', toolCallId: id, delta: '{}' })
        send({ type: 'TOOL_CALL_END', toolCallId: id })
        send({ type: 'TOOL_CALL_RESULT', toolCallId: id, content: 'found' })
      }
    }
    if (scenario === 'tools-text') text()
    send({ type: 'RUN_FINISHED', threadId: 'c' })
    const persisted = nativeRow({
      no: 77,
      role: 'assistant',
      id: UID,
      origin: { mode: 'agent', agent: 'common' },
      parts,
    })
    const loaded = mapSessionMessages(
      [persisted, ...toolIds.map((id) => nativeToolResultRow(id, 'found'))],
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
            nativeRow({
              no: 77,
              role: 'assistant',
              id: UID,
              parts: [
                { t: 'reasoning', text: 'think' },
                { t: 'text', text: 'answer' },
                tcPart('a'),
                tcPart('b'),
              ],
            }),
          ],
          'c'
        ),
      },
    }
    const before = [...map.value.c]
    const handler = createWireStreamHandler({
      getConversationId: () => 'c',
      messagesMap: map,
      onRunComplete: vi.fn(),
    })
    const events: WireEvent[] = [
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
    const handler = createWireStreamHandler({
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
    const handler = createWireStreamHandler({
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

  it.each([
    ['completed', '后台任务已完成'],
    ['failed', '后台任务失败'],
    ['running', '后台任务通知'],
  ])(
    'boolean-marker task notice (%s) keeps the same reminder and label across live SSE and history reload',
    (status, label) => {
      const display = { system_reminder: true, source: 'background_task:exec-9', status }
      const map: { value: Record<string, Message[]> } = { value: { c: [] } }
      const handler = createWireStreamHandler({
        getConversationId: () => 'c',
        messagesMap: map,
        onRunComplete: vi.fn(),
      })
      handler.handleEvent({ type: 'RUN_STARTED', threadId: 'c' })
      handler.handleEvent({
        type: 'CUSTOM',
        name: 'inbox_delivered',
        value: {
          seq: 9,
          kind: 'task_notification',
          message_id: 'inbox_9',
          message: {
            role: 'user',
            content: 'plain stdout',
            extra: { _display: display },
          },
        },
      })
      handler.handleEvent({ type: 'RUN_FINISHED', threadId: 'c' })

      const liveNotice = map.value.c?.find((m) => m.inboxId === 9)
      const [reloadedNotice] = mapSessionMessages(
        [
          nativeRow({
            no: 1,
            role: 'user',
            client_id: 'inbox_9',
            text: `<system-reminder kind="task_notification" source="background_task:exec-9" status="${status}">\nplain stdout\n</system-reminder>`,
            display,
            view: { uid: 'inbox_9', notice: true, inbox_seq: 9 },
          }),
        ],
        'c'
      )

      expect(liveNotice).toBeDefined()
      expect(reloadedNotice).toBeDefined()
      expect(liveNotice?.id).toBe(reloadedNotice?.id)
      expect(liveNotice?.sourceMessageId).toBe(reloadedNotice?.sourceMessageId)
      expect(liveNotice?.inboxId).toBe(reloadedNotice?.inboxId)
      expect(liveNotice?.hidden).toBe(true)
      expect(liveNotice?.notice).toBe(true)
      expect(liveNotice?.systemReminder).toEqual({
        type: 'task_notification',
        status,
        source: 'background_task:exec-9',
      })
      expect(reloadedNotice?.systemReminder).toEqual(liveNotice?.systemReminder)
      expect(liveNotice ? systemNoticeLabel(liveNotice) : undefined).toBe(label)
      expect(reloadedNotice ? systemNoticeLabel(reloadedNotice) : undefined).toBe(label)
    }
  )
})

it.each([false, true])(
  'UUID identity keeps conversation map branch anchors with mergeTools=%s',
  (mergeTools) => {
    const rows: NativeMessageRow[] = [
      nativeRow({ no: 1, role: 'user', text: 'request', branch_id: 'left' }),
      nativeRow({
        no: 2,
        parent_no: 1,
        role: 'assistant',
        id: UID,
        origin: { mode: 'agent' },
        parts: [tcPart('call')],
        branch_id: 'left',
      }),
      nativeToolResultRow('call', 'result', { no: 3, parent_no: 2, branch_id: 'left' }),
      nativeRow({
        no: 4,
        parent_no: 3,
        role: 'assistant',
        id: 'msg_answer',
        text: 'answer',
        branch_id: 'left',
      }),
      nativeRow({
        no: 5,
        parent_no: 3,
        role: 'user',
        text: 'fork',
        starts_branch: true,
        branch_id: 'right',
      }),
      nativeRow({
        no: 6,
        parent_no: 5,
        role: 'assistant',
        id: 'msg_fork',
        text: 'fork answer',
        branch_id: 'right',
      }),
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
