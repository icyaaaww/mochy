import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, inject, nextTick, ref, shallowRef, type Ref } from 'vue'
import { mount } from '@vue/test-utils'
import {
  captureBottomAnchorKey,
  computeAtBottom,
  useStickToBottom,
  type UseStickToBottomResult,
} from './useStickToBottom'

// ---------------------------------------------------------------------------
// Controllable RAF — tests drive frames manually.
// ---------------------------------------------------------------------------
let rafCallbacks = new Map<number, (ts: number) => void>()
let nextRafId = 0
let clock = 0

const flushFrame = () => {
  clock += 16
  const pending = rafCallbacks
  rafCallbacks = new Map()
  pending.forEach((cb) => cb(clock))
}

beforeEach(() => {
  rafCallbacks = new Map()
  nextRafId = 0
  clock = 0
  globalThis.requestAnimationFrame = ((cb: (ts: number) => void) => {
    const id = ++nextRafId
    rafCallbacks.set(id, cb)
    return id
  }) as typeof requestAnimationFrame
  globalThis.cancelAnimationFrame = (id) => {
    rafCallbacks.delete(id)
  }
})

afterEach(() => {
  rafCallbacks.clear()
  vi.unstubAllGlobals()
})

// ---------------------------------------------------------------------------
// Fake scrollable element: tracks scrollTop writes and a scroll listener.
// ---------------------------------------------------------------------------
interface FakeEl {
  scrollTop: number
  scrollHeight: number
  clientHeight: number
  scrollRangeFraction: number
  style: { overflowY: string }
  writes: number[]
  scrollToCalls: Array<{ top: number; behavior?: string }>
  _listener: (() => void) | null
  inputListeners: Map<string, Set<(event: Event) => void>>
  addEventListener: (type: string, fn: (event: Event) => void) => void
  removeEventListener: (type: string, fn: (event: Event) => void) => void
  scrollTo: (o: { top: number; behavior?: string }) => void
  /** Simulate the browser firing a scroll event for the current scrollTop. */
  fireScroll: () => void
  /** Simulate a user input event (wheel, touchstart, pointerdown...) on `target`. */
  fireInput: (type: string, target?: unknown, init?: Record<string, unknown>) => void
  /** Simulate a manual scroll: input event first, then the resulting scroll. */
  userScroll: (top: number) => void
}

function makeEl(scrollHeight = 1000, clientHeight = 500, scrollTop = 500): FakeEl {
  const el: FakeEl = {
    scrollTop,
    scrollHeight,
    clientHeight,
    scrollRangeFraction: 0,
    style: { overflowY: '' },
    writes: [],
    scrollToCalls: [],
    _listener: null,
    inputListeners: new Map(),
    addEventListener(type, fn) {
      if (type === 'scroll') this._listener = fn as () => void
      else this.inputListeners.set(type, (this.inputListeners.get(type) ?? new Set()).add(fn))
    },
    removeEventListener(type, fn) {
      if (type === 'scroll') this._listener = null
      else this.inputListeners.get(type)?.delete(fn)
    },
    fireInput(type, target = el, init = {}) {
      const event = {
        type,
        target,
        pointerType: 'mouse',
        button: 0,
        pointerId: 1,
        clientX: 0,
        clientY: 100,
        touches: [{ clientY: 100 }],
        ...init,
      } as unknown as Event
      this.inputListeners.get(type)?.forEach((fn) => fn(event))
    },
    userScroll(top) {
      this.fireInput('wheel', el, { deltaY: top - this.scrollTop || 1 })
      this.scrollTop = top
      this.fireScroll()
    },
    scrollTo(o) {
      this.scrollToCalls.push(o)
      this.scrollTop = o.top
    },
    fireScroll() {
      this._listener?.()
    },
  }
  // Intercept scrollTop assignments to record programmatic writes.
  let _top = scrollTop
  Object.defineProperty(el, 'scrollTop', {
    get: () => _top,
    set: (v: number) => {
      _top = Math.max(0, Math.min(v, el.scrollHeight - el.clientHeight + el.scrollRangeFraction))
      el.writes.push(_top)
    },
  })
  return el
}

function setup(
  el: FakeEl,
  isGenerating: Ref<boolean>,
  isMobile: Ref<boolean>,
  followRoom = 0,
  followsGrowth?: () => boolean,
  followRows?: () => ArrayLike<Element>
) {
  let api!: UseStickToBottomResult
  let captureAnchor!: () => () => void
  const Child = defineComponent({
    setup() {
      captureAnchor = inject(captureBottomAnchorKey, () => () => {})
      return () => null
    },
  })
  const Comp = defineComponent({
    setup() {
      // A template ref holds the raw element (DOM nodes are never proxied).
      const scrollRef = shallowRef(el as unknown as HTMLElement)
      api = useStickToBottom({
        scrollRef,
        isGenerating,
        isMobile,
        followRoom,
        followsGrowth,
        followRows,
      })
      return () => h(Child)
    },
  })
  const wrapper = mount(Comp)
  return { api, wrapper, captureAnchor }
}

describe('computeAtBottom', () => {
  it('true at exact bottom', () => {
    expect(computeAtBottom(500, 1000, 500, 200)).toBe(true) // 1000-500-500=0
  })
  it('true within threshold', () => {
    expect(computeAtBottom(350, 1000, 500, 200)).toBe(true) // 150 <= 200
  })
  it('boundary === threshold is true (<=)', () => {
    expect(computeAtBottom(300, 1000, 500, 200)).toBe(true) // 200 <= 200
  })
  it('false beyond threshold', () => {
    expect(computeAtBottom(250, 1000, 500, 200)).toBe(false) // 250 > 200
  })
  it('mobile threshold is wider', () => {
    // distance 300: false on desktop (200), true on mobile (400)
    expect(computeAtBottom(200, 1000, 500, 200)).toBe(false)
    expect(computeAtBottom(200, 1000, 500, 400)).toBe(true)
  })
})

