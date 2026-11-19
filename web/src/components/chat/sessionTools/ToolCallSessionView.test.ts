import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import ToolCallBubble from '../ToolCallBubble.vue'
import type { ToolCallState } from '@/features/chat/types'

const calls: {
  name: string
  title: string
  icon: string
  library: string
  args: NonNullable<ToolCallState['args']>
  result: object
  outcome: string
  detail: string
}[] = [
  {
    name: 'ListSessions',
    title: '列出会话',
    icon: 'layout-list',
    library: 'hugeicons',
    args: {},
    result: { pinnedSessions: [{ id: 'first', title: '发布', pinned: true }], sessions: [] },
    outcome: '1 个会话',
    detail: '发布',
  },
  {
    name: 'ReadSession',
    title: '读取会话',
    icon: 'book-open-text',
    library: 'hugeicons',
    args: { session_id: 'first' },
    result: {
      session: { title: '发布' },
      turns: [{ items: [{ type: 'assistant_message', text: '已完成测试' }] }],
    },
    outcome: '1 轮',
    detail: '已完成测试',
  },
  {
    name: 'SendMessage',
    title: '发送消息',
    icon: 'message-square',
    library: 'mingcute',
    args: { to: 'first', summary: '询问进度', message: '测试完成了吗？' },
    result: { success: true },
    outcome: '已排队',
    detail: '询问进度',
  },
]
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
describe('session tool bubbles', () => {
  it.each(calls)(
    'keeps the $name title and icon while disclosing details or raw data',
    async (c) => {
      const w = show({
        id: c.name,
        name: c.name,
        status: 'done',
        args: c.args,
        result: JSON.stringify(c.result),
      })
      try {
        expect(w.get(`[data-icon="${c.icon}"]`).attributes('data-icon-library')).toBe(c.library)
        const disclosure = w.get('[aria-label="展开工具详情"]')
        const details = () => w.get(`[id="${disclosure.attributes('aria-controls')}"]`)
        expect(disclosure.attributes('aria-expanded')).toBe('false')
        expect((details().element as HTMLElement).style.display).toBe('none')
        expect(
          w
            .findAll('span')
            .filter((span) => span.isVisible())
            .every((span) => span.text() !== c.detail)
        ).toBe(true)
        expect(w.findAll('span').some((span) => span.text() === c.title && span.isVisible())).toBe(
          true
        )
        expect(w.text()).toContain(c.outcome)
        await w.get('[aria-label="展开工具详情"]').trigger('click')
        expect(disclosure.attributes('aria-expanded')).toBe('true')
        expect((details().element as HTMLElement).style.display).not.toBe('none')
        expect(details().text()).toContain(c.detail)
        await w.get('[aria-label="查看原始数据"]').trigger('click')
        expect(w.text()).toContain(c.title)
        expect(w.find('[aria-label="查看易读视图"]').exists()).toBe(true)
      } finally {
        w.unmount()
      }
    }
  )
  it('reads a stored session result from its display preview', () => {
    const preview = JSON.stringify({ sessions: [{ id: 'first', title: '发布' }] })
    const w = show({
      id: 'l',
      name: 'ListSessions',
      status: 'done',
      result: 'Saved result',
      meta: { toolOutput: { original_bytes: 1024, saved_bytes: 1024, complete: true, preview } },
    })
    try {
      expect(w.text()).toContain('1 个会话')
    } finally {
      w.unmount()
    }
  })
  it('keeps the SendMessage title when a message has no summary or receipt', () => {
    const w = show({
      id: 's',
      name: 'SendMessage',
      status: 'running',
      args: { to: 'target', message: '正文第一行' },
    })
    try {
      expect(w.text()).toContain('发送消息')
      expect(w.text()).not.toContain('已排队')
      expect(w.find('[title="@target"]').exists()).toBe(true)
    } finally {
      w.unmount()
    }
  })
})
