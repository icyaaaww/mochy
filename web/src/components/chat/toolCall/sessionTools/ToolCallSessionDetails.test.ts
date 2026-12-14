import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import ToolCallSessionDetails from './ToolCallSessionDetails.vue'
import { buildSessionToolView } from './sessionToolView'

function show(tool: string, args: object, result: object = {}) {
  const view = buildSessionToolView(tool, args, result)
  if (!view) throw new Error(`Unknown session tool: ${tool}`)
  return mount(ToolCallSessionDetails, {
    attachTo: document.body,
    props: { view },
    global: { stubs: { ToolCallDetailsTransition: { inheritAttrs: false, template: '<slot />' } } },
  })
}

describe('session tool details', () => {
  it('puts the pin after the session name and leaves unpinned rows unmarked', () => {
    const w = show(
      'ListSessions',
      {},
      {
        pinnedSessions: [{ id: 'first', title: '发布', pinned: true }],
        sessions: [{ id: 'second', title: '测试' }],
      }
    )
    try {
      const rows = w.findAll('li')
      expect(rows.map((row) => row.text())).toEqual(['发布', '测试'])
      const [pinned, unpinned] = rows
      if (!pinned || !unpinned) throw new Error('Expected two sessions')
      expect(pinned.get('[aria-label="置顶"]').attributes('data-icon')).toBe('pin')
      expect(pinned.element.lastElementChild?.lastElementChild?.getAttribute('aria-label')).toBe(
        '置顶'
      )
      expect(unpinned.find('[aria-label="置顶"]').exists()).toBe(false)
    } finally {
      w.unmount()
    }
  })
  it('uses assistant and user icons followed by colons', () => {
    const w = show(
      'ReadSession',
      {},
      {
        turns: [
          { items: [{ type: 'assistant_message', text: '完成' }] },
          { items: [{ type: 'user_message', text: '开始' }] },
        ],
      }
    )
    try {
      for (const role of ['助手', '用户']) {
        const label = w.get(`[aria-label="${role}"]`)
        expect(label.find('svg').exists()).toBe(true)
        expect(label.text()).toBe('：')
      }
      expect(w.get('[aria-label="用户"] svg').attributes('data-icon')).toBe('user')
    } finally {
      w.unmount()
    }
  })
  it.each([undefined, '', '  \n '])('shows the body without an empty summary (%j)', (summary) => {
    const w = show('SendMessage', { to: 'target', summary, message: '完整正文' })
    try {
      expect(w.text()).not.toContain('摘要')
      expect(w.findAll('span').some((span) => span.text() === '完整正文' && span.isVisible())).toBe(
        true
      )
      expect(w.find('button').exists()).toBe(false)
    } finally {
      w.unmount()
    }
  })
  it('folds the body with a summary and lets the reader expand and collapse it', async () => {
    const w = show('SendMessage', { to: 'target', summary: '简短摘要', message: '完整正文' })
    try {
      const button = w.get('button')
      const body = w.get(`[id="${button.attributes('aria-controls')}"]`)
      expect(button.attributes('aria-expanded')).toBe('false')
      expect(body.isVisible()).toBe(false)
      expect(w.text()).toContain('简短摘要')
      await button.trigger('click')
      expect(button.attributes('aria-expanded')).toBe('true')
      expect(body.isVisible()).toBe(true)
      expect(body.text()).toBe('完整正文')
      await button.trigger('click')
      expect(body.isVisible()).toBe(false)
    } finally {
      w.unmount()
    }
  })
  it('folds a long summary-less SendMessage body and expands it on click', async () => {
    const longBody = ['line 1', 'line 2', 'line 3', 'line 4', 'line 5'].join('\n')
    const w = show('SendMessage', { to: 'target', message: longBody })
    try {
      const toggle = w.get('[aria-label="展开全部内容"]')
      expect(toggle.attributes('aria-expanded')).toBe('false')
      await toggle.trigger('click')
      expect(w.get('[aria-label="收起内容"]').attributes('aria-expanded')).toBe('true')
    } finally {
      w.unmount()
    }
  })
})
