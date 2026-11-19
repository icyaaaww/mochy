import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import TroubleAttempts from './TroubleAttempts.vue'
import type { RunTroubleAttempt } from '@/features/chat/types'

// An error longer than its line opens in full on a click, and its height moves
// there (and back) instead of jumping; other changes are not this motion's.

type Observer = { cb: ResizeObserverCallback; els: Element[] }
let observers: Observer[] = []
const Original = globalThis.ResizeObserver
// Frames run when the test says: `frames(ms)` runs those waiting at `ms`.
let waiting: FrameRequestCallback[] = []
const frames = (ms: number) => {
  for (let i = 0; i < 4; i++) {
    const run = waiting
    waiting = []
    run.forEach((f) => f(ms))
  }
}

beforeEach(() => {
  observers = []
  globalThis.ResizeObserver = vi.fn().mockImplementation((cb: ResizeObserverCallback) => {
    const o: Observer = { cb, els: [] }
    observers.push(o)
    return {
      observe: (el: Element) => o.els.push(el),
      unobserve: (el: Element) => (o.els = o.els.filter((e) => e !== el)),
      disconnect: () => (o.els = []),
    }
  }) as unknown as typeof ResizeObserver
  waiting = []
  vi.stubGlobal('requestAnimationFrame', (f: FrameRequestCallback) => waiting.push(f))
  vi.stubGlobal('cancelAnimationFrame', () => undefined)
})
afterEach(() => {
  globalThis.ResizeObserver = Original
  vi.unstubAllGlobals()
})

const long: RunTroubleAttempt = { at: 0, channel: 'A', error: 'stream error: '.repeat(20) }
const mountList = async () => {
  const w = mount(TroubleAttempts, { props: { attempts: [long], fold: true } })
  // The box takes hold of its content once it has rendered.
  await nextTick()
  const box = w.element as HTMLElement
  const content = box.firstElementChild!
  const observer = observers.find((o) => o.els.includes(content))!
  // The content resizes to `height`: what the observer reports.
  const resize = (height: number) =>
    observer.cb(
      [
        {
          target: content,
          borderBoxSize: [{ blockSize: height }],
        } as unknown as ResizeObserverEntry,
      ],
      {} as ResizeObserver
    )
  const error = w.get('.text-danger-ink span.cursor-pointer')
  return { w, box, error, resize }
}

describe('TroubleAttempts error in full', () => {
  it('a click opens the error in full, and the height moves there from where it was', async () => {
    const { box, error, resize } = await mountList()
    resize(16)
    expect(error.classes()).toContain('truncate')
    await error.trigger('click')
    expect(error.classes()).toContain('whitespace-pre-wrap')
    resize(48)
    // Held where it was this frame, clipped while it moves.
    expect(box.style.height).toBe('16px')
    expect(box.style.overflowY).toBe('clip')
  })

  it('a second click folds it back to its line, moving too', async () => {
    const { box, error, resize } = await mountList()
    resize(16)
    await error.trigger('click')
    resize(48)
    // It comes to rest open, and lets go of the height.
    frames(1000)
    frames(5000)
    expect(box.style.height).toBe('')
    await error.trigger('click')
    expect(error.classes()).toContain('truncate')
    resize(16)
    expect(box.style.overflowY).toBe('clip')
  })

  it('a resize no click made (a new attempt, the list folding) is not this motion', async () => {
    const { box, resize } = await mountList()
    resize(16)
    resize(48)
    expect(box.style.height).toBe('')
    expect(box.style.overflowY).toBe('')
  })
})
