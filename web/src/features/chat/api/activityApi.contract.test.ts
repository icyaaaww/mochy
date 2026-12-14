import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { BranchActivity } from '@/features/chat/wire'

// What the server's list and search routes answer, written by the activity httpapi tests
// (-update-web-list). A field renamed or dropped on either side fails here.
const responses = JSON.parse(
  readFileSync(join(process.cwd(), '../internal/activity/httpapi/testdata/web-list.json'), 'utf8')
) as Record<'page' | 'tree' | 'search', unknown>

const get = vi.hoisted(() => vi.fn())
vi.mock('@/shared/api/base', () => ({
  chatApiClient: { get },
  getRuntimeApiUrl: (path: string) => path,
  isAuthEnabled: false,
  notifyUnauthorized: vi.fn(),
}))

import { fetchActivityPage, fetchActivityTree, searchActivity } from './activityApi'

const deployed: BranchActivity = {
  session_id: 'b1',
  tree_id: 't1',
  title: 'Deploy',
  last_message: 'Deployed.',
  pinned: false,
  created_at: '2026-10-30T12:00:01Z',
  updated_at: '2026-10-30T12:00:02Z',
  responders: [
    { mode: 'agent', model: 'model-a-2026', upstream: 'model-a-2026', agent_id: 'agent_1' },
  ],
  group: '0',
  path_end: 2,
  read_up_to: 1,
  running: false,
  has_unread: true,
  latest_run: { run_id: 'c1', session_id: 'b1', status: 'succeeded', final_message_id: 2 },
  unread_runs: [{ run_id: 'c1', session_id: 'b1', status: 'succeeded', final_message_id: 2 }],
}

const failedRun = {
  run_id: 'c2',
  session_id: 'b2',
  status: 'failed',
  final_message_id: 1,
  stop: {
    kind: 'all_channels_failed',
    channel: 'ch',
    provider_id: 'p1',
    error: '429',
    at: '2026-10-30T12:00:04Z',
  },
} as const

// The fork is the newer line of the tree, so it is the primary one.
const forked: BranchActivity = {
  session_id: 'b2',
  tree_id: 't1',
  title: 'Deploy',
  last_message: 'deploy to staging',
  pinned: false,
  created_at: '2026-10-30T12:00:03Z',
  updated_at: '2026-10-30T12:00:03Z',
  responders: [],
  group: '0',
  primary: true,
  path_end: 2,
  read_up_to: 1,
  running: false,
  has_unread: true,
  latest_run: failedRun,
  unread_runs: [failedRun],
}

const delegatedRun = { run_id: 'c3', session_id: 'b3', status: 'running', final_message_id: 0 }

describe('activity list as the server writes it', () => {
  beforeEach(() => get.mockReset())

  it('maps a page: a delegated tree with its spawn and live run, a pinned tree marked unread, the cursor', async () => {
    get.mockResolvedValueOnce({ data: responses.page })
    expect(await fetchActivityPage({ limit: 2 })).toEqual({
      activities: {
        t2: {
          version: 1,
          branches: [
            {
              session_id: 'b3',
              tree_id: 't2',
              title: 'Plan the rollout',
              last_message: '',
              pinned: false,
              created_at: '2026-10-30T12:00:05Z',
              updated_at: '2026-10-30T12:00:05Z',
              responders: [],
              origin: {
                kind: 'agent',
                parent_tree_id: 't1',
                parent_session_id: 'b1',
                root_tree_id: 't1',
                depth: 1,
                spawned_by_tool_call_id: 'call_1',
                spawned_by_agent_id: 'agent_2',
                spawned_by_agent_name: 'Planner',
                task: 'Plan the rollout',
              },
              read_up_to: 0,
              running: true,
              has_unread: false,
              active_run: delegatedRun,
              latest_run: delegatedRun,
              unread_runs: [],
            },
          ],
        },
        t3: {
          version: 2,
          branches: [
            {
              session_id: 'b4',
              tree_id: 't3',
              title: '',
              last_message: 'notes',
              pinned: true,
              created_at: '2026-10-30T12:00:00Z',
              updated_at: '2026-10-30T12:00:00Z',
              responders: [],
              group: '0',
              primary: true,
              path_end: 1,
              marked_unread: true,
              read_up_to: 0,
              running: false,
              has_unread: true,
              unread_runs: [],
            },
          ],
        },
      },
      nextCursor: 'eyJwIjpmYWxzZSwiYSI6IjIwMjYtMTAtMzBUMTI6MDA6MDVaIiwidCI6InQyIn0',
    })
  })

  it('maps one tree: responders, an unread run, a forked branch whose run failed with its stop', async () => {
    get.mockResolvedValueOnce({ data: responses.tree })
    expect(await fetchActivityTree('t1')).toEqual({
      t1: {
        version: 1,
        branches: [deployed, forked],
      },
    })
  })

  it('maps search hits like list entries', async () => {
    get.mockResolvedValueOnce({ data: responses.search })
    expect(await searchActivity('deploy')).toEqual([forked, deployed])
  })
})
