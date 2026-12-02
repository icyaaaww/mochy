import { describe, expect, it } from 'vitest'
import { collapseConversationTools } from './collapseConversationTools'
import type { ConversationMapNode } from './conversationMapLayout'

const makeNode = (
  id: string,
  parentId: string | null,
  overrides: Partial<ConversationMapNode['message']> = {}
): ConversationMapNode => ({
  id,
  parentId,
  summary: overrides.content ?? '',
  message: {
    id,
    conversationId: 'tree-1',
    role: id === 'u' ? 'user' : 'assistant',
    content: '',
    timestamp: Number(id.replace(/\D/g, '')) || 1,
    ...overrides,
  },
})

describe('collapseConversationTools image guards', () => {
  it('does not collapse a tool-image node as the head of a tool run', () => {
    const imgTool = makeNode('t1', 'u', {
      tool_calls: [
        {
          id: 'tc-gen',
          name: 'generate_image',
          status: 'done',
          imageItems: [{ src: 'https://example.test/gen.png', s3Key: 'images/gen.png' }],
        },
      ],
    })
    const result = collapseConversationTools([
      makeNode('u', null, { content: 'draw a cat' }),
      imgTool,
      makeNode('a2', 't1', { content: 'done' }),
    ])
    expect(result.map((n) => n.id)).toEqual(['u', 't1', 'a2'])
  })

  it('does not swallow a tool-image child into an earlier collapsible tool run', () => {
    const searchTool = makeNode('t1', 'u', {
      tool_calls: [{ id: 'tc-search', name: 'WebSearch', status: 'done' }],
    })
    const genTool = makeNode('t2', 't1', {
      tool_calls: [
        {
          id: 'tc-gen',
          name: 'generate_image',
          status: 'done',
          images: ['https://example.test/gen.png'],
        },
      ],
    })
    const answer = makeNode('a3', 't2', { content: 'here it is' })

    const result = collapseConversationTools([
      makeNode('u', null, { content: 'research and draw' }),
      searchTool,
      genTool,
      answer,
    ])
    expect(result.map((n) => n.id)).toEqual(['u', 't1', 't2', 'a3'])
  })

  it('does not collapse an assistant tool node that carries message-level imageItems without images[]', () => {
    const imgWithTool = makeNode('t1', 'u', {
      imageItems: [{ src: '', s3Key: 'images/direct.png', ref: 'attachment:/t1/0' }],
      tool_calls: [{ id: 'tc-read', name: 'Read', status: 'done' }],
    })
    const result = collapseConversationTools([
      makeNode('u', null, { content: 'draw' }),
      imgWithTool,
      makeNode('a2', 't1', { content: 'follow-up' }),
    ])
    expect(result.map((n) => n.id)).toEqual(['u', 't1', 'a2'])
  })
})
