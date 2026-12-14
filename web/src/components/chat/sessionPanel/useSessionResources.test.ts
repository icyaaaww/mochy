import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h, inject, ref } from 'vue'
import { chatApiClient } from '@/shared/api/base'
import { backgroundTasksKey } from '@/features/chat/composables/backgroundTasks'
import { useChatStore } from '@/features/chat/stores/chatStore'
import type { Conversation, Message } from '@/features/chat'

const push = vi.fn()
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))
const cancelRun = vi.hoisted(() => vi.fn())
vi.mock('@/features/chat', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/chat')>()),
  cancelRun,
}))

import { useSessionResources } from './useSessionResources'
import { activity, agentCall, child, commandCall, monitor, reply, task } from './testSupport'

const messages = ref<Message[]>([])
const open = ref(false)
let state!: ReturnType<typeof useSessionResources>
let injected: unknown
function render() {
  const Child = defineComponent({
    setup() {
      injected = inject(backgroundTasksKey, undefined)
      return () => null
    },
  })
  return mount(
    defineComponent({
      setup() {
        state = useSessionResources({
          conversationId: ref('thread-1'),
          conversation: ref({ id: 'thread-1', treeId: 'tree-1' } as Conversation),
          messages,
          open,
        })
        return () => h(Child)
      },
    })
  )
}

let get: MockInstance<typeof chatApiClient.get>
beforeEach(() => {
  setActivePinia(createPinia())
  push.mockReset()
  open.value = false
  cancelRun.mockReset()
  messages.value = [reply([commandCall('c1', 't1', 'bun run build')]), reply([agentCall('a1')])]
  get = vi.spyOn(chatApiClient, 'get').mockResolvedValue({ data: { tasks: [task({ id: 't1' })] } })
  const store = useChatStore()
  store.conversations.push(child('s-child', 'a1', '查日志'))
  store.activities['s-child'] = activity(true)
})
afterEach(() => vi.restoreAllMocks())