describe('useStickToBottom', () => {
  describe('programmatic vs user scroll', () => {
    // NOTE: these tests avoid vi.useFakeTimers() because it also replaces
    // requestAnimationFrame, clobbering the manual RAF mock and breaking pin().
    // The 150ms debounce timing is exercised in the dedicated debounce test below.
    it('a programmatic write does NOT mark the user as scrolling', () => {
      const el = makeEl(1000, 500, 500) // at bottom
      const gen = ref(true)
      const { api } = setup(el, gen, ref(false))
      api.start()

      // content grows → pin schedules a write
      el.scrollHeight = 1100
      api.pin()
      flushFrame() // RAF flush → writeToBottom (scrollTop 500 → 600)
      expect(el.writes).toContain(600)

      // the browser now fires the scroll event for that programmatic write
      el.fireScroll()
      // isScrolling must NOT be set → the next pin still works
      el.scrollHeight = 1200
      api.pin()
      flushFrame()
      expect(el.writes).toContain(700)
    })

    it('keeps following a new tool after the previous tool shrinks and clamps the viewport', () => {
      const el = makeEl(1100, 500, 600)
      const { api, wrapper } = setup(el, ref(true), ref(false))
      api.start()
      api.pin()
      flushFrame()

      el.scrollHeight = 1096 // Tool finishes: its shell loses 4px.
      el.scrollTop = 596 // Native clamp happens before ResizeObserver writes.
      api.pin()
      flushFrame() // Unchanged write, but a native scroll event is pending.
      el.scrollHeight = 1110 // Next tool's entry has started by event delivery.
      el.fireScroll()
      api.pin()
      flushFrame()
      expect(el.scrollTop).toBe(610)

      el.fireScroll()
      el.userScroll(590) // A subsequent real scroll must still stop following.
      el.scrollHeight = 1142
      api.pin()
      flushFrame()
      expect(el.scrollTop).toBe(590)
      wrapper.unmount()
    })

    it('recognizes a native shrink event delivered before the resize observer', () => {
      const el = makeEl(1100, 500, 600)
      const { api, wrapper } = setup(el, ref(false), ref(false))
      api.start()
      api.pin({ requireGenerating: false })
      flushFrame()
      el.scrollHeight = 1070
      el.scrollTop = 570
      el.fireScroll() // Browser dispatches the clamp before ResizeObserver.
      el.scrollHeight = 1120 // The user reverses the collapse before it completes.
      api.pin({ requireGenerating: false })
      flushFrame()
      expect(el.scrollTop).toBe(620)
      el.fireScroll()
      el.userScroll(560)
      el.scrollHeight = 1150
      api.pin({ requireGenerating: false })
      flushFrame()
      expect(el.scrollTop).toBe(560)
      wrapper.unmount()
    })

    it('coalesced programmatic events cannot swallow the next user scroll', () => {
      const el = makeEl(1000, 500, 500)
      const { api, wrapper } = setup(el, ref(true), ref(false))
      api.start()
      el.scrollHeight = 1100
      api.pin()
      flushFrame()
      el.scrollHeight = 1121
      api.pin()
      flushFrame()
      // Browser emits a single event for both writes.
      el.fireScroll()
      el.userScroll(580)
      el.writes = []
      el.scrollHeight = 1150
      api.pin()
      flushFrame()
      expect(el.writes).toEqual([])
      expect(el.scrollTop).toBe(580)
      wrapper.unmount()
    })

    it('a genuine user scroll sets isScrolling and blocks pin', () => {
      const el = makeEl(2000, 500, 1500) // at bottom (2000-1500-500=0)
      const gen = ref(true)
      const { api } = setup(el, gen, ref(false))
      api.start()

      // user scrolls up to 400 (distance 1100 > 200) — NOT a programmatic write
      el.userScroll(400)
      el.writes.length = 0 // ignore the assignment above for the assertion
      expect(api.atBottom.value).toBe(false)

      // pin must be a no-op (gate closed: not at bottom + scrolling)
      api.pin()
      flushFrame()
      expect(el.writes.length).toBe(0)
    })

    it('isScrolling clears 150ms after the last user scroll, re-opening the gate', () => {
      // Fake only timers, NOT requestAnimationFrame (so the manual RAF mock survives).
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      try {
        const el = makeEl(1000, 500, 500) // at bottom
        const gen = ref(true)
        const { api } = setup(el, gen, ref(false))
        api.start()

        // user scroll while still within threshold → isScrolling=true, atBottom stays true
        el.userScroll(500)
        el.writes.length = 0
        el.scrollHeight = 1100
        api.pin()
        flushFrame()
        expect(el.writes.length).toBe(0) // blocked by isScrolling

        // after 150ms idle the gate re-opens
        vi.advanceTimersByTime(150)
        api.pin()
        flushFrame()
        expect(el.writes).toContain(600)
      } finally {
        vi.useRealTimers()
      }
    })
  })

  describe('layout measurement anchor', () => {
    it('restores bottom before paint after measuring a collapsed tool, without pausing following', () => {
      const el = makeEl(1400, 500, 800)
      const { api, wrapper, captureAnchor } = setup(el, ref(false), ref(false))
      api.start()
      api.forceToBottom()
      el.fireScroll()
      const restore = captureAnchor()
      // Natural target measurement clamps the native scroll offset.
      el.scrollHeight = 1100
      el.scrollTop = 900
      expect(el.scrollTop).toBe(600)
      // The animated shell restores its original height within the same paint.
      el.scrollHeight = 1400
      restore()
      expect(el.scrollTop).toBe(900)
      el.fireScroll()
      el.scrollHeight = 1350
      api.pin({ requireGenerating: false })
      flushFrame()
      expect(el.scrollTop).toBe(850)
      el.fireScroll()
      el.userScroll(500)
      el.scrollHeight = 1380
      api.pin({ requireGenerating: false })
      flushFrame()
      expect(el.scrollTop).toBe(500)
      wrapper.unmount()
    })

    it.each([0, 850])(
      'does not capture a history position even inside the near-bottom threshold (%s)',
      (top) => {
        const el = makeEl(1400, 500, top)
        const { api, wrapper, captureAnchor } = setup(el, ref(false), ref(false))
        api.start()
        const restore = captureAnchor()
        el.scrollHeight = 1450
        restore()
        expect(el.scrollTop).toBe(top)
        expect(el.writes).toEqual([])
        wrapper.unmount()
      }
    )
  })

  describe('following growth', () => {
    const ROOM = 60
    // A pinned conversation whose content grows or shrinks at its end; the observer
    // re-pins it in the same frame, as the browser runs it after layout.
    const pinned = (options: { reduce?: boolean; still?: () => boolean } = {}) => {
      let resize!: (entries: Array<{ target: unknown }>) => void
      vi.stubGlobal(
        'ResizeObserver',
        class {
          constructor(callback: typeof resize) {
            resize = callback
          }
          observe() {}
          disconnect() {}
        }
      )
      if (options.reduce)
        vi.stubGlobal('matchMedia', (query: string) => ({ matches: query.includes('reduce') }))
      const el = makeEl(1000, 500, 500)
      const content = document.createElement('div')
      const { api, wrapper } = setup(el, ref(true), ref(false), ROOM, options.still)
      api.start()
      api.observeContent(content)
      // Pinned by a first re-pin, as a conversation is by the time it streams.
      api.pin()
      flushFrame()
      // Where the content is painted relative to its layout (+ is lower).
      const painted = () => parseFloat(content.style.translate.split(' ')[1] ?? '') || 0
      const grow = (px: number) => {
        el.scrollHeight += px
        resize([{ target: content }])
      }
      return { el, api, wrapper, content, painted, grow, resize }
    }

    it('lands the scroll at once and carries the content up from where it was', () => {
      const { el, wrapper, painted, grow } = pinned()
      grow(22)
      expect(el.scrollTop).toBe(522)
      // Painted where it was, so the frame shows no jump.
      expect(painted()).toBe(22)
      const trail = [22]
      for (let i = 0; i < 60; i++) {
        flushFrame()
        trail.push(painted())
      }
      // It rises without overshoot, and is let go at its layout.
      for (let i = 1; i < trail.length; i++) {
        expect(trail[i]!).toBeLessThanOrEqual(trail[i - 1]!)
        expect(trail[i]!).toBeGreaterThanOrEqual(0)
      }
      expect(trail[4]!).toBeGreaterThan(5)
      expect(painted()).toBe(0)
      wrapper.unmount()
    })

    it('a line arriving mid-motion bends it from where it is painted', () => {
      const { wrapper, painted, grow } = pinned()
      grow(22)
      flushFrame()
      flushFrame()
      const before = painted()
      grow(22)
      // The new line adds to the distance still to go; nothing on screen moves now.
      expect(painted()).toBeCloseTo(before + 22, 6)
      flushFrame()
      // ...and the motion carries on at its speed instead of starting over from rest.
      expect(painted()).toBeLessThan(before + 22 - (22 - before) / 4)
      wrapper.unmount()
    })

    it('never trails growth by more than the room under the last line', () => {
      const { wrapper, painted, grow } = pinned()
      // A burst: a line every frame, faster than the spring can carry them.
      for (let i = 0; i < 12; i++) {
        grow(22)
        expect(painted()).toBeLessThanOrEqual(ROOM)
        flushFrame()
      }
      expect(painted()).toBeGreaterThan(0)
      wrapper.unmount()
    })

    it('a shrink and regrow within one frame is no growth', () => {
      const { el, wrapper, painted, resize, content } = pinned()
      // The shrink clamps the scroll before any observer runs; the regrow follows.
      el.scrollHeight = 900
      el.scrollHeight = 1000
      el.scrollTop = 400
      resize([{ target: content }])
      expect(el.scrollTop).toBe(500)
      expect(painted()).toBe(0)
      wrapper.unmount()
    })

    it('does not follow a shrink: what is below a folding block stays put', () => {
      const { el, wrapper, painted, grow } = pinned()
      el.scrollHeight = 1000
      grow(-40)
      expect(el.scrollTop).toBe(460)
      expect(painted()).toBe(0)
      wrapper.unmount()
    })

    it('measures the layout without the follow extending the scroll range', () => {
      const { el, wrapper, content, resize } = pinned()
      const layout = { height: 1000 }
      // A painted offset lower than the layout extends the range by as much.
      Object.defineProperty(el, 'scrollHeight', {
        configurable: true,
        get: () =>
          layout.height + Math.max(0, parseFloat(content.style.translate.split(' ')[1] ?? '') || 0),
        set: (v: number) => (layout.height = v),
      })
      const grow = (px: number) => {
        layout.height += px
        resize([{ target: content }])
      }
      grow(22)
      flushFrame()
      grow(22)
      expect(el.scrollTop).toBe(544)
      wrapper.unmount()
    })

    it('leaves a viewport change to the keyboard motion, and an explicit jump instant', () => {
      const { el, api, wrapper, painted, resize } = pinned()
      el.clientHeight = 400
      resize([{ target: el }])
      expect(el.scrollTop).toBe(600)
      expect(painted()).toBe(0)
      el.scrollHeight = 1300
      api.forceToBottom()
      expect(el.scrollTop).toBe(900)
      expect(painted()).toBe(0)
      wrapper.unmount()
    })

    it('keeps what stands below the growth still: no trailing while the dots show', () => {
      let dots = true
      const { el, wrapper, painted, grow } = pinned({ still: () => !dots })
      grow(22)
      // Pinned at once, as before: the dots under the growing thought do not bob.
      expect(el.scrollTop).toBe(522)
      expect(painted()).toBe(0)
      dots = false
      grow(22)
      expect(painted()).toBe(22)
      wrapper.unmount()
    })

    it('does not move under reduced motion', () => {
      const { el, wrapper, painted, grow } = pinned({ reduce: true })
      grow(22)
      expect(el.scrollTop).toBe(522)
      expect(painted()).toBe(0)
      wrapper.unmount()
    })

    it('a reader scrolling away keeps the motion only to its end', () => {
      const { el, wrapper, painted, grow } = pinned()
      grow(22)
      el.userScroll(300)
      grow(22)
      // Detached: no re-pin, no new move; the one running settles on its own.
      expect(el.scrollTop).toBe(300)
      for (let i = 0; i < 60; i++) flushFrame()
      expect(painted()).toBe(0)
      wrapper.unmount()
    })

    it('follows what rose on screen, not a row above the viewport settling its size', () => {
      // Ten 100px rows; on screen at their layout top less the scroll.
      const tops = Array.from({ length: 10 }, (_, i) => i * 100)
      let el!: FakeEl
      const rows = tops.map((_, i) => {
        const row = document.createElement('div')
        row.getBoundingClientRect = () =>
          ({ top: tops[i]! - el.scrollTop, bottom: tops[i]! + 100 - el.scrollTop }) as DOMRect
        document.body.append(row)
        return row
      })
      let resize!: (entries: Array<{ target: unknown }>) => void
      vi.stubGlobal(
        'ResizeObserver',
        class {
          constructor(callback: typeof resize) {
            resize = callback
          }
          observe() {}
          disconnect() {}
        }
      )
      el = makeEl(1000, 500, 500)
      ;(el as unknown as HTMLElement).getBoundingClientRect = () => ({ top: 0 }) as DOMRect
      const content = document.createElement('div')
      content.getBoundingClientRect = () => ({ top: -el.scrollTop }) as DOMRect
      const { api, wrapper } = setup(el, ref(true), ref(false), ROOM, undefined, () => rows)
      api.start()
      api.observeContent(content)
      api.pin()
      flushFrame()
      const painted = () => parseFloat(content.style.translate.split(' ')[1] ?? '') || 0
      // A row far above re-measures 100px taller: the scroll moves, the screen does not.
      for (let i = 0; i < tops.length; i++) tops[i]! += 100
      el.scrollHeight += 100
      resize([{ target: content }])
      expect(el.scrollTop).toBe(600)
      expect(painted()).toBe(0)
      // The last row grows a line: that is followed.
      el.scrollHeight += 22
      resize([{ target: content }])
      expect(painted()).toBe(22)
      wrapper.unmount()
      rows.forEach((row) => row.remove())
    })
  })

  describe('pin gate', () => {
    it('follows subpixel growth even when rounded scroll metrics do not change', () => {
      const el = makeEl(1000, 500, 500)
      const { api, wrapper } = setup(el, ref(true), ref(false))
      api.start()
      el.scrollRangeFraction = 0.375
      api.pin()
      flushFrame()
      expect(el.scrollTop).toBe(500.375)
      el.fireScroll()
      el.scrollRangeFraction = 0.625
      api.pin()
      flushFrame()
      expect(el.scrollTop).toBe(500.625)
      wrapper.unmount()
    })

    it('no-op when not at bottom', () => {
      const el = makeEl(2000, 500, 0) // far from bottom
      const { api } = setup(el, ref(true), ref(false))
      api.start() // recomputes atBottom → false
      api.pin()
      flushFrame()
      expect(el.writes.length).toBe(0)
    })

    it('no-op when not generating (default requireGenerating)', () => {
      const el = makeEl(1000, 500, 500)
      const { api } = setup(el, ref(false), ref(false))
      api.start()
      el.scrollHeight = 1100
      api.pin()
      flushFrame()
      expect(el.writes.length).toBe(0)
    })

    it('coalesces many pin() calls into one write per frame', () => {
      const el = makeEl(1000, 500, 500)
      const { api } = setup(el, ref(true), ref(false))
      api.start()
      el.scrollHeight = 1100
      api.pin()
      api.pin()
      api.pin()
      flushFrame()
      expect(el.writes.length).toBe(1)
    })

    it('ResizeObserver follows growth before the next paint, even when not generating', () => {
      let resize!: () => void
      vi.stubGlobal(
        'ResizeObserver',
        class {
          constructor(callback: () => void) {
            resize = callback
          }
          observe() {}
          disconnect() {}
        }
      )
      const el = makeEl(1000, 500, 500)
      const { api, wrapper } = setup(el, ref(false), ref(false))
      api.start()
      api.observeContent(document.createElement('div'))
      el.scrollHeight = 1100
      resize()
      // No flushFrame: the new line and its scroll adjustment must paint together.
      expect(el.writes).toEqual([600])
      el.fireScroll()
      el.scrollHeight = 1121
      resize()
      expect(el.writes).toEqual([600, 621])
      flushFrame()
      expect(el.writes).toEqual([600, 621])
      wrapper.unmount()
    })

    it.each([500, 400])('viewport resize preserves a bottom or history position (%s)', (top) => {
      let resize!: (entries: ResizeObserverEntry[]) => void
      const observed: unknown[] = []
      vi.stubGlobal(
        'ResizeObserver',
        class {
          constructor(callback: typeof resize) {
            resize = callback
          }
          observe(target: unknown) {
            observed.push(target)
          }
          disconnect() {}
        }
      )
      const el = makeEl(1000, 500, top)
      const { api, wrapper } = setup(el, ref(false), ref(true))
      api.start()
      api.observeContent(document.createElement('div'))
      expect(observed).toContainEqual(el)
      const entries = [{ target: observed[1] }] as ResizeObserverEntry[]
      el.clientHeight = 300
      resize(entries)
      expect(el.scrollTop).toBe(top === 500 ? 700 : 400)
      el.fireScroll()
      // The browser clamps the pinned viewport as the keyboard closes.
      el.clientHeight = 500
      if (top === 500) el.scrollTop = 500
      resize(entries)
      expect(el.scrollTop).toBe(top)
      wrapper.unmount()
    })

    it('cancels fractional paint drift while pinned and releases it on manual scroll', () => {
      let resize!: () => void
      vi.stubGlobal(
        'ResizeObserver',
        class {
          constructor(callback: () => void) {
            resize = callback
          }
          observe() {}
          disconnect() {}
        }
      )
      const el = makeEl(1000, 500, 500)
      Object.assign(el, { getBoundingClientRect: () => ({ bottom: 500 }) })
      vi.stubGlobal('getComputedStyle', () => ({
        borderBottomWidth: '0px',
        paddingBottom: '16px',
        position: 'relative',
      }))
      const content = document.createElement('div')
      document.body.append(content)
      let rawBottom = 484.375
      vi.spyOn(content, 'getBoundingClientRect').mockImplementation(
        () =>
          ({
            bottom: rawBottom + (parseFloat(content.style.top) || 0),
          }) as DOMRect
      )
      const { api, wrapper } = setup(el, ref(true), ref(false))
      try {
        api.start()
        api.observeContent(content)
        resize()
        expect(content.getBoundingClientRect().bottom).toBe(484)
        rawBottom = 483.75
        resize()
        expect(content.getBoundingClientRect().bottom).toBe(484)
        // Repeated measurements must not accumulate the existing offset.
        resize()
        expect(content.getBoundingClientRect().bottom).toBe(484)
        el.userScroll(450)
        expect(content.style.top).toBe('')
        rawBottom = 484.125
        api.forceToBottom()
        expect(content.getBoundingClientRect().bottom).toBe(484)
      } finally {
        wrapper.unmount()
        expect(content.style.top).toBe('')
        content.remove()
      }
    })

    it('a keyboard resize lands on the laid-out bottom, not the transformed overflow', () => {
      // The keyboard motion relayouts the viewport 336px shorter, then paints the
      // content 336px lower with a transform that eases to zero. That transform
      // extends the scroll range 188px past the real end; following it threw the
      // last bubble far above the composer until the transform decayed.
      let resize!: (entries: Array<{ target: unknown }>) => void
      vi.stubGlobal(
        'ResizeObserver',
        class {
          constructor(callback: (entries: Array<{ target: unknown }>) => void) {
            resize = callback
          }
          observe() {}
          disconnect() {}
        }
      )
      const el = makeEl(6400, 662, 5738)
      const viewportBottom = () => 663 - (662 - el.clientHeight)
      Object.assign(el, { getBoundingClientRect: () => ({ bottom: viewportBottom() }) })
      const content = document.createElement('div')
      document.body.append(content)
      let shift = 0
      // Laid out, the content ends 148px (dock + gap) above the scroller's bottom.
      const layoutBottom = () => 6400 - 148 - el.scrollTop + 1
      vi.spyOn(content, 'getBoundingClientRect').mockImplementation(
        () => ({ bottom: layoutBottom() + shift }) as DOMRect
      )
      vi.stubGlobal('getComputedStyle', (node: unknown) => ({
        borderBottomWidth: '0px',
        paddingBottom: '148px',
        position: 'relative',
        transform: node === content && shift ? `matrix(1, 0, 0, 1, 0, ${shift})` : 'none',
      }))
      const { api, wrapper } = setup(el, ref(false), ref(true))
      try {
        api.start()
        api.observeContent(content)
        // The viewport shrinks and the keyboard motion keeps the old scroll offset
        // plus the shrink, with the content painted back where it was.
        el.clientHeight = 326
        el.scrollTop = 6074
        shift = 336
        el.scrollHeight = 6588
        resize([{ target: el }])
        // Laid out, the conversation still ends exactly at the scroller's bottom.
        expect(el.scrollTop).toBe(6074)
        expect(layoutBottom()).toBe(viewportBottom() - 148)
        // Once the transform is gone, the range is back to the layout's.
        shift = 0
        el.scrollHeight = 6400
        resize([{ target: content }])
        expect(el.scrollTop).toBe(6074)
      } finally {
        wrapper.unmount()
        content.remove()
      }
    })

    it('ResizeObserver leaves a user scrolling upward in control', () => {
      let resize!: () => void
      vi.stubGlobal(
        'ResizeObserver',
        class {
          constructor(callback: () => void) {
            resize = callback
          }
          observe() {}
          disconnect() {}
        }
      )
      const el = makeEl(1000, 500, 500)
      const { api, wrapper } = setup(el, ref(true), ref(false))
      api.start()
      api.observeContent(document.createElement('div'))
      // Still within the bottom threshold, but actively scrolling by hand.
      el.userScroll(450)
      el.writes = []
      el.scrollHeight = 1121
      resize()
      flushFrame()
      expect(el.scrollTop).toBe(450)
      expect(el.writes).toEqual([])
      wrapper.unmount()
    })
  })

  describe('forceToBottom', () => {
    it('instant write + sets atBottom true (no smooth scrollTo)', () => {
      const el = makeEl(1000, 500, 0)
      const { api } = setup(el, ref(false), ref(false))
      api.start()
      expect(api.atBottom.value).toBe(false)
      api.forceToBottom()
      expect(el.writes).toContain(500) // scrollHeight - clientHeight
      expect(api.atBottom.value).toBe(true)
      expect(el.scrollToCalls.length).toBe(0) // never uses smooth scrollTo
    })

    it('settles: re-pins to the bottom as content height grows over frames', () => {
      const el = makeEl(1000, 500, 0)
      const { api } = setup(el, ref(false), ref(false))
      api.start()
      api.forceToBottom() // writes to 500 now
      expect(el.writes).toContain(500)
      // Content grows after the initial write (async layout: H1 / new bubble).
      el.scrollHeight = 1400
      flushFrame()
      expect(el.writes).toContain(900) // re-pinned to the new bottom (1400-500)
    })

    it('settle aborts if the user scrolls away mid-follow', () => {
      const el = makeEl(1000, 500, 0)
      const { api } = setup(el, ref(false), ref(false))
      api.start()
      api.forceToBottom() // writes to 500, arms the programmatic counter
      // The browser first fires the scroll event for our own programmatic write
      // (consumed by the counter, does not set isScrolling).
      el.fireScroll()
      // Now the user grabs the scrollbar — a genuine scroll → isScrolling=true.
      el.userScroll(100)
      el.writes.length = 0
      el.scrollHeight = 1400 // content grows, but the user is scrolling
      flushFrame()
      expect(el.writes.length).toBe(0) // settle bailed, didn't yank the user down
    })
  })

  describe('cleanup', () => {
    it('removes the scroll listener on unmount', () => {
      const el = makeEl(1000, 500, 500)
      const { api, wrapper } = setup(el, ref(true), ref(false))
      api.start()
      expect(el._listener).not.toBeNull()
      wrapper.unmount()
      expect(el._listener).toBeNull()
    })
  })
})

