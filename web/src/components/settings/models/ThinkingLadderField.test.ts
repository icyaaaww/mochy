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
    modelId: string
    creating: boolean
  }> = {}
) {
  wrapper = mount(ThinkingLadderField, {
    attachTo: document.body,
    props: {
      modelId: 'claude-opus-5-5',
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
  const tiers = w.findAll('.ladder-tier').map((t) => ({
    word: t.get('.ladder-mark').text(),
    at: Number((t.element as HTMLElement).style.getPropertyValue('--notch')),
  }))
  return tiers.sort((a, b) => a.at - b.at).map((t) => t.word)
}
const head = (w: VueWrapper) => w.get('.ms-group-head').text()
const value = (w: VueWrapper) => (w.props() as { modelValue: string[] | null }).modelValue
const link = (w: VueWrapper, text: string) =>
  w.findAll('button.ms-link').find((b) => b.text().includes(text))

describe('ThinkingLadderField', () => {
  it('follows the official ladder by default, tagged with its family', () => {
    const w = mountField()
    expect(marks(w)).toEqual(claude)
    expect(head(w)).toContain('官方 · Claude')
    expect(link(w, '恢复官方')).toBeUndefined()
  })

  it('says 官方 alone for a family it cannot name', () => {
    const w = mountField({ modelId: 'acme-1', official: ['off', 'high'] })
    expect(w.get('.ms-chip').text()).toBe('官方')
  })

  it('selects nothing at first: no level is the current one', () => {
    const w = mountField()
    expect(w.findAll('.ladder-tier.is-current')).toHaveLength(0)
    expect(w.text()).toContain('选择一档以修改或删除')
  })

  it('any edit makes it the user’s own, and 恢复官方 goes back to null', async () => {
    const w = mountField()
    await link(w, '添加一档')!.trigger('click')
    expect(value(w)).toEqual(['minimal', ...claude])
    expect(head(w)).toContain('自定义')
    await link(w, '恢复官方')!.trigger('click')
    expect(value(w)).toBeNull()
    expect(head(w)).toContain('官方 · Claude')
  })

  it('adds a level at its superset place and makes it the current one', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    await link(w, '添加一档')!.trigger('click')
    expect(value(w)).toEqual(['off', 'minimal', 'low', 'high'])
    expect(w.get('.ladder-tier.is-current .ladder-mark').text()).toBe('minimal')
  })

  it('renames in place by the visible pencil; auto is refused', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    await w.findAll('.ladder-stud')[2]!.trigger('click')
    await w.get('button[aria-label^="重命名"]').trigger('click')
    const input = w.get('.ladder-name-input')
    await input.setValue('auto')
    expect(w.get('.ladder-sub').text()).toContain('保留值')
    await input.setValue('Deep')
    await input.trigger('keydown', { key: 'Enter' })
    // Lower-cased, as the server takes it.
    expect(value(w)).toEqual(['off', 'low', 'deep'])
  })

  it('moves a level with the visible arrows, never past off', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    await w.findAll('.ladder-stud')[2]!.trigger('click')
    await w.get('button[aria-label$="左移"]').trigger('click')
    expect(value(w)).toEqual(['off', 'high', 'low'])
    await w.get('button[aria-label$="左移"]').trigger('click')
    expect(value(w)).toEqual(['off', 'high', 'low'])
  })

  it('off is fixed first: no move or rename; added back at the left', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    await w.findAll('.ladder-stud')[0]!.trigger('click')
    expect(w.find('button[aria-label^="重命名"]').exists()).toBe(false)
    expect(w.find('button[aria-label$="左移"]').exists()).toBe(false)
    await w.get('button[aria-label^="删除第"]').trigger('click')
    expect(value(w)).toEqual(['low', 'high'])
    await link(w, '添加 off')!.trigger('click')
    expect(value(w)).toEqual(['off', 'low', 'high'])
  })

  it('keeps at least two levels and at most ten', async () => {
    const w = mountField({ modelValue: ['low', 'high'] })
    await w.findAll('.ladder-stud')[0]!.trigger('click')
    expect(w.get('button[aria-label^="删除第"]').attributes('disabled')).toBeDefined()
    await w.setProps({ modelValue: Array.from({ length: 10 }, (_, i) => `l${i}`) })
    expect(link(w, '添加一档')!.attributes('disabled')).toBeDefined()
  })

  it('a new model starts from the superset; a built-in ID offers its official ladder', async () => {
    const superset = ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']
    const w = mountField({
      creating: true,
      modelValue: [...superset],
      official: null,
      modelId: 'x',
    })
    expect(marks(w)).toEqual(superset)
    expect(head(w)).toContain('自定义')
    expect(link(w, '官方档位')).toBeUndefined()
    await w.setProps({ modelId: 'claude-haiku-5-5', official: claude })
    expect(link(w, '改用 Claude 官方档位')).toBeDefined()
  })

  it('a model with no ladder at all offers to make one', async () => {
    const w = mountField({ official: null, modelId: 'acme-1' })
    expect(w.text()).toContain('暂无可选档位')
    await w
      .findAll('button')
      .find((b) => b.text().includes('自定义档位'))!
      .trigger('click')
    expect(value(w)).toEqual(['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'])
  })

  it('edits a copy: the ladder it was given stays as it was', async () => {
    const given = ['off', 'low', 'high']
    const w = mountField({ modelValue: given })
    await link(w, '添加一档')!.trigger('click')
    await w.findAll('.ladder-stud')[2]!.trigger('click')
    await w.get('button[aria-label$="右移"]').trigger('click')
    expect(value(w)).not.toBe(given)
    expect(given).toEqual(['off', 'low', 'high'])
  })

  it('a moved level keeps its stud; a ladder from outside gets new ones', async () => {
    const w = mountField({ modelValue: ['off', 'low', 'high'] })
    const studOf = (word: string) =>
      w.findAll('.ladder-tier').find((t) => t.get('.ladder-mark').text() === word)!.element
    const low = studOf('low')
    await w.findAll('.ladder-stud')[1]!.trigger('click')
    await w.get('button[aria-label$="右移"]').trigger('click')
    expect(marks(w)).toEqual(['off', 'high', 'low'])
    expect(studOf('low')).toBe(low)
    await w.setProps({ modelValue: ['off', 'low', 'max'] })
    expect(marks(w)).toEqual(['off', 'low', 'max'])
    expect(studOf('low')).not.toBe(low)
  })

  it('reports whether it can be saved', async () => {
    const w = mountField({ modelValue: ['low', 'high'] })
    const valid = () => (w.vm as unknown as { valid: () => boolean }).valid()
    expect(valid()).toBe(true)
    await w.setProps({ modelValue: ['low', 'low'] })
    expect(valid()).toBe(false)
  })
})
