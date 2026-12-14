import { mount, type VueWrapper } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it } from 'vitest'
import ToolCallBubble from './ToolCallBubble.vue'
import ToolCallFileGroupBubble, { type FileGroupKind } from './ToolCallFileGroupBubble.vue'
import type { ToolCallState } from '@/features/chat/types'
import type { ToolAutoDetails } from './useToolAutoDisclosure'

const groups: [string, FileGroupKind][] = [
  ['Read', 'read'],
  ['Write', 'write'],
  ['Edit', 'edit'],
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

function mountGroup(kind: FileGroupKind, toolCalls: ToolCallState[], autoDetails: ToolAutoDetails) {
  setActivePinia(createPinia())
  const wrapper = mount(ToolCallFileGroupBubble, {
    props: { kind, toolCalls, autoDetails },
    attachTo: document.body,
  })
  mounted = wrapper
  return wrapper
}

const errorRows = (wrapper: Pick<VueWrapper, 'findAll'>) =>
  wrapper.findAll('[role="alert"]').filter((row) => row.isVisible())

describe.each(groups)('%s group failures', (name, kind) => {
  const calls = () => [
    file(name, 'f1'),
    file(name, 'f2', { status: 'error', error: '权限不足', result: undefined }),
  ]

  it('shows the failure once while collapsed and once when expanded, with an error lamp', async () => {
    const wrapper = mountGroup(kind, calls(), 'collapsed')
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
    expect(wrapper.get('[role="img"]').attributes('aria-label')).toBe('失败')
    expect(wrapper.get('.tool-details').isVisible()).toBe(false)
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['权限不足'])

    await wrapper.get('[aria-expanded]').trigger('click')
    expect(wrapper.get('.tool-details').isVisible()).toBe(true)
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['权限不足'])
  })

  // The backend turns a tool error into an {error} result; the call itself ends done.
  it('lights the error lamp and shows an {error} result once across collapse and expand', async () => {
    const failed = file(name, 'f2', { result: JSON.stringify({ error: '权限不足' }) })
    const wrapper = mountGroup(kind, [file(name, 'f1'), failed], 'collapsed')
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
    expect(wrapper.get('.tool-details').isVisible()).toBe(false)
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['权限不足'])

    await wrapper.get('[aria-expanded]').trigger('click')
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['权限不足'])
  })

  it('has a done lamp and no failure row when every call succeeded', () => {
    const wrapper = mountGroup(kind, [file(name, 'f1'), file(name, 'f2')], 'collapsed')
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('done')
    expect(errorRows(wrapper)).toHaveLength(0)
  })
})

describe('file group raw fallback and externalized output', () => {
  it('shows the failure bar collapsed and expanded even when a group falls back to raw views', async () => {
    const wrapper = mountGroup(
      'read',
      [
        // Missing file_path forces buildFriendlyToolView to return null -> raw group fallback.
        { id: 'r1', name: 'Read', status: 'done', args: {}, result: 'unexpected' },
        file('Read', 'r2', { status: 'error', error: '权限不足', result: undefined }),
      ],
      'collapsed'
    )
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['权限不足'])

    await wrapper.get('[aria-expanded]').trigger('click')
    expect(wrapper.get('.tool-details').isVisible()).toBe(true)
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['权限不足'])
  })

  it('shows the saved badge while collapsed and ToolOutputNotice once a grouped Read opens', async () => {
    const toolOutput = {
      path: '/tmp/tool-results/r2.txt',
      environment_id: 'sandbox-1',
      original_bytes: 50000,
      saved_bytes: 50000,
      complete: true,
      preview: '1\tconst preview = 1',
    }
    const wrapper = mountGroup(
      'read',
      [file('Read', 'r1'), file('Read', 'r2', { result: 'truncated', meta: { toolOutput } })],
      'collapsed'
    )
    expect(wrapper.get('.tool-header').text()).toContain('已转存')
    expect(wrapper.text()).not.toContain('完整结果已保存')

    await wrapper.get('[aria-expanded]').trigger('click')
    expect(wrapper.get('.tool-header').text()).not.toContain('已转存')
    expect(wrapper.text()).toContain('完整结果已保存')
    expect(wrapper.text()).toContain('const preview = 1')
  })
})

describe('a lone failed Read', () => {
  it('shows a collapsed error strip with an error lamp and expands to the full callout once', async () => {
    setActivePinia(createPinia())
    const wrapper = mount(ToolCallBubble, {
      props: { toolCall: file('Read', 'r1', { result: JSON.stringify({ error: '文件不存在' }) }) },
      attachTo: document.body,
    })
    mounted = wrapper
    expect(wrapper.get('[data-status]').attributes('data-status')).toBe('error')
    expect(wrapper.get('[data-status]').text()).toContain('r1.ts')
    expect(wrapper.find('[data-tool-details]').exists()).toBe(false)
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['文件不存在'])

    const toggle = wrapper.get('[aria-label="展开工具详情"]')
    expect(toggle.attributes('aria-controls')).toBe(wrapper.get('[role="alert"]').attributes('id'))
    await toggle.trigger('click')
    expect(wrapper.find('[data-tool-details]').exists()).toBe(false)
    expect(wrapper.findAll('[role="alert"]')).toHaveLength(1)
    expect(errorRows(wrapper).map((row) => row.text())).toEqual(['文件不存在'])
  })
})
