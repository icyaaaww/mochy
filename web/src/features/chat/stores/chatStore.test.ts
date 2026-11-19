import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type { BranchActivity, RunState, TreeActivity } from '@/shared/types'

// Requirements under test:
// - list entries are branches: each tree's activity carries its entries, which
//   replace the tree's entries wholesale; versions are monotonic per tree
// - an entry that stops being listed (another branch grew from its tail) leaves
//   the list, unless it is open or streams here
// - a deleted tree removes all its entries and stops their streams
// - an agent-started entry carries its origin
// - any number of entries stream at once: each owns its stream, timing, probe and
//   replay hold; a new stream of one entry replaces only that entry's previous one
// - an entry's avatars come from the server's responders for its own path, so an
//   entry never opened here shows them; a reply not yet on the server keeps the
//   avatar this tab drew

const idle: RunState = { running: false, has_unread: false, unread_runs: [] }
const branch = (session: string, partial: Partial<BranchActivity> = {}): BranchActivity => ({
  ...idle,
  session_id: session,
  tree_id: 'tree',
  title: 'Task',
  last_message: `${session} preview`,
  pinned: false,
  updated_at: '2026-10-11T00:00:01Z',
  ...partial,
})
const tree = (version: number, branches: BranchActivity[]) => ({
  tree: { version, branches } satisfies TreeActivity,
})

describe('entries from tree activity', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('lists one entry per branch with its own run state', () => {
    const store = useChatStore()
    const running = {
      run_id: 'r',
      session_id: 'b',
      status: 'running' as const,
      final_message_id: 0,
    }
    store.applyActivities(
      tree(1, [branch('a'), branch('b', { running: true, active_run: running })])
    )
    expect(store.conversations.map((c) => [c.id, c.treeId, c.lastMessage?.content])).toEqual([
      ['a', 'tree', 'a preview'],
      ['b', 'tree', 'b preview'],
    ])
    expect(store.isConversationRunning('a')).toBe(false)
    expect(store.isConversationRunning('b')).toBe(true)
    // Cloud running is independent of a local stream.
    expect(store.isConversationStreaming('b')).toBe(false)
    expect(store.activities.b?.version).toBe(1)
  })

  // An agent-started entry is marked by its own origin; a fork is one branch
  // of a user tree, so its siblings stay unmarked.
  it('marks the entries an agent started', () => {
    const store = useChatStore()
    const origin = { kind: 'agent', parent_tree_id: 'tree', parent_session_id: 'a' }
    store.applyActivities(tree(1, [branch('a'), branch('fork', { origin })]))
    expect(store.conversations.map((c) => [c.id, c.origin])).toEqual([
      ['a', undefined],
      ['fork', origin],
    ])
  })

  it('applies newer tree versions only, keeping a selected historical node', () => {
    const store = useChatStore()
    store.applyActivities(tree(2, [branch('a', { title: 'Old' })]))
    store.conversations[0]!.sessionId = 'historical'
    store.applyActivities(tree(1, [branch('a', { title: 'Stale' })]))
    expect(store.conversations[0]?.title).toBe('Old')
    store.applyActivities(tree(3, [branch('a', { title: 'New', has_unread: true })]))
    expect(store.conversations[0]?.title).toBe('New')
    expect(store.conversations[0]?.sessionId).toBe('historical')
    expect(store.activities.a?.has_unread).toBe(true)
  })

  it("draws each entry's avatars from its own responders, opened or not", () => {
    const store = useChatStore()
    store.applyActivities(
      tree(1, [
        branch('a', { responders: [{ mode: 'chat', model: 'model-a' }] }),
        branch('b', { responders: [{ mode: 'agent', model: 'model-b', agent_id: 'writer' }] }),
        branch('older-server'),
      ])
    )
    const avatars = Object.fromEntries(store.conversations.map((c) => [c.id, c.avatars]))
    expect(avatars).toEqual({
      a: [{ type: 'model', id: 'model-a' }],
      b: [{ type: 'agent', id: 'writer', modelId: 'model-b' }],
      'older-server': undefined,
    })
  })

  it('keeps the avatar a streaming reply drew until the server lists a responder', () => {
    const store = useChatStore()
    store.applyActivities(tree(1, [branch('a')]))
    const drawn = [{ type: 'model' as const, id: 'model-new' }]
    store.conversations[0]!.avatars = drawn
    store.applyActivities(tree(2, [branch('a', { responders: [] })]))
    expect(store.conversations[0]?.avatars).toEqual(drawn)
    store.applyActivities(
      tree(3, [branch('a', { responders: [{ mode: 'chat', model: 'model-new' }] })])
    )
    expect(store.conversations[0]?.avatars).toEqual(drawn)
  })

  it('drops an entry that is no longer a leaf, unless it is open or streams', () => {
    const store = useChatStore()
    store.applyActivities(tree(1, [branch('a'), branch('b'), branch('c')]))
    store.activeConversationId = 'b'
    store.beginStreamingRequest('c')
    store.applyActivities(tree(2, [branch('grown')]))
    expect(store.conversations.map((c) => c.id).sort()).toEqual(['b', 'c', 'grown'])
    expect(store.isConversationRunning('b')).toBe(false)
    // Left and no longer listed: the next update removes it.
    store.activeConversationId = 'grown'
    store.applyActivities(tree(3, [branch('grown')]))
    expect(store.conversations.map((c) => c.id).sort()).toEqual(['c', 'grown'])
  })

  it('a deleted tree removes its entries, stops their streams, and rejects older deltas', () => {
    const store = useChatStore()
    store.applyActivities(tree(2, [branch('a'), branch('b')]))
    store.messages.a = []
    store.activeConversationId = 'a'
    const { controller } = store.beginStreamingRequest('b')
    store.applyActivities({ tree: { version: 3, deleted: true, branches: [] } })
    store.applyActivities(tree(2, [branch('a')]))
    expect(store.treeActivities.tree?.deleted).toBe(true)
    expect(store.conversations).toHaveLength(0)
    expect(store.messages.a).toBeUndefined()
    expect(store.activeConversationId).toBeNull()
    expect(controller.signal.aborted).toBe(true)
    expect(store.isConversationStreaming('b')).toBe(false)
  })

  it('another server starts from its own versions', () => {
    const store = useChatStore()
    store.applyActivities(tree(5, [branch('a')]))
    store.forgetActivity()
    store.applyActivities(tree(1, [branch('a', { title: 'From the other server' })]))
    expect(store.conversations.find((c) => c.id === 'a')?.title).toBe('From the other server')
  })

  it('reconciles absence only for authoritative reconnect snapshots', () => {
    const store = useChatStore()
    store.applyActivities(tree(2, [branch('a')]))
    store.applyActivities({})
    expect(store.conversations).toHaveLength(1)
    store.applySnapshot({})
    expect(store.conversations).toHaveLength(0)
  })
})

