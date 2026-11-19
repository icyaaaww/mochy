import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h, inject, nextTick, ref } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { useAssistantHandoff } from './useAssistantHandoff'
import { sharedSpring } from '@/shared/motion/sharedSpring'
import { toolBubbleMotionKey, useToolBubbleMotion } from '../useToolBubbleMotion'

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
  Reflect.deleteProperty(document, 'fonts')
})

// jsdom has no layout: the shell's natural size is whatever its stylesheet-free
// computed style says, so the test sets it through a fake getComputedStyle.
// A tool shell also hosts the details disclosure, which owns the shell's width while
// a pane opens or closes (MessageBubble wires both to the same bubble).
function mountHandoff(hasTools = false) {
  const waiting = ref(true)
  const text = ref('')
  let handoff: ReturnType<typeof useAssistantHandoff> | undefined
  let beginDisclosure: ((element: HTMLElement) => () => void) | undefined
  // Inject from below the provider, as a details pane does.
  const Pane = defineComponent({
    setup() {
      beginDisclosure = inject(toolBubbleMotionKey)
      return () => h('div', { class: 'tool-details' })
    },
  })
  const wrapper = mount(
    defineComponent({
      setup() {
        const bubble = ref<HTMLElement | null>(null)
        const content = ref<HTMLElement | null>(null)
        if (hasTools) useToolBubbleMotion()
        handoff = useAssistantHandoff({ bubble, content, waiting, whole: ref(hasTools) })
        return () =>
          h('div', { ref: bubble, class: 'ai-bubble' }, [
            h('div', { ref: content }, text.value),
            hasTools ? h(Pane) : null,
          ])
      },
    }),
    { attachTo: document.body }
  )
  const bubble = wrapper.element as HTMLElement
  bubble.animate = vi.fn() as unknown as HTMLElement['animate']
  const natural = { width: 54, height: 28 }
  const real = window.getComputedStyle
  vi.spyOn(window, 'getComputedStyle').mockImplementation((el, pseudo) => {
    const style = real(el, pseudo)
    if (el !== bubble) return style
    // Inline lengths (the hold, the morph's frames) win; otherwise the natural shape.
    const width = bubble.style.width || `${natural.width}px`
    const height = bubble.style.height || `${natural.height}px`
    return new Proxy(style, {
      get: (target, key) =>
        key === 'width' ? width : key === 'height' ? height : Reflect.get(target, key),
    })
  })
  const disclose = () => {
    const pane = bubble.querySelector<HTMLElement>('.tool-details')
    if (!pane || !beginDisclosure) throw Error('no tool details pane')
    return beginDisclosure(pane)
  }
  return { wrapper, bubble, waiting, text, natural, disclose, handoff: () => handoff! }
}

it('holds the dots’ shape, then morphs from it once parsed text reaches the DOM', async () => {
  const { wrapper, bubble, waiting, text, natural, handoff } = mountHandoff()
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    expect(handoff().active.value).toBe(true)
    // Held at the dots' shape until text renders, however long that takes.
    expect(bubble.style.width).toBe('54px')
    now = 2000
    natural.width = 200
    natural.height = 40
    text.value = 'First parsed text'
    await flushPromises()
    // The next frame still shows the start, then the shell opens toward the text.
    frame()
    expect(parseFloat(bubble.style.width)).toBeCloseTo(54, 0)
    frame()
    frame()
    expect(parseFloat(bubble.style.width)).toBeGreaterThan(54)
    expect(parseFloat(bubble.style.width)).toBeLessThan(200)
  } finally {
    wrapper.unmount()
  }
})

it('text arriving mid-morph bends it toward the new shape; the release carries its speed', async () => {
  const { wrapper, bubble, waiting, text, natural, handoff } = mountHandoff()
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    natural.width = 120
    text.value = 'First'
    await flushPromises()
    for (let i = 0; i < 4; i++) frame()
    const widths: number[] = []
    const paint = () => {
      frame()
      widths.push(parseFloat(bubble.style.width))
    }
    paint()
    paint()
    natural.width = 220
    text.value += ' and more'
    await flushPromises()
    paint()
    paint()
    // No stop and no jump where the target moved: the step keeps growing smoothly.
    const steps = widths.slice(1).map((w, i) => w - widths[i]!)
    for (const step of steps) expect(step).toBeGreaterThan(0)
    // Past the morph's window, the next text releases the shell to the streaming
    // motion, with where it is and how fast it moves.
    now += 400
    text.value += ' later'
    await flushPromises()
    expect(handoff().active.value).toBe(false)
    const released = handoff().releasedShape.value!
    expect(parseFloat(released.width)).toBeGreaterThan(120)
    expect(released.vx).toBeGreaterThan(0)
  } finally {
    wrapper.unmount()
  }
})

