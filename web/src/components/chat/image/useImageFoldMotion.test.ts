import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, ref, watch } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useImageFoldMotion } from './useImageFoldMotion'

// The motion runs on a springDriver (rAF-based); tests step frames by hand.
let now = 0
let pending: Array<(t: number) => void> = []
const frame = (ms = 1000 / 60) => {
  now += ms
  for (const cb of pending.splice(0)) cb(now)
}
const frames = (n: number) => {
  for (let i = 0; i < n; i++) frame()
}
let reduced = false
let resized: ResizeObserverCallback | undefined

beforeEach(() => {
  now = 0
  pending = []
  reduced = false
  resized = undefined
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (cb: (t: number) => void) => pending.push(cb))
  vi.stubGlobal('cancelAnimationFrame', () => {
    pending.length = 0
  })
  vi.stubGlobal('matchMedia', () => ({
    get matches() {
      return reduced
    },
    addEventListener() {},
    removeEventListener() {},
  }))
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: ResizeObserverCallback) {
        resized = callback
      }
      observe() {}
      disconnect() {}
    }
  )
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

// Four pictures 242px tall: spread one under another 4px apart, or piled at the pile's
// top margin (8px; none at the sides). The first is `first` wide, the others 242. The
// toggle (40×24) stands 12px beside the first picture's column, at its bottom: spread,
// that column is the first picture's own width; piled, the widest of the pile. The root
// rests 980px tall spread and 262px piled.
const STEP = 246
const HEIGHT = { folded: 262, open: 980 }
const GAP = 12
const TOGGLE = 40

function setup(
  options: {
    folded?: boolean
    end?: boolean
    play?: boolean
    visible?: boolean
    first?: number
  } = {}
) {
  const folded = ref(options.folded ?? false)
  // What the DOM lays out: the patch brings the new state's layout after the motion has
  // read the old one.
  let piled = folded.value
  const widths = [options.first ?? 242, 242, 242, 242]
  const column = () => (piled ? Math.max(...widths.slice(0, 3)) : (widths[0] as number))
  // Spread, a wider picture below spans both columns.
  const rootWidth = () => Math.max(column() + GAP + TOGGLE, piled ? 0 : 242)
  // The pictures stand against the left edge, or a user's right one.
  const left = (x: number, width: number) => (options.end ? rootWidth() - x - width : x)
  const root = document.createElement('div')
  document.body.append(root)
  const place = (el: HTMLElement, at: () => { x: number; y: number; width: number }) => {
    root.append(el)
    Object.defineProperties(el, {
      offsetParent: { get: () => root },
      offsetLeft: { get: () => left(at().x, at().width) },
      offsetTop: { get: () => at().y },
      offsetWidth: { get: () => at().width },
    })
    return el
  }
  const toggleEl = place(document.createElement('button'), () => ({
    x: column() + GAP,
    y: (piled ? 8 : 0) + 242 - 24,
    width: TOGGLE,
  }))
  const pictures = widths.map((width, i) =>
    place(document.createElement('div'), () => ({ x: 0, y: piled ? 8 : i * STEP, width }))
  )
  Object.defineProperty(root, 'offsetWidth', { get: () => rootWidth() })
  const top = options.visible === false ? -2000 : 100
  root.getBoundingClientRect = () =>
    ({ width: 242, height: 300, top, bottom: top + 300 }) as DOMRect
  vi.spyOn(window, 'getComputedStyle').mockImplementation(
    (el) =>
      ({
        width: '242px',
        height: (el as HTMLElement).style.height || `${piled ? HEIGHT.folded : HEIGHT.open}px`,
      }) as CSSStyleDeclaration
  )
  let moving: ReturnType<typeof useImageFoldMotion>['moving'] | undefined
  const wrapper = mount(
    defineComponent({
      setup() {
        moving = useImageFoldMotion({
          root: ref(root),
          folded,
          carried: () => [toggleEl, ...pictures],
          mayPlay: () => options.play ?? true,
          alignEnd: () => !!options.end,
        }).moving
        watch(folded, (value) => (piled = value), { flush: 'post' })
        return () => null
      },
    })
  )
  const toggle = async () => {
    folded.value = !folded.value
    await flushPromises()
  }
  const height = () => root.style.height
  const unfold = () => root.style.getPropertyValue('--unfold')
  const travelOf = (el: HTMLElement) =>
    ['--fold-from-x', '--fold-from-y', '--fold-span-x', '--fold-span-y'].map((name) =>
      el.style.getPropertyValue(name)
    )
  const travel = (i: number) => travelOf(pictures[i] as HTMLElement)
  return {
    root,
    wrapper,
    toggle,
    height,
    unfold,
    travel,
    toggleTravel: () => travelOf(toggleEl),
    moving: () => moving?.value,
  }
}

