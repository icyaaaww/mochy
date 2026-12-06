import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import ToolCallBubble from '../ToolCallBubble.vue'
import type { ToolCallState } from '@/features/chat/types'

function show(toolCall: ToolCallState) {
  return mount(ToolCallBubble, {
    attachTo: document.body,
    props: { toolCall, autoDetails: 'collapsed' },
    global: {
      plugins: [createPinia()],
      stubs: { ToolCallDetailsTransition: { template: '<slot />' } },
    },
  })
}

const calls = [
  {
    name: 'Monitor',
    title: '创建 Monitor',
    args: { description: 'CI 状态', prompt: '修复失败的任务', interval_ms: 600_000 },
    result: {
      task_id: 'm0123456789abcdef0123456789abcdef',
      next_fire_at: '2026-12-05T06:32:00Z',
      expires_at: '2026-12-12T06:22:00Z',
    },
    header: 'CI 状态',
    outcome: '每 10 分钟',
    detail: '修复失败的任务',
  },
  {
    name: 'MonitorList',
    title: '查看 Monitor',
    args: {},
    result: { monitors: [{ task_id: 'm1', description: '部署', status: 'expired', fires: 3 }] },
    header: '',
    outcome: '1 个',
    detail: '已过期 · 已触发 3 次',
  },
  {
    name: 'MonitorOutput',
    title: '查看 Monitor 输出',
    args: { task_id: 'm1', from: 1460 },
    result: { task_id: 'm1', from: 1460, to: 1470, text: 'ERROR one\n' },
    header: '',
    outcome: '字节 1460–1470',
    detail: 'ERROR one',
  },
]

describe('Monitor tool bubbles', () => {
  it.each(calls)('shows $name with its eye, title and outcome, details on demand', async (c) => {
    const w = show({
      id: c.name,
      name: c.name,
      status: 'done',
      args: c.args,
      result: JSON.stringify(c.result),
    })
    try {
      expect(w.find('[data-icon="eye"]').exists()).toBe(true)
      expect(w.text()).toContain(c.title)
      expect(w.text()).toContain(c.header)
      expect(w.text()).toContain(c.outcome)
      const disclosure = w.get('[aria-label="展开工具详情"]')
      const details = () => w.get(`[id="${disclosure.attributes('aria-controls')}"]`)
      expect((details().element as HTMLElement).style.display).toBe('none')
      await disclosure.trigger('click')
      expect(details().text()).toContain(c.detail)
      expect(w.find('[aria-label="查看原始数据"]').exists()).toBe(false)
    } finally {
      w.unmount()
    }
  })

  it('shows a refused create on its own card with the reason', async () => {
    const w = show({
      id: 'refused',
      name: 'Monitor',
      status: 'done',
      args: { description: 'CI 状态', prompt: 'p', interval_ms: 1000 },
      result: JSON.stringify({ error: 'interval_ms must be at least 1m' }),
    })
    try {
      expect(w.text()).toContain('创建 Monitor')
      expect(w.text()).toContain('interval_ms must be at least 1m')
    } finally {
      w.unmount()
    }
  })
})