describe('streams per entry', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('entries stream at once; a new stream of one entry replaces only its own', () => {
    const store = useChatStore()
    expect(store.isStreaming).toBe(false)
    const a = store.beginStreamingRequest('a')
    const b = store.beginStreamingRequest('b')
    expect(a.controller.signal.aborted).toBe(false)
    expect(store.isConversationStreaming('a')).toBe(true)
    expect(store.isConversationStreaming('b')).toBe(true)
    expect(store.isConversationStreaming(null)).toBe(false)
    expect(store.streamSignal('a')).toBe(a.controller.signal)

    const again = store.beginStreamingRequest('a')
    expect(a.controller.signal.aborted).toBe(true)
    expect(b.controller.signal.aborted).toBe(false)
    // The replaced request's completion leaves the new stream in place.
    store.completeStreamingRequest(a.requestId)
    expect(store.streamSignal('a')).toBe(again.controller.signal)

    store.completeStreamingRequest(again.requestId)
    expect(store.isConversationStreaming('a')).toBe(false)
    expect(store.isStreaming).toBe(true)
    store.abortStreamingRequest('b')
    expect(b.controller.signal.aborted).toBe(true)
    expect(store.isStreaming).toBe(false)
  })

  it('adopting an external controller (a resume) streams that entry', () => {
    const store = useChatStore()
    const other = store.beginStreamingRequest('other')
    const external = new AbortController()
    const { requestId } = store.adoptStreamingRequest(external, 'resumed')
    expect(store.streamSignal('resumed')).toBe(external.signal)
    expect(other.controller.signal.aborted).toBe(false)
    store.completeStreamingRequest(requestId)
    expect(store.isConversationStreaming('resumed')).toBe(false)
  })

  it('removing an entry drops its whole run record', () => {
    const store = useChatStore()
    const { controller } = store.beginStreamingRequest('a')
    store.holdReplay('a')
    store.removeConversation('a')
    expect(controller.signal.aborted).toBe(true)
    expect(store.runTiming('a')).toBeUndefined()
    expect(store.isReplayHeld('a')).toBe(false)
    expect(store.getConversationStreamVersion('a')).toBe(0)
  })

  it('promoting a local entry moves its stream, timing and hold to the real id', () => {
    const store = useChatStore()
    const { requestId } = store.beginStreamingRequest('local_1')
    store.holdReplay('local_1')
    store.renameStreamingConversation('local_1', 'session_1')
    expect(store.isConversationStreaming('local_1')).toBe(false)
    expect(store.isConversationStreaming('session_1')).toBe(true)
    expect(store.runTiming('session_1')).toMatchObject({ requestId, conversationId: 'session_1' })
    expect(store.runTiming('local_1')).toBeUndefined()
    expect(store.isReplayHeld('session_1')).toBe(true)
  })

  it('replay holds belong to one entry and only their own token releases them', () => {
    const store = useChatStore()
    const a = store.holdReplay('a')
    store.holdReplay('b')
    store.releaseReplay(Symbol('stale'))
    expect(store.isReplayHeld('a')).toBe(true)
    store.releaseReplay(a)
    expect(store.isReplayHeld('a')).toBe(false)
    expect(store.isReplayHeld('b')).toBe(true)
  })

  it('hydrate initializes once', () => {
    const store = useChatStore()
    store.hydrate([{ id: 'c-1', title: 'Chat 1', updatedAt: 1, unreadCount: 0 }], { 'c-1': [] })
    store.hydrate([], {})
    expect(store.conversations).toHaveLength(1)
    expect(store.messages['c-1']).toEqual([])
  })
})