describe('useSessionResources', () => {
  it('shows only calls through a selected map node even while the branch has older pages', async () => {
    const store = useChatStore()
    store.hasMoreMessages['thread-1'] = true
    messages.value = [reply([commandCall('c1', 't1', 'old')])]
    get.mockResolvedValue({
      data: {
        tasks: [
          task({ id: 't1', session_id: 'thread-1' }),
          task({ id: 'later', session_id: 'thread-1' }),
        ],
      },
    })
    const w = render()
    await flushPromises()
    expect(state.running.value.map((r) => r.key).sort()).toEqual([
      'agent:s-child',
      'task:later',
      'task:t1',
    ])
    store.showView({ sourceId: 'thread-1', anchor: 1, path: messages.value, messages: [] })
    await flushPromises()
    expect(state.running.value.map((r) => r.key)).toEqual(['task:t1'])
    expect(state.ended.value).toEqual([])
    w.unmount()
  })

  it.each(['background', 'foreground'])(
    'keeps the off-sidebar %s child stoppable across pages',
    async (mode) => {
      const store = useChatStore()
      store.hasMoreMessages['thread-1'] = true
      messages.value = []
      open.value = true
      const active = mode === 'background' ? 'current' : 'resumed'
      const old = task({ id: 'old', session_id: 'outside', tool: 'Agent', status: 'completed' })
      const current = task({ id: 'current', session_id: 'outside', tool: 'Agent', call_id: 'a2' })
      const agent = {
        session_id: 'outside',
        parent_session_id: 'thread-1',
        call_id: 'spawn',
        parent_run_id: 'later',
        started_at: old.started_at,
        active_id: active,
      }
      get.mockResolvedValue({
        data: {
          agents: [
            { ...agent, session_id: 'earlier', parent_run_id: 'first', active_id: 'unrelated' },
            agent,
            { ...agent, session_id: 'other', parent_session_id: 'sibling' },
          ],
          monitors: [],
          tasks: mode === 'background' ? [old, current] : [old],
        },
      })
      const post = vi
        .spyOn(chatApiClient, 'post')
        .mockResolvedValue({ data: { ...current, status: 'cancelled' } })
      const w = render()
      await flushPromises()
      expect(get).toHaveBeenCalledWith('/api/trees/tree-1/tasks?agents=1')
      const target = () => state.running.value.find((r) => r.sessionId === 'outside')!
      expect(target()).toMatchObject({
        activeId: active,
        taskId: mode === 'background' ? 'current' : undefined,
      })
      expect(state.running.value.some((r) => r.sessionId === 'other')).toBe(false)
      messages.value = [
        mode === 'background'
          ? reply([agentCall('spawn', {}, { taskId: 'old' })])
          : { ...reply([agentCall('spawn')]), replyRun: 'later' },
      ]
      store.hasMoreMessages['thread-1'] = false
      await flushPromises()
      expect(state.running.value.map((r) => r.key)).toEqual(['agent:outside'])
      await state.stop(target())
      if (mode === 'background') {
        expect(post).toHaveBeenCalledWith('/api/trees/tree-1/tasks/current/cancel')
        expect(cancelRun).not.toHaveBeenCalled()
      } else {
        expect(cancelRun).toHaveBeenCalledWith('outside', 'resumed')
        expect(post).not.toHaveBeenCalled()
      }
      w.unmount()
    }
  )

  it("lists the branch's running tasks and sub-agents from the live task list", async () => {
    render()
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/api/trees/tree-1/tasks')
    expect(state.running.value.map((r) => r.title)).toEqual(['查日志', 'bun run build'])
    expect(state.ended.value).toEqual([])
  })

  it('hands the same list to the tool cards below, fetched once', async () => {
    render()
    await flushPromises()
    expect(injected).toBeDefined()
    expect(get).toHaveBeenCalledTimes(1)
  })

  it('moves a sub-agent to the ended once its run ends', async () => {
    render()
    await flushPromises()
    useChatStore().activities['s-child'] = activity(false, 'succeeded')
    await flushPromises()
    expect(state.ended.value.map((r) => r.title)).toEqual(['查日志'])
  })

  it('stops a background task through its task, saying it is stopping meanwhile', async () => {
    let finish!: (value: unknown) => void
    const post = vi
      .spyOn(chatApiClient, 'post')
      .mockImplementation(() => new Promise((resolve) => (finish = resolve)))
    render()
    await flushPromises()
    const item = state.running.value.find((r) => r.kind === 'task')!
    void state.stop(item)
    await flushPromises()
    expect(post).toHaveBeenCalledWith('/api/trees/tree-1/tasks/t1/cancel')
    expect(state.running.value.find((r) => r.key === item.key)?.stopping).toBe(true)
    get.mockResolvedValue({ data: { tasks: [task({ id: 't1', status: 'cancelled' })] } })
    finish({ data: task({ id: 't1', status: 'cancelled' }) })
    await flushPromises()
    expect(state.ended.value.find((r) => r.key === item.key)?.detail).toBe('后台任务 · 已取消')
  })

  it("stops a sub-agent by cancelling its branch's run", async () => {
    cancelRun.mockResolvedValue({})
    render()
    await flushPromises()
    await state.stop(state.running.value.find((r) => r.kind === 'agent')!)
    expect(cancelRun).toHaveBeenCalledWith('s-child')
  })

  it('says when a stop failed and lets it be tried again', async () => {
    cancelRun.mockRejectedValueOnce(new Error('offline')).mockResolvedValue({})
    render()
    await flushPromises()
    const agent = () => state.running.value.find((r) => r.kind === 'agent')!
    await state.stop(agent())
    expect(agent()).toMatchObject({ stopping: false, detail: '停止失败，请重试' })
    await state.stop(agent())
    expect(cancelRun).toHaveBeenCalledTimes(2)
  })

  it('forgets a failed stop once the item ends on its own', async () => {
    cancelRun.mockRejectedValueOnce(new Error('offline'))
    render()
    await flushPromises()
    await state.stop(state.running.value.find((r) => r.kind === 'agent')!)
    useChatStore().activities['s-child'] = activity(false, 'succeeded')
    await flushPromises()
    expect(state.ended.value.find((r) => r.kind === 'agent')?.detail).toBe('子 Agent · 已完成')
  })

  it('a sub-agent stopped and later continued runs again, stoppable', async () => {
    cancelRun.mockResolvedValue({})
    render()
    await flushPromises()
    const agent = () =>
      [...state.running.value, ...state.ended.value].find((r) => r.kind === 'agent')!
    await state.stop(agent())
    useChatStore().activities['s-child'] = activity(false, 'cancelled')
    await flushPromises()
    useChatStore().activities['s-child'] = activity(true)
    await flushPromises()
    expect(agent()).toMatchObject({ running: true, stopping: false })
  })

  it("opens a sub-agent's conversation", async () => {
    render()
    await flushPromises()
    state.open(state.running.value.find((r) => r.kind === 'agent')!)
    expect(push).toHaveBeenCalledWith({ name: 'conversation', params: { id: 's-child' } })
  })

  describe('monitors', () => {
    // The task list and the monitor list answer on their own paths, each read a new list
    // as a real answer is.
    const serve = (monitors: ReturnType<typeof monitor>[]) =>
      get.mockImplementation(async (url: string) =>
        url.endsWith('/monitors') ? { data: { monitors: [...monitors] } } : { data: { tasks: [] } }
      )

    it('reads the tree’s monitors only while the panel is open', async () => {
      serve([monitor({ id: 'm1', description: 'CI 状态' })])
      render()
      await flushPromises()
      expect(get).not.toHaveBeenCalledWith('/api/trees/tree-1/monitors')
      expect(state.monitors.value.active).toEqual([])
      open.value = true
      await flushPromises()
      expect(get).toHaveBeenCalledWith('/api/trees/tree-1/monitors')
      expect(state.monitors.value.active.map((r) => r.title)).toEqual(['CI 状态'])
    })

    it('says it is cancelling until the monitor ends, then folds it away', async () => {
      serve([monitor({ id: 'm1' })])
      let finish!: (value: unknown) => void
      const post = vi
        .spyOn(chatApiClient, 'post')
        .mockImplementation(() => new Promise((resolve) => (finish = resolve)))
      open.value = true
      render()
      await flushPromises()
      void state.cancelMonitor(state.monitors.value.active[0]!)
      await flushPromises()
      expect(post).toHaveBeenCalledWith('/api/trees/tree-1/monitors/m1/cancel')
      expect(state.monitors.value.active[0]).toMatchObject({ stopping: true, detail: '正在取消…' })
      serve([monitor({ id: 'm1', status: 'cancelled' })])
      finish({ data: monitor({ id: 'm1', status: 'cancelled' }) })
      await flushPromises()
      expect(state.monitors.value.active).toEqual([])
      expect(state.monitors.value.ended[0]?.schedule).toContain('已取消')
    })

    it('says when a cancel failed and lets it be tried again', async () => {
      serve([monitor({ id: 'm1' })])
      const post = vi.spyOn(chatApiClient, 'post').mockRejectedValueOnce(new Error('offline'))
      open.value = true
      render()
      await flushPromises()
      await state.cancelMonitor(state.monitors.value.active[0]!)
      expect(state.monitors.value.active[0]).toMatchObject({
        stopping: false,
        cancelFailed: true,
        detail: '取消失败，请重试',
      })
      post.mockResolvedValue({ data: monitor({ id: 'm1', status: 'cancelled' }) })
      await state.cancelMonitor(state.monitors.value.active[0]!)
      expect(post).toHaveBeenCalledTimes(2)
    })

    it('drops a failed cancel’s note once the list is read again', async () => {
      serve([monitor({ id: 'm1' })])
      vi.spyOn(chatApiClient, 'post').mockRejectedValueOnce(new Error('offline'))
      open.value = true
      render()
      await flushPromises()
      await state.cancelMonitor(state.monitors.value.active[0]!)
      expect(state.monitors.value.active[0]?.cancelFailed).toBe(true)
      window.dispatchEvent(new Event('focus'))
      await flushPromises()
      expect(state.monitors.value.active[0]).toMatchObject({
        cancelFailed: false,
        detail: '无检查命令 · 已触发 0 次',
      })
    })
  })
})
