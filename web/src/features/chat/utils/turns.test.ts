import { describe, expect, it } from 'vitest'
import type { Message } from '../types'
import { latestTurnIds } from './turns'

const msg = (id: string, role: Message['role'], continuesRun?: boolean) => ({
  id,
  role,
  continuesRun,
})

describe('latestTurnIds', () => {
  it('starts the latest turn at the last user message', () => {
    const ids = latestTurnIds([
      msg('u1', 'user'),
      msg('a1', 'assistant'),
      msg('u2', 'user'),
      msg('a2', 'assistant'),
      msg('a3', 'assistant'),
    ])
    expect([...ids]).toEqual(['u2', 'a2', 'a3'])
  })

  it('counts a just-sent user message as the whole latest turn', () => {
    expect([
      ...latestTurnIds([msg('u1', 'user'), msg('a1', 'assistant'), msg('u2', 'user')]),
    ]).toEqual(['u2'])
  })

  it("keeps a notice delivered inside the run in that run's turn", () => {
    const ids = latestTurnIds([
      msg('u1', 'user'),
      msg('a1', 'assistant'),
      msg('n1', 'user', true),
      msg('a2', 'assistant'),
    ])
    expect([...ids]).toEqual(['u1', 'a1', 'n1', 'a2'])
  })

  it('treats a conversation with no user message as one turn', () => {
    expect([...latestTurnIds([msg('a1', 'assistant'), msg('a2', 'assistant')])]).toEqual([
      'a1',
      'a2',
    ])
  })

  it('is empty for an empty conversation', () => {
    expect(latestTurnIds([]).size).toBe(0)
  })
})
