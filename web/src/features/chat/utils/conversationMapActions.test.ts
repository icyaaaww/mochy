import { describe, expect, it } from 'vitest'
import { conversationMapAction } from './conversationMapActions'
import { conversationPath, type ConversationMapNode } from './conversationMapLayout'

const rows: Array<[string, string | null, 'user' | 'assistant', string]> = [
  ['root', null, 'user', '最初的问题'],
  ['reply', 'root', 'assistant', '原来的回答'],
  ['followup', 'reply', 'user', '保留 **原文**\n以及换行'],
  ['answer', 'followup', 'assistant', '后续回答'],
]
const nodes: ConversationMapNode[] = rows.map(([id, parentId, role, content]) => ({
  id,
  parentId,
  summary: content,
  message: {
    id,
    role,
    content,
    conversationId: 'demo',
    timestamp: 0,
  },
}))

describe('map node actions', () => {
  it('forks a user message from its parent and preserves the exact draft', () => {
    const action = conversationMapAction(nodes, 'followup')
    expect(action).toEqual({
      type: 'fork',
      nodeId: 'followup',
      parentId: 'reply',
      text: '保留 **原文**\n以及换行',
    })
    expect(conversationPath(nodes, action?.parentId ?? '')).toEqual(['root', 'reply'])
  })
  it('forks the first user message into an empty conversation', () => {
    const action = conversationMapAction(nodes, 'root')
    expect(action).toEqual({ type: 'fork', nodeId: 'root', parentId: null, text: '最初的问题' })
    expect(conversationPath(nodes, action?.parentId ?? '')).toEqual([])
  })
  it('retries the assistant from the preceding message without changing the old branch', () => {
    const before = structuredClone(nodes)
    const action = conversationMapAction(nodes, 'answer')
    expect(action).toEqual({ type: 'retry', nodeId: 'answer', parentId: 'followup' })
    expect(conversationPath(nodes, action?.parentId ?? '')).toEqual(['root', 'reply', 'followup'])
    expect(nodes).toEqual(before)
  })
  it('ignores unknown nodes', () => {
    expect(conversationMapAction(nodes, 'missing')).toBeUndefined()
  })
})
