import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { computed, ref, type Ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ToolCallBubble from './ToolCallBubble.vue'
import {
  backgroundTasksKey,
  type BackgroundTask,
} from '@/features/chat/composables/backgroundTasks'
import type { ToolCallState } from '@/features/chat/types'

const TASK = '7f3a9c2e-41d8-4b6e-9a0f-2c5d8e1b3a64'
const RECEIPT = `Command started in background with ID: ${TASK}. You will be notified when it completes. Use TaskStop to cancel.`

const makeTask = (
  status: BackgroundTask['status'],
  extra: Partial<BackgroundTask> = {}
): BackgroundTask => ({
  id: TASK,
  call_id: 'call',
  run_id: 'run',
  tool: 'exec_command',
  status,
  created_at: '2026-10-01T00:00:00Z',
  started_at: '2026-10-01T00:00:00Z',
  ...extra,
})

const backgroundCall = (
  name: string,
  args: Record<string, unknown>,
  meta: ToolCallState['meta'] = {}
): ToolCallState => ({
  id: 'call',
  name,
  args: JSON.stringify(args),
  status: 'done',
  result: RECEIPT,
  meta: { ...meta, backgroundTask: { task_id: TASK, status: 'running' } },
})

const command = backgroundCall('exec_command', {
  cmd: 'npm run build',
  description: '构建前端',
})

// CSS :empty ignores comments and zero-length text (Vue's fragment anchors); jsdom
// counts those anchors, browsers do not.
const isCssEmpty = (el: Element) =>
  [...el.childNodes].every(
    (node) =>
      node.nodeType === Node.COMMENT_NODE || (node.nodeType === Node.TEXT_NODE && !node.nodeValue)
  )

const mountBubble = (
  toolCall: ToolCallState,
  context?: { tasks: Ref<BackgroundTask[]>; cancel: (taskId: string) => Promise<void> }
) =>
  mount(ToolCallBubble, {
    props: { toolCall, expandDetails: true },
    global: {
      plugins: [createPinia()],
      provide: context
        ? {
            [backgroundTasksKey as symbol]: {
              ...context,
              running: computed(() => context.tasks.value.some((t) => t.status === 'running')),
            },
          }
        : {},
    },
  })

describe('ToolCallBubble in the background', () => {
  it('keeps the tool view with its input, without the task id or the receipt', () => {
    const wrapper = mountBubble(command, { tasks: ref([makeTask('running')]), cancel: vi.fn() })
    expect(wrapper.get('.tool-header').text()).toContain('构建前端')
    expect(wrapper.get('.tool-details').text()).toContain('npm run build')
    expect(wrapper.text()).not.toContain(TASK)
    expect(wrapper.text()).not.toContain('started in background')
    expect(wrapper.text()).not.toContain('等待输出')
  })

  it.each([
    [{ prompt: 'Review the change', description: 'Review' }, '子 Agent'],
    [{ prompt: 'Also check the tests', session_id: 'session_child' }, '发消息'],
  ])('shows the background failure once for the operation', async (args, label) => {
    const error = 'branch already has an active run'
    const call = backgroundCall('Agent', args)
    const tasks = ref([makeTask('running', { tool: 'Agent' })])
    const wrapper = mountBubble(call, { tasks, cancel: vi.fn() })
    expect(wrapper.text()).toContain(label)
    expect(wrapper.text()).not.toContain(error)
    tasks.value = [makeTask('failed', { tool: 'Agent', failure_reason: error })]
    await flushPromises()
    expect(wrapper.text()).toContain('失败')
    expect(wrapper.text()).toContain(error)
    expect(wrapper.text().split(error)).toHaveLength(2)
    wrapper.unmount()
  })

  it('stops from the header and keeps running until the task exits', async () => {
    const tasks = ref([makeTask('running')])
    let finish!: () => void
    const cancel = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve
        })
    )
    const wrapper = mountBubble(command, { tasks, cancel })
    const header = wrapper.get('.tool-header')
    expect(header.text()).toContain('后台运行中')
    expect(header.find('.background-layers-icon').exists()).toBe(true)
    const stop = header.get('[data-testid="background-tool"] button')
    await stop.trigger('click')
    expect(cancel).toHaveBeenCalledWith(TASK)
    expect(stop.attributes('disabled')).toBeDefined()
    expect(header.text()).not.toContain('已取消')
    tasks.value = [makeTask('cancelled')]
    finish()
    await flushPromises()
    await new Promise((resolve) => setTimeout(resolve, 200))
    expect(header.text()).toContain('已取消')
    expect(header.find('.background-layers-icon').exists()).toBe(true)
    expect(header.find('.background-layers-icon--animated').exists()).toBe(false)
    expect(header.find('.tool-status-tick').exists()).toBe(false)
    expect(header.find('[data-testid="background-tool"] button').exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows a requested stop as stopping, with no second stop', () => {
    const tasks = ref([makeTask('running', { cancel_requested_at: '2026-10-01T00:01:00Z' })])
    const wrapper = mountBubble(command, { tasks, cancel: vi.fn() })
    expect(wrapper.get('.tool-header').text()).toContain('正在停止')
    expect(wrapper.find('[data-testid="background-tool"] button').exists()).toBe(false)
  })

  it('reports a failed stop and lets it be retried', async () => {
    const cancel = vi.fn().mockRejectedValueOnce(new Error('network'))
    const wrapper = mountBubble(command, { tasks: ref([makeTask('running')]), cancel })
    await wrapper.get('[data-testid="background-tool"] button').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('停止失败，请重试')
    expect(
      wrapper.get('[data-testid="background-tool"] button').attributes('disabled')
    ).toBeUndefined()
  })

  it.each([
    ['completed', '已完成', 'done'],
    ['failed', '失败', 'error'],
    ['cancelled', '已取消', 'error'],
    ['timed_out', '已超时', 'error'],
    ['interrupted', '已中断', 'error'],
  ] as const)('restores %s from the task list', (status, label, indicator) => {
    const wrapper = mountBubble(command, { tasks: ref([makeTask(status)]), cancel: vi.fn() })
    const header = wrapper.get('.tool-header')
    expect(header.text()).toContain(label)
    expect(header.attributes('data-status')).toBe(indicator)
    expect(header.find('.background-layers-icon').exists()).toBe(true)
    expect(header.find('.background-layers-icon--animated').exists()).toBe(false)
    expect(header.find('.tool-status-tick').exists()).toBe(false)
    expect(header.find('[data-testid="background-tool"] button').exists()).toBe(false)
    expect(wrapper.text()).toContain('npm run build')
  })

  it('keeps the background icon when a live task completes', async () => {
    const tasks = ref([makeTask('running')])
    const wrapper = mountBubble(command, { tasks, cancel: vi.fn() })
    const header = wrapper.get('.tool-header')
    const icon = header.get('.background-layers-icon').element
    expect(header.get('.tool-status-slot').attributes('aria-label')).toBe('后台运行中')
    expect(header.find('.background-layers-icon--animated').exists()).toBe(true)

    tasks.value = [makeTask('completed')]
    await flushPromises()

    expect(header.attributes('data-status')).toBe('done')
    expect(header.get('.tool-status-slot').attributes('aria-label')).toBe('后台已完成')
    expect(header.get('.background-layers-icon').element).toBe(icon)
    expect(header.find('.background-layers-icon--animated').exists()).toBe(false)
    expect(header.find('.tool-status-tick').exists()).toBe(false)
    expect(header.find('[data-testid="background-tool"] button').exists()).toBe(false)
    wrapper.unmount()
  })

  it('stays running without a stop control where no task list is provided', () => {
    const wrapper = mountBubble(command)
    expect(wrapper.get('.tool-header').text()).toContain('后台运行中')
    expect(wrapper.find('.background-layers-icon').exists()).toBe(true)
    expect(wrapper.find('[data-testid="background-tool"] button').exists()).toBe(false)
  })

  it('names the page of a backgrounded fetch', () => {
    const call = backgroundCall('WebFetch', {
      url: 'https://example.com/slow-report',
      prompt: '总结这份报告',
    })
    const wrapper = mountBubble(call, { tasks: ref([makeTask('running')]), cancel: vi.fn() })
    expect(wrapper.get('.tool-header').text()).toContain('https://example.com/slow-report')
    expect(wrapper.get('.tool-details').text()).toContain('总结这份报告')
    expect(wrapper.text()).not.toContain('没有可显示')
  })

  it('does not count results a backgrounded search has not returned', () => {
    const call = backgroundCall('WebSearch', { query: 'vue 3.5 useTemplateRef' })
    const wrapper = mountBubble(call, { tasks: ref([makeTask('running')]), cancel: vi.fn() })
    expect(wrapper.get('.tool-header').text()).toContain('vue 3.5 useTemplateRef')
    expect(wrapper.text()).not.toContain('找到 0 条结果')
    expect(wrapper.text()).not.toContain('没有')
    expect(wrapper.find('[aria-label="展开工具详情"]').exists()).toBe(false)
    // A backgrounded search without domain filters mounts no empty details shell.
    expect(wrapper.find('[data-tool-details]').exists()).toBe(false)
  })

  it('keeps the domains a backgrounded search is limited to', () => {
    const call = backgroundCall('WebSearch', { query: 'vue', allowed_domains: ['vuejs.org'] })
    const wrapper = mountBubble(call, { tasks: ref([makeTask('running')]), cancel: vi.fn() })
    expect(wrapper.get('.tool-details').text()).toContain('vuejs')
    expect(isCssEmpty(wrapper.get('.tool-details').element)).toBe(false)
  })

  it('drops the progress a transfer had when it moved to the background', () => {
    const call = backgroundCall(
      'cloud_pull',
      { path: 'docs/' },
      { progress: { done: 3, total: 8, bytes: 1_200_000, total_bytes: 3_400_000 } }
    )
    const wrapper = mountBubble(call, { tasks: ref([makeTask('running')]), cancel: vi.fn() })
    expect(wrapper.get('.tool-header').text()).toContain('docs/')
    expect(wrapper.find('[role="progressbar"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('%')
  })

  // Its own progress stopped at the handoff; the task list carries the rounds after.
  it("counts a backgrounded sub-agent's steps from its task as the list refreshes", async () => {
    const call = backgroundCall(
      'Agent',
      { description: 'Audit doc', prompt: 'Find errors' },
      { progress: { done: 0, total: 0, bytes: 0, total_bytes: 0, round: 2 } }
    )
    const tasks = ref([makeTask('running', { tool: 'Agent' })])
    const wrapper = mountBubble(call, { tasks, cancel: vi.fn() })
    const header = () => wrapper.get('.tool-header').text()
    expect(header()).toContain('第 1 步')
    tasks.value = [makeTask('running', { tool: 'Agent', rounds: 40 })]
    await flushPromises()
    expect(header()).toContain('第 41 步')
    expect(header()).toContain('后台运行中')
    tasks.value = [makeTask('completed', { tool: 'Agent', rounds: 48 })]
    await flushPromises()
    expect(header()).not.toContain('步')
    expect(header()).toContain('已完成')
  })

  it('keeps a background failure visible when an unrecognized raw tool card expands', async () => {
    const call = backgroundCall('custom_plugin', { job: 'index' })
    const tasks = ref([
      makeTask('failed', { tool: 'custom_plugin', failure_reason: 'worker exited 137' }),
    ])
    const wrapper = mount(ToolCallBubble, {
      attachTo: document.body,
      props: { toolCall: call, autoDetails: 'collapsed' },
      global: {
        plugins: [createPinia()],
        provide: {
          [backgroundTasksKey as symbol]: {
            tasks,
            cancel: vi.fn(),
            running: computed(() => tasks.value.some((t) => t.status === 'running')),
          },
        },
      },
    })
    try {
      expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
      expect(wrapper.findAll('[role="alert"]').map((row) => row.text())).toEqual([
        'worker exited 137',
      ])
      expect(wrapper.get('[role="alert"]').isVisible()).toBe(true)

      await wrapper.get('[aria-label="展开工具详情"]').trigger('click')
      expect(wrapper.findAll('[role="alert"]').map((row) => row.text())).toEqual([
        'worker exited 137',
      ])
      expect(wrapper.get('[role="alert"]').isVisible()).toBe(true)
    } finally {
      wrapper.unmount()
    }
  })
})

it('shows later session work without changing the returned foreground result', async () => {
  const call: ToolCallState = {
    id: 'first',
    name: 'Agent',
    status: 'done',
    args: JSON.stringify({ prompt: 'work', session_id: 'child-session' }),
    result: '<result>first answer</result>',
    meta: { subagent: { status: 'max_iterations', background_work_pending: true } },
  }
  const tasks = ref<BackgroundTask[]>([])
  const wrapper = mountBubble(call, { tasks, cancel: vi.fn() })
  expect(wrapper.text()).toContain('本轮结束时仍有后台工作')
  tasks.value = [
    makeTask('running', {
      id: 'next-run',
      tool: 'Agent',
      session_id: 'child-session',
      call_id: '',
    }),
  ]
  await flushPromises()
  expect(wrapper.text()).toContain('子代理继续运行中')
  expect(wrapper.text()).toContain('步数上限')
  expect(wrapper.text()).toContain('first answer')
  expect(call.status).toBe('done')
  tasks.value = []
  await flushPromises()
  expect(wrapper.text()).not.toContain('子代理继续运行中')
  wrapper.unmount()
})
