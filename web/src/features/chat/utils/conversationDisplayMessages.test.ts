import { describe, expect, it } from 'vitest'
import { conversationDisplayMessages } from './conversationDisplayMessages'
import { conversationLabels } from './conversationLabels'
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

it('starts a new group at the compaction boundary so its divider and summary stay on that row', () => {
  const second = { ...tool, id: 'tool-2', compactedAbove: true, compactionSummary: 'Prior summary' }
  const grouped = conversationDisplayMessages([tool, second, answer], true)
  expect(grouped.map((m) => m.id)).toEqual(['tool', 'tool-2'])
  expect(grouped[1]).toMatchObject({
    compactedAbove: true,
    compactionSummary: 'Prior summary',
    content: 'answer',
  })
})

it('starts a new group at a pending compactingTarget so its divider is never swallowed', () => {
  const second = { ...tool, id: 'tool-2', sourceMessageId: 'msg-2', dbId: 2 }
  const third = { ...answer, id: 'answer-2', sourceMessageId: 'msg-2' }
  const grouped = conversationDisplayMessages([tool, second, third], true, undefined, undefined, {
    no: 2,
    uid: 'msg-2',
  })
  expect(grouped.map((m) => m.id)).toEqual(['tool', 'tool-2'])
  expect(grouped[1]).toMatchObject({ id: 'tool-2', content: 'answer' })
})

describe('speakers named by model key or catalog id', () => {
  const keys: Record<string, string> = { mdl_1: 'sonnet', mdl_2: 'opus' }
  const resolve = (ref: string | undefined) => (ref ? (keys[ref] ?? ref) : undefined)
  // History rows name the model by catalog id, rows streamed since a reload by key.
  const stored = { ...tool, speakerModel: 'mdl_1', replyRun: 'run' }
  const streamed = { ...answer, speakerModel: 'sonnet', replyRun: 'run' }

  it('keeps one run in one bubble, labelled once, whichever form each row carries', () => {
    const grouped = conversationDisplayMessages([stored, streamed], true, undefined, resolve)
    expect(grouped).toHaveLength(1)
    expect(grouped[0]).toMatchObject({ id: 'tool', content: 'answer' })
    expect(conversationLabels(grouped, undefined, resolve)[0]?.hideLabel).toBe(false)
  })

  it('still starts a new bubble for another model', () => {
    const other = { ...streamed, speakerModel: 'mdl_2' }
    const grouped = conversationDisplayMessages([stored, other], true, undefined, resolve)
    expect(grouped.map((m) => m.id)).toEqual(['tool', 'answer'])
    expect(conversationLabels(grouped, undefined, resolve).map((l) => l.hideLabel)).toEqual([
      false,
      false,
    ])
  })
})
