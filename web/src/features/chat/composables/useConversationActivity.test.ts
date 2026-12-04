import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { ACTIVITY_SILENCE_MS, useConversationActivity } from './useConversationActivity'
import { useChatStore } from '../stores/chatStore'
import { fetchActivity, streamActivity, type ActivityUpdate } from '../api/activityApi'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import type { PreferenceTopic } from '@/shared/api/preferencesApi'
import { useAgentStore } from '@/features/agent'
vi.mock('../api/activityApi', () => ({ fetchActivity: vi.fn(), streamActivity: vi.fn() }))
vi.mock('@/shared/api/base', () => ({ onRuntimeApiOriginChange: vi.fn(() => () => {}) }))
beforeEach(() => {
  vi.useFakeTimers()
  setActivePinia(createPinia())
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
})
afterEach(() => vi.useRealTimers())
describe('incremental account feed', () => {
  it('updates account state without taking ownership of message streams', async () => {
    const connections: {
      signal: AbortSignal
      apply: (value: ActivityUpdate) => void
      finish: () => void
    }[] = []
    vi.mocked(streamActivity).mockImplementation(
      (signal, apply) =>
        new Promise<void>((finish) => {
          connections.push({ signal, apply, finish })
          signal.addEventListener('abort', () => finish())
        })
    )
    const store = useChatStore()
    store.activeConversationId = 'open'
    const wrapper = mount(
      defineComponent({
        setup() {
          useConversationActivity()
          return () => null
        },
      })
    )
    const { controller } = store.beginStreamingRequest('open')
    store.messages.open = [
      { id: 'live', conversationId: 'open', role: 'assistant', content: 'partial', timestamp: 1 },
    ]
    const state = { version: 2, branches: [] }
    connections[0]!.apply({ activities: { other: state } })
    await flushPromises()
    expect(store.treeActivities.other?.version).toBe(2)
    connections[0]!.apply({ activities: { open: state } })
    await flushPromises()
    expect(store.treeActivities.open?.version).toBe(2)
    connections[0]!.apply({ activities: { open: { ...state, version: 1 } } })
    await flushPromises()
    expect(store.treeActivities.open?.version).toBe(2)
    expect(store.streamSignal('open')).toBe(controller.signal)
    expect(store.messages.open[0]?.content).toBe('partial')
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    expect(connections).toHaveLength(2)
    expect(connections[0]!.signal.aborted).toBe(true)
    const persistedPageShow = new Event('pageshow')
    Object.defineProperty(persistedPageShow, 'persisted', { value: true })
    window.dispatchEvent(persistedPageShow)
    await flushPromises()
    expect(connections).toHaveLength(3)
    expect(connections[1]!.signal.aborted).toBe(true)
    connections[0]!.apply({ activities: { open: { ...state, version: 50 } } })
    expect(store.treeActivities.open?.version).toBe(2)
    connections[2]!.finish()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1000)
    expect(connections).toHaveLength(4)
    expect(fetchActivity).not.toHaveBeenCalled()
    wrapper.unmount()
    expect(connections[3]!.signal.aborted).toBe(true)
  })
})