it('holds the first line within padded width and restores its clip when handing over', async () => {
  const { wrapper, bubble, waiting, text, natural, handoff } = mountHandoff()
  const content = bubble.firstElementChild as HTMLElement
  const originalClip = 'inset(0px)'
  content.style.clipPath = originalClip
  bubble.getBoundingClientRect = () =>
    new DOMRect(0, 0, parseFloat(getComputedStyle(bubble).width), 40)
  content.getBoundingClientRect = () => new DOMRect(10, 10, 180, 20)
  Object.defineProperty(Range.prototype, 'getClientRects', {
    configurable: true,
    value: () => [new DOMRect(10, 10, 150, 20)],
  })
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    natural.width = 200
    natural.height = 40
    text.value = 'A complete first line'
    await flushPromises()
    expect(content.style.clipPath).toContain('100% - 0px')
    for (let i = 0; i < 30 && handoff().active.value; i++) frame()
    expect(handoff().active.value).toBe(false)
    expect(content.style.clipPath).toBe(originalClip)
    expect(handoff().releasedShape.value?.firstText).toBeDefined()
  } finally {
    wrapper.unmount()
  }
})

it('retargets an active handoff when a font loads without a DOM or height change', async () => {
  const fonts = new EventTarget()
  Object.defineProperty(document, 'fonts', { configurable: true, value: fonts })
  const { wrapper, bubble, waiting, text, natural, handoff } = mountHandoff()
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    natural.width = 120
    text.value = 'Font swap'
    await flushPromises()
    for (let i = 0; i < 4; i++) frame()
    const before = parseFloat(bubble.style.width)
    natural.width = 250
    fonts.dispatchEvent(new Event('loadingdone'))
    expect(parseFloat(bubble.style.width)).toBe(before)
    for (let i = 0; i < 8; i++) frame()
    expect(parseFloat(bubble.style.width)).toBeGreaterThan(120)
    const style = vi.mocked(getComputedStyle)
    wrapper.unmount()
    style.mockClear()
    fonts.dispatchEvent(new Event('loadingdone'))
    expect(style).not.toHaveBeenCalled()
    expect(handoff().active.value).toBe(false)
  } finally {
    wrapper.unmount()
  }
})

// A tool card's details can open while the shell still morphs from the dots; the
// disclosure then owns the shell's width and measures it at its natural size.
it('a tool shell lets go of its width when another owner takes the shared spring mid-morph', async () => {
  const { wrapper, bubble, waiting, text, natural, handoff } = mountHandoff(true)
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    natural.width = 300
    text.value = 'Run command'
    await flushPromises()
    for (let i = 0; i < 4; i++) frame()
    expect(parseFloat(bubble.style.width)).toBeLessThan(300)
    sharedSpring(bubble, 'width').claim({})
    expect(handoff().active.value).toBe(false)
    // The morph's frame is gone: the new owner reads the shell's own width.
    expect(bubble.style.width).toBe('')
    expect(getComputedStyle(bubble).width).toBe('300px')
    for (let i = 0; i < 4; i++) frame()
    expect(bubble.style.width).toBe('')
  } finally {
    wrapper.unmount()
  }
})

it('a takeover while the shell is still held at the dots releases the hold', async () => {
  const { wrapper, bubble, waiting, handoff } = mountHandoff(true)
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    expect(bubble.style.width).toBe('54px')
    sharedSpring(bubble, 'width').claim({})
    expect(handoff().active.value).toBe(false)
    expect(bubble.style.width).toBe('')
    expect(bubble.style.height).toBe('')
    expect(bubble.style.overflow).toBe('')
  } finally {
    wrapper.unmount()
  }
})

