import { mount } from '@vue/test-utils'
import { defineComponent, h, nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { paintedToolWidths, useToolBubbleWidthMotion } from './useToolBubbleWidthMotion'
import { captureBottomAnchorKey } from './messageBubble/useStickToBottom'

// The composable drives the shell via a springDriver (rAF-based): stepping rAF
// advances the motion. Tests inspect inline style, not WAAPI keyframes.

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

/** Read an inline length back as Chromium does: fractional px rounded to 3 places. */
function roundOnReadback(style: CSSStyleDeclaration, property: 'width' | 'gridTemplateColumns') {
  let value = ''
  Object.defineProperty(style, property, {
    configurable: true,
    get: () => value,
    set: (next: string) => {
      value = next.replace(/\d+\.\d+/g, (n) => String(Number(Number(n).toFixed(3))))
    },
  })
}

function required<T>(value: T | null | undefined): T {
  if (value == null) throw new Error('Missing test fixture')
  return value
}

async function setup(
  options: { enabled?: boolean; busy?: boolean; reduced?: boolean; anchor?: () => () => void } = {}
) {
  const enabled = ref(options.enabled ?? true)
  const busy = ref(options.busy ?? false)
  const bubble = ref<HTMLElement | null>(null)
  let natural = 100
  let summary = 80
  let resized: ResizeObserverCallback = () => {}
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
  const media = { matches: options.reduced ?? false }
  vi.spyOn(window, 'matchMedia').mockImplementation(
    () =>
      ({
        get matches() {
          return media.matches
        },
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
      }) as unknown as MediaQueryList
  )
  const nativeStyle = getComputedStyle
  vi.spyOn(globalThis, 'getComputedStyle').mockImplementation((element) => {
    if ((element as HTMLElement).classList?.contains('tool-header-main'))
      return { width: `${summary}px` } as CSSStyleDeclaration
    if (element !== bubble.value) return nativeStyle(element)
    return { width: bubble.value.style.width || `${natural}px` } as CSSStyleDeclaration
  })
  const wrapper = mount(
    defineComponent({
      setup() {
        useToolBubbleWidthMotion({ bubble, enabled, busy })
        return () =>
          h('div', { ref: bubble, class: 'ai-bubble' }, [
            h('div', { class: 'tool-header' }, [
              h('div', { class: 'tool-header-main' }, [
                h('span', { class: 'summary truncate' }, 'Bash'),
              ]),
            ]),
            h('div', { class: 'tool-details' }, 'output'),
          ])
      },
    }),
    {
      attachTo: document.body,
      global: {
        provide: options.anchor ? { [captureBottomAnchorKey as symbol]: options.anchor } : {},
      },
    }
  )
  await nextTick()
  const el = required(bubble.value)
  // The composable starts before the element was stubbed; restart on the real element.
  enabled.value = !enabled.value
  await nextTick()
  enabled.value = !enabled.value
  await nextTick()
  const details = required(el.querySelector<HTMLElement>('.tool-details'))
  details.getBoundingClientRect = () => ({ width: natural - 24 }) as DOMRect
  details.getClientRects = () => [{}] as unknown as DOMRectList
  const main = required(el.querySelector<HTMLElement>('.tool-header-main'))
  const header = required(main.parentElement)
  const paint = (width: number, summaryWidth?: number) =>
    resized(
      [
        { target: el, borderBoxSize: [{ inlineSize: width, blockSize: 30 }] },
        ...(summaryWidth === undefined
          ? []
          : [{ target: main, borderBoxSize: [{ inlineSize: summaryWidth, blockSize: 24 }] }]),
      ] as unknown as ResizeObserverEntry[],
      { unobserve() {} } as unknown as ResizeObserver
    )
  const layoutSummary = (width: number) => {
    summary = width
  }
  const stream = async (text: string, width: number) => {
    natural = width
    required(el.querySelector('.summary')).textContent = text
    await Promise.resolve()
    await Promise.resolve()
  }
  return { wrapper, el, header, details, enabled, busy, media, paint, stream, layoutSummary }
}

describe('tool bubble width follows streamed args', () => {
  it('animates from the painted width to the new natural width instead of jumping', async () => {
    const s = await setup()
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      // Spring driver pins the shell at the start position before the first frame.
      expect(s.el.style.width).toBe('100px')
      expect(s.el.style.overflow).toBe('clip')
      // After several frames the shell moves toward 180px.
      frames(5)
      expect(parseFloat(s.el.style.width)).toBeGreaterThan(100)
      expect(parseFloat(s.el.style.width)).toBeLessThan(180)
    } finally {
      s.wrapper.unmount()
    }
  })

  it('settles at the natural width and releases inline style', async () => {
    const s = await setup()
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      frames(80)
      expect(s.el.style.width).toBe('')
      expect(s.el.style.overflow).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })

  it('animates a shrinking header too', async () => {
    const s = await setup()
    try {
      s.paint(240)
      await s.stream('Bash', 150)
      expect(s.el.style.width).toBe('240px')
      frames(5)
      expect(parseFloat(s.el.style.width)).toBeLessThan(240)
    } finally {
      s.wrapper.unmount()
    }
  })

  it('retargets mid-flight from the on-screen width, without restarting from rest', async () => {
    const s = await setup()
    try {
      s.paint(100)
      await s.stream('Bash bun', 160)
      frames(6)
      const before = parseFloat(s.el.style.width)
      frame()
      const midWidth = parseFloat(s.el.style.width)
      // A second patch arrives mid-flight.
      await s.stream('Bash bun run test', 220)
      // The shell stays where it is on screen and carries on toward the new width
      // at the speed it had: a restart from rest would step less than before.
      expect(parseFloat(s.el.style.width)).toBeCloseTo(midWidth, 5)
      frame()
      expect(parseFloat(s.el.style.width) - midWidth).toBeGreaterThan(midWidth - before)
    } finally {
      s.wrapper.unmount()
    }
  })

  it('coalesces one Vue patch of many text nodes into a single motion', async () => {
    const s = await setup()
    try {
      s.paint(100)
      const summary = required(s.el.querySelector('.summary'))
      summary.textContent = 'a'
      summary.append(document.createTextNode('b'))
      await s.stream('Bash bun run test', 200)
      // One motion; rAF queue should have exactly one pending callback.
      expect(pending).toHaveLength(1)
    } finally {
      s.wrapper.unmount()
    }
  })

  it('does nothing when the width is unchanged', async () => {
    const s = await setup()
    try {
      s.paint(100)
      await s.stream('Bash ', 100.2)
      expect(s.el.style.width).toBe('')
      expect(s.el.style.overflow).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })

  it('lays details out at their destination width while the shell moves, then restores', async () => {
    const s = await setup()
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      expect(s.details.style.width).toBe('156px')
      expect(s.details.style.boxSizing).toBe('border-box')
      frames(80)
      expect(s.details.style.width).toBe('')
      expect(s.details.style.boxSizing).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })
})

describe('tool details pinned at a fractional width', () => {
  it('restores details the browser reads back rounded', async () => {
    const s = await setup()
    try {
      roundOnReadback(s.details.style, 'width')
      s.paint(100)
      await s.stream('Bash bun run test', 180.33333587646484)
      expect(s.details.style.width).toBe('156.333px')
      frames(80)
      expect(s.details.style.width).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })
})

describe('tool header summary while actions appear', () => {
  it('keeps the summary at its painted width instead of squeezing and re-expanding', async () => {
    const s = await setup()
    try {
      s.paint(200, 132)
      s.layoutSummary(134)
      await s.stream('Bash bun run test 00:21', 236)
      expect(s.header.style.gridTemplateColumns).toBe('minmax(132px, 1fr) auto')
      frames(80)
      expect(s.header.style.gridTemplateColumns).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })

  it('lets go of a fractional hold the browser reads back rounded', async () => {
    const s = await setup()
    try {
      roundOnReadback(s.header.style, 'gridTemplateColumns')
      s.paint(200, 132.33333587646484)
      s.layoutSummary(134)
      await s.stream('Bash bun run test 00:21', 236)
      expect(s.header.style.gridTemplateColumns).toBe('minmax(132.333px, 1fr) auto')
      frames(80)
      expect(s.header.style.gridTemplateColumns).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })

  it('never holds the summary wider than its destination when it really shrinks', async () => {
    const s = await setup()
    try {
      s.paint(240, 180)
      s.layoutSummary(120)
      await s.stream('Bash', 180)
      expect(s.header.style.gridTemplateColumns).toBe('minmax(120px, 1fr) auto')
    } finally {
      s.wrapper.unmount()
    }
  })

  it('does not hold a summary that was never painted', async () => {
    const s = await setup()
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      expect(s.header.style.gridTemplateColumns).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })
})

describe('tool header text while the shell moves', () => {
  it('cuts text that fits at the destination at the edge, without an ellipsis, until rest', async () => {
    const s = await setup()
    try {
      s.paint(100)
      const text = required(s.el.querySelector<HTMLElement>('.summary'))
      await s.stream('Bash bun run test', 180)
      // An ellipsis would hide the last letters until the spring is exactly there.
      expect(text.style.textOverflow).toBe('clip')
      frames(80)
      expect(text.style.textOverflow).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })

  it('keeps the ellipsis on text too long even at the destination', async () => {
    const s = await setup()
    try {
      s.paint(100)
      const text = required(s.el.querySelector<HTMLElement>('.summary'))
      Object.defineProperty(text, 'scrollWidth', { configurable: true, value: 400 })
      Object.defineProperty(text, 'clientWidth', { configurable: true, value: 120 })
      await s.stream('Bash bun run test --reporter verbose --coverage', 180)
      expect(text.style.textOverflow).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })
})

describe('tool bubble width keeps a pinned transcript pinned', () => {
  const recorder = () => {
    const events: string[] = []
    const anchor = () => {
      events.push('capture')
      return () => events.push('restore')
    }
    return { events, anchor }
  }

  it('captures and restores the anchor around each measurement', async () => {
    const { events, anchor } = recorder()
    const s = await setup({ anchor })
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      expect(events).toEqual(['capture', 'restore'])
    } finally {
      s.wrapper.unmount()
    }
  })

  it('leaves the scroll alone when another owner has the shell', async () => {
    const { events, anchor } = recorder()
    const s = await setup({ anchor, busy: true })
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      // Nothing was written to the shell, so there is nothing to re-pin.
      expect(events).toEqual([])
    } finally {
      s.wrapper.unmount()
    }
  })

  it('leaves the scroll alone when a patch keeps the width', async () => {
    const { events, anchor } = recorder()
    const s = await setup({ anchor })
    try {
      s.paint(100)
      // Streamed args that do not change the header's width (a file's content).
      for (const text of ['a', 'ab', 'abc']) {
        s.details.textContent = text
        await Promise.resolve()
        await Promise.resolve()
      }
      expect(events).toEqual([])
      expect(s.el.style.width).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })

  it('re-pins around every measurement while the shell moves', async () => {
    const { events, anchor } = recorder()
    const s = await setup({ anchor })
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      frames(3)
      // A change in the header mid-flight measures again from the moving frame.
      await s.stream('Bash bun run test --watch', 220)
      expect(events).toEqual(['capture', 'restore', 'capture', 'restore'])
    } finally {
      s.wrapper.unmount()
    }
  })
})

describe('tool bubble width while its details stream', () => {
  it('does not measure for text streaming into details pinned by the motion', async () => {
    const s = await setup()
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      frames(3)
      const width = s.el.style.width
      const style = vi.mocked(getComputedStyle)
      const before = style.mock.calls.filter(([el]) => el === s.el).length
      s.details.textContent = 'output streamed in'
      await Promise.resolve()
      await Promise.resolve()
      expect(style.mock.calls.filter(([el]) => el === s.el).length).toBe(before)
      // The motion carries on toward the header's width.
      frames(60)
      expect(s.el.style.width).not.toBe(width)
    } finally {
      s.wrapper.unmount()
    }
  })

  it('still follows a header change while details are pinned', async () => {
    const s = await setup()
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      frames(3)
      await s.stream('Bash bun run test --coverage', 240)
      frames(200)
      // Settled at the new natural width: inline width cleared.
      expect(s.el.style.width).toBe('')
      expect(parseFloat(getComputedStyle(s.el).width)).toBe(240)
    } finally {
      s.wrapper.unmount()
    }
  })
})

describe('tool bubble width yields to other owners', () => {
  it('stays out while a disclosure or handoff owns the shell', async () => {
    const s = await setup({ busy: true })
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      expect(s.el.style.width).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })

  it('stays out while the shell has an inline width pinned by another owner', async () => {
    const s = await setup()
    try {
      s.paint(100)
      s.el.style.width = '100px'
      await s.stream('Bash bun run test', 180)
      expect(pending).toHaveLength(0)
    } finally {
      s.wrapper.unmount()
    }
  })

  it('jumps straight to the new width with reduced motion', async () => {
    const s = await setup({ reduced: true })
    try {
      s.paint(100)
      await s.stream('Bash bun run test', 180)
      expect(pending).toHaveLength(0)
      expect(s.el.style.width).toBe('')
    } finally {
      s.wrapper.unmount()
    }
  })

  it('stops observing when disabled and clears the spring state on unmount', async () => {
    const s = await setup()
    s.paint(100)
    await s.stream('Bash bun', 160)
    frames(3)
    s.enabled.value = false
    await nextTick()
    expect(s.el.style.width).toBe('')
    expect(paintedToolWidths.has(s.el)).toBe(false)
    s.wrapper.unmount()
  })
})
