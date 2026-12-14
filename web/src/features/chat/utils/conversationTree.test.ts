import { describe, expect, it, vi } from 'vitest'
import {
  addLiveRunPlaceholders,
  buildConversationTree,
  loadConversationTree,
} from './conversationTree'
import type { LiveRunStatus } from './conversationMapLayout'
import { conversationWorkGroups } from './conversationWorkGroups'
import type { BranchActivity, NativeMessageRow } from '@/features/chat/wire'
import { nativeRow, nativeToolResultRow } from '../__tests__/nativeRowFixture'

const row = (
  no: number,
  parentNo = 0,
  role: 'user' | 'assistant' | 'tool' = 'assistant',
  branchId = 'b1'
): NativeMessageRow =>
  nativeRow({
    no,
    parent_no: parentNo,
    branch_id: branchId,
    role,
    text: String(no),
    created_at: `2026-09-24T00:00:${String(no).padStart(2, '0')}Z`,
  })

const options = { mergeTools: false }

describe('persisted conversation tree', () => {
  it('discovers siblings recursively, deduplicates shared ancestors and preserves chronology', async () => {
    const root = row(1, 0, 'user', 'left')
    const left: NativeMessageRow = {
      ...row(2, 1, 'assistant', 'left'),
      siblings: {
        current: 1,
        total: 2,
        options: [
          { no: 2, branch_id: 'left' },
          { no: 3, branch_id: 'right' },
        ],
      },
    }
    const fetch = vi.fn(async () => ({
      messages: [root, left, row(3, 1, 'assistant', 'right'), row(4, 2, 'user', 'left')],
    }))
    const tree = await loadConversationTree('tree', 'left', fetch, options)
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(fetch).toHaveBeenCalledWith('tree')
    expect(tree.nodes.map((n) => [n.id, n.parentId])).toEqual([
      ['tree-1', null],
      ['tree-2', 'tree-1'],
      ['tree-3', 'tree-1'],
      ['tree-4', 'tree-2'],
    ])
    expect(tree.targets['tree-2']).toMatchObject({ anchor: 2, branch: true })
    expect(tree.targets['tree-3']).toMatchObject({ sessionId: 'right', anchor: 3, branch: false })
    expect(tree.targets['tree-2']!.messages.map((m) => m.dbId)).toEqual([1, 2])
  })

  it('folds tool bubbles into the answer without losing tool results or its persisted anchor', async () => {
    const raw: NativeMessageRow[] = [
      row(1, 0, 'user', 's'),
      nativeRow({
        no: 2,
        parent_no: 1,
        branch_id: 's',
        role: 'assistant',
        parts: [{ t: 'tool_call', call: 'call', name: 'Read', args: '{}' }],
        created_at: '2026-09-24T00:00:02Z',
      }),
      nativeToolResultRow('call', '3', {
        no: 3,
        parent_no: 2,
        branch_id: 's',
        created_at: '2026-09-24T00:00:03Z',
      }),
      row(4, 3, 'assistant', 's'),
    ]
    const tree = await loadConversationTree('tree', 's', async () => ({ messages: raw }), options)
    expect(tree.nodes.map((n) => n.id)).toEqual(['tree-1', 'tree-4'])
    expect(tree.nodes[1]?.sourceIds).toEqual(['tree-tool-call', 'tree-4'])
    expect(tree.targets['tree-4']).toMatchObject({ anchor: 4, branch: false })
    expect(tree.targets['tree-4']?.messages).toHaveLength(3)
    expect(tree.targets['tree-tool-call']).toMatchObject({ anchor: 3, branch: true })
    const merged = await loadConversationTree('tree', 's', async () => ({ messages: raw }), {
      ...options,
      mergeTools: true,
    })
    expect(merged.nodes).toHaveLength(2)
    expect(merged.targets['tree-tool-call']).toMatchObject({ anchor: 4, branch: false })
  })

  it('rejects incomplete trees instead of silently dropping a failed branch', async () => {
    await expect(
      loadConversationTree(
        'tree',
        's',
        async () => {
          throw new Error('offline')
        },
        options
      )
    ).rejects.toThrow('offline')
  })
})

it('discovers cross-role siblings in a single flat snapshot', async () => {
  const raw = [
    row(1, 0, 'user', 'original'),
    row(2, 1, 'assistant', 'original'),
    row(3, 2, 'assistant', 'original'),
    row(4, 2, 'user', 'fork'),
    row(5, 4, 'assistant', 'fork'),
  ]
  const tree = await loadConversationTree('tree', 'fork', async () => ({ messages: raw }), options)
  expect(tree.nodes.map((n) => n.id)).toEqual(['tree-1', 'tree-2', 'tree-3', 'tree-4', 'tree-5'])
  expect(tree.targets['tree-3']!.messages.map((m) => m.dbId)).toEqual([1, 2, 3])
  expect(tree.targets['tree-5']!.messages.map((m) => m.dbId)).toEqual([1, 2, 4, 5])
})

