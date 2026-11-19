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
import { activity, agentCall, child, commandCall, reply, task } from './testSupport'

const messages = ref<Message[]>([])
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
  cancelRun.mockReset()
  messages.value = [reply([commandCall('c1', 't1', 'bun run build')]), reply([agentCall('a1')])]
  get = vi.spyOn(chatApiClient, 'get').mockResolvedValue({ data: { tasks: [task({ id: 't1' })] } })
  const store = useChatStore()
  store.conversations.push(child('s-child', 'a1', '查日志'))
  store.activities['s-child'] = activity(true)
})
afterEach(() => vi.restoreAllMocks())

describe('useSessionResources', () => {
  it("lists the branch's running tasks and sub-agents from the live task list", async () => {
    render()
    await flushPromises()
    expect(get).toHaveBeenCalledWith('/api/v1/sessions/thread-1/tasks')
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
    expect(post).toHaveBeenCalledWith('/api/v1/sessions/thread-1/tasks/t1/cancel')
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
})