describe('smooth return and strict arrival', () => {
  it('scrolls through intermediate positions, follows growth and only clears on arrival', () => {
    const el = makeEl(4000, 500, 300)
    const { api, wrapper } = setup(el, ref(true), ref(false))
    api.start()
    expect(api.arrivedBottom.value).toBe(false)
    api.smoothToBottom()
    expect(el.scrollTop).toBe(300)
    flushFrame()
    flushFrame()
    flushFrame()
    expect(el.scrollTop).toBeGreaterThan(300)
    expect(el.scrollTop).toBeLessThan(3500)
    expect(api.arrivedBottom.value).toBe(false)
    const midway = el.scrollTop
    api.forceToBottom() // append/resize watchers must not snap during animation
    expect(el.scrollTop).toBe(midway)
    el.scrollHeight += 500
    for (let frame = 0; frame < 55; frame++) flushFrame()
    expect(el.scrollTop).toBe(4000)
    expect(api.arrivedBottom.value).toBe(true)
    wrapper.unmount()
  })
  it('cancels without snapping and distinguishes near-bottom from arrived', () => {
    const el = makeEl(2000, 500, 1400)
    const { api, wrapper } = setup(el, ref(false), ref(false))
    api.start()
    expect(api.atBottom.value).toBe(true)
    expect(api.arrivedBottom.value).toBe(false)
    api.smoothToBottom()
    flushFrame()
    flushFrame()
    api.cancelSmooth()
    const interrupted = el.scrollTop
    for (let frame = 0; frame < 50; frame++) flushFrame()
    expect(el.scrollTop).toBe(interrupted)
    expect(api.arrivedBottom.value).toBe(false)
    wrapper.unmount()
  })
})

