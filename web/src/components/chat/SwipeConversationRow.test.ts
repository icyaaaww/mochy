import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { nextTick } from 'vue'
import SwipeConversationRow from './SwipeConversationRow.vue'

// Time and frames by hand, so a release has a speed and the settle can be stepped.
let now = 0
let queue: FrameRequestCallback[] = []
let wrapper: VueWrapper | undefined
beforeEach(() => {
  now = 0
  queue = []
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => queue.push(cb))
  vi.stubGlobal('cancelAnimationFrame', () => (queue = []))
  HTMLElement.prototype.setPointerCapture = () => {}
})
afterEach(() => {
  wrapper?.unmount()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})
const FRAME = 1000 / 60
const frame = () => {
  const run = queue
  queue = []
  for (const cb of run) cb(now)
}
const settle = () => {
  for (let i = 0; i < 120 && queue.length; i++) {
    now += FRAME
    frame()
  }
}

const mountRow = (open = false) => {
  wrapper = mount(SwipeConversationRow, {
    props: { open, pinned: false, 'onUpdate:open': (v: boolean) => wrapper!.setProps({ open: v }) },
    slots: { default: '<div>row</div>' },
    attachTo: document.body,
  })
  return wrapper
}
const offset = (w: VueWrapper) => {
  const t = (w.get('.swipe-track').element as HTMLElement).style.transform
  return t ? parseFloat(t.slice('translateX('.length)) : 0
}
// jsdom has no PointerEvent and its MouseEvent fields are getters: build the event
// with the fields the row reads.
const pointer = async (w: VueWrapper, type: string, x: number) => {
  const event = new Event(type, { bubbles: true, cancelable: true })
  for (const [key, value] of Object.entries({
    pointerId: 1,
    isPrimary: true,
    button: 0,
    clientX: x,
    clientY: 0,
  }))
    Object.defineProperty(event, key, { value })
  w.get('.swipe-track').element.dispatchEvent(event)
  await nextTick()
}
// Moves `distance` px at `speed` px/ms, one event per frame, then optionally holds.
const drag = async (w: VueWrapper, distance: number, speed: number, hold = 0) => {
  await pointer(w, 'pointerdown', 300)
  const frames = Math.ceil(Math.abs(distance) / (speed * FRAME))
  for (let k = 1; k <= frames; k++) {
    now += FRAME
    await pointer(w, 'pointermove', 300 + (distance * k) / frames)
  }
  now += hold
  await pointer(w, 'pointerup', 300 + distance)
}

describe('SwipeConversationRow release', () => {
  it('a slow drag past a third of the actions opens the row', async () => {
    const w = mountRow()
    await drag(w, -100, 0.3, 200)
    expect(w.emitted('update:open')?.at(-1)).toEqual([true])
    settle()
    await w.vm.$nextTick()
    expect(offset(w)).toBe(-216)
  })

  it('a slow drag short of a third springs back closed', async () => {
    const w = mountRow()
    await drag(w, -50, 0.3, 200)
    expect(w.emitted('update:open')?.at(-1)).toEqual([false])
  })

  it('a quick flick opens the row even short of a third (iOS projection)', async () => {
    const w = mountRow()
    await drag(w, -50, 1.5)
    expect(w.emitted('update:open')?.at(-1)).toEqual([true])
  })

  it('a quick flick back closes an open row', async () => {
    const w = mountRow(true)
    await drag(w, 40, 1.5)
    expect(w.emitted('update:open')?.at(-1)).toEqual([false])
  })

  it('carries the finger speed into the settle: the first frame keeps moving', async () => {
    const w = mountRow()
    await drag(w, -100, 1.5)
    const released = offset(w)
    now += FRAME
    frame()
    await w.vm.$nextTick()
    // The finger moved 25px a frame; the row keeps going rather than stopping.
    expect(released - offset(w)).toBeGreaterThan(12)
  })

  it('caught mid-settle, the row stays where it is under the finger', async () => {
    const w = mountRow()
    await drag(w, -70, 0.6, 200)
    for (let i = 0; i < 3; i++) {
      now += FRAME
      frame()
    }
    await w.vm.$nextTick()
    const shown = offset(w)
    expect(shown).toBeLessThan(0)
    await pointer(w, 'pointerdown', 300)
    now += FRAME
    await pointer(w, 'pointermove', 290)
    await w.vm.$nextTick()
    // Past the 8px axis lock: moved 10px from where it was shown, no jump.
    expect(offset(w)).toBeCloseTo(shown - 10, 1)
  })

  it('a cancelled gesture keeps the open state it had', async () => {
    const w = mountRow()
    await pointer(w, 'pointerdown', 300)
    now += FRAME
    await pointer(w, 'pointermove', 200)
    await pointer(w, 'pointercancel', 200)
    expect(w.emitted('update:open')?.at(-1)).toEqual([false])
  })

  it('with reduced motion lands on its end state at once', async () => {
    const media = window.matchMedia
    vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
      ...media(query),
      matches: query === '(prefers-reduced-motion: reduce)',
    }))
    const w = mountRow()
    await drag(w, -100, 0.3, 200)
    await w.vm.$nextTick()
    expect(offset(w)).toBe(-216)
    expect(queue).toHaveLength(0)
  })
})
