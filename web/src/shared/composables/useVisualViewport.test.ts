import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { holdVisualViewport, initVisualViewportFix, keyboardInsetStyle } from './useVisualViewport'

let viewport: EventTarget & { height: number; offsetTop: number; scale: number }
let clock: number
let cleanup: (() => void) | undefined
let app: HTMLDivElement
let frames: Map<number, FrameRequestCallback>
let sequence: number
function frame(elapsed = 16) {
  clock += elapsed
  const callbacks = [...frames.values()]
  frames.clear()
  callbacks.forEach((callback) => callback(clock))
}
const height = () => parseFloat(app.style.height)

function resize(height: number) {
  viewport.height = height
  viewport.dispatchEvent(new Event('resize'))
}

beforeEach(() => {
  clock = 0
  sequence = 0
  frames = new Map()
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    frames.set(++sequence, callback)
    return sequence
  })
  vi.stubGlobal('cancelAnimationFrame', (id: number) => frames.delete(id))
  app = document.createElement('div')
  app.id = 'app'
  document.body.append(app)
  viewport = Object.assign(new EventTarget(), { height: 844, offsetTop: 0, scale: 1 })
  vi.stubGlobal('visualViewport', viewport)
  vi.stubGlobal('innerHeight', 844)
  vi.stubGlobal('navigator', { maxTouchPoints: 1 })
  vi.spyOn(performance, 'now').mockImplementation(() => clock)
})
afterEach(() => {
  cleanup?.()
  cleanup = undefined
  app.remove()
  vi.unstubAllGlobals()
})

describe('mobile visual viewport', () => {
  it('moves the container smoothly without changing inherited root styles', () => {
    const rootStyle = document.documentElement.getAttribute('style')
    cleanup = initVisualViewportFix()
    resize(500)
    frame()
    expect(height()).toBeLessThan(844)
    expect(height()).toBeGreaterThan(800)
    for (let i = 0; i < 30; i++) frame()
    expect(height()).toBe(500)
    expect(frames.size).toBe(0)
    expect(document.documentElement.getAttribute('style')).toBe(rootStyle)
    resize(844)
    frame()
    expect(height()).toBeGreaterThan(500)
    expect(height()).toBeLessThan(544)
    frame(500)
    expect(height()).toBe(844)
  })

  it('retains motion across continuous updates without jumping or restarting at rest', () => {
    cleanup = initVisualViewportFix()
    resize(680)
    frame()
    frame()
    const before = height()
    frame()
    const step = before - height()
    const atResize = height()
    resize(580)
    expect(height()).toBe(atResize)
    frame()
    expect(atResize - height()).toBeGreaterThan(step)
    resize(500)
    let previous = height()
    for (let i = 0; i < 30; i++) {
      frame()
      expect(height()).toBeLessThanOrEqual(previous)
      expect(height()).toBeGreaterThanOrEqual(500)
      previous = height()
    }
    expect(height()).toBe(500)
  })

  it('settles at the new target when the keyboard closes during opening', () => {
    cleanup = initVisualViewportFix()
    resize(500)
    frame(60)
    resize(844)
    frame(500)
    expect(height()).toBe(844)
    expect(frames.size).toBe(0)
  })

  it('ignores a queued frame timestamp preceding the resize event', () => {
    cleanup = initVisualViewportFix()
    clock = 20
    resize(500)
    clock = 0
    frame(10)
    expect(height()).toBe(844)
    frame(500)
    expect(height()).toBe(500)
  })

  it('compensates browser panning without forcing document scroll', () => {
    const scrollTo = vi.spyOn(window, 'scrollTo')
    cleanup = initVisualViewportFix()
    viewport.offsetTop = 120
    viewport.dispatchEvent(new Event('scroll'))
    expect(app.style.top).toBe('120px')
    expect(scrollTo).not.toHaveBeenCalled()
    expect(app.style.height).toBe('844px')
  })

  it('does not relayout on pinch zoom', () => {
    cleanup = initVisualViewportFix()
    viewport.scale = 2
    resize(422)
    expect(app.style.height).toBe('844px')
  })

  it('respects reduced motion', () => {
    vi.mocked(window.matchMedia).mockReturnValue({ matches: true } as MediaQueryList)
    cleanup = initVisualViewportFix()
    resize(500)
    expect(app.style.height).toBe('500px')
    expect(frames.size).toBe(0)
  })

  it('updates window size immediately without the visual viewport API', () => {
    vi.stubGlobal('visualViewport', undefined)
    cleanup = initVisualViewportFix()
    vi.stubGlobal('innerHeight', 600)
    window.dispatchEvent(new Event('resize'))
    expect(app.style.height).toBe('600px')
    expect(frames.size).toBe(0)
  })

  it('keeps the layout still under a native menu and follows the keyboard once released', () => {
    cleanup = initVisualViewportFix()
    resize(500)
    frame(500)
    const release = holdVisualViewport()
    resize(844)
    viewport.offsetTop = 40
    viewport.dispatchEvent(new Event('scroll'))
    frame(500)
    expect(height()).toBe(500)
    expect(app.style.top).toBe('0px')
    viewport.offsetTop = 0
    release()
    // The keyboard closed while held, so release moves with the same closing motion.
    expect(frames.size).toBe(1)
    frame(500)
    expect(height()).toBe(844)
    resize(500)
    frame(500)
    expect(height()).toBe(500)
  })

  it('removes container overrides and event listeners on cleanup', () => {
    cleanup = initVisualViewportFix()
    resize(500)
    cleanup?.()
    resize(600)
    viewport.dispatchEvent(new Event('scroll'))
    expect(app.style.height).toBe('')
    expect(app.style.top).toBe('')
    expect(frames.size).toBe(0)
  })
})