// User intent comes from input events, never from scroll events alone: a
// layout shrink-then-regrow inside one frame produces a scroll event at a
// clamped offset that looks exactly like a manual scroll-up.
describe('user intent from input, not scroll events', () => {
  let resize: (entries?: ResizeObserverEntry[]) => void
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: typeof resize) {
          resize = callback
        }
        observe() {}
        disconnect() {}
      }
    )
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  const mountPinned = (generating = true, mobile = false) => {
    const el = makeEl(1000, 500, 500)
    const isGenerating = ref(generating)
    const ctx = setup(el, isGenerating, ref(mobile))
    ctx.api.start()
    ctx.api.observeContent(document.createElement('div'))
    return { el, isGenerating, ...ctx }
  }
  const grow = (el: FakeEl, by: number) => {
    el.scrollHeight += by
    resize()
  }

  it('keeps following through unmatched layout scroll events during a run', () => {
    const { el, api, wrapper } = mountPinned()
    // Event for an unchanged write (no target registered), then growth lands
    // before the next event, leaving the offset above the new bottom.
    el.fireScroll()
    el.scrollHeight = 1075
    el.fireScroll()
    expect(api.atBottom.value).toBe(true)
    expect(el.scrollTop).toBe(575) // snapped back before paint
    grow(el, 40)
    expect(el.scrollTop).toBe(615)
    api.pin()
    el.scrollHeight += 10
    flushFrame()
    expect(el.scrollTop).toBe(625)
    wrapper.unmount()
  })

  it('the echo of a bottom write stays arrived when growth lands before it', () => {
    const { el, api, wrapper } = mountPinned()
    grow(el, 100)
    // The next line lays out before the write's scroll event; the observer
    // catches up in the same frame, so the back-to-bottom button must not flash.
    el.scrollHeight += 20
    el.fireScroll()
    expect(api.arrivedBottom.value).toBe(true)
    resize()
    expect(el.scrollTop).toBe(620)
    expect(api.arrivedBottom.value).toBe(true)
    wrapper.unmount()
  })

  it('a wheel scroll-up inside the near-bottom threshold detaches for good', () => {
    const { el, api, wrapper } = mountPinned(true, true)
    el.userScroll(420) // 80px up: well within the 400px mobile threshold
    expect(api.atBottom.value).toBe(false)
    vi.advanceTimersByTime(1000) // gesture window long over
    el.writes = []
    grow(el, 60)
    api.pin()
    flushFrame()
    expect(el.writes).toEqual([])
    expect(el.scrollTop).toBe(420)
    wrapper.unmount()
  })

  it('detaches when upward input coalesces with an automatic bottom write', () => {
    const { el, api, wrapper } = mountPinned()
    grow(el, 100)
    expect(el.scrollTop).toBe(600)
    // The browser has not delivered the scroll event for the automatic write.
    el.userScroll(560)
    expect(api.atBottom.value).toBe(false)
    vi.advanceTimersByTime(200)
    grow(el, 30)
    api.pin()
    flushFrame()
    expect(el.scrollTop).toBe(560)
    wrapper.unmount()
  })

  it('detaches when upward input interrupts a smooth write before its scroll event', () => {
    const { el, api, wrapper } = mountPinned()
    el.userScroll(100)
    vi.advanceTimersByTime(200)
    api.smoothToBottom()
    for (let i = 0; i < 13; i++) flushFrame()
    const beforeInput = el.scrollTop
    expect(beforeInput).toBeGreaterThan(480)
    el.userScroll(beforeInput - 20)
    // Being inside the reattach slack must not turn this upward input into arrival.
    expect(api.atBottom.value).toBe(false)
    vi.advanceTimersByTime(200)
    grow(el, 30)
    flushFrame()
    expect(el.scrollTop).toBe(beforeInput - 20)
    wrapper.unmount()
  })

  it('a layout scroll event never re-attaches a reader near the bottom', () => {
    const { el, api, wrapper } = mountPinned(true, true)
    el.userScroll(420)
    vi.advanceTimersByTime(1000)
    // Native anchoring / clamp moves the offset; it is still inside the threshold.
    el.scrollHeight = 990
    el.scrollTop = 470
    el.fireScroll()
    expect(api.atBottom.value).toBe(false)
    el.writes = []
    grow(el, 60)
    api.pin()
    flushFrame()
    expect(el.writes).toEqual([])
    wrapper.unmount()
  })

  it('scrolling back down to the bottom re-attaches', () => {
    const { el, api, wrapper } = mountPinned()
    el.userScroll(100)
    expect(api.atBottom.value).toBe(false)
    vi.advanceTimersByTime(1000)
    el.userScroll(500)
    expect(api.atBottom.value).toBe(true)
    expect(api.arrivedBottom.value).toBe(true)
    vi.advanceTimersByTime(1000)
    grow(el, 30)
    expect(el.scrollTop).toBe(530)
    wrapper.unmount()
  })

  it('scrolling down onto a growing tail re-attaches within a small slack', () => {
    const { el, api, wrapper } = mountPinned()
    el.userScroll(100)
    el.scrollHeight = 1030 // a line streamed in while the user scrolls down
    el.userScroll(500)
    expect(api.atBottom.value).toBe(true)
    wrapper.unmount()
  })

  it('a scroll-up gesture with growth landing mid-gesture stays detached', () => {
    const { el, api, wrapper } = mountPinned()
    el.userScroll(300)
    el.scrollHeight = 1040
    el.fireScroll() // same offset, larger range: neither up nor arrived
    expect(api.atBottom.value).toBe(false)
    wrapper.unmount()
  })

  it('a click on message content does not pause following', () => {
    const { el, api, wrapper } = mountPinned()
    el.fireInput('pointerdown', document.createElement('button'))
    // The expand it triggers clamps then regrows before the observer runs.
    el.scrollHeight = 980
    el.scrollTop = 480
    el.scrollHeight = 1100
    el.fireScroll()
    expect(api.atBottom.value).toBe(true)
    expect(el.scrollTop).toBe(600)
    api.pin()
    el.scrollHeight += 10
    flushFrame()
    expect(el.scrollTop).toBe(610)
    wrapper.unmount()
  })

  it('Space on a focused button presses it and does not pause following', () => {
    const { el, api, wrapper, captureAnchor } = mountPinned()
    el.fireInput('keydown', document.createElement('button'), { key: ' ' })
    // The press answers a gate; its shorter frame clamps and the next regrows.
    const restore = captureAnchor()
    el.scrollHeight = 900
    el.scrollTop = 400
    el.scrollHeight = 1040
    restore()
    expect(el.scrollTop).toBe(540)
    el.fireScroll()
    expect(api.atBottom.value).toBe(true)
    api.pin()
    el.scrollHeight += 10
    flushFrame()
    expect(el.scrollTop).toBe(550)
    wrapper.unmount()
  })

  const pointer = (type: string, x: number, buttons = 1) =>
    Object.assign(new Event(type), {
      pointerId: 1,
      pointerType: 'mouse',
      button: 0,
      buttons,
      clientX: x,
      clientY: 100,
    })

  const pressContent = (el: FakeEl) => {
    const event = pointer('pointerdown', 100)
    Object.defineProperty(event, 'target', { value: document.createElement('p') })
    el.inputListeners.get('pointerdown')?.forEach((fn) => fn(event))
  }

  it.each([true, false])('lets a held text selection scroll upward (generating=%s)', (gen) => {
    const { el, api, wrapper } = mountPinned(gen)
    pressContent(el)
    window.dispatchEvent(Object.assign(pointer('pointermove', 120), { clientY: 80 }))
    vi.advanceTimersByTime(1000) // pause while still holding the selection
    grow(el, 20)
    expect(el.scrollTop).toBe(500)
    el.scrollTop = 450
    el.fireScroll()
    expect(api.atBottom.value).toBe(false)
    window.dispatchEvent(pointer('pointerup', 120, 0))
    vi.advanceTimersByTime(200)
    grow(el, 30)
    expect(el.scrollTop).toBe(450)
    api.forceToBottom()
    grow(el, 20)
    expect(el.scrollTop).toBe(570)
    wrapper.unmount()
  })

  it.each(['pointerup', 'pointercancel'])(
    'clears a content press on %s without blocking follow',
    (type) => {
      const { el, wrapper } = mountPinned()
      pressContent(el)
      window.dispatchEvent(pointer(type, 100, 0))
      window.dispatchEvent(pointer('pointermove', 120))
      grow(el, 20)
      expect(el.scrollTop).toBe(520)
      wrapper.unmount()
    }
  )

  it('a held scrollbar drag stays user input past the idle window until release', () => {
    const { el, api, wrapper } = mountPinned()
    el.fireInput('pointerdown', el)
    vi.advanceTimersByTime(1000) // user pauses mid-drag
    el.scrollTop = 300
    el.fireScroll()
    expect(api.atBottom.value).toBe(false)
    window.dispatchEvent(new Event('pointerup'))
    vi.advanceTimersByTime(1000)
    el.writes = []
    grow(el, 50)
    expect(el.writes).toEqual([])
    wrapper.unmount()
  })

  it('a resting finger is not a scroll; a pan and its momentum are', () => {
    const { el, api, wrapper } = mountPinned()
    el.fireInput('touchstart')
    grow(el, 20)
    expect(el.scrollTop).toBe(520) // still following
    el.fireInput('touchmove', el, { touches: [{ clientY: 120 }] })
    el.fireInput('touchend')
    vi.advanceTimersByTime(100)
    el.scrollTop = 300 // momentum continues after lift
    el.fireScroll()
    expect(api.atBottom.value).toBe(false)
    wrapper.unmount()
  })

  // A pan flung upward that is still coasting when `ms` have passed.
  const flingUp = (el: FakeEl, ms: number) => {
    el.fireInput('touchstart')
    el.fireInput('touchmove', el, { touches: [{ clientY: 120 }] })
    el.fireInput('touchend')
    el.scrollTop = 0
    el.fireScroll()
    vi.advanceTimersByTime(ms)
  }

  it('returning to the bottom mid-fling drops the leftover momentum and lands there', () => {
    const { el, api, wrapper } = mountPinned(false, true)
    flingUp(el, 50)
    api.smoothToBottom()
    expect(el.style.overflowY).toBe('hidden') // scrolling disabled: the fling is dropped
    flushFrame()
    expect(el.style.overflowY).toBe('hidden') // held across a rendered frame
    flushFrame()
    expect(el.style.overflowY).toBe('') // the reader can scroll again
    for (let frame = 0; frame < 50; frame++) flushFrame()
    expect(el.scrollTop).toBe(500)
    expect(api.arrivedBottom.value).toBe(true)
    expect(api.atBottom.value).toBe(true)
    wrapper.unmount()
  })

  it('drops a fling once: a second return leaves scrolling enabled', () => {
    const { el, api, wrapper } = mountPinned(false, true)
    flingUp(el, 50)
    api.smoothToBottom()
    for (let frame = 0; frame < 50; frame++) flushFrame()
    el.scrollTop = 0
    el.fireScroll()
    api.smoothToBottom()
    expect(el.style.overflowY).toBe('')
    wrapper.unmount()
  })

  // A busy page can go far past the idle window between the scroll events of a
  // fling that is still coasting; the main thread cannot tell that from rest.
  it('drops a fling that has sent no scroll event for a long while', () => {
    const { el, api, wrapper } = mountPinned(false, true)
    flingUp(el, 1000)
    api.smoothToBottom()
    expect(el.style.overflowY).toBe('hidden')
    for (let frame = 0; frame < 50; frame++) flushFrame()
    expect(el.style.overflowY).toBe('')
    expect(el.scrollTop).toBe(500)
    wrapper.unmount()
  })

  it.each([
    ['after a wheel scroll', (el: FakeEl) => el.userScroll(0)],
    [
      'after a fling a wheel scroll took over',
      (el: FakeEl) => {
        flingUp(el, 50)
        el.userScroll(0)
      },
    ],
    [
      'after a fling a resting finger stopped',
      (el: FakeEl) => {
        flingUp(el, 50)
        el.fireInput('touchstart')
        el.fireInput('touchend')
      },
    ],
  ])('returning to the bottom %s leaves scrolling enabled', (_case, scrollAway) => {
    const { el, api, wrapper } = mountPinned(false, true)
    scrollAway(el)
    api.smoothToBottom()
    for (let frame = 0; frame < 50; frame++) {
      expect(el.style.overflowY).toBe('')
      flushFrame()
    }
    expect(el.scrollTop).toBe(500)
    wrapper.unmount()
  })

  it('only scrolling keys count as input', () => {
    const { el, api, wrapper } = mountPinned()
    const keyListeners = el.inputListeners.get('keydown') ?? new Set()
    keyListeners.forEach((fn) => fn(new KeyboardEvent('keydown', { key: 'a' })))
    el.scrollHeight = 1050
    el.fireScroll()
    expect(api.atBottom.value).toBe(true)
    keyListeners.forEach((fn) => fn(new KeyboardEvent('keydown', { key: 'PageUp' })))
    el.scrollTop = 100
    el.fireScroll()
    expect(api.atBottom.value).toBe(false)
    wrapper.unmount()
  })

  it('at rest, a layout event near the bottom keeps the pin; a far jump detaches', () => {
    const { el, api, wrapper } = mountPinned(false)
    api.forceToBottom() // mount lands on the bottom
    el.fireScroll()
    el.scrollHeight = 1032
    el.fireScroll()
    expect(api.atBottom.value).toBe(true)
    expect(el.scrollTop).toBe(532)
    el.scrollTop = 0 // find-in-page jumps to the top
    el.fireScroll()
    expect(api.atBottom.value).toBe(false)
    wrapper.unmount()
  })

  it('at rest, an input-less jump within one screen but past the threshold detaches', () => {
    const { el, api, wrapper } = mountPinned(false)
    api.forceToBottom()
    el.fireScroll()
    el.scrollTop = 200 // find-in-page lands 300px above the bottom: beyond 200, within 500
    el.fireScroll()
    expect(api.atBottom.value).toBe(false)
    expect(el.scrollTop).toBe(200)
    wrapper.unmount()
  })

  it('forceToBottom re-attaches a detached reader', () => {
    const { el, api, wrapper } = mountPinned()
    el.userScroll(100)
    vi.advanceTimersByTime(1000)
    api.forceToBottom()
    expect(api.atBottom.value).toBe(true)
    grow(el, 25)
    expect(el.scrollTop).toBe(525)
    wrapper.unmount()
  })

  it.each([false, true])('resumes final growth after selection (generating=%s)', async (gen) => {
    const { el, api, isGenerating, wrapper } = mountPinned(gen)
    pressContent(el)
    window.dispatchEvent(pointer('pointermove', 120))
    grow(el, 30)
    expect(api.arrivedBottom.value).toBe(false)
    isGenerating.value = false
    await nextTick()
    window.dispatchEvent(pointer('pointerup', 120, 0))
    vi.advanceTimersByTime(1000)
    flushFrame()
    const actual = {
      top: el.scrollTop,
      following: api.atBottom.value,
      arrived: api.arrivedBottom.value,
    }
    wrapper.unmount()
    expect(actual).toEqual({ top: 530, following: true, arrived: true })
  })

  it('native anchoring during a gesture never reattaches a reader', () => {
    const { el, api, wrapper } = mountPinned()
    el.userScroll(480)
    expect(api.atBottom.value).toBe(false)
    // Content above the viewport grows; native anchoring preserves what is visible.
    el.scrollHeight += 20
    el.scrollTop += 20
    el.fireScroll()
    expect(api.atBottom.value).toBe(false)
    vi.advanceTimersByTime(1000)
    grow(el, 30)
    flushFrame()
    expect(el.scrollTop).toBe(500)
    wrapper.unmount()
  })

  it('a shrink onto the bottom during a gesture does not reattach a reader', () => {
    const { el, api, wrapper } = mountPinned()
    el.userScroll(480)
    el.scrollHeight = 900
    el.scrollTop = 400 // native clamp as content collapses
    el.fireScroll()
    expect(api.arrivedBottom.value).toBe(true)
    expect(api.atBottom.value).toBe(false)
    vi.advanceTimersByTime(1000)
    grow(el, 100)
    flushFrame()
    expect(el.scrollTop).toBe(400)
    wrapper.unmount()
  })

  it('a paused touch pan holds the gate until release, then catches up', () => {
    const { el, api, wrapper } = mountPinned(false)
    el.fireInput('touchstart')
    el.fireInput('touchmove', el, { touches: [{ clientY: 120 }] })
    grow(el, 30)
    vi.advanceTimersByTime(1000)
    flushFrame()
    expect(el.scrollTop).toBe(500)
    el.fireInput('touchend')
    vi.advanceTimersByTime(200)
    flushFrame()
    expect(el.scrollTop).toBe(530)
    expect(api.arrivedBottom.value).toBe(true)
    wrapper.unmount()
  })

  it('a resting finger on viewport padding keeps following', () => {
    const { el, wrapper } = mountPinned()
    const press = Object.assign(new Event('pointerdown'), {
      pointerType: 'touch',
      pointerId: 1,
      button: 0,
    })
    Object.defineProperty(press, 'target', { value: el })
    el.inputListeners.get('pointerdown')?.forEach((fn) => fn(press))
    el.fireInput('touchstart')
    grow(el, 30)
    const actual = el.scrollTop
    window.dispatchEvent(new Event('pointerup'))
    wrapper.unmount()
    expect(actual).toBe(530)
  })

  const sendDirection = (el: FakeEl, source: string, down: boolean) => {
    if (source === 'wheel') el.fireInput('wheel', el, { deltaY: down ? 30 : -30 })
    else if (source === 'keyboard') el.fireInput('keydown', el, { key: down ? 'End' : 'Home' })
    else if (source === 'touch') {
      el.fireInput('touchstart')
      el.fireInput('touchmove', el, { touches: [{ clientY: down ? 80 : 120 }] })
      el.fireInput('touchend')
    } else {
      pressContent(el)
      window.dispatchEvent(Object.assign(pointer('pointermove', 120), { clientY: down ? 120 : 80 }))
      window.dispatchEvent(pointer('pointerup', 120, 0))
    }
  }

  it.each(['wheel', 'keyboard', 'touch', 'selection'])(
    'restores follow after a layout clamp and regrowth (%s)',
    (source) => {
      const { el, api, wrapper } = mountPinned()
      sendDirection(el, source, false)
      el.scrollTop = 480
      el.fireScroll()
      el.scrollHeight = 900
      el.scrollTop = 400
      el.fireScroll()
      expect(api.atBottom.value).toBe(false)
      grow(el, 100)
      sendDirection(el, source, true)
      el.scrollTop = 500
      el.fireScroll()
      const follows = api.atBottom.value
      vi.advanceTimersByTime(300)
      grow(el, 30)
      flushFrame()
      const top = el.scrollTop
      wrapper.unmount()
      expect({ follows, top }).toEqual({ follows: true, top: 530 })
    }
  )
  it.each(['wheel', 'keyboard', 'touch', 'selection'])(
    'combined layout changes cannot reverse upward intent (%s)',
    (source) => {
      const { el, api, wrapper } = mountPinned()
      sendDirection(el, source, false)
      el.scrollTop = 470
      el.fireScroll()
      // +20 above the anchor, -20 below it: range is unchanged but native
      // anchoring advances scrollTop, without any downward user input.
      el.scrollTop += 20
      el.fireScroll()
      const follows = api.atBottom.value
      wrapper.unmount()
      expect(follows).toBe(false)
    }
  )
  it.each([
    { deltaX: 100, deltaY: 0 },
    { deltaY: 100, ctrlKey: true },
  ])('ignores horizontal scrolling and zoom input (%j)', (input) => {
    const { el, wrapper } = mountPinned()
    el.fireInput('wheel', el, input)
    grow(el, 30)
    expect(el.scrollTop).toBe(530)
    wrapper.unmount()
  })

  it('does not turn editing keys into viewport navigation', () => {
    const { el, wrapper } = mountPinned()
    el.fireInput('keydown', document.createElement('textarea'), { key: 'Home' })
    grow(el, 30)
    expect(el.scrollTop).toBe(530)
    wrapper.unmount()
  })

  it('expires downward intent before later layout changes', () => {
    const { el, api, wrapper } = mountPinned()
    el.userScroll(100)
    el.userScroll(200)
    vi.advanceTimersByTime(1000)
    el.scrollTop = 500
    el.fireScroll()
    expect(api.atBottom.value).toBe(false)
    grow(el, 30)
    flushFrame()
    expect(el.scrollTop).toBe(500)
    wrapper.unmount()
  })

  it.each([false, true])(
    'rechecks input before restoring a captured bottom anchor (scrolled=%s)',
    (scrolled) => {
      const { el, api, captureAnchor, wrapper } = mountPinned()
      const restore = captureAnchor()
      el.fireInput('wheel', el, { deltaY: -30 })
      if (scrolled) {
        el.scrollTop = 470
        el.fireScroll()
      }
      el.scrollHeight += 100
      restore()
      expect(el.scrollTop).toBe(scrolled ? 470 : 500)
      expect(api.atBottom.value).toBe(!scrolled)
      wrapper.unmount()
    }
  )

  it('removes window and input listeners on unmount', () => {
    const remove = vi.spyOn(window, 'removeEventListener')
    const { el, wrapper } = mountPinned()
    wrapper.unmount()
    expect(remove.mock.calls.map(([type]) => type)).toEqual(
      expect.arrayContaining(['pointerup', 'pointercancel', 'pointermove'])
    )
    for (const type of ['wheel', 'touchstart', 'touchmove', 'touchend', 'pointerdown', 'keydown'])
      expect(el.inputListeners.get(type)?.size ?? 0).toBe(0)
    remove.mockRestore()
  })
})