// A tool's details can render inside the shell while it is still held at the dots,
// laid out at their width; unclipped they reach far below it and lengthen the list.
it('the shell held at the dots clips what renders inside it', async () => {
  const { wrapper, bubble, waiting } = mountHandoff(true)
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    expect(bubble.style.width).toBe('54px')
    expect(bubble.style.overflow).toBe('clip')
  } finally {
    wrapper.unmount()
  }
})

it('the shell gets its own overflow back once the morph from the dots rests', async () => {
  const { wrapper, bubble, waiting, text, natural, handoff } = mountHandoff(true)
  try {
    bubble.style.overflow = 'hidden'
    await nextTick()
    waiting.value = false
    await nextTick()
    expect(bubble.style.overflow).toBe('clip')
    natural.width = 160
    text.value = 'Run command'
    await flushPromises()
    frame()
    // Morphing still clips.
    expect(bubble.style.overflow).toBe('clip')
    for (let i = 0; i < 120 && handoff().active.value; i++) frame()
    expect(handoff().active.value).toBe(false)
    expect(bubble.style.overflow).toBe('hidden')
  } finally {
    wrapper.unmount()
  }
})

it('unmounting while held at the dots lets go of the clip', async () => {
  const { wrapper, bubble, waiting } = mountHandoff(true)
  await nextTick()
  waiting.value = false
  await nextTick()
  expect(bubble.style.overflow).toBe('clip')
  wrapper.unmount()
  expect(bubble.style.overflow).toBe('')
})

it('a morph reaching rest gives the shared width spring back', async () => {
  const { wrapper, bubble, waiting, text, natural, handoff } = mountHandoff(true)
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    expect(sharedSpring(bubble, 'width').owner).toBeDefined()
    natural.width = 160
    text.value = 'Run command'
    await flushPromises()
    for (let i = 0; i < 120 && handoff().active.value; i++) frame()
    expect(handoff().active.value).toBe(false)
    expect(sharedSpring(bubble, 'width').owner).toBeUndefined()
  } finally {
    wrapper.unmount()
  }
})

it('unmounting mid-morph gives the shared width spring back', async () => {
  const { wrapper, bubble, waiting, text, natural } = mountHandoff(true)
  await nextTick()
  waiting.value = false
  await nextTick()
  natural.width = 160
  text.value = 'Run command'
  await flushPromises()
  frame()
  wrapper.unmount()
  expect(sharedSpring(bubble, 'width').owner).toBeUndefined()
})

// The streaming case: args arrive while the shell still morphs from the dots, and the
// details open over the morph, then close once the call finishes.
it('details opening mid-morph measure the shell at its own width, open and closed', async () => {
  const { wrapper, bubble, waiting, text, natural, disclose, handoff } = mountHandoff(true)
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    natural.width = 300
    text.value = 'Run command'
    await flushPromises()
    for (let i = 0; i < 4; i++) frame()
    const midMorph = parseFloat(bubble.style.width)
    expect(midMorph).toBeLessThan(300)
    const release = disclose()
    expect(handoff().active.value).toBe(false)
    await nextTick()
    // Opening: the shell heads for its natural width, from where it was on screen.
    for (let i = 0; i < 120; i++) frame()
    expect(parseFloat(bubble.style.width)).toBeCloseTo(300, 0)
    release()
    await nextTick()
    for (let i = 0; i < 120; i++) frame()
    // Closed and at rest: the shell's own (empty) inline width, not a morph frame.
    expect(bubble.style.width).toBe('')
    expect(getComputedStyle(bubble).width).toBe('300px')
  } finally {
    wrapper.unmount()
  }
})

it('details opening while the shell is held at the dots leave no width or clip behind', async () => {
  const { wrapper, bubble, waiting, natural, disclose } = mountHandoff(true)
  try {
    await nextTick()
    waiting.value = false
    await nextTick()
    expect(bubble.style.width).toBe('54px')
    natural.width = 240
    const release = disclose()
    await nextTick()
    for (let i = 0; i < 120; i++) frame()
    expect(parseFloat(bubble.style.width)).toBeCloseTo(240, 0)
    release()
    await nextTick()
    for (let i = 0; i < 120; i++) frame()
    expect(bubble.style.width).toBe('')
    expect(bubble.style.overflow).toBe('')
  } finally {
    wrapper.unmount()
  }
})
