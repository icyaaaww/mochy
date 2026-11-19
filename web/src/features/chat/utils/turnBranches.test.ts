import { describe, expect, it } from 'vitest'
import type { Message, MessageBranchInfo } from '../types'
import { turnBranches } from './turnBranches'

// Requirements: every assistant message of a turn maps to that turn's switcher, the
// first message in the turn with siblings (total > 1), wherever it sits in the turn;
// a turn without one has no entry; a user message that continues the run stays in it.
const branch = (current: number, total: number): MessageBranchInfo => ({
  current,
  total,
  options: [],
})
const message = (id: string, role: Message['role'], extra: Partial<Message> = {}): Message => ({
  id,
  conversationId: 'c',
  role,
  content: id,
  timestamp: 1,
  status: 'sent',
  ...extra,
})

describe('turnBranches', () => {
  it('is empty for no messages', () => {
    expect(turnBranches([]).size).toBe(0)
  })

  it('has no entry for a turn without siblings', () => {
    const map = turnBranches([
      message('u1', 'user'),
      message('a1', 'assistant'),
      message('a2', 'assistant', { branch: branch(0, 1) }),
    ])
    expect(map.has('a1')).toBe(false)
    expect(map.has('a2')).toBe(false)
  })

  it('maps every assistant message of the turn, before and after the branch point', () => {
    const b = branch(1, 3)
    const map = turnBranches([
      message('u1', 'user'),
      message('a1', 'assistant'),
      message('a2', 'assistant', { branch: b }),
      message('a3', 'assistant'),
    ])
    expect(map.get('a1')).toBe(b)
    expect(map.get('a2')).toBe(b)
    expect(map.get('a3')).toBe(b)
    expect(map.has('u1')).toBe(false)
  })

  it('takes the first switcher when a turn has several', () => {
    const first = branch(0, 2)
    const map = turnBranches([
      message('u1', 'user'),
      message('a1', 'assistant', { branch: first }),
      message('a2', 'assistant', { branch: branch(1, 4) }),
    ])
    expect(map.get('a2')).toBe(first)
  })

  it('keeps each turn to its own switcher', () => {
    const b = branch(0, 2)
    const map = turnBranches([
      message('u1', 'user'),
      message('a1', 'assistant', { branch: b }),
      message('u2', 'user'),
      message('a2', 'assistant'),
    ])
    expect(map.get('a1')).toBe(b)
    expect(map.has('a2')).toBe(false)
  })

  it('does not split a turn at a user message that continues the run', () => {
    const b = branch(0, 2)
    const map = turnBranches([
      message('u1', 'user'),
      message('a1', 'assistant'),
      message('n1', 'user', { continuesRun: true, hidden: true }),
      message('a2', 'assistant', { branch: b }),
    ])
    expect(map.get('a1')).toBe(b)
    expect(map.get('a2')).toBe(b)
  })
})
