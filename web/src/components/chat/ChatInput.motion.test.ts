import { mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import ChatInput from './ChatInput.vue'

// One frame callback queue on a 60fps clock.
let now = 0
let pending: FrameRequestCallback[] = []
let clock: { mockRestore: () => void } | undefined
const frame = () => {
  now += 1000 / 60
  const run = pending
  pending = []
  for (const cb of run) cb(now)
}
const stubMotion = (reduced = false) => {
  now = 0
  pending = []
  vi.mocked(window.matchMedia).mockReturnValue({
    matches: reduced,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  } as unknown as MediaQueryList)
  clock = vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => pending.push(cb))
  vi.stubGlobal('cancelAnimationFrame', () => {})
}
afterEach(() => {
  vi.unstubAllGlobals()
  clock?.mockRestore()
})

// jsdom has no layout: the textarea's natural height is its line count × 24px.
const withLines = (textarea: HTMLTextAreaElement) => {
  Object.defineProperty(textarea, 'scrollHeight', {
    configurable: true,
    get: () => textarea.value.split('\n').length * 24,
  })
  textarea.getBoundingClientRect = () =>
    ({ height: parseFloat(textarea.style.height) || 24 }) as DOMRect
}

describe('ChatInput: the textarea grows on the layout spring', () => {
  it('a second line arriving mid-growth bends the motion: no frame steps back or jumps', async () => {
    stubMotion()
    const w = mount(ChatInput, { props: { conversationId: 'grow' } })
    const textarea = w.get('textarea').element as HTMLTextAreaElement
    withLines(textarea)
    await w.get('textarea').setValue('a\nb')
    const heights: number[] = []
    for (let i = 0; i < 6; i++) {
      frame()
      heights.push(parseFloat(textarea.style.height))
    }
    await w.get('textarea').setValue('a\nb\nc')
    for (let i = 0; i < 40; i++) {
      frame()
      heights.push(parseFloat(textarea.style.height))
    }
    const steps = heights.slice(1).map((h, i) => h - heights[i]!)
    expect(Math.min(...steps)).toBeGreaterThanOrEqual(0)
    // The first frame moves a little; the step into the new target is no jump.
    expect(heights[0]! - 24).toBeLessThan(24 / 6)
    expect(steps[5]! - steps[4]!).toBeLessThan(2)
    expect(heights.at(-1)).toBe(72)
    w.unmount()
  })

  it('reduced motion: the height is set at once', async () => {
    stubMotion(true)
    const w = mount(ChatInput, { props: { conversationId: 'grow-reduced' } })
    const textarea = w.get('textarea').element as HTMLTextAreaElement
    withLines(textarea)
    await w.get('textarea').setValue('a\nb')
    expect(textarea.style.height).toBe('48px')
    w.unmount()
  })
})
