import { mount } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref } from 'vue'
import { afterEach, describe, expect, it } from 'vitest'
import Collapse from './Collapse.vue'

// jsdom runs no CSS transitions: a running rows transition is faked through
// getAnimations, its end through a transitionend event.
let rowsMoving = false
Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
  configurable: true,
  value: () => (rowsMoving ? [{ transitionProperty: 'grid-template-rows' }] : []),
})
afterEach(() => {
  rowsMoving = false
  document.body.innerHTML = ''
})

function setup(options: { lazy?: boolean; open?: boolean } = {}) {
  const open = ref(options.open ?? false)
  const hold = ref('A')
  const wrapper = mount(
    defineComponent({
      setup: () => () =>
        h(
          Collapse,
          { open: open.value, lazy: options.lazy, hold: hold.value },
          { default: ({ held }: { held: string }) => h('p', { class: 'content' }, held) }
        ),
    }),
    { attachTo: document.body }
  )
  const root = () => wrapper.find('.grid')
  const end = async (propertyName = 'grid-template-rows') => {
    const event = new Event('transitionend') as TransitionEvent
    Object.defineProperty(event, 'propertyName', { value: propertyName })
    root().element.dispatchEvent(event)
    await nextTick()
  }
  return { wrapper, open, hold, root, end, content: () => wrapper.find('.content') }
}

describe('Collapse', () => {
  it('opens and closes on grid rows, inert while closed', async () => {
    const { open, root } = setup()
    expect(root().classes()).toContain('grid-rows-[0fr]')
    expect(root().attributes('inert')).toBeDefined()
    open.value = true
    await nextTick()
    expect(root().classes()).toContain('grid-rows-[1fr]')
    expect(root().attributes('inert')).toBeUndefined()
  })

  it('keeps eager content mounted while closed', () => {
    const { content } = setup()
    expect(content().exists()).toBe(true)
  })

  it('mounts lazy content only once opened', async () => {
    const { open, content } = setup({ lazy: true })
    expect(content().exists()).toBe(false)
    open.value = true
    await nextTick()
    expect(content().exists()).toBe(true)
  })

  it('keeps lazy content while it closes, until the rows transition ends', async () => {
    const { open, content, end } = setup({ lazy: true, open: true })
    rowsMoving = true
    open.value = false
    await nextTick()
    expect(content().exists()).toBe(true)
    // Another property ending does not settle it.
    await end('opacity')
    expect(content().exists()).toBe(true)
    await end()
    expect(content().exists()).toBe(false)
  })

  it('unmounts lazy content at once when nothing moves (reduced motion)', async () => {
    const { open, content } = setup({ lazy: true, open: true })
    open.value = false
    await nextTick()
    await nextTick()
    expect(content().exists()).toBe(false)
  })

  it('reopened while closing, keeps its content when the reversed transition ends', async () => {
    const { open, content, end } = setup({ lazy: true, open: true })
    rowsMoving = true
    open.value = false
    await nextTick()
    open.value = true
    await nextTick()
    await end()
    expect(content().exists()).toBe(true)
  })

  it('shows the data it had when last open while it closes', async () => {
    const { open, hold, content } = setup({ lazy: true, open: true })
    rowsMoving = true
    expect(content().text()).toBe('A')
    // Another target's data arrives as this one closes (editing B instead of A).
    open.value = false
    hold.value = 'B'
    await nextTick()
    expect(content().text()).toBe('A')
    open.value = true
    await nextTick()
    expect(content().text()).toBe('B')
  })
})
