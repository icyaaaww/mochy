import { describe, expect, it } from 'vitest'
import { conversationWorkGroups, conversationWorkDetail } from './conversationWorkGroups'
import { collapseConversationTools } from './collapseConversationTools'
import { layoutConversationMap, type ConversationMapNode } from './conversationMapLayout'
const node = (
  id: string,
  parentId: string | null,
  role: 'user' | 'assistant' = 'assistant',
  timestamp = 0
): ConversationMapNode => ({
  id,
  parentId,
  summary: id,
  message: { id, role, content: id, timestamp, conversationId: 'test' },
})
describe('work rounds as a reversible map projection', () => {
  it('keeps the full inner history and user boundaries without requiring phase metadata', () => {
    const original = [
      node('u', null, 'user'),
      node('a', 'u'),
      node('b', 'a'),
      node('u2', 'b', 'user'),
      node('c', 'u2'),
    ]
    const before = JSON.stringify(original)
    const result = conversationWorkGroups(original, 'c')
    expect(result.map((n) => [n.id, n.parentId])).toEqual([
      ['u', null],
      ['u2', 'work:a'],
      ['work:a', 'u'],
      ['c', 'u2'],
    ])
    const group = result.find((n) => n.id === 'work:a')!
    expect(group.work).toMatchObject({ finalId: 'b', messageCount: 2 })
    expect(conversationWorkDetail(group, original).map((n) => n.id)).toEqual(['u', 'a', 'b'])
    expect(JSON.stringify(original)).toBe(before)
  })
  it('counts folded tools once and preserves their message owners', () => {
    const tool = node('t', 'u')
    tool.message.content = ''
    tool.message.tool_calls = [{ id: 'call', name: 'Read', status: 'done', args: {} }]
    const source = collapseConversationTools([node('u', null, 'user'), tool, node('a', 't')])
    const group = conversationWorkGroups(source, 'a').find((n) => n.work)!
    expect(group.sourceIds).toEqual(['t', 'a'])
    expect(group.work).toMatchObject({ toolCount: 1, messageCount: 2 })
    expect(conversationWorkDetail(group, source)[1]?.stack?.map((n) => n.id)).toEqual(['t', 'a'])
  })
  it('preserves internal forks, external continuations and separate retry roots', () => {
    const source = [
      node('u', null, 'user'),
      node('a', 'u'),
      node('b', 'a'),
      node('c', 'a'),
      node('u2', 'b', 'user'),
      node('retry', 'u'),
    ]
    const result = conversationWorkGroups(source, 'c')
    const group = result.find((n) => n.id === 'work:a')!
    expect(group.work).toMatchObject({ finalId: 'c', branchCount: 1 })
    expect(result.find((n) => n.id === 'u2')?.parentId).toBe(group.id)
    expect(result.find((n) => n.id === 'retry')?.parentId).toBe('u')
    expect(conversationWorkDetail(group, source).map((n) => [n.id, n.parentId])).toEqual([
      ['u', null],
      ['a', 'u'],
      ['b', 'a'],
      ['c', 'a'],
    ])
  })
  it('keeps long work cards clear of subsequent rows at minimum zoom', () => {
    const source = [
      node('u', null, 'user'),
      node('a', 'u'),
      node('a-final', 'a'),
      node('u2', 'a-final', 'user'),
      node('b', 'u2'),
    ]
    const result = conversationWorkGroups(source, 'b')
    const positions = layoutConversationMap(result, 'work:b')
    expect(
      ((positions.get('u2')?.y ?? 0) - (positions.get('work:a')?.y ?? 0)) * 0.6
    ).toBeGreaterThan(136)
  })
})

it('uses the current ancestry for a previous work round preview, not its newest sibling', () => {
  const source = [
    node('u', null, 'user', 1),
    node('a', 'u', 'assistant', 2),
    node('b', 'a', 'assistant', 3),
    node('other', 'a', 'assistant', 6),
    node('u2', 'b', 'user', 4),
    node('c', 'u2', 'assistant', 5),
  ]
  const group = conversationWorkGroups(source, 'c').find((node) => node.id === 'work:a')!
  expect(group.work?.finalId).toBe('b')
})

it('leaves single replies and retry siblings directly accessible with valid continuation parents', () => {
  const source = [
    node('u', null, 'user', 1),
    node('a', 'u', 'assistant', 2),
    node('retry', 'u', 'assistant', 3),
    node('u2', 'a', 'user', 4),
    node('b', 'u2', 'assistant', 5),
  ]
  const result = conversationWorkGroups(source, 'b')
  expect(result).toEqual(source)
  expect(result.every((n) => !n.work)).toBe(true)
})
