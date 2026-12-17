import { mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import ThinkingLadderField from './ThinkingLadderField.vue'

let wrapper: VueWrapper | undefined
beforeEach(() => {
  HTMLElement.prototype.setPointerCapture = vi.fn()
})
afterEach(() => wrapper?.unmount())

const claude = ['low', 'medium', 'high', 'xhigh', 'max']
function mountField(
  props: Partial<{
    modelValue: string[] | null
    official: string[] | null
  }> = {}
) {
  wrapper = mount(ThinkingLadderField, {
    attachTo: document.body,
    props: {
      official: claude,
      modelValue: null,
      'onUpdate:modelValue': (modelValue: string[] | null) => wrapper!.setProps({ modelValue }),
      ...props,
    },
  })
  return wrapper
}
const marks = (w: VueWrapper) => {
  // Rendered in creation order; read back in ladder order by each tier's place.
  const tiers = w.findAll('[data-testid="ladder-tier"]').map((t) => ({
    word: t.attributes('data-word') ?? '',
    at: Number((t.element as HTMLElement).style.getPropertyValue('--notch')),
  }))
  return tiers.sort((a, b) => a.at - b.at).map((t) => t.word)
}
const titleText = (w: VueWrapper) => w.get('#ladder-title').text()
const value = (w: VueWrapper) => (w.props() as { modelValue: string[] | null }).modelValue
const buttonByText = (w: VueWrapper, text: string) =>
  w.findAll('button').find((b) => b.text().trim() === text)
const studs = (w: VueWrapper) => w.findAll('button[aria-pressed]')

describe('ThinkingLadderField', () => {
  it('follows the default ladder with a 默认配置 chip and no vendor name', () => {
    const w = mountField()
    expect(marks(w)).toEqual(claude)
    expect(titleText(w)).toContain('默认配置')
    expect(titleText(w)).not.toContain('官方')
    expect(buttonByText(w, '恢复默认')).toBeUndefined()
  })

  it('shows 默认配置 for any model following its official ladder', () => {
    const w = mountField({ official: ['off', 'high'] })
    expect(titleText(w)).toContain('默认配置')
  })

  it('selects nothing at first: no level is pressed', () => {
    const w = mountField()
    expect(w.findAll('button[aria-pressed="true"]')).toHaveLength(0)
    expect(w.text()).toContain('选择一档以修改或删除')
  })

  it('any edit makes it the user’s own, and 恢复默认 goes back to null', async () => {
    const w = mountField()
    await buttonByText(w, '添加一档')!.trigger('click')
    expect(value(w)).toEqual(['minimal', ...claude])
    expect(titleText(w)).toContain('自定义')
    await buttonByText(w, '恢复默认')!.trigger('click')
    expect(value(w)).toBeNull()
    expect(titleText(w)).toContain('默认配置')
  })

  it('adds a level at its superset place and makes it the current one', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    await buttonByText(w, '添加一档')!.trigger('click')
    expect(value(w)).toEqual(['off', 'minimal', 'low', 'high'])
    expect(w.get('button[aria-pressed="true"]').attributes('aria-label')).toContain('minimal')
  })

  it('renames in place by the visible pencil; auto is refused', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    await studs(w)[2]!.trigger('click')
    await w.get('button[aria-label^="重命名"]').trigger('click')
    const input = w.get('input[aria-label$="的取值"]')
    await input.setValue('auto')
    expect(w.get('[data-testid="ladder-sub"]').text()).toContain('保留值')
    await input.setValue('Deep')
    await input.trigger('keydown', { key: 'Enter' })
    // Lower-cased, as the server takes it.
    expect(value(w)).toEqual(['off', 'low', 'deep'])
  })

  it('moves a level with the visible arrows, never past off', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    await studs(w)[2]!.trigger('click')
    await w.get('button[aria-label$="左移"]').trigger('click')
    expect(value(w)).toEqual(['off', 'high', 'low'])
    await w.get('button[aria-label$="左移"]').trigger('click')
    expect(value(w)).toEqual(['off', 'high', 'low'])
  })

  it('off is fixed first: no move or rename; added back at the left', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    await studs(w)[0]!.trigger('click')
    expect(w.find('button[aria-label^="重命名"]').exists()).toBe(false)
    expect(w.find('button[aria-label$="左移"]').exists()).toBe(false)
    await w.get('button[aria-label^="删除第"]').trigger('click')
    expect(value(w)).toEqual(['low', 'high'])
    await buttonByText(w, '添加 off')!.trigger('click')
    expect(value(w)).toEqual(['off', 'low', 'high'])
  })

  it('keeps at least two levels and at most ten', async () => {
    const w = mountField({ modelValue: ['low', 'high'] })
    await studs(w)[0]!.trigger('click')
    expect(w.get('button[aria-label^="删除第"]').attributes('disabled')).toBeDefined()
    await w.setProps({ modelValue: Array.from({ length: 10 }, (_, i) => `l${i}`) })
    expect(buttonByText(w, '添加一档')!.attributes('disabled')).toBeDefined()
  })

  it('a new model starts from the superset; a built-in ID offers 恢复默认', async () => {
    const superset = ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']
    const w = mountField({
      modelValue: [...superset],
      official: null,
    })
    expect(marks(w)).toEqual(superset)
    expect(titleText(w)).toContain('自定义')
    expect(buttonByText(w, '恢复默认')).toBeUndefined()
    await w.setProps({ official: claude })
    expect(buttonByText(w, '恢复默认')).toBeDefined()
  })

  it('a model with no ladder at all offers to make one', async () => {
    const w = mountField({ official: null })
    expect(w.text()).toContain('暂无可选档位')
    await buttonByText(w, '自定义档位')!.trigger('click')
    expect(value(w)).toEqual(['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'])
  })

  it('edits a copy: the ladder it was given stays as it was', async () => {
    const given = ['off', 'low', 'high']
    const w = mountField({ modelValue: given })
    await buttonByText(w, '添加一档')!.trigger('click')
    await studs(w)[2]!.trigger('click')
    await w.get('button[aria-label$="右移"]').trigger('click')
    expect(value(w)).not.toBe(given)
    expect(given).toEqual(['off', 'low', 'high'])
  })

  it('a moved level keeps its stud; a ladder from outside gets new ones', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    const tierOf = (word: string) =>
      w.findAll('[data-testid="ladder-tier"]').find((t) => t.attributes('data-word') === word)!
        .element
    const low = tierOf('low')
    await studs(w)[1]!.trigger('click')
    await w.get('button[aria-label$="右移"]').trigger('click')
    expect(marks(w)).toEqual(['off', 'high', 'low'])
    expect(tierOf('low')).toBe(low)
    await w.setProps({ modelValue: ['off', 'low', 'max'] })
    expect(marks(w)).toEqual(['off', 'low', 'max'])
    expect(tierOf('low')).not.toBe(low)
  })

  it('reports whether it can be saved', async () => {
    const w = mountField({ modelValue: ['low', 'high'] })
    const valid = () => (w.vm as unknown as { valid: () => boolean }).valid()
    expect(valid()).toBe(true)
    await w.setProps({ modelValue: ['low', 'low'] })
    expect(valid()).toBe(false)
  })
})
