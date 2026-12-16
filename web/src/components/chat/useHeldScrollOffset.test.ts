import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, nextTick, ref } from 'vue'
import { useHeldScrollOffset } from './useHeldScrollOffset'

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

function setup() {
  const el = document.createElement('div')
  let top = 1000
  Object.defineProperty(el, 'scrollTop', {
    get: () => top,
    set: (v: number) => (top = v),
  })
  let api!: ReturnType<typeof useHeldScrollOffset>
  const wrapper = mount(
    defineComponent({
      setup() {
        api = useHeldScrollOffset(ref(el))
        api.start()
        return () => null
      },
    })
  )
  const fire = (type: string) => el.dispatchEvent(new Event(type))
  return { el, api, wrapper, fire, top: () => top }
}

describe('useHeldScrollOffset', () => {
  it('holds a change above the reader in the spacer while scrolling, not in scrollTop', async () => {
    const { api, fire, top, wrapper } = setup()
    fire('scroll')
    api.hold(300)
    await nextTick()
    expect(api.held.value).toBe(300)
    expect(top()).toBe(1000)
    // Still scrolling: momentum keeps it held.
    vi.advanceTimersByTime(100)
    fire('scroll')
    vi.advanceTimersByTime(100)
    expect(api.held.value).toBe(300)
    wrapper.unmount()
  })

  it('hands what it holds over to scrollTop once scrolling stops', async () => {
    const { api, top, wrapper } = setup()
    api.hold(300)
    api.hold(-120)
    vi.advanceTimersByTime(150)
    await nextTick()
    expect(api.held.value).toBe(0)
    expect(top()).toBe(1180)
    wrapper.unmount()
  })

  it('waits for the finger to lift, then for its momentum', async () => {
    const { api, fire, top, wrapper } = setup()
    fire('touchstart')
    api.hold(200)
    vi.advanceTimersByTime(1000)
    expect(api.held.value).toBe(200)
    fire('touchend')
    vi.advanceTimersByTime(100)
    fire('scroll') // momentum after the lift
    vi.advanceTimersByTime(100)
    expect(api.held.value).toBe(200)
    vi.advanceTimersByTime(50)
    await nextTick()
    expect(api.held.value).toBe(0)
    expect(top()).toBe(1200)
    wrapper.unmount()
  })

  it('moves into scrollTop at once what the spacer cannot hold (the start of history)', async () => {
    const { api, el, fire, top, wrapper } = setup()
    fire('scroll')
    api.hold(500)
    api.clamp(180) // the unmounted rows above measure 180
    expect(api.held.value).toBe(180)
    // Until the patch completes the hand-over, the reader's view already counts it.
    expect(api.viewTop(el)).toBe(1320)
    await nextTick()
    expect(top()).toBe(1320)
    api.clamp(400) // a limit above what is held moves nothing
    await nextTick()
    expect(top()).toBe(1320)
    vi.advanceTimersByTime(150)
    await nextTick()
    expect(api.held.value).toBe(0)
    expect(top()).toBe(1500)
    wrapper.unmount()
  })

  // Rows above shrank by 200: the spacer stands 200 taller. Handing that back shrinks
  // the list, and the browser clamps a reader at the bottom before the write lands.
  it('hands a shrink over from where the reader was, so a pinned reader stays at the bottom', async () => {
    const el = document.createElement('div')
    let top = 1000
    let api!: ReturnType<typeof useHeldScrollOffset>
    const max = () => 1000 - 200 - api.held.value
    Object.defineProperty(el, 'scrollTop', {
      get: () => Math.min(top, max()),
      set: (v: number) => (top = Math.min(v, max())),
    })
    const wrapper = mount(
      defineComponent({
        setup() {
          api = useHeldScrollOffset(ref(el))
          return () => null
        },
      })
    )
    api.hold(-200)
    expect(el.scrollTop).toBe(1000)
    vi.advanceTimersByTime(150)
    await nextTick()
    expect(el.scrollTop).toBe(800)
    wrapper.unmount()
  })

  it('adds up hand-overs made before one patch', async () => {
    const { api, fire, top, wrapper } = setup()
    fire('scroll')
    api.hold(500)
    api.clamp(300)
    api.clamp(100)
    expect(api.held.value).toBe(100)
    await nextTick()
    expect(top()).toBe(1400)
    wrapper.unmount()
  })

  it('drops what it holds for another conversation, including an in-flight hand-over', async () => {
    const { api, el, fire, top, wrapper } = setup()
    fire('scroll')
    api.hold(300)
    api.clamp(100)
    expect(api.inFlight.value).toBe(200)
    api.reset()
    vi.advanceTimersByTime(500)
    await nextTick()
    expect(api.held.value).toBe(0)
    expect(api.inFlight.value).toBe(0)
    expect(api.viewTop(el)).toBe(1000)
    expect(top()).toBe(1000)
    wrapper.unmount()
  })

  it('settles an in-flight hand-over when another writer places scrollTop on the patched layout', async () => {
    const { api, el, fire, top, wrapper } = setup()
    fire('scroll')
    api.hold(400)
    api.clamp(100) // hands 300 over while from=1000
    expect(api.viewTop(el)).toBe(1300)

    el.scrollTop = 1800
    api.settle()
    expect(api.inFlight.value).toBe(0)
    expect(api.viewTop(el)).toBe(1800)

    await nextTick()
    expect(top()).toBe(1800)
    wrapper.unmount()
  })

  it('reports viewTop from the pre-patch offset while a shrink hand-over is in flight', async () => {
    const el = document.createElement('div')
    let top = 1000
    let api!: ReturnType<typeof useHeldScrollOffset>
    const max = () => 1000 - 200 - api.held.value
    Object.defineProperty(el, 'scrollTop', {
      get: () => Math.min(top, max()),
      set: (v: number) => (top = Math.min(v, max())),
    })
    const wrapper = mount(
      defineComponent({
        setup() {
          api = useHeldScrollOffset(ref(el))
          return () => null
        },
      })
    )
    api.hold(-200)
    vi.advanceTimersByTime(150)
    // Browser clamped el.scrollTop to 800, yet the view stays at from + (-200) = 800.
    expect(el.scrollTop).toBe(800)
    expect(api.viewTop(el)).toBe(800)
    await nextTick()
    expect(api.inFlight.value).toBe(0)
    expect(api.viewTop(el)).toBe(800)
    wrapper.unmount()
  })
})
