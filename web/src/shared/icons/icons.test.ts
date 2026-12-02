import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { h, type Component } from 'vue'
import * as icons from './index'
import { CheckSquare, MessageSquare, Search, Send, X } from './index'

describe('application icons', () => {
  it('preserves sizing, attributes, classes and events through the Hugeicons adapter', async () => {
    const onClick = vi.fn()
    const wrapper = mount(Search, {
      props: { size: 16, color: '#6056f0' },
      attrs: { class: 'h-4 w-4', 'aria-label': '搜索', onClick },
    })
    expect(wrapper.element.tagName.toLowerCase()).toBe('svg')
    expect(wrapper.attributes()).toMatchObject({
      width: '16',
      height: '16',
      color: '#6056f0',
      'aria-label': '搜索',
      'data-icon-library': 'hugeicons',
    })
    expect(wrapper.attributes('aria-hidden')).toBeUndefined()
    expect(wrapper.classes()).toContain('w-4')
    expect(wrapper.get('path').attributes('stroke-width')).toBe('1.5')
    await wrapper.trigger('click')
    expect(onClick).toHaveBeenCalledTimes(1)
    await wrapper.setProps({ size: 20 })
    expect(wrapper.attributes('width')).toBe('20')
  })

  it('retains explicit stroke overrides used by existing controls', () => {
    const wrapper = mount(X, { props: { size: 16, strokeWidth: 2 } })
    expect(wrapper.attributes('aria-hidden')).toBe('true')
    expect(wrapper.get('path').attributes('stroke-width')).toBe('2')
  })

  it('keeps the conversation size and stroke stable when switching its artwork', async () => {
    const wrapper = mount(MessageSquare, { props: { size: 14 }, attrs: { class: 'h-3.5 w-3.5' } })
    expect(wrapper.attributes()).toMatchObject({
      width: '14',
      height: '14',
      'data-icon-library': 'mingcute',
    })
    expect(wrapper.get('path').attributes('stroke-width')).toBe('1.5')
    expect(wrapper.classes()).toContain('w-3.5')
    await wrapper.setProps({ filled: true })
    expect(wrapper.attributes('width')).toBe('14')
    expect(wrapper.get('path').attributes()).toMatchObject({
      fill: 'currentColor',
      'fill-rule': 'evenodd',
      'stroke-width': '1.5',
    })
  })

  it('uses Phosphor Regular for send even with an inherited different weight', () => {
    const wrapper = mount(Send, {
      props: { size: 16 },
      global: { provide: { weight: 'fill' } },
    })
    expect(wrapper.attributes()).toMatchObject({
      width: '16',
      height: '16',
      viewBox: '0 0 256 256',
      'data-icon-library': 'phosphor',
    })
    expect(wrapper.get('path').attributes('d')).toContain('M227.32,28.68')
  })

  it('draws the selection box in the Hugeicons stroke and lets callers add animated pieces', () => {
    const wrapper = mount(CheckSquare, {
      props: { size: 16 },
      slots: { default: () => h('path', { class: 'mark', d: 'M8.5 10L12 13.5L21 3.5' }) },
    })
    expect(wrapper.attributes()).toMatchObject({
      width: '16',
      'stroke-width': '1.5',
      'stroke-linecap': 'round',
      'data-icon-library': 'hugeicons',
    })
    expect(wrapper.findAll('path')).toHaveLength(2)
    expect(wrapper.find('path.mark').exists()).toBe(true)
  })

  it('draws the quote mark as the Hugeicons opening quote, never a glyph', () => {
    const wrapper = mount(icons.Quote, { props: { size: 16 } })
    expect(wrapper.element.tagName.toLowerCase()).toBe('svg')
    expect(wrapper.attributes('data-icon-library')).toBe('hugeicons')
    expect(wrapper.text()).toBe('')
  })

  it('exports no Lucide icon', () => {
    expect('Bot' in icons).toBe(false)
    for (const icon of Object.values(icons)) {
      const wrapper = mount(icon as Component, { props: { size: 16 } })
      expect(wrapper.attributes('data-icon-library')).not.toBe('lucide')
      expect(wrapper.classes().some((c) => c.startsWith('lucide'))).toBe(false)
    }
  })
})
