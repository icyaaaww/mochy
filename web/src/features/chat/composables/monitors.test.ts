import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { defineComponent, ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { chatApiClient } from '@/shared/api/base'
import { useChatStore } from '../stores/chatStore'
import { useMonitors, type Monitor } from './monitors'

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
