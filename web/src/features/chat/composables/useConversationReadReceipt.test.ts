import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { effectScope, nextTick, ref } from 'vue'
import { useConversationReadReceipt } from './useConversationReadReceipt'
import { markRunsRead } from '../api/activityApi'
import { useChatStore } from '../stores/chatStore'
import type { ConversationActivity } from '@/features/chat/wire'
import type { Message } from '../types'
vi.mock('../api/activityApi', () => ({ markRunsRead: vi.fn() }))
function setup(overrides: { atBottom?: boolean; live?: boolean } = {}) {
  const scope = effectScope()
  const options = {
    conversationId: ref('tree'),
    sessionId: ref('branch'),
    activity: ref<ConversationActivity>({
      version: 1,
      running: false,
      has_unread: true,
      unread_runs: [
        { run_id: 'run', session_id: 'branch', final_message_id: 10, status: 'succeeded' },
      ],
    }),
    arrivedBottom: ref(overrides.atBottom ?? false),
    generating: ref(false),
    enabled: ref(true),
    hydrating: ref(false),
    messages: ref<Message[]>([
      { id: 'm', dbId: 10, content: 'done', role: 'assistant', timestamp: 1 } as Message,
    ]),
    bubblesPending: ref(false),
    renderPending: ref(false),
  }
  if (overrides.live) {
    options.generating.value = true
    const message = options.messages.value[0]
    if (message) message.dbId = undefined
    options.activity.value = {
      version: 1,
      running: true,
      has_unread: false,
      unread_runs: [],
      active_run: { run_id: 'run', session_id: 'branch', status: 'running', final_message_id: 0 },
    }
  }
  scope.run(() => useConversationReadReceipt(options))
  return { scope, options }
}
beforeEach(() => {
  vi.useFakeTimers()
  vi.mocked(markRunsRead).mockReset().mockResolvedValue(undefined)
  Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
})
afterEach(() => vi.useRealTimers())
describe('read receipt lifecycle', () => {
  it.each(['dispose', 'switch'] as const)(
    'does not schedule retries from a stale request after %s',
    async (action) => {
      let reject!: (error: Error) => void
      vi.mocked(markRunsRead).mockImplementation(
        () =>
          new Promise((_, fail) => {
            reject = fail
          })
      )
      const { scope, options } = setup()
      options.arrivedBottom.value = true
      await nextTick()
      await vi.advanceTimersByTimeAsync(300)
      expect(markRunsRead).toHaveBeenCalledTimes(1)
      if (action === 'dispose') scope.stop()
      else {
        options.sessionId.value = 'old'
        await nextTick()
      }
      reject(new Error('disconnected'))
      await vi.advanceTimersByTimeAsync(5000)
      expect(markRunsRead).toHaveBeenCalledTimes(1)
      expect(vi.getTimerCount()).toBe(0)
      scope.stop()
    }
  )
  it('retries failures only while the displayed result remains readable', async () => {
    vi.mocked(markRunsRead).mockRejectedValueOnce(new Error('offline')).mockResolvedValue(undefined)
    const { scope, options } = setup()
    options.arrivedBottom.value = true
    await nextTick()
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).toHaveBeenCalledTimes(1)
    options.arrivedBottom.value = false
    await nextTick()
    await vi.advanceTimersByTimeAsync(3000)
    expect(markRunsRead).toHaveBeenCalledTimes(1)
    options.arrivedBottom.value = true
    await nextTick()
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).toHaveBeenCalledTimes(2)
    scope.stop()
  })
})

async function finishLive(options: ReturnType<typeof setup>['options'], notify = true) {
  options.generating.value = false
  options.activity.value = {
    version: 2,
    running: false,
    has_unread: notify,
    latest_run: { run_id: 'run', session_id: 'branch', status: 'succeeded', final_message_id: 10 },
    unread_runs: notify
      ? [{ run_id: 'run', session_id: 'branch', status: 'succeeded', final_message_id: 10 }]
      : [],
  }
  await nextTick()
  await vi.advanceTimersByTimeAsync(300)
}

