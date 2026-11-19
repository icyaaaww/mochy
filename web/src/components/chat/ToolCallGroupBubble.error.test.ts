import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it } from 'vitest'
import type { Component } from 'vue'
import ToolCallBubble from './ToolCallBubble.vue'
import ToolCallEditGroupBubble from './ToolCallEditGroupBubble.vue'
import ToolCallReadGroupBubble from './ToolCallReadGroupBubble.vue'
import ToolCallWriteGroupBubble from './ToolCallWriteGroupBubble.vue'
import type { ToolCallState } from '@/features/chat/types'
import type { ToolAutoDetails } from './useToolAutoDisclosure'

const groups: [string, Component][] = [
  ['Read', ToolCallReadGroupBubble],
  ['Write', ToolCallWriteGroupBubble],
  ['Edit', ToolCallEditGroupBubble],
]

const file = (name: string, id: string, overrides: Partial<ToolCallState> = {}): ToolCallState => ({
  id,
  name,
  status: 'done',
  args: { file_path: `/workspace/${id}.ts`, content: 'x', old_string: 'a', new_string: 'b' },
  result: 'ok',
  ...overrides,
})

let mounted: { unmount: () => void } | undefined
afterEach(() => mounted?.unmount())

function mountGroup(group: Component, toolCalls: ToolCallState[], autoDetails: ToolAutoDetails) {
  setActivePinia(createPinia())
  const wrapper = mount(group, { props: { toolCalls, autoDetails }, attachTo: document.body })
  mounted = wrapper
  return wrapper
}

// An open edit pane also shows its removed lines on red; those are not failures.
const errorRows = (wrapper: ReturnType<typeof mountGroup>) =>
  wrapper.findAll('.bg-destructive\\/10:not([data-diff])').filter((row) => row.isVisible())

describe.each(groups)('%s group failures', (name, group) => {
  const calls = () => [
    file(name, 'f1'),
    file(name, 'f2', { status: 'error', error: '权限不足', result: undefined }),
  ]

  it('shows the failure while the group is collapsed', () => {
    const wrapper = mountGroup(group, calls(), 'collapsed')
    expect(wrapper.get('.tool-details').isVisible()).toBe(false)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['权限不足'])
  })

  it('shows the failure once, not twice, when the group is expanded', async () => {
    const wrapper = mountGroup(group, calls(), 'collapsed')
    await wrapper.get('[aria-expanded]').trigger('click')
    expect(wrapper.get('.tool-details').isVisible()).toBe(true)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['权限不足'])
  })

  // The backend turns a tool error into an {error} result; the call itself ends done.
  it('shows a failure the backend reported as an {error} result while collapsed', () => {
    const failed = file(name, 'f2', { result: JSON.stringify({ error: '权限不足' }) })
    const wrapper = mountGroup(group, [file(name, 'f1'), failed], 'collapsed')
    expect(wrapper.get('.tool-details').isVisible()).toBe(false)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['权限不足'])
  })

  it('has no failure row when every call succeeded', () => {
    const wrapper = mountGroup(group, [file(name, 'f1'), file(name, 'f2')], 'collapsed')
    expect(errorRows(wrapper)).toHaveLength(0)
  })
})

describe('a lone failed Read', () => {
  it('keeps its file view and shows the {error} result under it', () => {
    setActivePinia(createPinia())
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: file('Read', 'r1', { result: JSON.stringify({ error: '文件不存在' }) }) },
      attachTo: document.body,
    })
    mounted = wrapper
    expect(wrapper.find('.tool-raw-content').exists()).toBe(false)
    expect(wrapper.get('.tool-header').text()).toContain('r1.ts')
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['文件不存在'])
  })
})
