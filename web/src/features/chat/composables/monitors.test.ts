import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import { useChatStore } from '../stores/chatStore'
import { cronRefreshDelay, useMonitors, type Monitor } from './monitors'

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

const monitor = (id: string, overrides: Partial<Monitor> = {}): Monitor => ({
  id,
  description: id,
  prompt: 'p',
  interval_ms: 600_000,
  has_command: false,
  recurring: true,
  status: 'active',
  fires: 0,
  check_errors: 0,
  next_at: '2026-12-05T06:32:00Z',
  expires_at: '2026-12-12T06:22:00Z',
  created_at: '2026-12-05T06:22:00Z',
  branch: 'thread-1',
  ...overrides,
})
const list = (...monitors: Monitor[]) => ({ data: { monitors } })

function render(
  options: { open?: boolean; conversation?: string | null; tree?: string | null } = {}
) {
  const pinia = createPinia()
  const open = ref(options.open ?? true)
  const conversation = ref<string | null | undefined>(
    options.conversation === undefined ? 'thread-1' : options.conversation
  )
  const tree = ref<string | null | undefined>(options.tree === undefined ? 'tree-1' : options.tree)
  let state!: ReturnType<typeof useMonitors>
  const wrapper = mount(
    defineComponent({
      setup() {
        state = useMonitors(conversation, tree, open)
        return () => null
      },
    }),
    { global: { plugins: [pinia] } }
  )
  return { wrapper, state: () => state, open, conversation, tree, store: useChatStore(pinia) }
}

