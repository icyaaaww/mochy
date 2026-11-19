import { describe, expect, it } from 'vitest'
import {
  collapseConversationTools,
  conversationMapOwner,
  conversationStackLayers,
  conversationStackOffset,
} from './collapseConversationTools'
import type { ConversationMapNode } from './conversationMapLayout'
const node = (
  id: string,
  parentId: string | null,
  content = '',
  tool = false
): ConversationMapNode => ({
  id,
  parentId,
  summary: content,
  message: {
    id,
    conversationId: 'tree',
    role: id === 'u' ? 'user' : 'assistant',
    content,
    timestamp: Number(id.replace(/\D/g, '')),
    ...(tool ? { tool_calls: [{ id: `call-${id}`, name: 'Read', status: 'done' as const }] } : {}),
  },
})
describe('tool compression in conversation maps', () => {
  it('absorbs consecutive tools into the answer, keeping the original messages untouched', () => {
    const input = [
      node('u', null, 'question'),
      node('t1', 'u', '', true),
      node('t2', 't1', '', true),
      node('a3', 't2', 'answer'),
    ]
    const result = collapseConversationTools(input)
    expect(result.map((n) => [n.id, n.parentId])).toEqual([
      ['u', null],
      ['a3', 'u'],
    ])
    expect(result[1]?.sourceIds).toEqual(['t1', 't2', 'a3'])
    expect(conversationMapOwner(result, 't1')).toBe('a3')
    expect(input[3]?.parentId).toBe('t2')
  })
  it('keeps intermediate text and groups tools without an answer into one summary', () => {
    const result = collapseConversationTools([
      node('u', null, 'question'),
      node('t1', 'u', '', true),
      node('a2', 't1', 'progress'),
      node('t3', 'a2', '', true),
      node('t4', 't3', '', true),
    ])
    expect(result.map((n) => [n.id, n.parentId])).toEqual([
      ['u', null],
      ['a2', 'u'],
      ['t4', 'a2'],
    ])
    expect(result[2]?.summary).toBe('2 次工具调用 · Read')
    expect(result[2]?.stack?.map((n) => n.id)).toEqual(['t3', 't4'])
    expect(conversationStackLayers(result[2]!)).toBe(1)
  })
  it('retains the real internal fork while exposing only the stack front', () => {
    const result = collapseConversationTools([
      node('u', null, 'question'),
      node('t1', 'u', '', true),
      node('t2', 't1', '', true),
      node('a3', 't2', 'left'),
      node('a4', 't2', 'right'),
    ])
    expect(result.map((n) => [n.id, n.parentId])).toEqual([
      ['u', null],
      ['a3', 'u'],
      ['a4', 'a3'],
    ])
    expect(result[1]?.sourceIds).toEqual(['t1', 't2', 'a3'])
    expect(result[2]?.parentSourceId).toBe('t2')
    expect(conversationStackOffset(result[1]!, 't2')).toBe(1)
  })
  it('caps visible layers without discarding long chains', () => {
    const tools = Array.from({ length: 8 }, (_, i) =>
      node(`t${i + 1}`, i ? `t${i}` : 'u', '', true)
    )
    const result = collapseConversationTools([
      node('u', null, 'question'),
      ...tools,
      node('a9', 't8', 'answer'),
    ])
    expect(result[1]?.stack).toHaveLength(9)
    expect(conversationStackLayers(result[1]!)).toBe(3)
    expect(conversationStackOffset(result[1]!, 't1')).toBe(3)
  })
  it('does not hide failed tools or image replies', () => {
    const failed = node('t1', 'u', '', true)
    failed.message.tool_calls![0]!.status = 'error'
    const image = node('t2', 't1', '', true)
    image.message.images = ['https://example.test/image.png']
    const result = collapseConversationTools([
      node('u', null, 'question'),
      failed,
      image,
      node('a3', 't2', 'answer'),
    ])
    expect(result).toHaveLength(4)
  })
})
