import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, ref, nextTick, type Ref } from 'vue'
import { mount } from '@vue/test-utils'
import { useRenderedActivity } from './useRenderedActivity'
import { useConversationReadReceipt } from '@/features/chat/composables/useConversationReadReceipt'
import { markRunsRead } from '@/features/chat/api/activityApi'
import type { ConversationActivity } from '@/features/chat/wire'
import type { Message } from '@/features/chat/types'
vi.mock('@/features/chat/api/activityApi', () => ({
  markRunsRead: vi.fn().mockResolvedValue(undefined),
}))

function setup() {
  const activity = ref<ConversationActivity>({
    version: 1,
    running: true,
    has_unread: false,
    active_run: { run_id: 'run1', session_id: 's1', status: 'running', final_message_id: 0 },
    unread_runs: [],
  })
  const options = {
    conversationId: ref('tree1'),
    sessionId: ref('s1'),
    activity,
    arrivedBottom: ref(true),
    generating: ref(true),
    enabled: ref(true),
    hydrating: ref(false),
    messages: ref<Message[]>([
      {
        id: 'm1',
        dbId: 10,
        sessionId: 's1',
        conversationId: 'tree1',
        role: 'assistant',
        content: 'done',
        timestamp: 1,
      },
    ]),
    renderKeys: ref(['one']),
    mountedKeys: ref(['one']),
    liveKeys: ref(['one']),
    displayPreference: ref(false),
    renderPending: ref(false),
  }
  let api!: ReturnType<typeof useRenderedActivity>
  const wrapper = mount(
    defineComponent({
      setup() {
        api = useRenderedActivity(options)
        useConversationReadReceipt({ ...options, bubblesPending: api.pending })
        return () => null
      },
    })
  )
  return { options, api, wrapper }
}
async function finish(activity: Ref<ConversationActivity>) {
  activity.value = {
    version: 2,
    running: false,
    has_unread: true,
    latest_run: { run_id: 'run1', session_id: 's1', status: 'succeeded', final_message_id: 10 },
    unread_runs: [{ run_id: 'run1', session_id: 's1', status: 'succeeded', final_message_id: 10 }],
  }
  await nextTick()
}
beforeEach(() => {
  vi.useFakeTimers()
  vi.mocked(markRunsRead).mockResolvedValue(undefined)
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
})
afterEach(() => {
  vi.useRealTimers()
})
describe('rendered bubble activity', () => {
  it('counts new visible units once, preserves local count on remote read, then shows success', async () => {
    const { options, api, wrapper } = setup()
    api.update('one', { units: ['reasoning'], pending: false })
    await nextTick()
    options.arrivedBottom.value = false
    await nextTick()
    api.update('one', { units: ['reasoning', 'body'], pending: true })
    await nextTick()
    expect(api.count.value).toBe(1)
    api.update('one', { units: ['reasoning', 'body'], pending: false })
    await nextTick()
    options.activity.value = { ...options.activity.value, version: 2, has_unread: false }
    await nextTick()
    expect(api.count.value).toBe(1)
    await finish(options.activity)
    options.generating.value = false
    await nextTick()
    expect(api.completed.value).toBe(true)
    expect(markRunsRead).not.toHaveBeenCalled()
    options.arrivedBottom.value = true
    await nextTick()
    await vi.advanceTimersByTimeAsync(300)
    expect(api.count.value).toBe(0)
    expect(api.completed.value).toBe(false)
    expect(markRunsRead).toHaveBeenCalledWith('tree1', ['run1'])
    wrapper.unmount()
  })
  it('waits only on mounted rows, so unmounted history never holds the read receipt', async () => {
    const { options, api, wrapper } = setup()
    // A virtualized list: three rows of history, one of them mounted.
    options.renderKeys.value = ['old1', 'old2', 'one']
    const mounted = ref(['one'])
    const live = ref<string[]>([])
    let scoped!: ReturnType<typeof useRenderedActivity>
    const host = mount(
      defineComponent({
        setup() {
          scoped = useRenderedActivity({ ...options, mountedKeys: mounted, liveKeys: live })
          return () => null
        },
      })
    )
    scoped.update('one', { units: ['body'], pending: false })
    await nextTick()
    expect(scoped.pending.value).toBe(false)
    // A row mounted but not yet reported still counts as rendering.
    mounted.value = ['old2', 'one']
    await nextTick()
    expect(scoped.pending.value).toBe(true)
    expect(scoped.stillRendering('one')).toBe(false)
    scoped.update('old2', { units: ['body'], pending: true })
    await nextTick()
    expect(scoped.stillRendering('old2')).toBe(true)
    host.unmount()
    void api
    wrapper.unmount()
  })
  it('does not acknowledge a hidden page, old branch, or pending typewriter', async () => {
    const { options, api, wrapper } = setup()
    api.update('one', { units: ['body'], pending: false })
    await nextTick()
    options.generating.value = false
    options.renderPending.value = true
    await finish(options.activity)
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).not.toHaveBeenCalled()
    options.renderPending.value = false
    options.sessionId.value = 'old'
    await nextTick()
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).not.toHaveBeenCalled()
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    options.sessionId.value = 's1'
    await nextTick()
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).not.toHaveBeenCalled()
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    document.dispatchEvent(new Event('visibilitychange'))
    await nextTick()
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
  it.each(['failed', 'cancelled', 'interrupted'] as const)(
    'does not show success for %s',
    async (status) => {
      const { options, api, wrapper } = setup()
      api.update('one', { units: ['reasoning'], pending: false })
      await nextTick()
      options.arrivedBottom.value = false
      await nextTick()
      api.update('one', { units: ['reasoning', 'body'], pending: false })
      await nextTick()
      expect(api.count.value).toBe(1)
      options.generating.value = false
      options.activity.value = {
        version: 2,
        running: false,
        has_unread: true,
        latest_run: { run_id: 'run1', session_id: 's1', status, final_message_id: 10 },
        unread_runs: [],
      }
      await nextTick()
      expect(api.completed.value).toBe(false)
      expect(api.count.value).toBe(0)
      wrapper.unmount()
    }
  )
  it('shows successful completion while away even without another bubble', async () => {
    const { options, api, wrapper } = setup()
    api.update('one', { units: ['body'], pending: false })
    await nextTick()
    options.arrivedBottom.value = false
    await nextTick()
    options.generating.value = false
    await finish(options.activity)
    expect(api.count.value).toBe(0)
    expect(api.completed.value).toBe(true)
    wrapper.unmount()
  })
  it('rebases grouping and history hydration without counting old bubbles', async () => {
    const { options, api, wrapper } = setup()
    api.update('one', { units: ['merged'], pending: false })
    await nextTick()
    options.arrivedBottom.value = false
    await nextTick()
    options.displayPreference.value = true
    api.update('one', { units: ['tool:a', 'tool:b', 'body'], pending: false })
    await nextTick()
    expect(api.count.value).toBe(0)
    options.hydrating.value = true
    options.renderKeys.value.push('history')
    api.update('history', { units: ['body'], pending: false })
    await nextTick()
    options.hydrating.value = false
    await nextTick()
    expect(api.count.value).toBe(0)
    wrapper.unmount()
  })
})