// What lays out against the app's height without the keyboard (an empty conversation's
// greeting and watermark) reads how far the keyboard has shrunk it.
describe('keyboard inset', () => {
  const inset = () => keyboardInsetStyle.value?.['--keyboard-inset']

  it('is the keyboard’s height while it is up, and nothing once it is down', () => {
    cleanup = initVisualViewportFix()
    expect(inset()).toBeUndefined()
    resize(500)
    expect(inset()).toBe('344px')
    resize(844)
    expect(inset()).toBeUndefined()
  })

  it('leaves out a shrink no larger than browser bars', () => {
    cleanup = initVisualViewportFix()
    resize(764)
    expect(inset()).toBeUndefined()
    resize(763)
    expect(inset()).toBe('81px')
  })

  it('follows the keyboard under reduced motion too', () => {
    vi.mocked(window.matchMedia).mockReturnValue({ matches: true } as MediaQueryList)
    cleanup = initVisualViewportFix()
    resize(500)
    expect(inset()).toBe('344px')
  })

  it('holds under a native menu and pinch zoom, and catches up once released', () => {
    cleanup = initVisualViewportFix()
    const release = holdVisualViewport()
    resize(500)
    expect(inset()).toBeUndefined()
    release()
    expect(inset()).toBe('344px')
    viewport.scale = 2
    resize(844)
    expect(inset()).toBe('344px')
  })

  it('is gone after cleanup', () => {
    cleanup = initVisualViewportFix()
    resize(500)
    cleanup?.()
    cleanup = undefined
    expect(inset()).toBeUndefined()
  })
})

