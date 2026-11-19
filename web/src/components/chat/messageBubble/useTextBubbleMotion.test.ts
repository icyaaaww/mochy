import { mount } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref, type Ref } from 'vue'
import type { ReleasedShape } from './useAssistantHandoff'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useTextBubbleMotion } from './useTextBubbleMotion'

function required<T>(value: T | null | undefined): T {
  if (value == null) throw new Error('Missing mounted element')
  return value
}

async function setup(
  initialStreaming = true,
  initiallyReduced = false,
  initialShape?: Ref<ReleasedShape | undefined>
) {
  const enabled = ref(true)
  const streaming = ref(initialStreaming)
  const bubble = ref<HTMLElement | null>(null)
  const content = ref<HTMLElement | null>(null)
  const natural = { width: 100, height: 40 }
  const frames = new Map<number, FrameRequestCallback>()
  let now = 0
  let id = 0
  let reduced = initiallyReduced
  let preferenceChanged = () => {}
  let resizeContent: ResizeObserverCallback = () => {}
  const observed: Element[] = []
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: ResizeObserverCallback) {
        resizeContent = callback
      }
      observe(element: Element) {
        observed.push(element)
      }
      disconnect() {}
    }
  )
  vi.spyOn(window, 'matchMedia').mockImplementation(
    () =>
      ({
        get matches() {
          return reduced
        },
        addEventListener: (_: string, listener: () => void) => {
          preferenceChanged = listener
        },
        removeEventListener: vi.fn(),
      }) as unknown as MediaQueryList
  )
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (callback: FrameRequestCallback) => {
    frames.set(++id, callback)
    return id
  })
  vi.stubGlobal('cancelAnimationFrame', (key: number) => frames.delete(key))
  const nativeStyle = getComputedStyle
  vi.spyOn(globalThis, 'getComputedStyle').mockImplementation((element) => {
    const original = nativeStyle(element)
    if (element !== bubble.value)
      return {
        ...original,
        width: `${natural.width - 32}px`,
        height: `${natural.height - 18}px`,
      } as CSSStyleDeclaration
    return {
      ...original,
      width: required(bubble.value).style.width || `${natural.width}px`,
      height: required(bubble.value).style.height || `${natural.height}px`,
      paddingRight: '16px',
      paddingBottom: '8px',
      borderBottomWidth: '1px',
    } as CSSStyleDeclaration
  })
  const wrapper = mount(
    defineComponent({
      setup() {
        useTextBubbleMotion({ bubble, content, enabled, streaming, initialShape })
        return () =>
          h(
            'div',
            { ref: bubble },
            h('div', { ref: content }, h('div', { class: 'md-editor-preview' }, 'a'))
          )
      },
    }),
    { attachTo: document.body }
  )
  await nextTick()
  required(bubble.value).getBoundingClientRect = () =>
    ({
      top: 0,
      width: parseFloat(required(bubble.value).style.width),
    }) as DOMRect
  const step = (delta = 16) => {
    now += delta
    const callbacks = [...frames.values()]
    frames.clear()
    callbacks.forEach((callback) => callback(now))
  }
  const mutate = async (html: string) => {
    required(required(content.value).querySelector('.md-editor-preview')).innerHTML = html
    await Promise.resolve()
    await nextTick()
  }
  return {
    wrapper,
    natural,
    bubble,
    content,
    streaming,
    enabled,
    frames,
    step,
    mutate,
    observed,
    resize(width: number, height: number, target = required(content.value)) {
      resizeContent(
        [
          {
            target,
            contentRect: new DOMRect(0, 0, width, height),
            borderBoxSize: [{ inlineSize: width, blockSize: height }],
            contentBoxSize: [{ inlineSize: width, blockSize: height }],
            devicePixelContentBoxSize: [{ inlineSize: width, blockSize: height }],
          },
        ],
        {} as ResizeObserver
      )
    },
    reduce() {
      reduced = true
      preferenceChanged()
    },
    width: () => parseFloat(required(bubble.value).style.width),
    height: () => parseFloat(required(bubble.value).style.height),
  }
}

afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  Reflect.deleteProperty(document, 'fonts')
})

it('carries width motion across frequent code updates without jumping or restarting on unchanged targets', async () => {
  const s = await setup()
  try {
    s.step(200)
    let previous = s.width()
    for (let target = 120; target <= 260; target += 20) {
      s.natural.width = target
      await s.mutate(`<pre data-line="0">${'x'.repeat(target)}</pre>`)
      expect(s.width()).toBe(previous)
      s.step(8)
      expect(s.width()).toBeGreaterThan(previous)
      expect(s.width()).toBeLessThan(target + 14)
      previous = s.width()
      await s.mutate(`<pre data-line="0">${'y'.repeat(target)}</pre>`)
      expect(s.width()).toBe(previous)
      expect(s.frames.size).toBe(1)
      s.step(8)
      previous = s.width()
    }
    s.step(200)
    expect(s.width()).toBe(274)
  } finally {
    s.wrapper.unmount()
  }
})

// Bubble-relative boxes for the mocked Markdown; the bubble keeps its own mock and the
// content box starts below an 8px padding.
function layout(boxes: (element: HTMLElement) => { top: number; bottom: number } | undefined) {
  return vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (
    this: HTMLElement
  ) {
    const { top, bottom } = boxes(this) ?? { top: 8, bottom: 8 }
    return { top, bottom, height: bottom - top, width: 80 } as DOMRect
  })
}
const rows = (count: number) =>
  `<table data-line="2"><tbody>${Array.from({ length: count }, (_, i) => `<tr><td>${i}</td></tr>`).join('')}</tbody></table>`
// The hold line in bubble coordinates, or undefined when nothing is held.
const holdLine = (content: HTMLElement) => {
  const match = /calc\(100% - ([\d.]+)px\)/.exec(content.style.clipPath)
  return match ? 8 + Number(match[1]) : undefined
}

describe('shell leads content', () => {
  it('holds rows below the shell edge and reveals each whole as the shell reaches it', async () => {
    const s = await setup()
    // Three 30px rows below the 31px of text that is already visible.
    const bounds = layout((element) => {
      if (element.tagName === 'TABLE') return { top: 31, bottom: 121 }
      if (element.tagName !== 'TR') return undefined
      const index = [...(element.parentElement?.children ?? [])].indexOf(element)
      return { top: 31 + index * 30, bottom: 61 + index * 30 }
    })
    try {
      s.step(200)
      s.natural.height = 130
      await s.mutate(rows(3))
      const content = required(s.content.value)
      expect(holdLine(content)).toBe(31)
      const lines = [31]
      while (s.frames.size) {
        s.step(16)
        const line = holdLine(content)
        if (line === undefined) break
        // Nothing below the shell's inner edge (height minus the 1px border) is painted.
        expect(line).toBeLessThanOrEqual(s.height() - 1 + 0.5)
        lines.push(line)
      }
      // The line only ever rests on whole-row edges, moving down one row at a time.
      expect([...new Set(lines)]).toEqual([31, 61, 91])
      expect(content.style.clipPath).toBe('')
      while (s.frames.size) s.step(16)
      expect(s.height()).toBeCloseTo(130, 0)
      expect(required(content.querySelector('table')).style.opacity).toBe('')
    } finally {
      bounds.mockRestore()
      s.wrapper.unmount()
    }
  })

  it('never hides content that was visible when Markdown re-parses it into a new block', async () => {
    const s = await setup()
    try {
      s.step(200)
      // The visible paragraph `| a | b |` becomes a taller table header row in place.
      const bounds = layout((element) =>
        element.tagName === 'TR'
          ? { top: 9, bottom: 48 }
          : element.tagName === 'TABLE'
            ? { top: 9, bottom: 48 }
            : undefined
      )
      s.natural.height = 57
      await s.mutate(rows(1))
      const content = required(s.content.value)
      for (let previous = 31; s.frames.size; ) {
        s.step(8)
        const line = holdLine(content) ?? Infinity
        // The row was already on screen: its visible part never disappears.
        expect(line).toBeGreaterThanOrEqual(previous)
        previous = line
      }
      expect(content.style.clipPath).toBe('')
      expect(required(content.querySelector('tr')).style.opacity).toBe('')
      bounds.mockRestore()
    } finally {
      s.wrapper.unmount()
    }
  })

  it('keeps springing the height instead of snapping when rows arrive', async () => {
    const s = await setup()
    const bounds = layout((element) =>
      element.tagName === 'TR' || element.tagName === 'TABLE'
        ? { top: 21, bottom: s.natural.height - 9 }
        : undefined
    )
    try {
      s.step(200)
      s.natural.height = 80
      await s.mutate(rows(1))
      s.step(16)
      const before = s.height()
      expect(before).toBeLessThan(80)
      s.natural.height = 150
      await s.mutate(rows(2))
      expect(s.height()).toBe(before)
      s.step(16)
      expect(s.height()).toBeGreaterThan(before)
      expect(s.height() - before).toBeLessThan(40)
      // Text keeps its destination width; it is never reflowed with the shell.
      expect(required(s.content.value).style.width).toBe('68px')
      expect(required(s.content.value).style.maxWidth).toBe('')
    } finally {
      bounds.mockRestore()
      s.wrapper.unmount()
    }
  })
})