describe('live run placeholders', () => {
  const activity = (
    session: string,
    run: string,
    status: LiveRunStatus = 'running',
    finalMessageId = 0
  ) =>
    ({
      session_id: session,
      tree_id: 'tree',
      title: 'Task',
      last_message: '',
      pinned: false,
      updated_at: '2026-10-20T00:00:00Z',
      running: status === 'running',
      has_unread: false,
      unread_runs: [],
      active_run:
        status === 'running'
          ? { run_id: run, session_id: session, status, final_message_id: 0 }
          : undefined,
      latest_run: { run_id: run, session_id: session, status, final_message_id: finalMessageId },
    }) as BranchActivity
  // main: 1 (user) → 2; retry: a sibling reply to 1; fork: 1 → 4 (user).
  const rows = [
    row(1, 0, 'user', 'main'),
    row(2, 1, 'assistant', 'main'),
    row(3, 1, 'assistant', 'retry'),
    row(4, 1, 'user', 'fork'),
  ]
  const tree = () => buildConversationTree('tree', 'main', rows, options)

  it('adds a stable placeholder under the running branch tail, targeting its persisted prefix', () => {
    // A branch's own messages place it; its path end only stands in for none.
    const main = { ...activity('main', 'r1'), path_end: 1 }
    const live = addLiveRunPlaceholders(tree(), [main], 'tree')
    expect(live.nodes.at(-1)).toMatchObject({
      id: 'live:main:r1',
      parentId: 'tree-2',
      summary: '生成中',
      message: { role: 'assistant', status: 'streaming' },
      live: { sessionId: 'main', runId: 'r1', status: 'running' },
    })
    const target = live.targets['live:main:r1']!
    expect(target).toMatchObject({ sessionId: 'main', anchor: 2, branch: false })
    expect(target.messages.map((message) => message.dbId)).toEqual([1, 2])
  })

  it('projects the same placeholder on every refresh and leaves persisted nodes as they were', () => {
    const persisted = tree()
    const first = addLiveRunPlaceholders(persisted, [activity('main', 'r1')], 'tree')
    const second = addLiveRunPlaceholders(tree(), [activity('main', 'r1')], 'tree')
    expect(second.nodes.map((node) => [node.id, node.parentId])).toEqual(
      first.nodes.map((node) => [node.id, node.parentId])
    )
    expect(first.nodes.slice(0, -1)).toEqual(persisted.nodes)
    expect(persisted.nodes.some((node) => node.id.startsWith('live:'))).toBe(false)
  })

  it('gives each running branch its own placeholder', () => {
    const live = addLiveRunPlaceholders(
      tree(),
      [activity('main', 'r1'), activity('fork', 'r2')],
      'tree'
    )
    expect(live.nodes.filter((node) => node.live).map((node) => [node.id, node.parentId])).toEqual([
      ['live:main:r1', 'tree-2'],
      ['live:fork:r2', 'tree-4'],
    ])
  })

  it('marks the persisted reply instead once the run names it', () => {
    const live = addLiveRunPlaceholders(tree(), [activity('main', 'r1', 'succeeded', 2)], 'tree')
    expect(live.nodes.some((node) => node.id === 'live:main:r1')).toBe(false)
    expect(live.nodes.find((node) => node.id === 'tree-2')?.live).toEqual({
      sessionId: 'main',
      runId: 'r1',
      status: 'succeeded',
    })
  })

  it.each(['succeeded', 'failed', 'cancelled', 'interrupted'] as const)(
    'keeps end state %s on a placeholder whose run saved no reply',
    (status) => {
      const node = addLiveRunPlaceholders(
        tree(),
        [activity('main', 'r1', status)],
        'tree'
      ).nodes.at(-1)!
      expect(node).toMatchObject({ id: 'live:main:r1', summary: '没有新的回复' })
      expect(node.live?.status).toBe(status)
      expect(node.message.status).toBe(status === 'failed' ? 'error' : 'sent')
    }
  )

  it('places a branch with no persisted message at the end of its path', () => {
    const persisted = buildConversationTree('tree', 'main', rows.slice(0, 2), options)
    expect(addLiveRunPlaceholders(persisted, [activity('retry', 'r1')], 'tree').nodes).toEqual(
      persisted.nodes
    )
    const retry = { ...activity('retry', 'r1'), path_end: 1 }
    const live = addLiveRunPlaceholders(persisted, [retry], 'tree')
    expect(live.nodes.at(-1)).toMatchObject({ id: 'live:retry:r1', parentId: 'tree-1' })
    // Opening it enters the retry branch; its prefix is the user turn it answers.
    expect(live.targets['live:retry:r1']).toMatchObject({ sessionId: 'retry', anchor: 1 })
    expect(live.targets['live:retry:r1']!.messages.map((message) => message.dbId)).toEqual([1])
  })

  it('stays its own map node, never folded into the replies before it', () => {
    // 2 → 5 are consecutive replies of one turn: the map folds them into one card.
    const turn = [...rows.slice(0, 2), row(5, 2, 'assistant', 'main')]
    const persisted = buildConversationTree('tree', 'main', turn, options)
    const live = addLiveRunPlaceholders(persisted, [activity('main', 'r1')], 'tree')
    const grouped = conversationWorkGroups(live.nodes, 'live:main:r1')
    const work = grouped.find((node) => node.work)!
    expect(work.work!.nodes.map((node) => node.id)).toEqual(['tree-2', 'tree-5'])
    expect(grouped.find((node) => node.id === 'live:main:r1')?.parentId).toBe(work.id)
  })
})