describe('local run timing per entry', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.useFakeTimers()
    vi.setSystemTime(10000)
  })
  afterEach(() => vi.useRealTimers())

  it('each entry keeps its own timing through switches; completion is idempotent', () => {
    const store = useChatStore()
    const a = store.beginStreamingRequest('a')
    vi.setSystemTime(12000)
    const b = store.beginStreamingRequest('b')
    store.setActiveConversation('c')
    vi.setSystemTime(15000)
    store.completeStreamingRequest(a.requestId)
    vi.setSystemTime(20000)
    store.completeStreamingRequest(a.requestId)
    expect(store.runTiming('a')).toMatchObject({
      requestId: a.requestId,
      startedAt: 10000,
      finishedAt: 15000,
    })
    expect(store.runTiming('b')).toMatchObject({ requestId: b.requestId, startedAt: 12000 })
    expect(store.runTiming('b')?.finishedAt).toBeUndefined()
    store.reset()
    expect(store.runTiming('a')).toBeUndefined()
    expect(store.runTiming('b')).toBeUndefined()
  })

  it('server start time updates only its live request and keeps the timing object', () => {
    const store = useChatStore()
    const a = store.beginStreamingRequest('a')
    const b = store.beginStreamingRequest('b')
    const timing = store.runTiming('a')
    store.setRunStartedAt(a.requestId, 1000)
    expect(store.runTiming('a')).toBe(timing)
    expect(timing?.startedAt).toBe(1000)
    expect(store.runTiming('b')?.startedAt).toBe(10000)
    store.setRunStartedAt(a.requestId, NaN)
    expect(timing?.startedAt).toBe(1000)
    store.beginStreamingRequest('a')
    store.setRunStartedAt(a.requestId, 2000)
    expect(store.runTiming('a')?.startedAt).toBe(10000)
    store.completeStreamingRequest(b.requestId)
    store.setRunStartedAt(b.requestId, 2000)
    expect(store.runTiming('b')?.startedAt).toBe(10000)
  })

  it('actor name and phase reach only their live request', () => {
    const store = useChatStore()
    const a = store.beginStreamingRequest('a', '代码助手')
    const b = store.beginStreamingRequest('b', 'Claude')
    store.setRunActorName(a.requestId, 'Agent A')
    store.setRunPhase(b.requestId, 'compacting')
    expect(store.runTiming('a')).toMatchObject({ actorName: 'Agent A' })
    expect(store.runTiming('a')?.phase).toBeUndefined()
    expect(store.runTiming('b')).toMatchObject({ actorName: 'Claude', phase: 'compacting' })
    const replaced = store.beginStreamingRequest('a')
    store.setRunActorName(a.requestId, '旧任务')
    expect(store.runTiming('a')?.actorName).toBeUndefined()
    store.completeStreamingRequest(replaced.requestId)
    store.setRunPhase(replaced.requestId, 'compacting')
    expect(store.runTiming('a')?.phase).toBeUndefined()
  })

  it('an abort freezes the timing and settles pending tool state', () => {
    const store = useChatStore()
    store.beginStreamingRequest('b')
    store.setConversationMessages('b', [
      {
        id: 'm',
        conversationId: 'b',
        role: 'assistant',
        content: '',
        timestamp: 10000,
        retryHint: '请求失败，正在重试...',
        streamConnected: true,
        tool_calls: [{ id: 't', name: 'exec_command', status: 'running', awaitingResult: true }],
      },
    ])
    vi.setSystemTime(16000)
    store.abortStreamingRequest('b')
    expect(store.runTiming('b')?.finishedAt).toBe(16000)
    const message = store.messages.b![0]!
    expect(message.tool_calls![0]).toMatchObject({ awaitingResult: false, status: 'done' })
    expect(message.retryHint).toBeUndefined()
    expect(message.streamConnected).toBe(false)
  })
})