it('never shrinks the shell while streaming, then settles once on the final size', async () => {
  const s = await setup()
  try {
    s.step(200)
    // A wrapped table: each arriving cell rebalances the columns, so the natural
    // size grows, dips, and grows again.
    const sizes: [number, number][] = [
      [200, 120],
      [190, 98],
      [230, 160],
      [230, 138],
    ]
    let width = s.width()
    let height = s.height()
    for (const [w, h] of sizes) {
      s.natural.width = w
      s.natural.height = h
      await s.mutate(`<p>${w}x${h}</p>`)
      for (let i = 0; i < 6; i++) {
        s.step(16)
        expect(s.width()).toBeGreaterThanOrEqual(width)
        expect(s.height()).toBeGreaterThanOrEqual(height)
        width = s.width()
        height = s.height()
      }
    }
    while (s.frames.size) s.step(16)
    // The held peak: 230 plus the streaming lead space, and the tallest layout seen.
    expect(s.width()).toBeCloseTo(244, 0)
    expect(s.height()).toBeCloseTo(160, 0)
    s.streaming.value = false
    await nextTick()
    s.step(16)
    // The final size is smaller: one continuous move down, no jump.
    expect(s.height()).toBeLessThan(160)
    expect(s.height()).toBeGreaterThan(138)
    while (s.frames.size) s.step(16)
    expect(required(s.bubble.value).style.height).toBe('')
    expect(required(s.bubble.value).style.width).toBe('')
  } finally {
    s.wrapper.unmount()
  }
})

it('starts a new stream from its own size, not the previous peak', async () => {
  const s = await setup()
  try {
    s.natural.height = 160
    await s.mutate('<p>long</p>')
    while (s.frames.size) s.step(16)
    s.streaming.value = false
    await nextTick()
    while (s.frames.size) s.step(16)
    s.natural.height = 60
    s.streaming.value = true
    await nextTick()
    await s.mutate('<p>short</p>')
    while (s.frames.size) s.step(16)
    expect(s.height()).toBeCloseTo(60, 0)
  } finally {
    s.wrapper.unmount()
  }
})

it('animates a late timestamp and restores natural layout after stream completion', async () => {
  const s = await setup()
  try {
    s.step(200)
    s.streaming.value = false
    await nextTick()
    s.step(200)
    expect(required(s.bubble.value).style.height).toBe('')
    s.natural.height = 60
    required(s.bubble.value).append(document.createElement('time'))
    await Promise.resolve()
    await nextTick()
    expect(s.height()).toBe(40)
    s.step(16)
    expect(s.height()).toBeGreaterThan(40)
    expect(s.height()).toBeLessThan(60)
    s.step(200)
    expect(required(s.bubble.value).style.height).toBe('')
    expect(required(s.content.value).style.width).toBe('')
    expect(required(s.content.value).style.maxWidth).toBe('')
  } finally {
    s.wrapper.unmount()
  }
})

