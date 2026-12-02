import { describe, expect, it } from 'vitest'
import type { ToolCallState } from '@/features/chat/types'
import { groupToolCalls, singleToGroupRunIds } from './toolCallRenderItems'

const call = (id: string, name: string): ToolCallState => ({ id, name, status: 'done' })

describe('groupToolCalls', () => {
  it('groups a run of file tools of one kind and leaves other calls their own cards', () => {
    const items = groupToolCalls([
      call('a', 'Read'),
      call('b', 'Read'),
      call('c', 'Bash'),
      call('d', 'Bash'),
      call('e', 'Edit'),
    ])
    expect(items.map((item) => [item.kind, item.id])).toEqual([
      ['read', 'read-group-a'],
      ['single', 'c'],
      ['single', 'd'],
      ['single', 'edit-group-e'],
    ])
  })

  it('splits runs where the kind changes, and handles no calls', () => {
    const items = groupToolCalls([call('a', 'Read'), call('b', 'Write'), call('c', 'Write')])
    expect(items.map((item) => item.id)).toEqual(['read-group-a', 'write-group-b'])
    expect(groupToolCalls([])).toEqual([])
  })
})

describe('singleToGroupRunIds', () => {
  it('names the groups that were a single file tool before', () => {
    const before = [call('a', 'Read'), call('x', 'Bash')]
    const after = [call('a', 'Read'), call('b', 'Read'), call('x', 'Bash')]
    expect(singleToGroupRunIds(after, before)).toEqual(new Set(['read-group-a']))
  })

  it('names none for a group that already was one or a call that stays single', () => {
    const group = [call('a', 'Read'), call('b', 'Read')]
    expect(singleToGroupRunIds([...group, call('c', 'Read')], group)).toEqual(new Set())
    expect(singleToGroupRunIds([call('a', 'Read')], [call('a', 'Read')])).toEqual(new Set())
  })
})
