import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import ToolCallBubble from './ToolCallBubble.vue'
import type { ToolCallState } from '@/features/chat/types'

const mountBubble = (toolCall: Omit<ToolCallState, 'id'>) =>
  mount(ToolCallBubble, {
    props: { toolCall: { id: 't1', ...toolCall }, expandDetails: true },
    global: { plugins: [createPinia()] },
  })

describe('ToolCallBubble cloud_tree', () => {
  it('names the cloud path in the header', () => {
    const wrapper = mountBubble({ name: 'cloud_tree', args: { path: 'docs' }, status: 'running' })
    expect(wrapper.get('.tool-header').text()).toContain('查看云端文件')
    expect(wrapper.get('.tool-header').text()).toContain('云端/docs')
  })

  it('lists entries with sizes and totals the space', () => {
    const wrapper = mountBubble({
      name: 'cloud_tree',
      args: {},
      status: 'done',
      result:
        'space:/\n├── docs/\n│   └── plan.md  (2.4 KB)\n└── a.png  (1.2 MB)\n\n2 files, 1.2 MB total',
    })
    const details = wrapper.get('.tool-details').text()
    expect(details).toContain('plan.md')
    expect(details).toContain('2.4 KB')
    expect(details).toContain('2 个文件 · 1.2 MB')
    expect(details).not.toContain('├──')
  })

  it('shows a failed listing as its error, not as an empty list', () => {
    const wrapper = mountBubble({
      name: 'cloud_tree',
      args: {},
      status: 'done',
      result: JSON.stringify({ error: 'list cloud files: denied' }),
    })
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
    expect(wrapper.get('[role="alert"]').text()).toBe('list cloud files: denied')
    expect(wrapper.get('.tool-details').text()).not.toContain('共')
  })
})

