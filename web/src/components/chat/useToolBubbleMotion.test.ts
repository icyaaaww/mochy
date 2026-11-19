import { mount } from '@vue/test-utils'
import { defineComponent, h, inject, nextTick } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import {
  toolBubbleMotionKey,
  toolDetailsTargetWidths,
  useToolBubbleMotion,
} from './useToolBubbleMotion'

// Requirement: a tool's details opening while its arguments stream, and its result
// landing before the pane has opened, leave the shell as wide as the result needs —
// not the width the pane was first measured at.

let now = 0
let pending: FrameRequestCallback[] = []
const frame = () => {
  now += 1000 / 60
  const run = pending
  pending = []
  for (const cb of run) cb(now)
}
beforeEach(() => {
  now = 0
  pending = []
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => pending.push(cb))
  vi.stubGlobal('cancelAnimationFrame', () => {
    pending = []
  })
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

// jsdom has no layout: a shrink-to-fit shell as wide as its pane plus padding, a pane
// as wide as an inline width says or else as its content.
function mountShell() {
  let begin: ((element: HTMLElement) => () => void) | undefined
  const Pane = defineComponent({
    setup() {
      begin = inject(toolBubbleMotionKey)
      return () => h('div', { class: 'tool-details', 'data-tool-details-motion': 'enter' })
    },
  })
  const wrapper = mount(
    defineComponent({
      setup() {
        useToolBubbleMotion()
        return () => h('div', { class: 'ai-bubble' }, [h(Pane)])
      },
    }),
    { attachTo: document.body }
  )
  const bubble = wrapper.element as HTMLElement
  const pane = bubble.querySelector<HTMLElement>('.tool-details')!
  const content = { width: 150 }
  const PADDING = 34
  const real = window.getComputedStyle
  vi.spyOn(window, 'getComputedStyle').mockImplementation((el, pseudo) => {
    const style = real(el, pseudo)
    const paneWidth = () => parseFloat(pane.style.width) || content.width
    const width =
      el === pane
        ? `${paneWidth()}px`
        : el === bubble
          ? bubble.style.width || `${paneWidth() + PADDING}px`
          : undefined
    if (!width) return style
    return new Proxy(style, {
      get: (target, key) =>
        key === 'width' ? width : key === 'height' ? '100px' : Reflect.get(target, key),
    })
  })
  vi.spyOn(pane, 'getClientRects').mockImplementation(
    () => [{ width: 1, height: 1 }] as unknown as DOMRectList
  )
  return { wrapper, bubble, pane, content, PADDING, open: () => begin!(pane) }
}

it('widens the shell to a result that lands while its pane is still opening', async () => {
  const { wrapper, bubble, pane, content, PADDING, open } = mountShell()
  try {
    // The pane opens on the streaming arguments, 150px wide.
    open()
    await nextTick()
    expect(toolDetailsTargetWidths.get(pane)).toBe(150)
    // The opening pane is laid out at that destination (useToolDetailsMotion).
    pane.style.width = '150px'
    // The result lands: its lines want 300px.
    content.width = 300
    pane.append(document.createElement('pre'))
    await Promise.resolve()
    await nextTick()
    expect(toolDetailsTargetWidths.get(pane)).toBe(300)
    for (let i = 0; i < 60; i++) frame()
    expect(parseFloat(bubble.style.width)).toBeCloseTo(300 + PADDING, 0)
  } finally {
    wrapper.unmount()
  }
})
