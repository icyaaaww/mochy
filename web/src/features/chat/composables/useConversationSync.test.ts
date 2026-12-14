import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { effectScope, ref } from 'vue'
import { flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { useConversationSync } from './useConversationSync'
import { useChatStore } from '../stores/chatStore'
import type { ConversationActivity } from '@/features/chat/wire'

beforeEach(() => {
  vi.useFakeTimers()
  setActivePinia(createPinia())
})
afterEach(() => vi.useRealTimers())

const activity = (
  version: number,
  status: 'running' | 'succeeded',
  runId = 'run'
): ConversationActivity => ({
  version,
  running: status === 'running',
  has_unread: false,
  unread_runs: [],
  latest_run: { run_id: runId, session_id: 'session', status, final_message_id: 0 },
})

// `reconcile` resolves whether its request failed.
const start = (reconcile: () => Promise<boolean>) => {
  const store = useChatStore()
  store.activeConversationId = 'tree'
  store.activities.tree = activity(1, 'running')
  // The feed's count of arrived snapshots.
  const snapshots = ref(0)
  const scope = effectScope()
  scope.run(() => useConversationSync(reconcile, snapshots))
  return { store, snapshots, scope }
}

describe('useConversationSync — no polling', () => {
  it('a reconcile that found nothing to do schedules no timer, even while a run is shown', async () => {
    const reconcile = vi.fn().mockResolvedValue(false)
    const { scope } = start(reconcile)
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(reconcile).toHaveBeenCalledTimes(1)
    scope.stop()
  })

  it('an activity object replaced with the same state is no event', async () => {
    const reconcile = vi.fn().mockResolvedValue(false)
    const { store, scope } = start(reconcile)
    await flushPromises()
    store.activities.tree = activity(1, 'running')
    store.activities.other = activity(7, 'succeeded')
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(1)
    scope.stop()
  })
})

describe('useConversationSync — events that re-run catch-up', () => {
  it('the open entry changes', async () => {
    const reconcile = vi.fn().mockResolvedValue(false)
    const { store, scope } = start(reconcile)
    await flushPromises()
    store.activeConversationId = 'other'
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(2)
    scope.stop()
  })

  it('the activity version moves (a round persisted elsewhere)', async () => {
    const reconcile = vi.fn().mockResolvedValue(false)
    const { store, scope } = start(reconcile)
    await flushPromises()
    store.activities.tree = activity(2, 'running')
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(2)
    scope.stop()
  })

  it('the latest run ends or another run starts', async () => {
    const reconcile = vi.fn().mockResolvedValue(false)
    const { store, scope } = start(reconcile)
    await flushPromises()
    store.activities.tree = { ...activity(1, 'succeeded') }
    await flushPromises()
    store.activities.tree = { ...activity(1, 'running', 'next') }
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(3)
    scope.stop()
  })

  it('a stream starts here (resume opened) and ends or fails', async () => {
    const reconcile = vi.fn().mockResolvedValue(false)
    const { store, scope } = start(reconcile)
    await flushPromises()
    store.beginStreamingRequest('tree')
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(2)
    store.abortStreamingRequest('tree')
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(3)
    scope.stop()
  })

  it('each feed snapshot (reconnect, back online, visible again), even one equal to the store', async () => {
    const reconcile = vi.fn().mockResolvedValue(false)
    const { snapshots, scope } = start(reconcile)
    await flushPromises()
    snapshots.value++
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(2)
    snapshots.value++
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(3)
    scope.stop()
  })

  it('a snapshot that also changes the open entry is one event', async () => {
    const reconcile = vi.fn().mockResolvedValue(false)
    const { store, snapshots, scope } = start(reconcile)
    await flushPromises()
    // As the feed applies a snapshot: the store, then the count, in one tick.
    store.activities.tree = activity(2, 'running')
    snapshots.value++
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(2)
    scope.stop()
  })
})

describe('useConversationSync — failure recovery', () => {
  it('retries a failed request with doubling delays capped at 15s', async () => {
    const reconcile = vi.fn().mockResolvedValue(true)
    const { scope } = start(reconcile)
    await flushPromises()
    const calls: number[] = []
    for (const delay of [1000, 2000, 4000, 8000, 15000, 15000]) {
      await vi.advanceTimersByTimeAsync(delay - 1)
      calls.push(reconcile.mock.calls.length)
      await vi.advanceTimersByTimeAsync(1)
    }
    expect(calls).toEqual([1, 2, 3, 4, 5, 6])
    expect(reconcile).toHaveBeenCalledTimes(7)
    scope.stop()
  })

  it('a thrown reconcile counts as a failure', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {})
    const reconcile = vi.fn().mockRejectedValueOnce(new Error('boom')).mockResolvedValue(false)
    const { scope } = start(reconcile)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1000)
    expect(reconcile).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(reconcile).toHaveBeenCalledTimes(2)
    scope.stop()
  })

  it('a success stops retrying and resets the backoff', async () => {
    const reconcile = vi
      .fn()
      .mockResolvedValueOnce(true)
      .mockResolvedValueOnce(true)
      .mockResolvedValueOnce(false)
      .mockResolvedValue(true)
    const { store, scope } = start(reconcile)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1000 + 2000)
    expect(reconcile).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(reconcile).toHaveBeenCalledTimes(3)
    store.activities.tree = activity(2, 'running')
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(4)
    await vi.advanceTimersByTimeAsync(1000)
    expect(reconcile).toHaveBeenCalledTimes(5)
    scope.stop()
  })

  it('an event during a backoff replaces the pending retry', async () => {
    const reconcile = vi.fn().mockResolvedValueOnce(true).mockResolvedValue(false)
    const { snapshots, scope } = start(reconcile)
    await flushPromises()
    snapshots.value++
    await flushPromises()
    expect(reconcile).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(60_000)
    expect(reconcile).toHaveBeenCalledTimes(2)
    scope.stop()
  })

  it('a failure superseded by a newer request is not retried', async () => {
    let failFirst!: (failed: boolean) => void
    const reconcile = vi
      .fn()
      .mockImplementationOnce(() => new Promise<boolean>((resolve) => (failFirst = resolve)))
      .mockResolvedValue(false)
    const { snapshots, scope } = start(reconcile)
    await flushPromises()
    snapshots.value++
    await flushPromises()
    failFirst(true)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(reconcile).toHaveBeenCalledTimes(2)
    scope.stop()
  })

  it('stops retrying once disposed', async () => {
    const reconcile = vi.fn().mockResolvedValue(true)
    const { scope } = start(reconcile)
    await flushPromises()
    scope.stop()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(reconcile).toHaveBeenCalledTimes(1)
  })
})
