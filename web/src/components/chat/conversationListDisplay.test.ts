import { describe, expect, it } from 'vitest'
import type { Conversation } from '@/features/chat'
import type { ActivityRun, ConversationActivity } from '@/features/chat/wire'
import {
  branchStaysVisible,
  conversationAgentState,
  conversationLines,
  subagentBranchId,
  subagentStarter,
} from './conversationListDisplay'

describe('subagentStarter', () => {
  const entry = (id: string, treeId: string, title: string, origin?: Conversation['origin']) =>
    ({ id, treeId, title, updatedAt: 1, unreadCount: 0, origin }) as Conversation
  const forkOrigin = {
    kind: 'agent',
    parent_tree_id: 'tree_p',
    parent_session_id: 'session_p',
    spawned_by_agent_name: 'common',
  }

  it('names the branch whose run started it', () => {
    const fork = entry('session_f', 'tree_p', 'Verify', forkOrigin)
    const entries = [
      entry('session_x', 'tree_p', 'Other'),
      entry('session_p', 'tree_p', 'Plan'),
      fork,
    ]
    expect(subagentStarter(fork, entries)).toBe('Plan')
  })

  // A fork shares its parent's tree: when the parent branch is not listed, the
  // spawning agent names it, never a sibling branch or the fork itself.
  it('falls back to the spawning agent when the parent branch is not listed', () => {
    const fork = entry('session_f', 'tree_p', 'Verify', forkOrigin)
    expect(subagentStarter(fork, [fork, entry('session_x', 'tree_p', 'Other')])).toBe('common')
  })
})

describe('subagentBranchId', () => {
  const started = (id: string, call: string, parentTree = 'tree_p') =>
    ({
      id,
      treeId: 't',
      title: 'x',
      updatedAt: 1,
      unreadCount: 0,
      origin: { kind: 'agent', parent_tree_id: parentTree, spawned_by_tool_call_id: call },
    }) as Conversation

  it('finds the branch whose origin names the call', () => {
    const entries = [started('session_a', 'call_a'), started('session_b', 'call_b')]
    expect(
      subagentBranchId({ id: 'call_b', treeId: 'tree_p', continuedSessionId: '' }, entries)
    ).toBe('session_b')
  })

  // Call ids repeat across replies (call_0 in every conversation).
  it('matches the call only within the conversation it was made in', () => {
    const entries = [
      started('session_other', 'call_0', 'tree_other'),
      started('session_mine', 'call_0'),
    ]
    expect(
      subagentBranchId({ id: 'call_0', treeId: 'tree_p', continuedSessionId: '' }, entries)
    ).toBe('session_mine')
    expect(
      subagentBranchId({ id: 'call_0', treeId: 'tree_x', continuedSessionId: '' }, entries)
    ).toBe('')
  })

  it('opens the sub-agent a follow-up continues', () => {
    expect(subagentBranchId({ id: 'call_x', continuedSessionId: 'session_a' }, [])).toBe(
      'session_a'
    )
  })

  it('finds nothing before the branch exists', () => {
    expect(subagentBranchId({ id: 'call_a', treeId: 'tree_p', continuedSessionId: '' }, [])).toBe(
      ''
    )
  })
})

