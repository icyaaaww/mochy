import { defineComponent, h, provide } from 'vue'
import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useFlowEnterMotion } from '../useFlowEnterMotion'
import { captureBottomAnchorKey } from '../messageBubble/useStickToBottom'

const matchMediaMock = (reduced: boolean) =>
  vi.fn().mockImplementation((query: string) => ({
    matches: reduced && query.includes('prefers-reduced-motion'),
    media: query,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  }))

describe('useFlowEnterMotion with pin: true', () => {
  const originalMatchMedia = window.matchMedia
  let rafQueue: FrameRequestCallback[] = []

  beforeEach(() => {
    rafQueue = []
    vi.stubGlobal(
      'requestAnimationFrame',
      vi.fn((cb: FrameRequestCallback) => {
        rafQueue.push(cb)
        return rafQueue.length
      })
    )
    vi.stubGlobal('cancelAnimationFrame', vi.fn())
  })

  afterEach(() => {
    window.matchMedia = originalMatchMedia
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
  })

  function setupHost(reduced = false) {
    window.matchMedia = matchMediaMock(reduced)
    const restore = vi.fn()
    const capture = vi.fn(() => restore)
    let motion!: ReturnType<typeof useFlowEnterMotion>
    const Host = defineComponent({
      setup() {
        provide(captureBottomAnchorKey, capture)
        return () => h(Child)
      },
    })
    const Child = defineComponent({
      setup() {
        motion = useFlowEnterMotion({ clip: true, fade: true, pin: true })
        return () =>
          h('div', { 'data-testid': 'outer', 'data-flow-enter': 'true' }, [
            h('div', { 'data-testid': 'inner', style: { height: '44px' } }),
          ])
      },
    })
    const wrapper = mount(Host, { attachTo: document.body })
    const outer = wrapper.get('[data-testid="outer"]').element as HTMLElement
    outer.animate = vi.fn(() => ({ cancel: vi.fn(), finished: Promise.resolve() })) as never
    ;(outer.firstElementChild as HTMLElement).animate = vi.fn(() => ({
      cancel: vi.fn(),
      finished: Promise.resolve(),
    })) as never
    return { wrapper, outer, motion, capture, restore }
  }

  it('keeps bottom anchor pinned with follow=false during enter and cleans up on cancel', () => {
    const { wrapper, outer, motion, capture, restore } = setupHost(false)
    const done = vi.fn()
    motion.beforeEnter(outer)
    expect(outer.style.height).toBe('0px')

    motion.enter(outer, done)
    expect(capture).toHaveBeenCalled()
    expect(restore).toHaveBeenCalledWith(false)

    // Step one frame of the spring driver.
    const next = rafQueue.shift()
    if (next) next(performance.now() + 16)
    expect(restore).toHaveBeenCalledWith(false)

    motion.cancel(outer)
    expect(outer.style.height).toBe('')
    expect(done).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('skips animation and leaves no inline styles under prefers-reduced-motion', () => {
    const { wrapper, outer, motion, capture } = setupHost(true)
    const done = vi.fn()
    motion.beforeEnter(outer)
    expect(outer.style.height).toBe('')
    motion.enter(outer, done)
    expect(done).toHaveBeenCalledOnce()
    expect(outer.style.height).toBe('')
    expect(capture).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('skips animation when data-flow-enter is false', () => {
    const { wrapper, outer, motion } = setupHost(false)
    outer.dataset.flowEnter = 'false'
    const done = vi.fn()
    motion.beforeEnter(outer)
    expect(outer.style.height).toBe('')
    motion.enter(outer, done)
    expect(done).toHaveBeenCalledOnce()
    expect(outer.style.height).toBe('')
    wrapper.unmount()
  })
})
