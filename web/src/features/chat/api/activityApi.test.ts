import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { StreamSseOptions } from '@/shared/api/sse'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  streamSse: vi.fn(),
}))

vi.mock('@/shared/api/base', () => ({
  chatApiClient: { get: mocks.get, post: mocks.post },
  getRuntimeApiUrl: (path: string) => `http://test-api${path}`,
  isAuthEnabled: false,
  notifyUnauthorized: vi.fn(),
}))
vi.mock('@/shared/api/sse', () => ({ streamSse: mocks.streamSse }))

import {
  fetchActivity,
  markRunsRead,
  setConversationRead,
  streamActivity,
} from '@/features/chat/api/activityApi'

describe('activityApi (native)', () => {
  beforeEach(() => {
    mocks.get.mockReset()
    mocks.post.mockReset()
    mocks.streamSse.mockReset()
  })

  it('fetches /api/activity/list and preserves raw responder model ids without reading Pinia', async () => {
    mocks.get.mockResolvedValueOnce({
      data: {
        trees: {
          tree_1: {
            version: 5,
            branches: [
              {
                branch_id: 'b_1',
                tree_id: 'tree_1',
                title: 'Delegated',
                last_message: 'done',
                pinned: true,
                created_at: '2026-11-22T00:00:00Z',
                updated_at: '2026-11-22T01:00:00Z',
                running: false,
                has_unread: true,
                read_up_to: 4,
                responders: [
                  { mode: 'chat', model: 'm-1', agent_id: 'builtin:chat' },
                  { mode: 'agent', model: 'm-1', upstream: 'Claude Upstream', agent_id: 'ag-1' },
                ],
                origin: {
                  kind: 'delegation',
                  parent_tree_id: 'tree_0',
                  parent_branch_id: 'b_0',
                },
                latest_run: { run_id: 'r-1', status: 'succeeded', final_message_id: 12 },
                unread_runs: [{ run_id: 'r-1', status: 'succeeded', final_message_id: 12 }],
              },
            ],
          },
        },
      },
    })

    const snapshot = await fetchActivity()
    expect(mocks.get).toHaveBeenCalledWith('/api/activity/list')
    const branch = snapshot.tree_1?.branches[0]
    expect(branch).toMatchObject({
      session_id: 'b_1',
      tree_id: 'tree_1',
      read_up_to: 4,
      created_at: '2026-11-22T00:00:00Z',
      origin: { kind: 'agent', parent_tree_id: 'tree_0', parent_session_id: 'b_0' },
      latest_run: { run_id: 'r-1', session_id: 'b_1', status: 'succeeded', final_message_id: 12 },
      unread_runs: [
        { run_id: 'r-1', session_id: 'b_1', status: 'succeeded', final_message_id: 12 },
      ],
      responders: [
        { mode: 'chat', model: 'm-1' },
        { mode: 'agent', model: 'Claude Upstream', upstream: 'Claude Upstream', agent_id: 'ag-1' },
      ],
    })
    expect(branch?.responders?.[0]?.agent_id).toBeUndefined()
  })

  it('acknowledges runs on /api/activity/trees/{tree}/ack and skips empty lists', async () => {
    await markRunsRead('tree/1', [])
    expect(mocks.post).not.toHaveBeenCalled()

    mocks.post.mockResolvedValueOnce({ data: undefined })
    await markRunsRead('tree/1', ['r1', 'r2'])
    expect(mocks.post).toHaveBeenCalledWith('/api/activity/trees/tree%2F1/ack', {
      runs: ['r1', 'r2'],
    })
  })

  it('splits read and unread across native /read and /unread routes', async () => {
    mocks.post.mockResolvedValue({ data: undefined })
    await setConversationRead('branch/1', true, 7)
    expect(mocks.post).toHaveBeenLastCalledWith('/api/activity/branches/branch%2F1/read', {
      up_to: 7,
    })

    await setConversationRead('branch/1', false)
    expect(mocks.post).toHaveBeenLastCalledWith('/api/activity/branches/branch%2F1/unread')
  })

  it('streams /api/activity/stream for snapshot, trees, pref-changed, and agent.presets events', async () => {
    const onPrefChanged = vi.fn()
    const onPresetsChanged = vi.fn()
    const updates: unknown[] = []
    mocks.streamSse.mockImplementationOnce(
      async (url: string, _init: RequestInit, options: StreamSseOptions) => {
        expect(url).toBe('http://test-api/api/activity/stream')
        options.onMessage?.({ event: 'snapshot', data: JSON.stringify({ trees: {} }), id: '' })
        options.onMessage?.({
          event: 'trees',
          data: JSON.stringify({ trees: { t1: { version: 2, branches: [] } } }),
          id: '',
        })
        options.onMessage?.({
          event: 'pref-changed',
          data: JSON.stringify({ topic: 'memory' }),
          id: '',
        })
        options.onMessage?.({
          event: 'pref-changed',
          data: JSON.stringify({ topic: 'agent.presets' }),
          id: '',
        })
        options.onMessage?.({
          event: 'pref-changed',
          data: JSON.stringify({ topic: '*' }),
          id: '',
        })
        options.onMessage?.({
          event: 'pref-changed',
          data: JSON.stringify({ topic: 'unknown' }),
          id: '',
        })
      }
    )

    await streamActivity(
      new AbortController().signal,
      (u) => updates.push(u),
      undefined,
      onPrefChanged,
      onPresetsChanged
    )
    expect(updates).toEqual([
      { activities: {}, snapshot: true },
      { activities: { t1: { version: 2, branches: [] } } },
    ])
    // agent.presets triggers only onPresetsChanged; '*' triggers both callbacks.
    expect(onPrefChanged.mock.calls).toEqual([['memory'], ['*']])
    expect(onPresetsChanged).toHaveBeenCalledTimes(2)
  })
})