describe('feed state, silence and manual sync', () => {
  type Connection = {
    signal: AbortSignal
    apply: (value: ActivityUpdate) => void
    alive: () => void
    prefChanged: (topic: PreferenceTopic) => void
    presetsChanged: () => void
    finish: () => void
    fail: (error: Error) => void
  }
  let connections: Connection[]
  let feed: ReturnType<typeof useConversationActivity>
  const mountFeed = () => {
    connections = []
    vi.mocked(streamActivity).mockImplementation(
      (signal, apply, alive, onPrefChanged, onPresetsChanged) =>
        new Promise<void>((finish, fail) => {
          connections.push({
            signal,
            apply,
            alive: alive ?? (() => {}),
            prefChanged: onPrefChanged ?? (() => {}),
            presetsChanged: onPresetsChanged ?? (() => {}),
            finish,
            fail,
          })
          signal.addEventListener('abort', () => finish())
        })
    )
    return mount(
      defineComponent({
        setup() {
          feed = useConversationActivity()
          return () => null
        },
      })
    )
  }
  const snapshot: ActivityUpdate = { activities: {}, snapshot: true }

  it('is syncing until the snapshot, then live', async () => {
    const wrapper = mountFeed()
    expect(feed.state.value).toBe('syncing')
    connections[0]!.apply({ activities: {} })
    expect(feed.state.value).toBe('syncing')
    connections[0]!.apply(snapshot)
    expect(feed.state.value).toBe('live')
    wrapper.unmount()
  })

  it('counts every snapshot, a reconnect equal to the last too, and no delta', async () => {
    const wrapper = mountFeed()
    connections[0]!.apply({ activities: {} })
    expect(feed.snapshots.value).toBe(0)
    connections[0]!.apply(snapshot)
    expect(feed.snapshots.value).toBe(1)
    document.dispatchEvent(new Event('visibilitychange'))
    await flushPromises()
    connections[1]!.apply(snapshot)
    expect(feed.snapshots.value).toBe(2)
    wrapper.unmount()
  })

  it('reconnects a connection silent past the limit, not one kept alive', async () => {
    const wrapper = mountFeed()
    connections[0]!.apply(snapshot)
    for (let i = 0; i < 5; i++) {
      await vi.advanceTimersByTimeAsync(ACTIVITY_SILENCE_MS - 1)
      connections[0]!.alive()
    }
    expect(connections).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(ACTIVITY_SILENCE_MS)
    expect(connections).toHaveLength(2)
    expect(connections[0]!.signal.aborted).toBe(true)
    expect(feed.state.value).toBe('offline')
    connections[1]!.apply(snapshot)
    expect(feed.state.value).toBe('live')
    wrapper.unmount()
  })

  it('a connection that never answers ends a pending sync as failed', async () => {
    const wrapper = mountFeed()
    const synced = feed.sync()
    await vi.advanceTimersByTimeAsync(ACTIVITY_SILENCE_MS)
    await expect(synced).resolves.toBeUndefined()
    expect(feed.state.value).toBe('offline')
    wrapper.unmount()
  })

  it('does not reconnect a silent connection while the page is hidden', async () => {
    const wrapper = mountFeed()
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    await vi.advanceTimersByTimeAsync(ACTIVITY_SILENCE_MS * 3)
    expect(connections).toHaveLength(1)
    wrapper.unmount()
  })

  it('is offline after a failed connection until a later one delivers its snapshot', async () => {
    const wrapper = mountFeed()
    connections[0]!.apply(snapshot)
    connections[0]!.fail(new Error('network'))
    await flushPromises()
    expect(feed.state.value).toBe('offline')
    await vi.advanceTimersByTimeAsync(1000)
    expect(connections).toHaveLength(2)
    expect(feed.state.value).toBe('offline')
    connections[1]!.apply(snapshot)
    expect(feed.state.value).toBe('live')
    wrapper.unmount()
  })

  it('treats a stream the server ended cleanly as a reconnect, not an outage', async () => {
    const wrapper = mountFeed()
    connections[0]!.apply(snapshot)
    connections[0]!.finish()
    await flushPromises()
    expect(feed.state.value).toBe('syncing')
    wrapper.unmount()
  })

  it('sync reconnects at once and resolves true on the new snapshot', async () => {
    const wrapper = mountFeed()
    connections[0]!.apply(snapshot)
    const synced = feed.sync()
    expect(connections).toHaveLength(2)
    expect(connections[0]!.signal.aborted).toBe(true)
    connections[1]!.apply(snapshot)
    await synced
    expect(fetchActivity).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('sync resolves false when the connection fails, and on unmount', async () => {
    const wrapper = mountFeed()
    const failed = feed.sync()
    connections[1]!.fail(new Error('network'))
    await expect(failed).resolves.toBeUndefined()
    const pending = feed.sync()
    wrapper.unmount()
    await expect(pending).resolves.toBeUndefined()
  })

  it('retries an outage at most every 4s, so run states return soon after the server', async () => {
    const wrapper = mountFeed()
    for (const wait of [1000, 2000, 4000, 4000]) {
      const count = connections.length
      connections.at(-1)!.fail(new Error('network'))
      await flushPromises()
      await vi.advanceTimersByTimeAsync(wait - 1)
      expect(connections).toHaveLength(count)
      await vi.advanceTimersByTimeAsync(1)
      expect(connections).toHaveLength(count + 1)
    }
    wrapper.unmount()
  })

  it('sync during an offline backoff skips the wait', async () => {
    const wrapper = mountFeed()
    connections[0]!.fail(new Error('network'))
    await flushPromises()
    void feed.sync()
    expect(connections).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(1000)
    expect(connections).toHaveLength(2)
    wrapper.unmount()
  })

  it('reloads preference topics only from the active connection and drops stale/unmounted ones', async () => {
    const prefs = usePreferenceStore()
    const reload = vi.spyOn(prefs, 'reloadPreferenceTopic').mockResolvedValue(true)
    const wrapper = mountFeed()

    connections[0]!.prefChanged('memory')
    expect(reload).toHaveBeenCalledExactlyOnceWith('memory')

    // Reconnecting supersedes connection 0: late events from the old stream are dropped.
    void feed.sync()
    connections[0]!.prefChanged('capture')
    expect(reload).toHaveBeenCalledTimes(1)

    // Active connection 1 dispatches, then unmounting blocks subsequent events.
    connections[1]!.prefChanged('model')
    expect(reload).toHaveBeenCalledTimes(2)
    expect(reload).toHaveBeenLastCalledWith('model')
    wrapper.unmount()
    connections[1]!.prefChanged('memory')
    expect(reload).toHaveBeenCalledTimes(2)
  })

  it('refreshes agent presets silently only from the active connection and drops stale/unmounted ones', () => {
    const agents = useAgentStore()
    const refresh = vi.spyOn(agents, 'refreshInBackground').mockResolvedValue(true)
    const wrapper = mountFeed()

    connections[0]!.presetsChanged()
    expect(refresh).toHaveBeenCalledTimes(1)

    void feed.sync()
    connections[0]!.presetsChanged()
    expect(refresh).toHaveBeenCalledTimes(1)

    connections[1]!.presetsChanged()
    expect(refresh).toHaveBeenCalledTimes(2)
    wrapper.unmount()
    connections[1]!.presetsChanged()
    expect(refresh).toHaveBeenCalledTimes(2)
  })
})