describe('conversationLines', () => {
  const c = (id: string, updatedAt: number, extra: Partial<Conversation> = {}): Conversation => ({
    id,
    treeId: 't',
    group: '0',
    title: id,
    updatedAt,
    unreadCount: 0,
    ...extra,
  })

  it('leads each line with its row and keeps its branches newest first', () => {
    const lines = conversationLines([
      c('b1', 9),
      c('b2', 8),
      c('row', 7, { primary: true }),
      c('b3', 6),
    ])
    expect(lines).toHaveLength(1)
    expect(lines[0]!.head.id).toBe('row')
    expect(lines[0]!.branches.map((b) => b.id)).toEqual(['b1', 'b2', 'b3'])
    expect(lines[0]!.updatedAt).toBe(9)
  })

  it('keeps lines apart by tree and by line, in the order of their newest entry', () => {
    const lines = conversationLines([
      c('a', 9, { treeId: 't1', primary: true }),
      c('b', 8, { treeId: 't2', primary: true }),
      c('c', 7, { treeId: 't1', group: '42', primary: true }),
      c('d', 6, { treeId: 't1' }),
    ])
    expect(lines.map((l) => [l.head.id, l.branches.map((b) => b.id)])).toEqual([
      ['a', ['d']],
      ['b', []],
      ['c', []],
    ])
  })

  it('lists an entry without a line, or one just pinned, on its own', () => {
    const lines = conversationLines([
      c('free', 9, { group: undefined }),
      c('pinned', 8, { pinned: true }),
      c('row', 7, { primary: true }),
    ])
    expect(lines.map((l) => l.head.id)).toEqual(['free', 'pinned', 'row'])
  })

  it('keeps a pinned row with its branches', () => {
    const lines = conversationLines([c('row', 9, { primary: true, pinned: true }), c('b', 8)])
    expect(lines.map((l) => [l.head.id, l.branches.map((b) => b.id)])).toEqual([['row', ['b']]])
  })

  it('leads a line with its newest entry when its row is not listed', () => {
    const lines = conversationLines([c('b1', 9), c('b2', 8)])
    expect(lines[0]!.head.id).toBe('b1')
    expect(lines[0]!.branches.map((b) => b.id)).toEqual(['b2'])
  })
})

describe('branchStaysVisible', () => {
  const base: Conversation = { id: 'x', title: '', updatedAt: 0, unreadCount: 0 }
  const activity = (running: boolean, has_unread: boolean) => ({
    version: 1,
    running,
    has_unread,
    unread_runs: [],
  })
  it.each([
    ['open', undefined, 'x', true],
    ['running', activity(true, false), null, true],
    ['unread', activity(false, true), null, true],
    ['idle', undefined, null, false],
  ] as const)('%s → %s', (_name, runState, activeId, want) => {
    expect(branchStaysVisible(base, runState, activeId)).toBe(want)
  })
})

describe('conversationAgentState', () => {
  const ended = (status: ActivityRun['status'], id: string = status): ActivityRun => ({
    run_id: id,
    session_id: 's',
    status,
    final_message_id: 1,
  })
  const withActivity = (
    activity?: Partial<ConversationActivity>
  ): ConversationActivity | undefined =>
    activity && { version: 1, running: false, has_unread: false, unread_runs: [], ...activity }

  it('works while a run is going, open or not', () => {
    const running = withActivity({ running: true, unread_runs: [ended('failed')] })
    expect(conversationAgentState(running, false)).toBe('working')
    expect(conversationAgentState(running, true)).toBe('working')
  })

  it.each([
    ['succeeded', 'done'],
    ['failed', 'failed'],
    ['interrupted', 'failed'],
    ['cancelled', 'rest'],
  ] as const)('shows an unread %s run as %s', (status, state) => {
    const entry = withActivity({ has_unread: true, unread_runs: [ended(status)] })
    expect(conversationAgentState(entry, false)).toBe(state)
  })

  it('reads the newest unread run', () => {
    const entry = withActivity({
      has_unread: true,
      unread_runs: [ended('failed', 'old'), ended('succeeded', 'new')],
    })
    expect(conversationAgentState(entry, false)).toBe('done')
  })

  it('rests once read, however the last run ended', () => {
    const read = withActivity({ latest_run: ended('failed') })
    expect(conversationAgentState(read, false)).toBe('rest')
  })

  it('rests for a conversation marked unread by hand, with no run to report', () => {
    const marked = withActivity({ has_unread: true, marked_unread: true })
    expect(conversationAgentState(marked, false)).toBe('rest')
  })

  it('rests for the open conversation: its own timing row reports the ending', () => {
    const open = withActivity({ has_unread: true, unread_runs: [ended('succeeded')] })
    expect(conversationAgentState(open, true)).toBe('rest')
  })

  it('rests without any activity', () => {
    expect(conversationAgentState(withActivity(), false)).toBe('rest')
  })
})