describe('useImageFoldMotion', () => {
  it('spreads a pile from where it is painted on the layout spring, and leaves nothing at rest', async () => {
    const fold = setup({ folded: true })
    await fold.toggle()
    // Held at its painted height across the patch; every picture painted on the pile.
    expect(fold.height()).toBe('262px')
    expect(fold.unfold()).toBe('0')
    expect(fold.moving()).toBe(true)
    // The last picture's way: from the pile (8px down) to its place three steps down.
    expect(fold.travel(3)).toEqual(['0px', `${8 - 3 * STEP}px`, '0px', `${3 * STEP - 8}px`])
    // The toggle rides with the first picture: from beside the pile to beside it, spread.
    expect(fold.toggleTravel()).toEqual(['0px', '8px', '0px', '-8px'])
    // The clock starts once the patched frame has painted: nothing moves on it.
    frame()
    frame()
    expect(fold.height()).toBe('262px')
    frames(6)
    const early = parseFloat(fold.height())
    expect(early).toBeGreaterThan(262)
    expect(Number(fold.unfold())).toBeGreaterThan(0)
    frames(6)
    expect(parseFloat(fold.height())).toBeGreaterThan(early)
    frames(200)
    expect(fold.moving()).toBe(false)
    expect(fold.root.getAttribute('style')).toBe('')
    expect(fold.travel(3)).toEqual(['', '', '', ''])
  })

  it('settles within half a second, however far the pictures travel', async () => {
    // 262 to 980px: four pictures spreading 718px.
    for (const folded of [true, false]) {
      const fold = setup({ folded })
      await fold.toggle()
      frames(30)
      expect(fold.moving()).toBe(false)
      expect(fold.root.getAttribute('style')).toBe('')
      fold.wrapper.unmount()
    }
  })

  it('folds a list into the pile the same way, from the list it painted', async () => {
    const fold = setup()
    await fold.toggle()
    expect(fold.height()).toBe('980px')
    expect(fold.unfold()).toBe('1')
    // Laid out on the pile now; its way runs from there to its place in the list, where
    // it is painted (fully open) until the motion moves it.
    expect(fold.travel(2)).toEqual(['0px', '0px', '0px', `${2 * STEP - 8}px`])
    frames(10)
    expect(parseFloat(fold.height())).toBeLessThan(980)
    frames(200)
    expect(fold.root.getAttribute('style')).toBe('')
  })

  it('turns back mid-flight from the frame on screen, keeping its speed', async () => {
    const fold = setup({ folded: true })
    await fold.toggle()
    frames(10)
    const before = parseFloat(fold.height())
    frame()
    const at = parseFloat(fold.height())
    const speed = at - before
    expect(speed).toBeGreaterThan(0)

    await fold.toggle()
    // No jump: the pile's layout is in, painted where the spread had reached.
    expect(parseFloat(fold.height())).toBe(at)
    expect(fold.travel(1)).toEqual(['0px', '0px', '0px', `${STEP - 8}px`])
    frame()
    // It bends: it moves on the very next frame (a start from rest holds its first frame),
    // and by no more than a frame's travel at the speed it had (no jump).
    const next = parseFloat(fold.height())
    expect(next).not.toBe(at)
    expect(Math.abs(next - at)).toBeLessThanOrEqual(speed + 0.5)
    frames(300)
    expect(fold.moving()).toBe(false)
    expect(fold.root.getAttribute('style')).toBe('')
  })

  it.each([
    ['reduced motion', { reduce: true }],
    ['the pictures are off screen', { visible: false }],
    ['the change is neither the reader’s nor a turn they watched begin', { play: false }],
  ])(
    'lands at once when %s',
    async (_, options: { reduce?: boolean; visible?: boolean; play?: boolean }) => {
      reduced = !!options.reduce
      const fold = setup({ folded: true, visible: options.visible, play: options.play })
      await fold.toggle()
      expect(fold.moving()).toBe(false)
      expect(fold.root.getAttribute('style')).toBeNull()
      expect(pending).toHaveLength(0)
    }
  )

  it('lands at once when a picture resizes mid-flight, or the window does', async () => {
    const fold = setup({ folded: true })
    await fold.toggle()
    frames(8)
    const entry = (height: number) =>
      [
        { target: fold.root.firstElementChild, contentRect: { width: 240, height } },
      ] as unknown as ResizeObserverEntry[]
    resized?.(entry(240), {} as ResizeObserver)
    expect(fold.moving()).toBe(true)
    resized?.(entry(300), {} as ResizeObserver)
    expect(fold.moving()).toBe(false)
    expect(fold.root.getAttribute('style')).toBe('')

    await fold.toggle()
    frames(4)
    expect(fold.moving()).toBe(true)
    window.dispatchEvent(new Event('resize'))
    expect(fold.moving()).toBe(false)
    expect(fold.root.getAttribute('style')).toBe('')
  })

  it('stops and leaves nothing behind when the row unmounts mid-flight', async () => {
    const fold = setup({ folded: true })
    await fold.toggle()
    frames(8)
    fold.wrapper.unmount()
    expect(fold.root.getAttribute('style')).toBe('')
    frames(20)
    expect(fold.root.getAttribute('style')).toBe('')
  })

  it.each([
    ['the left', false, 1],
    ["a user's right", true, -1],
  ])(
    'carries the toggle between a wider pile and a narrower first picture, measured from %s edge',
    async (_, end, sign) => {
      // The first picture is 160 wide: spread, the toggle stands 12px beside it; piled, 12px
      // beside the pile, which is as wide as its widest picture (242).
      const fold = setup({ folded: true, end, first: 160 })
      await fold.toggle()
      const dx = 160 + GAP - (242 + GAP)
      expect(fold.toggleTravel()).toEqual([`${sign * -dx}px`, '8px', `${sign * dx}px`, '-8px'])
    }
  )
})