describe('ToolCallBubble TaskStop', () => {
  const taskId = '7c9e6679-7425-40de-944b-e07fc1f90ae7'

  it('names the task by its short id before the result', () => {
    const wrapper = mountBubble({ name: 'TaskStop', args: { task_id: taskId }, status: 'running' })
    const header = wrapper.get('.tool-header')
    expect(header.text()).toContain('停止后台任务')
    expect(header.text()).toContain('7c9e6679')
    expect(header.text()).not.toContain(taskId)
    expect(header.find('[data-icon="square"]').exists()).toBe(true)
  })

  it('names the stopped tool and its outcome on one line', () => {
    const wrapper = mountBubble({
      name: 'TaskStop',
      args: { task_id: taskId },
      status: 'done',
      result: JSON.stringify({ id: taskId, tool: 'Bash', status: 'cancelled' }),
    })
    expect(wrapper.get('.tool-header').text()).toContain('Bash · 已取消')
    expect(wrapper.find('.tool-friendly--single-line').exists()).toBe(true)
  })

  it('tells a cancellation that is still taking effect', () => {
    const wrapper = mountBubble({
      name: 'TaskStop',
      args: { task_id: taskId },
      status: 'done',
      result: JSON.stringify({
        id: taskId,
        tool: 'Bash',
        status: 'running',
        cancel_requested_at: '2026-08-01T10:00:00Z',
      }),
    })
    expect(wrapper.get('.tool-header').text()).toContain('Bash · 正在停止')
  })

  it.each([
    ['cancelled', '已取消'],
    ['done', '已结束（已完成）'],
    ['expired', '已结束（已过期）'],
    ['check_failing', '已结束（检查连续失败）'],
    ['environment_gone', '已结束（环境已不可用）'],
    ['branch_deleted', '已结束（对话已删除）'],
    ['failed', '已结束（失败）'],
    ['exited', '已结束（命令已退出）'],
  ])('names how a stopped monitor stands, an earlier end as such (%s)', (status, label) => {
    const id = 'm0123456789abcdef0123456789abcdef'
    const wrapper = mountBubble({
      name: 'TaskStop',
      args: { task_id: id },
      status: 'done',
      result: JSON.stringify({ id, tool: 'Monitor', status }),
    })
    expect(wrapper.get('.tool-header').text()).toContain(`Monitor · ${label}`)
  })

  it('shows a status it has no label for as it came', () => {
    const wrapper = mountBubble({
      name: 'TaskStop',
      args: { task_id: taskId },
      status: 'done',
      result: JSON.stringify({ id: taskId, tool: 'Bash', status: 'paused' }),
    })
    expect(wrapper.get('.tool-header').text()).toContain('Bash · paused')
  })

  it('keeps a failure on its header above the error', () => {
    const wrapper = mountBubble({
      name: 'TaskStop',
      args: { task_id: taskId },
      status: 'done',
      result: JSON.stringify({ error: 'background task not found' }),
    })
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
    expect(wrapper.get('.tool-header').text()).toContain('7c9e6679')
    expect(wrapper.find('.tool-disclosure').exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toBe('background task not found')
  })
})

describe('ToolCallBubble {error} results', () => {
  const failure = (wrapper: ReturnType<typeof mountBubble>) => wrapper.findAll('[role="alert"]')

  it('shows a command error once, in the error box', () => {
    const wrapper = mountBubble({
      name: 'exec_command',
      args: { cmd: 'ls' },
      status: 'done',
      result: JSON.stringify({ error: 'sandbox unavailable' }),
    })
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
    expect(failure(wrapper)).toHaveLength(1)
    expect(wrapper.text().split('sandbox unavailable')).toHaveLength(2)
  })

  it('leaves a result with other fields to its view', () => {
    const wrapper = mountBubble({
      name: 'TaskStop',
      args: {},
      status: 'done',
      result: JSON.stringify({ id: 'x', status: 'failed', error: 'exit 1' }),
    })
    expect(failure(wrapper)).toHaveLength(0)
  })

  it('shows the transport error over a friendly view', () => {
    const wrapper = mountBubble({
      name: 'activate_skill',
      args: { name: 'pdf' },
      status: 'error',
      error: 'stream closed',
    })
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
    expect(failure(wrapper).map((box) => box.text())).toEqual(['stream closed'])
  })

  it('shows a single visible error strip when collapsed and expands once without duplicating', async () => {
    const wrapper = mount(ToolCallBubble, {
      attachTo: document.body,
      props: {
        toolCall: {
          id: 't-opt2',
          name: 'exec_command',
          args: { cmd: 'ls' },
          status: 'done',
          result: JSON.stringify({ error: 'sandbox unavailable' }),
        },
      },
      global: { plugins: [createPinia()] },
    })
    try {
      expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
      expect(failure(wrapper)).toHaveLength(1)
      expect(failure(wrapper)[0]?.isVisible()).toBe(true)
      expect(failure(wrapper)[0]?.text()).toBe('sandbox unavailable')
      await wrapper.get('[aria-label="展开工具详情"]').trigger('click')
      expect(failure(wrapper)).toHaveLength(1)
      expect(failure(wrapper)[0]?.isVisible()).toBe(true)
    } finally {
      wrapper.unmount()
    }
  })

  it('shows a collapsed error strip for an unrecognized failed tool and keeps it visible when raw details open', async () => {
    const wrapper = mount(ToolCallBubble, {
      attachTo: document.body,
      props: {
        autoDetails: 'collapsed',
        toolCall: {
          id: 't-unknown-err',
          name: 'custom_plugin',
          args: '{}',
          status: 'done',
          result: JSON.stringify({ error: 'plugin rejected request' }),
        },
      },
      global: { plugins: [createPinia()] },
    })
    try {
      expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
      expect(failure(wrapper).map((box) => box.text())).toEqual(['plugin rejected request'])
      await wrapper.get('[aria-label="展开工具详情"]').trigger('click')
      expect(failure(wrapper).map((box) => box.text())).toEqual(['plugin rejected request'])
      expect(failure(wrapper)[0]?.isVisible()).toBe(true)
    } finally {
      wrapper.unmount()
    }
  })
})