describe('run probe handoff per entry', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.useFakeTimers()
    vi.setSystemTime(10000)
  })
  afterEach(() => vi.useRealTimers())

  it('adopting the stream the probe found keeps its timing object and gives it the real id', () => {
    const store = useChatStore()
    const probe = store.beginRunProbe('a', 'Agent')
    expect(probe.requestId).toBe(0)
    vi.setSystemTime(13000)
    const { requestId } = store.adoptStreamingRequest(new AbortController(), 'a', 'Agent 2', probe)
    expect(store.runTiming('a')).toBe(probe)
    expect(probe).toMatchObject({ requestId, startedAt: 10000, actorName: 'Agent 2' })
    store.endRunProbe(probe)
    expect(store.runTiming('a')).toBe(probe)
  })

  it('a probe that found nothing gives back what that entry showed before', () => {
    const store = useChatStore()
    const run = store.beginStreamingRequest('a')
    store.completeStreamingRequest(run.requestId)
    const finished = store.runTiming('a')
    const probe = store.beginRunProbe('a')
    const other = store.beginRunProbe('b')
    expect(store.runTiming('a')).toBe(probe)
    store.endRunProbe(probe)
    expect(store.runTiming('a')).toBe(finished)
    store.endRunProbe(other)
    expect(store.runTiming('b')).toBeUndefined()
  })

  it('a probe replacing an earlier one of the same entry gives back what that one replaced', () => {
    const store = useChatStore()
    const first = store.beginRunProbe('a')
    const second = store.beginRunProbe('a')
    store.endRunProbe(first)
    expect(store.runTiming('a')).toBe(second)
    store.endRunProbe(second)
    expect(store.runTiming('a')).toBeUndefined()
  })

  it('a probe the indicator moved past is not carried on: adopting starts fresh', () => {
    const store = useChatStore()
    const stale = store.beginRunProbe('a')
    store.beginRunProbe('a')
    vi.setSystemTime(12000)
    const fresh = store.adoptStreamingRequest(new AbortController(), 'a', undefined, stale)
    expect(store.runTiming('a')).not.toBe(stale)
    expect(store.runTiming('a')).toMatchObject({ requestId: fresh.requestId, startedAt: 12000 })
  })

  it('adopting without a probe starts fresh even while a probe is shown', () => {
    const store = useChatStore()
    const probe = store.beginRunProbe('a')
    vi.setSystemTime(11000)
    store.adoptStreamingRequest(new AbortController(), 'a')
    expect(store.runTiming('a')).not.toBe(probe)
    expect(store.runTiming('a')).toMatchObject({ startedAt: 11000 })
  })
})

// A queued turn delivered while its real turn is held back with a replay stays
// shown until the replay shows that turn: never a frame with neither on screen.
describe('queued turns across a replay hold', () => {
  beforeEach(() => setActivePinia(createPinia()))
  const turn = (localId: string, inboxId: number) => ({
    localId,
    inboxId,
    text: localId,
    status: 'queued' as const,
    deliver: 'next_call' as const,
  })
  const shown = (store: ReturnType<typeof useChatStore>) =>
    store.shownQueuedInputs('c').map((item) => item.localId)

  it('keeps a delivered turn shown while held and lets it go with the release', () => {
    const store = useChatStore()
    store.addQueuedInput('c', turn('a', 1))
    store.addQueuedInput('c', turn('b', 2))
    const hold = store.holdReplay('c')
    store.handOffQueuedInput('c', 'a')
    expect(store.queuedInputs.c?.map((item) => item.localId)).toEqual(['b'])
    expect(shown(store)).toEqual(['a', 'b'])
    store.releaseReplay(hold)
    expect(shown(store)).toEqual(['b'])
  })

  it('without a hold a delivered turn leaves at once', () => {
    const store = useChatStore()
    store.addQueuedInput('c', turn('a', 1))
    store.handOffQueuedInput('c', 'a')
    expect(shown(store)).toEqual([])
  })

  it('anything other than a delivery leaves at once, hold or not', () => {
    const store = useChatStore()
    store.addQueuedInput('c', turn('a', 1))
    store.holdReplay('c')
    store.removeQueuedInput('c', 'a')
    expect(shown(store)).toEqual([])
  })

  it('another conversation’s release does not let it go; removing the conversation does', () => {
    const store = useChatStore()
    store.addQueuedInput('c', turn('a', 1))
    store.holdReplay('c')
    const other = store.holdReplay('d')
    store.handOffQueuedInput('c', 'a')
    store.releaseReplay(other)
    expect(shown(store)).toEqual(['a'])
    store.removeConversation('c')
    expect(shown(store)).toEqual([])
  })
})