describe('watching a live run to the bottom', () => {
  it('acknowledges auto-followed output without waiting for database message IDs', async () => {
    const { scope, options } = setup({ live: true, atBottom: true })
    await finishLive(options)
    expect(markRunsRead).toHaveBeenCalledExactlyOnceWith('tree', ['run'])
    scope.stop()
  })
  it('acknowledges only after manually reaching the bottom after completion', async () => {
    const { scope, options } = setup({ live: true })
    await finishLive(options)
    expect(markRunsRead).not.toHaveBeenCalled()
    options.arrivedBottom.value = true
    await nextTick()
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).toHaveBeenCalledExactlyOnceWith('tree', ['run'])
    scope.stop()
  })
  it('remembers having seen the completed output when the unread notification arrives late', async () => {
    const { scope, options } = setup({ live: true, atBottom: true })
    await finishLive(options, false)
    options.arrivedBottom.value = false
    await finishLive(options)
    expect(markRunsRead).toHaveBeenCalledExactlyOnceWith('tree', ['run'])
    scope.stop()
  })
  it.each(['bubblesPending', 'renderPending'] as const)('waits until %s clears', async (key) => {
    const { scope, options } = setup({ live: true, atBottom: true })
    options[key].value = true
    await finishLive(options)
    expect(markRunsRead).not.toHaveBeenCalled()
    options[key].value = false
    await nextTick()
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).toHaveBeenCalledExactlyOnceWith('tree', ['run'])
    scope.stop()
  })
  it.each(['page', 'conversation'] as const)(
    'does not use live proof after leaving the %s',
    async (kind) => {
      const { scope, options } = setup({ live: true, atBottom: true })
      if (kind === 'page') {
        Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
        document.dispatchEvent(new Event('visibilitychange'))
        Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
        document.dispatchEvent(new Event('visibilitychange'))
      } else {
        options.enabled.value = false
        options.enabled.value = true
      }
      await finishLive(options)
      expect(markRunsRead).not.toHaveBeenCalled()
      // The existing persisted-history proof still works when the final message loads.
      const message = options.messages.value[0]
      if (message) message.dbId = 10
      await nextTick()
      await vi.advanceTimersByTimeAsync(300)
      expect(markRunsRead).toHaveBeenCalledExactlyOnceWith('tree', ['run'])
      scope.stop()
    }
  )
  it('does not acknowledge older unread runs whose final messages are not loaded', async () => {
    const { scope, options } = setup({ live: true, atBottom: true })
    await finishLive(options, false)
    options.activity.value.unread_runs = [
      { run_id: 'old-run', session_id: 'branch', status: 'succeeded', final_message_id: 5 },
      { run_id: 'run', session_id: 'branch', status: 'succeeded', final_message_id: 10 },
      { run_id: 'other-branch', session_id: 'other', status: 'succeeded', final_message_id: 0 },
    ]
    await nextTick()
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).toHaveBeenCalledExactlyOnceWith('tree', ['run'])
    scope.stop()
  })
  it('sends a receipt for a history view that mounts already at the bottom', async () => {
    const { scope } = setup({ atBottom: true })
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).toHaveBeenCalledExactlyOnceWith('tree', ['run'])
    scope.stop()
  })
  it('sends the resolved treeId (not branch conversationId) to markRunsRead', async () => {
    const scope = effectScope()
    scope.run(() =>
      useConversationReadReceipt({
        conversationId: ref('branch-1'),
        treeId: ref('tree-99'),
        sessionId: ref('branch-1'),
        activity: ref<ConversationActivity>({
          version: 1,
          running: false,
          has_unread: true,
          unread_runs: [
            { run_id: 'run-x', session_id: 'branch-1', final_message_id: 10, status: 'succeeded' },
          ],
        }),
        arrivedBottom: ref(true),
        generating: ref(false),
        enabled: ref(true),
        hydrating: ref(false),
        messages: ref<Message[]>([
          { id: 'm', dbId: 10, content: 'done', role: 'assistant', timestamp: 1 } as Message,
        ]),
        bubblesPending: ref(false),
        renderPending: ref(false),
      })
    )
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).toHaveBeenCalledExactlyOnceWith('tree-99', ['run-x'])
    scope.stop()
  })

  it('resolves treeId from chatStore.recordBranchTree before conversations are populated', async () => {
    setActivePinia(createPinia())
    const store = useChatStore()
    store.recordBranchTree('branch-fork', 'tree-backfilled')
    const scope = effectScope()
    scope.run(() =>
      useConversationReadReceipt({
        conversationId: ref('branch-fork'),
        sessionId: ref('branch-fork'),
        activity: ref<ConversationActivity>({
          version: 1,
          running: false,
          has_unread: true,
          unread_runs: [
            {
              run_id: 'run-fork',
              session_id: 'branch-fork',
              final_message_id: 10,
              status: 'succeeded',
            },
          ],
        }),
        arrivedBottom: ref(true),
        generating: ref(false),
        enabled: ref(true),
        hydrating: ref(false),
        messages: ref<Message[]>([
          { id: 'm', dbId: 10, content: 'done', role: 'assistant', timestamp: 1 } as Message,
        ]),
        bubblesPending: ref(false),
        renderPending: ref(false),
      })
    )
    await vi.advanceTimersByTimeAsync(300)
    expect(markRunsRead).toHaveBeenCalledExactlyOnceWith('tree-backfilled', ['run-fork'])
    scope.stop()
    setActivePinia(undefined)
  })
})