describe('chat keyboard motion', () => {
  // jsdom has no Web Animations: a keyframe animation on the test clock, with
  // linear interpolation between keyframes as the browser composites it. Like the
  // browser, a new one holds its first frame until the next frame starts it.
  type Keyframe = { offset: number; transform: string }
  type FakeAnimation = {
    start: number | null
    duration: number
    keyframes: Keyframe[]
    cancelled: boolean
    done: () => void
  }
  let animations: Map<Element, FakeAnimation>
  const translateY = (transform: string) =>
    parseFloat(transform.match(/translate3d\([^,]+,\s*([^,]+)px/)?.[1] ?? '0')
  const running = (el: Element) => {
    const animation = animations.get(el)
    return animation && !animation.cancelled ? animation : undefined
  }
  // Painted y offset, as getBoundingClientRect would add it.
  function shift(el: HTMLElement) {
    const animation = running(el)
    if (!animation) return translateY(el.style.transform)
    const p = Math.min(1, (clock - (animation.start ?? clock)) / animation.duration)
    const frames = animation.keyframes
    const i = Math.max(
      1,
      frames.findIndex((k) => k.offset >= p)
    )
    const [a, b] = [frames[i - 1]!, frames[i]!]
    const local = b.offset === a.offset ? 1 : (p - a.offset) / (b.offset - a.offset)
    return translateY(a.transform) + (translateY(b.transform) - translateY(a.transform)) * local
  }
  // Advance the clock; finished animations settle as the browser resolves them.
  async function tick(elapsed = 16) {
    frame(elapsed)
    for (const animation of animations.values()) {
      animation.start ??= clock
      if (!animation.cancelled && clock - animation.start >= animation.duration) animation.done()
    }
    await Promise.resolve()
    await Promise.resolve()
  }
  const moving = (el: HTMLElement) => !!running(el) || !!el.style.transform
  beforeEach(() => {
    animations = new Map()
    Object.defineProperty(document, 'timeline', {
      configurable: true,
      value: {
        get currentTime() {
          return clock
        },
      },
    })
    HTMLElement.prototype.animate = function (keyframes, options) {
      let done = () => {}
      const finished = new Promise<void>((resolve) => (done = resolve))
      const animation: FakeAnimation = {
        start: null,
        duration: Number((options as KeyframeAnimationOptions).duration),
        keyframes: keyframes as Keyframe[],
        cancelled: false,
        done,
      }
      animations.set(this, animation)
      return {
        get currentTime() {
          if (animation.cancelled) return null
          return Math.min(clock - (animation.start ?? clock), animation.duration)
        },
        set startTime(time: number) {
          animation.start = time
        },
        finished,
        cancel: () => void (animation.cancelled = true),
      } as unknown as Animation
    }
  })
  afterEach(() => {
    delete (HTMLElement.prototype as Partial<HTMLElement>).animate
    Reflect.deleteProperty(document, 'timeline')
  })
  function chat(pinned = true) {
    app.innerHTML =
      '<div data-keyboard-scroll><div data-keyboard-content></div></div><div data-keyboard-composer></div>'
    const scroll = app.querySelector<HTMLElement>('[data-keyboard-scroll]')!
    const content = app.querySelector<HTMLElement>('[data-keyboard-content]')!
    const composer = app.querySelector<HTMLElement>('[data-keyboard-composer]')!
    Object.defineProperties(scroll, {
      // Content painted below its place extends the scroll range, as browsers do.
      scrollHeight: { get: () => 2000 + Math.max(0, shift(content)) },
      clientHeight: { get: () => height() - 100 },
    })
    scroll.scrollTop = pinned ? 1256 : 400
    const rect = (top: number) => ({ top, y: top, width: 380 }) as DOMRect
    vi.spyOn(composer, 'getBoundingClientRect').mockImplementation(() =>
      rect(height() - 100 + shift(composer))
    )
    vi.spyOn(content, 'getBoundingClientRect').mockImplementation(() =>
      rect(-scroll.scrollTop + shift(content))
    )
    return { scroll, composer, content }
  }
  const visible = (el: HTMLElement) => el.getBoundingClientRect().top

  it('relayouts once and moves the composer and pinned messages from where they were', async () => {
    cleanup = initVisualViewportFix()
    const { scroll, composer, content } = chat()
    resize(500)
    expect(height()).toBe(500)
    expect(scroll.scrollTop).toBe(1600)
    // Painted where they were until the motion starts.
    expect(shift(composer)).toBe(344)
    expect(shift(content)).toBe(344)
    expect(visible(composer)).toBe(744)
    // The motion runs on the animation clock, not on page frames.
    expect(frames.size).toBe(0)
    await tick()
    expect(visible(composer)).toBe(744)
    let previous = visible(composer)
    const steps: number[] = []
    while (moving(composer)) {
      await tick()
      steps.push(previous - visible(composer))
      expect(visible(composer)).toBeLessThanOrEqual(previous)
      previous = visible(composer)
      expect(steps.length).toBeLessThan(60)
    }
    // Moves from the first frame, no frame takes more than a sixth of the way.
    expect(steps[0]).toBeGreaterThan(0)
    expect(Math.max(...steps)).toBeLessThan(344 / 6)
    expect(visible(composer)).toBe(400)
    expect(moving(content)).toBe(false)
    expect(content.style.transform).toBe('')
  })

  it('leaves a history reader at the same message position', () => {
    cleanup = initVisualViewportFix()
    const { scroll, composer, content } = chat(false)
    resize(500)
    expect(scroll.scrollTop).toBe(400)
    expect(shift(composer)).toBe(344)
    expect(moving(content)).toBe(false)
    resize(844)
    expect(scroll.scrollTop).toBe(400)
    expect(height()).toBe(844)
  })

  it('reverses from the painted position at its speed when the keyboard turns back', async () => {
    cleanup = initVisualViewportFix()
    const { composer } = chat(false)
    resize(500)
    for (let i = 0; i < 4; i++) await tick()
    const before = visible(composer)
    await tick()
    const lastStep = before - visible(composer)
    const atTurn = visible(composer)
    resize(844)
    // Same place on screen after the relayout (within a pixel: the browser paints
    // straight segments between keyframes, retargeting samples the spring itself)...
    const relaid = visible(composer)
    expect(Math.abs(relaid - atTurn)).toBeLessThan(0.5)
    await tick()
    // ...and it carries on upwards on the very next frame instead of standing still.
    expect(relaid - visible(composer)).toBeGreaterThan(lastStep / 4)
    expect(relaid - visible(composer)).toBeLessThan(lastStep * 1.5)
    for (let i = 0; i < 60 && moving(composer); i++) await tick()
    expect(visible(composer)).toBe(744)
    expect(moving(composer)).toBe(false)
  })

  it('keeps moving through a burst of viewport updates', async () => {
    cleanup = initVisualViewportFix()
    const { composer } = chat(false)
    resize(700)
    await tick()
    await tick()
    let previous = visible(composer)
    const steps: number[] = []
    for (const next of [600, 500]) {
      resize(next)
      const relaid = visible(composer)
      expect(Math.abs(relaid - previous)).toBeLessThan(0.5)
      await tick()
      // Moves on the frame right after each update.
      expect(relaid - visible(composer)).toBeGreaterThan(1)
      steps.push(previous - visible(composer))
      previous = visible(composer)
    }
    // Each update bends the running motion; none restarts it from rest.
    expect(steps[1]).toBeGreaterThan(steps[0]!)
    for (let i = 0; i < 60 && moving(composer); i++) await tick()
    expect(visible(composer)).toBe(400)
  })

  it('keeps pinned messages at the bottom through a burst of updates', async () => {
    cleanup = initVisualViewportFix()
    const { scroll, content } = chat()
    resize(700)
    await tick()
    resize(600)
    await tick()
    resize(500)
    expect(scroll.scrollTop).toBe(1600)
    for (let i = 0; i < 60 && moving(content); i++) await tick()
    expect(visible(content)).toBe(-1600)
  })

  it('moves a floating dock as one piece with its composer', () => {
    cleanup = initVisualViewportFix()
    const { composer } = chat()
    // The activity row above the composer must not snap ahead of it.
    const dock = document.createElement('div')
    dock.setAttribute('data-keyboard-dock', '')
    composer.replaceWith(dock)
    dock.append(composer)
    vi.spyOn(dock, 'getBoundingClientRect').mockImplementation(
      () => ({ top: height() - 132 + shift(dock), width: 380 }) as DOMRect
    )
    resize(500)
    expect(shift(dock)).toBe(344)
    expect(moving(composer)).toBe(false)
  })

  it('clears its transforms on cleanup', async () => {
    cleanup = initVisualViewportFix()
    const { composer, content } = chat()
    resize(500)
    await tick()
    await tick()
    cleanup?.()
    cleanup = undefined
    expect(moving(composer)).toBe(false)
    expect(moving(content)).toBe(false)
    expect(frames.size).toBe(0)
    expect(app.style.height).toBe('')
  })

  it('jumps straight to the new layout under reduced motion', () => {
    vi.mocked(window.matchMedia).mockReturnValue({ matches: true } as MediaQueryList)
    cleanup = initVisualViewportFix()
    const { composer } = chat()
    resize(500)
    expect(moving(composer)).toBe(false)
    expect(visible(composer)).toBe(400)
  })
})
