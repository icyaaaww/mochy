import { mount } from '@vue/test-utils'
import { defineComponent, nextTick, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useHeightFold } from './useHeightFold'

// The fold runs on a springDriver (rAF-based); tests step frames by hand.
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

beforeEach(() => {
  now = 0
  pending = []
  reduced = false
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
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

/** A block 46px folded and 300px open; its painted height is what the fold wrote. */
function setup() {
  const open = ref(false)
  let fold: ReturnType<typeof useHeightFold> | undefined
  const element = document.createElement('div')
  document.body.append(element)
  // Laid out: an inline height wins; otherwise the state's natural height.
  vi.spyOn(window, 'getComputedStyle').mockImplementation(
    (el) =>
      ({
        width: '300px',
        height: (el as HTMLElement).style.height || `${open.value ? 300 : 46}px`,
      }) as CSSStyleDeclaration
  )
  const wrapper = mount(
    defineComponent({
      setup() {
        fold = useHeightFold(ref(element))
        return () => null
      },
    })
  )
  const height = () => parseFloat(element.style.height)
  const toggle = async () => {
    void fold!.toggle(() => (open.value = !open.value))
    await nextTick()
  }
  return { fold: () => fold!, element, height, toggle, open, wrapper }
}

describe('useHeightFold', () => {
  it('opens from the height on screen on the layout spring, then hands back to layout', async () => {
    const { fold, element, height, toggle, open } = setup()
    await toggle()
    expect(open.value).toBe(true)
    // The first frame shows the start: nothing jumps in.
    expect(height()).toBe(46)
    expect(element.dataset.toolFold).toBe('true')
    expect(fold().moving.value).toBe(true)
    frame()
    frame()
    // Moving, a little first: well under a sixth of the travel on the first frame.
    expect(height()).toBeGreaterThan(46)
    expect(height() - 46).toBeLessThan((300 - 46) / 6)
    frames(40)
    // At rest: no motion styles left, the block's classes describe it again.
    expect(fold().moving.value).toBe(false)
    expect(element.style.height).toBe('')
    expect(element.style.maxHeight).toBe('')
    expect(element.dataset.toolFold).toBeUndefined()
    expect(fold().openness.value).toBeUndefined()
  })

  it('reports how open it is while it moves, for a fade that follows the height', async () => {
    const { fold, toggle } = setup()
    await toggle()
    expect(fold().openness.value).toBe(0)
    frames(8)
    const midway = fold().openness.value!
    expect(midway).toBeGreaterThan(0)
    expect(midway).toBeLessThan(1)
  })

  it('folds back mid-flight from the frame on screen, keeping its speed', async () => {
    const { height, toggle, open } = setup()
    await toggle()
    frames(6)
    const before = height()
    frame()
    const speed = height() - before
    expect(speed).toBeGreaterThan(0)
    const at = height()
    await toggle()
    expect(open.value).toBe(false)
    // Not back to the open target or the folded start: it carries on from here.
    expect(height()).toBe(at)
    frame()
    // Still moving up for a moment (its speed carried over), then turning back.
    expect(height()).toBeGreaterThan(at)
    frames(40)
    expect(height() || 46).toBe(46)
  })

  it('switches at once under reduced motion', async () => {
    reduced = true
    const { fold, element, toggle, open } = setup()
    await toggle()
    expect(open.value).toBe(true)
    expect(fold().moving.value).toBe(false)
    expect(element.style.height).toBe('')
    expect(pending).toHaveLength(0)
  })

  it('leaves no styles behind when unmounted mid-flight', async () => {
    const { element, toggle, wrapper } = setup()
    await toggle()
    frames(4)
    wrapper.unmount()
    expect(element.style.height).toBe('')
    expect(element.dataset.toolFold).toBeUndefined()
  })
})