it('releases hidden content and cancels the frame when reduced motion is enabled or on unmount', async () => {
  const s = await setup()
  s.natural.height = 200
  await s.mutate('<pre data-line="0">code</pre>')
  expect(s.frames.size).toBe(1)
  s.reduce()
  expect(s.frames.size).toBe(0)
  expect(required(s.bubble.value).style.height).toBe('')
  expect(required(s.content.value).style.clipPath).toBe('')
  s.wrapper.unmount()
  expect(s.frames.size).toBe(0)
})

describe('observer lifecycle', () => {
  // Live window resize handlers, the way the DOM dedupes them.
  const resize = new Set<unknown>()
  const resizeListeners = () => resize.size

  beforeEach(() => {
    vi.useFakeTimers()
    resize.clear()
    const add = window.addEventListener.bind(window)
    const remove = window.removeEventListener.bind(window)
    vi.spyOn(window, 'addEventListener').mockImplementation((type, listener, opts) => {
      if (type === 'resize') resize.add(listener)
      add(type, listener, opts)
    })
    vi.spyOn(window, 'removeEventListener').mockImplementation((type, listener, opts) => {
      if (type === 'resize') resize.delete(listener)
      remove(type, listener, opts)
    })
    vi.spyOn(MutationObserver.prototype, 'observe')
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it('leaves a history bubble unobserved', async () => {
    const { wrapper } = await setup(false)
    await nextTick()
    expect(MutationObserver.prototype.observe).not.toHaveBeenCalled()
    expect(resizeListeners()).toBe(0)
    wrapper.unmount()
  })

  it('observes while streaming, then releases once the settle window passes', async () => {
    const { streaming, wrapper } = await setup(true)
    await nextTick()
    expect(MutationObserver.prototype.observe).toHaveBeenCalledTimes(1)
    expect(resizeListeners()).toBe(1)
    streaming.value = false
    await nextTick()
    // The settle window is still open for the late timestamp.
    expect(resizeListeners()).toBe(1)
    vi.advanceTimersByTime(1000)
    expect(resizeListeners()).toBe(0)
    // A viewport resize after release does not wake a resting bubble.
    window.dispatchEvent(new Event('resize'))
    expect(MutationObserver.prototype.observe).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('starts observing when a resting bubble begins streaming again', async () => {
    const { streaming, wrapper } = await setup(false)
    await nextTick()
    streaming.value = true
    await nextTick()
    expect(MutationObserver.prototype.observe).toHaveBeenCalledTimes(1)
    expect(resizeListeners()).toBe(1)
    wrapper.unmount()
  })

  it('drops observers and listeners when unmounted mid-stream', async () => {
    const disconnect = vi.spyOn(MutationObserver.prototype, 'disconnect')
    const { wrapper } = await setup(true)
    await nextTick()
    wrapper.unmount()
    expect(disconnect).toHaveBeenCalled()
    expect(resizeListeners()).toBe(0)
  })

  it('lets go once disabled, even mid-stream', async () => {
    const { enabled, wrapper } = await setup(true)
    await nextTick()
    enabled.value = false
    await nextTick()
    expect(resizeListeners()).toBe(0)
    wrapper.unmount()
  })
})

it('does no layout reads or subtree scans while frames chase an unchanged target', async () => {
  const s = await setup()
  try {
    s.natural.width = 260
    await s.mutate('<p>more text</p>')
    const styles = vi.mocked(getComputedStyle)
    const rect = vi.spyOn(Element.prototype, 'getBoundingClientRect')
    const scan = vi.spyOn(Element.prototype, 'querySelectorAll')
    styles.mockClear()
    for (let i = 0; i < 12; i++) s.step(8)
    expect(styles).not.toHaveBeenCalled()
    expect(rect).not.toHaveBeenCalled()
    expect(scan).not.toHaveBeenCalled()
    expect(s.width()).toBeGreaterThan(100)
  } finally {
    s.wrapper.unmount()
  }
})

it('measures only the unrevealed tail of a long answer, and shrinks once the stream ends', async () => {
  const s = await setup()
  const bounds = layout((element) =>
    element.tagName === 'PRE'
      ? {
          top: Number(element.dataset.line) * 20 + 8,
          bottom: (Number(element.dataset.line) + 1) * 20,
        }
      : undefined
  )
  try {
    const history = Array.from({ length: 100 }, (_, i) => `<pre data-line="${i}">code</pre>`).join(
      ''
    )
    s.natural.height = 2009
    await s.mutate(history)
    while (s.frames.size) s.step(16)
    expect(s.height()).toBeCloseTo(2009, 0)
    bounds.mockClear()
    await s.mutate(history.replace('code</pre>', 'changed</pre>'))
    // The content box and the last, already shown block; never the whole history.
    expect(bounds.mock.calls.length).toBeLessThanOrEqual(2)
    // A closing fence can shorten the tail: the shell holds without stalling, then
    // follows it down once the stream ends.
    s.natural.height = 1900
    await s.mutate(history.replace('code', 'changed'))
    for (let i = 0; i < 40; i++) s.step(16)
    expect(s.frames.size).toBe(0)
    expect(s.height()).toBeCloseTo(2009, 0)
    expect(required(s.content.value).style.clipPath).toBe('')
    s.streaming.value = false
    await nextTick()
    for (let i = 0; i < 40; i++) s.step(16)
    expect(s.frames.size).toBe(0)
    expect(required(s.bubble.value).style.height).toBe('')
  } finally {
    bounds.mockRestore()
    s.wrapper.unmount()
  }
})

it('ignores shell-driven resize echoes but measures an independently loaded image', async () => {
  const s = await setup()
  try {
    s.step(200)
    const styles = vi.mocked(getComputedStyle)
    s.resize(80, 22)
    styles.mockClear()
    s.resize(90, 22)
    s.resize(100, 22)
    await nextTick()
    expect(styles).not.toHaveBeenCalled()
    s.natural.height = 80
    s.resize(100, 62)
    await nextTick()
    expect(styles).toHaveBeenCalled()
  } finally {
    s.wrapper.unmount()
  }
})

it('preserves mainline row-resize handling without reacting to shell-driven row height changes', async () => {
  const s = await setup()
  try {
    const row = required(required(s.bubble.value).parentElement)
    expect(s.observed).toEqual([s.content.value, row])
    s.resize(600, 40, row)
    const styles = vi.mocked(getComputedStyle)
    styles.mockClear()
    s.resize(600, 80, row)
    expect(styles).not.toHaveBeenCalled()
    s.resize(390, 80, row)
    expect(styles).toHaveBeenCalledWith(s.bubble.value)
  } finally {
    s.wrapper.unmount()
  }
})

it('never starts motion or pins the shell when mounted with reduced motion', async () => {
  const observed = vi.spyOn(MutationObserver.prototype, 'observe')
  const s = await setup(true, true)
  try {
    await s.mutate('<p>grown</p>')
    expect(s.frames.size).toBe(0)
    expect(required(s.bubble.value).style.width).toBe('')
    expect(observed).not.toHaveBeenCalled()
  } finally {
    s.wrapper.unmount()
  }
})

it('finishes a released handoff even when the burst has already stopped streaming', async () => {
  const initial = ref<ReleasedShape>({
    width: '54px',
    height: '28px',
    paddingRight: '16px',
    vx: 0.2,
    vy: 0.1,
  })
  const s = await setup(false, false, initial)
  try {
    expect(s.width()).toBe(54)
    expect(s.height()).toBe(28)
    expect(initial.value).toBeUndefined()
    s.step(16)
    expect(s.height()).toBeGreaterThan(28)
    expect(s.height()).toBeLessThan(40)
    while (s.frames.size) s.step(16)
    expect(required(s.bubble.value).style.height).toBe('')
    expect(required(s.content.value).style.clipPath).toBe('')
  } finally {
    s.wrapper.unmount()
  }
})

it('carries a pending first-text hold across row-width changes and releases it when disabled', async () => {
  const hold = 'inset(-9999px -9999px calc(100% - 0px) -9999px)'
  const firstText = { measure: vi.fn(), seal: vi.fn(), clip: vi.fn(() => hold), dispose: vi.fn() }
  const initial = ref<ReleasedShape | undefined>({
    width: '54px',
    height: '28px',
    paddingRight: '16px',
    vx: 0,
    vy: 0,
    firstText,
  })
  const s = await setup(true, false, initial)
  try {
    const content = required(s.content.value)
    const row = required(required(s.bubble.value).parentElement)
    expect(content.style.clipPath).toBe(hold)
    expect(initial.value).toBeUndefined()
    s.resize(600, 40, row)
    firstText.measure.mockClear()
    firstText.clip.mockClear()
    s.resize(390, 40, row)
    expect(firstText.measure).toHaveBeenCalledOnce()
    expect(firstText.clip).toHaveBeenCalled()
    expect(content.style.clipPath).toBe(hold)
    expect(firstText.dispose).not.toHaveBeenCalled()
    s.enabled.value = false
    await nextTick()
    expect(content.style.clipPath).toBe('')
    expect(firstText.dispose).toHaveBeenCalledOnce()
    firstText.clip.mockClear()
    s.enabled.value = true
    await nextTick()
    expect(firstText.clip).not.toHaveBeenCalled()
  } finally {
    s.wrapper.unmount()
  }
})

it.each(['reduced', 'unmount', 'complete'] as const)(
  'disposes the first-text range on %s',
  async (action) => {
    let held: string | undefined = 'inset(-9999px -9999px 100%)'
    const firstText = {
      measure: vi.fn(),
      seal: vi.fn(),
      clip: vi.fn(() => held),
      dispose: vi.fn(),
    }
    const initial = ref<ReleasedShape | undefined>({
      width: '54px',
      height: '28px',
      paddingRight: '16px',
      vx: 0,
      vy: 0,
      firstText,
    })
    const s = await setup(true, false, initial)
    try {
      expect(firstText.dispose).not.toHaveBeenCalled()
      if (action === 'reduced') s.reduce()
      else if (action === 'unmount') s.wrapper.unmount()
      else {
        held = undefined
        s.step()
      }
      expect(firstText.dispose).toHaveBeenCalledOnce()
    } finally {
      s.wrapper.unmount()
    }
  }
)

it('remeasures a pending guard on font arrival and removes the listener after release', async () => {
  const fonts = new EventTarget()
  Object.defineProperty(document, 'fonts', { configurable: true, value: fonts })
  let hold: string | undefined = 'inset(-9999px -9999px 100%)'
  const firstText = { measure: vi.fn(), seal: vi.fn(), clip: vi.fn(() => hold), dispose: vi.fn() }
  const initial = ref<ReleasedShape | undefined>({
    width: '54px',
    height: '28px',
    paddingRight: '16px',
    vx: 0,
    vy: 0,
    firstText,
  })
  const s = await setup(true, false, initial)
  try {
    firstText.measure.mockClear()
    s.natural.width = 240
    const before = s.width()
    fonts.dispatchEvent(new Event('loadingdone'))
    expect(firstText.measure).toHaveBeenCalledOnce()
    expect(firstText.measure.mock.calls[0]![0].width).toBe(254)
    expect(s.width()).toBe(before)
    s.step(32)
    expect(s.width()).toBeGreaterThan(before)
    hold = undefined
    s.step(16)
    expect(firstText.dispose).toHaveBeenCalledOnce()
    const styles = vi.mocked(getComputedStyle)
    styles.mockClear()
    fonts.dispatchEvent(new Event('loadingdone'))
    expect(styles).not.toHaveBeenCalled()
  } finally {
    s.wrapper.unmount()
  }
})
