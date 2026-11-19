import { describe, expect, it } from 'vitest'
import { conversationDisplayMessages } from './conversationDisplayMessages'
import type { Message } from '../types'
const tool: Message = {
  id: 'tool',
  conversationId: 'tree',
  role: 'assistant',
  content: '',
  timestamp: 1,
  tool_calls: [{ id: 'call', name: 'Read', args: {}, status: 'done' }],
}
const answer: Message = {
  id: 'answer',
  conversationId: 'tree',
  role: 'assistant',
  content: 'answer',
  timestamp: 2,
}
describe('conversation display grouping at forks', () => {
  it('keeps sibling answers separate from their shared tool bubble', () => {
    const branch = { ...answer, branch: { current: 1, total: 2, options: [] } }
    expect(conversationDisplayMessages([tool, branch], true).map((m) => m.id)).toEqual([
      'tool',
      'answer',
    ])
  })
  it('retains the existing grouping when there is no fork', () => {
    const merged = conversationDisplayMessages([tool, answer], true)
    expect(merged).toHaveLength(1)
    expect(merged[0]).toMatchObject({ id: 'tool', content: 'answer' })
  })
})

it('keeps a structural cross-role fork separate without showing false role switcher options', () => {
  expect(
    conversationDisplayMessages([tool, { ...answer, startsBranch: true }], true).map((m) => m.id)
  ).toEqual(['tool', 'answer'])
})

it('starts a new group at the compaction boundary so its divider stays above that message', () => {
  const second = { ...tool, id: 'tool-2', compactedAbove: true }
  expect(conversationDisplayMessages([tool, second, answer], true).map((m) => m.id)).toEqual([
    'tool',
    'tool-2',
  ])
  expect(conversationDisplayMessages([tool, second, answer], true)[1]).toMatchObject({
    compactedAbove: true,
    content: 'answer',
  })
})
