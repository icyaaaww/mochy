import { mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { describe, expect, it } from 'vitest'
import ToolCallBubble from './ToolCallBubble.vue'
import ToolCallSkillView from './ToolCallSkillView.vue'
import type { FriendlySkillView } from './toolCallFriendly'

function view(overrides: Partial<FriendlySkillView> = {}): FriendlySkillView {
  return {
    kind: 'skill',
    displayName: '启用技能',
    name: 'pdf',
    directory: '/skills/pdf',
    resources: ['scripts/fill.py', 'reference.md'],
    hasResult: true,
    hasBundle: true,
    ...overrides,
  }
}

const mountView = (skill: FriendlySkillView) => mount(ToolCallSkillView, { props: { skill } })

describe('ToolCallSkillView', () => {
  it('shows the skill directory and its files', () => {
    const wrapper = mountView(view())
    expect(wrapper.text()).toContain('/skills/pdf')
    expect(wrapper.findAll('li').map((row) => row.text())).toEqual([
      'scripts/fill.py',
      'reference.md',
    ])
  })

  it('caps the files and counts the rest', () => {
    const resources = Array.from({ length: 11 }, (_, i) => `f${i}.md`)
    const wrapper = mountView(view({ resources }))
    expect(wrapper.findAll('li')).toHaveLength(9)
    expect(wrapper.text()).toContain('还有 3 个文件')
  })
})

describe('ToolCallBubble activate_skill', () => {
  const mountBubble = (result?: string) =>
    mount(ToolCallBubble, {
      props: {
        toolCall: {
          id: 's1',
          name: 'activate_skill',
          args: { name: 'pdf' },
          status: result === undefined ? 'running' : 'done',
          ...(result === undefined ? {} : { result }),
        },
      },
      global: { plugins: [createPinia()] },
    })

  it('names the skill on one line while it loads', () => {
    const wrapper = mountBubble()
    expect(wrapper.get('.tool-header').text()).toContain('启用技能')
    expect(wrapper.get('.tool-header').text()).toContain('pdf')
    expect(wrapper.get('.tool-header').find('[data-icon="zap"]').exists()).toBe(true)
    expect(wrapper.find('.tool-disclosure').exists()).toBe(false)
  })

  it('keeps an instruction-only skill on one line', () => {
    const wrapper = mountBubble('<skill_content name="pdf">\nBe brief.\n</skill_content>')
    expect(wrapper.find('.tool-disclosure').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('Be brief.')
  })

  it('offers the bundled files behind a disclosure', () => {
    const wrapper = mountBubble(
      '<skill_content name="pdf">\nUse it.\n\nSkill directory: /skills/pdf\nRelative paths in this skill are relative to the skill directory.\n</skill_content>'
    )
    expect(wrapper.find('.tool-disclosure').exists()).toBe(true)
  })

  it('keeps a failed activation on one line above its error', () => {
    const wrapper = mountBubble(JSON.stringify({ error: 'skill "x" not found' }))
    expect(wrapper.get('.tool-header').text()).toContain('启用技能')
    expect(wrapper.find('.tool-disclosure').exists()).toBe(false)
    expect(wrapper.get('.bg-destructive\\/10').text()).toBe('skill "x" not found')
  })
})
