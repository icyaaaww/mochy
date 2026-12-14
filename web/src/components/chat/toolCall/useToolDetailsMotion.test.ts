import { mount } from '@vue/test-utils'
import { defineComponent, nextTick } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useToolDetailsMotion } from './useToolDetailsMotion'
import { captureBottomAnchorKey } from '../messageBubble/useStickToBottom'

// The disclosure runs on a springDriver (rAF-based); tests step frames by hand.
let now = 0
let pending: Array<(t: number) => void> = []
const frame = (ms = 1000 / 60) => {
  now += ms
  const run = pending.splice(0)
  for (const cb of run) cb(now)
}
const frames = (n: number) => {
  for (let i = 0; i < n; i++) frame()
}

beforeEach(() => {
  now = 0
  pending = []
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (cb: (t: number) => void) => {
    pending.push(cb)
    return pending.length
  })
  vi.stubGlobal('cancelAnimationFrame', () => {
    pending.length = 0
  })
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

function setup(anchor?: () => () => void) {
  let motion: ReturnType<typeof useToolDetailsMotion> | undefined
  const wrapper = mount(
    defineComponent({
      setup() {
        motion = useToolDetailsMotion({ flow: () => true })
        return () => null
      },
    }),
    { global: { provide: anchor ? { [captureBottomAnchorKey as symbol]: anchor } : {} } }
  )
  const element = document.createElement('div')
  document.body.append(element)
  let height = 180
  vi.spyOn(element, 'getBoundingClientRect').mockImplementation(() => ({
    height,
    width: 300,
    top: 0,
    bottom: height,
    left: 0,
    right: 300,
    x: 0,
    y: 0,
    toJSON() {},
  }))
  return {
    motion: () => {
      if (!motion) throw Error('missing host')
      return motion
    },
    element,
    height: (value: number) => {
      height = value
    },
    cleanup: () => {
      wrapper.unmount()
      element.remove()
    },
  }
}

describe('tool disclosure motion', () => {
  it('collapses from the height on screen, not from content a tool result just added', () => {
    let painted: ResizeObserverCallback = () => {}
    vi.stubGlobal(
      'ResizeObserver',
      class {
        constructor(callback: ResizeObserverCallback) {
          painted = callback
        }
        observe() {}
        disconnect() {}
      }
    )
    const s = setup()
    try {
      s.motion().track(s.element)
      painted(
        [
          { target: s.element, borderBoxSize: [{ inlineSize: 300, blockSize: 59 }] },
        ] as unknown as ResizeObserverEntry[],
        {} as ResizeObserver
      )
      // The result text is patched in the same render that starts the collapse.
      s.height(68)
      s.motion().beforeLeave(s.element)
      s.motion().leave(s.element, vi.fn())
      // Spring driver pins the start height on the element before the first frame.
      expect(s.element.style.height).toBe('59px')
    } finally {
      s.cleanup()
    }
  })

  it('reverses a collapse from its painted frame even after v-show hides it', async () => {
    const s = setup()
    s.element.style.paddingTop = '6px'
    s.element.style.marginTop = '4px'
    const done = vi.fn(),
      reopened = vi.fn()
    try {
      s.motion().beforeLeave(s.element)
      s.motion().leave(s.element, done)
      expect(s.element.inert).toBe(true)
      frames(6)
      const painted = parseFloat(s.element.style.height)
      expect(painted).toBeGreaterThan(0)
      expect(painted).toBeLessThan(180)
      // v-show hides the pane; its layout box measures nothing from here.
      s.height(0)
      s.element.style.display = 'none'
      s.motion().cancel(s.element)
      expect(done).toHaveBeenCalledOnce()
      s.height(180)
      s.element.style.display = ''
      s.motion().beforeEnter(s.element)
      s.motion().enter(s.element, reopened)
      await nextTick()
      // The reopen starts where the cancelled collapse was painted.
      expect(parseFloat(s.element.style.height)).toBeCloseTo(painted, 5)
      frames(80)
      expect(reopened).toHaveBeenCalledOnce()
      expect(s.element.style.height).toBe('')
      expect(s.element.style.width).toBe('')
      expect(s.element.style.paddingTop).toBe('6px')
      expect(s.element.style.marginTop).toBe('4px')
      expect(s.element.inert).not.toBe(true)
      expect(s.element.dataset.toolDetailsMotion).toBeUndefined()
    } finally {
      s.cleanup()
    }
  })

  it('animates padding and margin down to zero instead of snapping the last pixels', () => {
    const s = setup()
    s.element.style.paddingTop = '6px'
    s.element.style.paddingBottom = '6px'
    s.element.style.marginTop = '4px'
    const done = vi.fn()
    try {
      s.motion().leave(s.element, done)
      expect(s.element.style.paddingTop).toBe('6px')
      const paddings: number[] = []
      for (let i = 0; i < 80 && !done.mock.calls.length; i++) {
        frame()
        if (s.element.dataset.toolDetailsMotion === 'leave')
          paddings.push(parseFloat(s.element.style.paddingTop))
      }
      // Closes gradually, all the way down, rather than snapping the last pixels.
      expect(paddings[1]!).toBeLessThan(6)
      expect(paddings[1]!).toBeGreaterThan(0)
      expect(paddings.at(-1)!).toBeLessThan(0.25)
      expect(done).toHaveBeenCalledOnce()
      // At rest the pane gets its own styles back; v-show hides it from here.
      expect(s.element.style.paddingTop).toBe('6px')
      expect(s.element.style.paddingBottom).toBe('6px')
      expect(s.element.style.marginTop).toBe('4px')
    } finally {
      s.cleanup()
    }
  })

  it('clips only the height while opening, keeping full-bleed sides visible', async () => {
    const s = setup()
    s.element.style.overflowX = 'auto'
    s.element.style.overflowY = 'auto'
    try {
      s.motion().enter(s.element, vi.fn())
      await nextTick()
      expect(s.element.style.overflowY).toBe('clip')
      expect(s.element.style.overflowX).toBe('visible')
      frames(80)
      expect(s.element.style.overflowX).toBe('auto')
      expect(s.element.style.overflowY).toBe('auto')
    } finally {
      s.cleanup()
    }
  })

  it('retargets to new content mid-open without restarting from rest', async () => {
    const s = setup()
    try {
      s.motion().enter(s.element, vi.fn())
      await nextTick()
      frames(6)
      const midHeight = parseFloat(s.element.style.height)
      expect(midHeight).toBeGreaterThan(0)
      expect(midHeight).toBeLessThan(180)
      // Content grows while it opens: the motion bends, not restarts.
      s.height(240)
      frames(2)
      // The step from midHeight is continuous (not a reset to 0).
      const after = parseFloat(s.element.style.height)
      expect(after).toBeGreaterThan(midHeight)
      expect(after - midHeight).toBeLessThan(midHeight)
      frames(80)
      expect(s.element.style.height).toBe('')
    } finally {
      s.cleanup()
    }
  })

  it('settles an active disclosure when motion preferences change and when unmounted', () => {
    let change = () => {}
    vi.spyOn(window, 'matchMedia').mockReturnValue({
      matches: false,
      addEventListener: (_event: string, callback: () => void) => {
        change = callback
      },
      removeEventListener: vi.fn(),
    } as unknown as MediaQueryList)
    const s = setup(),
      done = vi.fn()
    try {
      s.motion().leave(s.element, done)
      change()
      expect(done).toHaveBeenCalledOnce()
      expect(s.element.style.height).toBe('')
      expect(s.element.inert).not.toBe(true)
    } finally {
      s.cleanup()
    }
  })

  it('re-pins a pinned transcript only when streamed content changes the height', async () => {
    const events: string[] = []
    const s = setup(() => {
      events.push('capture')
      return () => events.push('restore')
    })
    const stream = async (text: string) => {
      s.element.append(text)
      await Promise.resolve()
      frame()
    }
    try {
      s.motion().enter(s.element, vi.fn())
      await nextTick()
      expect(events).toEqual(['capture', 'restore'])
      frames(3)
      // Content streams in without changing the destination height.
      await stream('a')
      await stream('b')
      expect(events.filter((e) => e === 'restore')).toHaveLength(1)
      // It grows: measure, bend toward it, and keep the transcript pinned.
      s.height(240)
      await stream('c')
      expect(events.filter((e) => e === 'restore')).toHaveLength(2)
      frames(80)
      expect(s.element.style.height).toBe('')
    } finally {
      s.cleanup()
    }
  })
})