describe('useMonitors', () => {
  it('reads nothing while the panel is closed, and the tree’s list once it opens', async () => {
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue(list(monitor('m1')))
    const { open, state, wrapper } = render({ open: false })
    await flushPromises()
    expect(get).not.toHaveBeenCalled()
    open.value = true
    await flushPromises()
    expect(get).toHaveBeenCalledExactlyOnceWith('/api/trees/tree-1/monitors')
    expect(state().monitors.value.map((m) => m.id)).toEqual(['m1'])
    wrapper.unmount()
  })

  it('reads again on an activity version, focus or reconnect only while open', async () => {
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue(list())
    const { open, store, wrapper } = render()
    await flushPromises()
    store.activities['thread-1'] = {
      version: 2,
      running: false,
      has_unread: false,
      unread_runs: [],
    }
    await flushPromises()
    window.dispatchEvent(new Event('focus'))
    window.dispatchEvent(new Event('online'))
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(4)
    open.value = false
    await flushPromises()
    store.activities['thread-1'] = {
      version: 3,
      running: false,
      has_unread: false,
      unread_runs: [],
    }
    window.dispatchEvent(new Event('focus'))
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(4)
    wrapper.unmount()
    window.dispatchEvent(new Event('online'))
    expect(get).toHaveBeenCalledTimes(4)
  })

  it('reads the conversation’s own id without a tree id, and follows a tree change', async () => {
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue(list())
    const { wrapper, tree } = render({ tree: null })
    await flushPromises()
    expect(get).toHaveBeenLastCalledWith('/api/trees/thread-1/monitors')
    tree.value = 'tree-2'
    await flushPromises()
    expect(get).toHaveBeenLastCalledWith('/api/trees/tree-2/monitors')
    wrapper.unmount()
  })

  it('lists nothing without a conversation', async () => {
    const get = vi.spyOn(chatApiClient, 'get')
    const { state, wrapper } = render({ conversation: null })
    await flushPromises()
    expect(get).not.toHaveBeenCalled()
    expect(state().monitors.value).toEqual([])
    wrapper.unmount()
  })

  it('ignores an answer for the tree it left', async () => {
    let finishOld!: (value: unknown) => void
    vi.spyOn(chatApiClient, 'get')
      .mockImplementationOnce(() => new Promise((resolve) => (finishOld = resolve)))
      .mockResolvedValue(list(monitor('current')))
    const { state, tree, wrapper } = render()
    tree.value = 'tree-2'
    await flushPromises()
    finishOld(list(monitor('stale')))
    await flushPromises()
    expect(state().monitors.value.map((m) => m.id)).toEqual(['current'])
    wrapper.unmount()
  })

  it('retries a failed read after three seconds while open', async () => {
    vi.useFakeTimers()
    const get = vi
      .spyOn(chatApiClient, 'get')
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValue(list(monitor('m1')))
    const { state, wrapper } = render()
    await flushPromises()
    expect(state().monitors.value).toEqual([])
    await vi.advanceTimersByTimeAsync(3000)
    expect(get).toHaveBeenCalledTimes(2)
    expect(state().monitors.value.map((m) => m.id)).toEqual(['m1'])
    wrapper.unmount()
  })

  it('stops retrying once the panel closes', async () => {
    vi.useFakeTimers()
    const get = vi.spyOn(chatApiClient, 'get').mockRejectedValue(new Error('offline'))
    const { open, wrapper } = render()
    await flushPromises()
    open.value = false
    await flushPromises()
    await vi.advanceTimersByTimeAsync(10_000)
    expect(get).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('moves its clock while open, so a passed next check steps on', async () => {
    vi.useFakeTimers()
    vi.spyOn(chatApiClient, 'get').mockResolvedValue(list())
    const { open, state, wrapper } = render()
    await flushPromises()
    const first = state().now.value
    await vi.advanceTimersByTimeAsync(30_000)
    expect(state().now.value).toBeGreaterThanOrEqual(first + 30_000)
    open.value = false
    await flushPromises()
    const closed = state().now.value
    await vi.advanceTimersByTimeAsync(60_000)
    expect(state().now.value).toBe(closed)
    wrapper.unmount()
  })

  it('cancels through the tree, takes the answer in place and reads again', async () => {
    const get = vi.spyOn(chatApiClient, 'get').mockResolvedValue(list(monitor('m1')))
    const post = vi
      .spyOn(chatApiClient, 'post')
      .mockResolvedValue({ data: monitor('m1', { status: 'cancelled' }) })
    const { state, wrapper } = render()
    await flushPromises()
    get.mockResolvedValue(list(monitor('m1', { status: 'cancelled' })))
    await state().cancel('m1')
    expect(post).toHaveBeenCalledExactlyOnceWith('/api/trees/tree-1/monitors/m1/cancel')
    expect(state().monitors.value[0]?.status).toBe('cancelled')
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('adds a cancelled monitor the list did not have yet', async () => {
    vi.spyOn(chatApiClient, 'get').mockResolvedValue(list())
    vi.spyOn(chatApiClient, 'post').mockResolvedValue({
      data: monitor('m9', { status: 'cancelled' }),
    })
    const { state, wrapper } = render()
    await flushPromises()
    await state().cancel('m9')
    expect(state().monitors.value.map((m) => m.id)).toEqual(['m9'])
    wrapper.unmount()
  })

  it('passes a failed cancel to its caller', async () => {
    vi.spyOn(chatApiClient, 'get').mockResolvedValue(list(monitor('m1')))
    vi.spyOn(chatApiClient, 'post').mockRejectedValue(new Error('404'))
    const { state, wrapper } = render()
    await flushPromises()
    await expect(state().cancel('m1')).rejects.toThrow('404')
    expect(state().monitors.value[0]?.status).toBe('active')
    wrapper.unmount()
  })

  it('drops a cancel answer for a tree it left', async () => {
    vi.spyOn(chatApiClient, 'get').mockResolvedValue(list())
    let finish!: (value: unknown) => void
    vi.spyOn(chatApiClient, 'post').mockImplementation(
      () => new Promise((resolve) => (finish = resolve))
    )
    const { state, tree, wrapper } = render()
    await flushPromises()
    const cancelling = state().cancel('m1')
    tree.value = 'tree-2'
    finish({ data: monitor('m1', { status: 'cancelled' }) })
    await cancelling
    expect(state().monitors.value).toEqual([])
    wrapper.unmount()
  })

  it('does not cancel without a conversation', async () => {
    const post = vi.spyOn(chatApiClient, 'post')
    const { state, wrapper } = render({ conversation: null })
    await state().cancel('m1')
    expect(post).not.toHaveBeenCalled()
    wrapper.unmount()
  })
})

describe('cron monitors', () => {
  const NOW = Date.parse('2026-12-05T06:30:00Z')
  const daily = (id: string, next: string, overrides: Partial<Monitor> = {}) =>
    monitor(id, {
      interval_ms: undefined,
      cron: '0 9 * * *',
      time_zone: 'Asia/Shanghai',
      next_at: next,
      ...overrides,
    })

  it('reads the list again just after the earliest active cron monitor comes due', () => {
    expect(
      cronRefreshDelay(
        [
          daily('late', '2026-12-05T08:00:00Z'),
          daily('soon', '2026-12-05T06:40:00Z'),
          daily('ended', '2026-12-05T06:31:00Z', { status: 'done' }),
          monitor('interval', { next_at: '2026-12-05T06:31:00Z' }),
        ],
        NOW
      )
    ).toBe(10 * 60_000 + 2_000)
  })

  it('reads again every 30 s while a cron monitor still shows as checking', () => {
    expect(cronRefreshDelay([daily('due', '2026-12-05T06:29:00Z')], NOW)).toBe(30_000)
    expect(cronRefreshDelay([daily('now', '2026-12-05T06:30:00Z')], NOW)).toBe(30_000)
  })

  it('waits at most a day before setting the timer again', () => {
    expect(cronRefreshDelay([daily('far', '2026-12-30T06:30:00Z')], NOW)).toBe(86_400_000)
  })

  it('has nothing to wait for without an active cron monitor', () => {
    expect(cronRefreshDelay([], NOW)).toBeUndefined()
    expect(cronRefreshDelay([monitor('interval')], NOW)).toBeUndefined()
    expect(
      cronRefreshDelay([daily('ended', '2026-12-05T06:40:00Z', { status: 'expired' })], NOW)
    ).toBeUndefined()
  })

  it('reads the list when a cron monitor comes due, only while the panel is open', async () => {
    vi.useFakeTimers({ now: NOW })
    const get = vi
      .spyOn(chatApiClient, 'get')
      .mockImplementation(async () => list(daily('m1', '2026-12-05T06:31:00Z')))
    const { open, wrapper } = render()
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(61_000)
    expect(get).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1_000)
    expect(get).toHaveBeenCalledTimes(2)
    open.value = false
    await flushPromises()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(get).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('reads again every 30 s while a cron monitor is overdue, and waits for the new next check once it moves', async () => {
    vi.useFakeTimers({ now: NOW })
    let next = '2026-12-05T06:29:00Z'
    const get = vi
      .spyOn(chatApiClient, 'get')
      .mockImplementation(async () => list(daily('m1', next)))
    const { wrapper } = render()
    await flushPromises()
    expect(get).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(get).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(30_000)
    expect(get).toHaveBeenCalledTimes(3)
    // The check concluded: the next one is a day away.
    next = '2026-12-06T06:29:00Z'
    await vi.advanceTimersByTimeAsync(30_000)
    expect(get).toHaveBeenCalledTimes(4)
    await vi.advanceTimersByTimeAsync(10 * 60_000)
    expect(get).toHaveBeenCalledTimes(4)
    wrapper.unmount()
  })

  it('stops its due timer when unmounted', async () => {
    vi.useFakeTimers({ now: NOW })
    const get = vi
      .spyOn(chatApiClient, 'get')
      .mockImplementation(async () => list(daily('m1', '2026-12-05T06:31:00Z')))
    const { wrapper } = render()
    await flushPromises()
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(120_000)
    expect(get).toHaveBeenCalledTimes(1)
  })
})
