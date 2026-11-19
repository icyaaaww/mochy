import { mount } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import EnterLeaveGroup from './EnterLeaveGroup'

function setup(initial: string[]) {
  const items = ref(initial)
  const leaving: Array<[HTMLElement, () => void]> = []
  const hooks = {
    beforeEnter: vi.fn(),
    enter: vi.fn(),
    // Two parameters: Vue waits for done only from a hook that declares it.
    leave: (el: Element, done: () => void) => void leaving.push([el as HTMLElement, done]),
  }
  const wrapper = mount(
    defineComponent({
      setup: () => () =>
        h(
          EnterLeaveGroup,
          {
            class: 'list',
            onBeforeEnter: hooks.beforeEnter,
            onEnter: hooks.enter,
            onLeave: hooks.leave,
          },
          () => items.value.map((id) => h('div', { key: id, 'data-id': id }, id))
        ),
    }),
    { attachTo: document.body }
  )
  const ids = () => wrapper.findAll('[data-id]').map((row) => row.attributes('data-id'))
  return { wrapper, items, hooks, leaving, ids }
}

describe('EnterLeaveGroup', () => {
  it('renders its rows in a div carrying its class, without playing enter on mount', () => {
    const s = setup(['a', 'b'])
    expect(s.wrapper.get('.list').element.tagName).toBe('DIV')
    expect(s.ids()).toEqual(['a', 'b'])
    expect(s.hooks.enter).not.toHaveBeenCalled()
    s.wrapper.unmount()
  })

  it('plays enter for a row added later', async () => {
    const s = setup(['a'])
    s.items.value = ['a', 'b']
    await nextTick()
    expect(s.hooks.beforeEnter).toHaveBeenCalledOnce()
    expect(s.hooks.enter).toHaveBeenCalledOnce()
    expect((s.hooks.enter.mock.calls[0]![0] as HTMLElement).dataset.id).toBe('b')
    s.wrapper.unmount()
  })

  it('keeps a removed row in place until its leave finishes', async () => {
    const s = setup(['a', 'b', 'c'])
    s.items.value = ['a', 'c']
    await nextTick()
    expect(s.leaving).toHaveLength(1)
    const [el, done] = s.leaving[0]!
    expect(el.dataset.id).toBe('b')
    expect(s.ids()).toEqual(['a', 'b', 'c'])
    done()
    expect(s.ids()).toEqual(['a', 'c'])
    s.wrapper.unmount()
  })

  it('does not read styles when its rows only re-render', async () => {
    const s = setup(['a', 'b'])
    const style = vi.spyOn(window, 'getComputedStyle')
    s.items.value = ['a', 'b']
    s.items.value = [...s.items.value]
    await nextTick()
    expect(style).not.toHaveBeenCalled()
    style.mockRestore()
    s.wrapper.unmount()
  })
})
