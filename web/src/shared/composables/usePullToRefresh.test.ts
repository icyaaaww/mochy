import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount, type VueWrapper } from '@vue/test-utils'
import { nextTick, ref } from 'vue'
import { PULL_THRESHOLD, usePullToRefresh } from './usePullToRefresh'

const touch = (el: HTMLElement, type: string, x = 0, y = 0) => {
  const event = new Event(type) as TouchEvent
  const touches = type === 'touchend' || type === 'touchcancel' ? [] : [{ clientX: x, clientY: y }]
  Object.defineProperty(event, 'touches', { value: touches })
  el.dispatchEvent(event)
}

const wrappers: VueWrapper[] = []
afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount()
  wrappers.length = 0
})

const setup = (scrollTop = 0) => {
  const el = document.createElement('div')
  el.scrollTop = scrollTop
  const onPull = vi.fn()
  let gesture!: ReturnType<typeof usePullToRefresh>
  const wrapper = mount({
    setup() {
      gesture = usePullToRefresh(ref(el), onPull)
      return () => null
    },
  })
  wrappers.push(wrapper)
  return { el, onPull, ...gesture, wrapper }
}

describe('usePullToRefresh', () => {
  it('fires once a pull from the top passes the threshold and is released', () => {
    const { el, onPull, progress, pulling } = setup()
    touch(el, 'touchstart', 100, 100)
    touch(el, 'touchmove', 100, 100 + PULL_THRESHOLD / 2)
    expect(progress.value).toBeCloseTo(0.5)
    expect(pulling.value).toBe(true)
    touch(el, 'touchmove', 100, 100 + PULL_THRESHOLD * 2)
    expect(progress.value).toBe(1)
    touch(el, 'touchend')
    expect(onPull).toHaveBeenCalledOnce()
    expect(progress.value).toBe(0)
    expect(pulling.value).toBe(false)
  })

  it('does not fire for a pull released short of the threshold', () => {
    const { el, onPull, pulling } = setup()
    touch(el, 'touchstart', 0, 0)
    touch(el, 'touchmove', 0, PULL_THRESHOLD - 1)
    touch(el, 'touchend')
    expect(onPull).not.toHaveBeenCalled()
    expect(pulling.value).toBe(false)
  })

  it('ignores a drag that starts with the list scrolled down', () => {
    const { el, onPull, progress } = setup(40)
    touch(el, 'touchstart', 0, 0)
    touch(el, 'touchmove', 0, PULL_THRESHOLD * 2)
    touch(el, 'touchend')
    expect(progress.value).toBe(0)
    expect(onPull).not.toHaveBeenCalled()
  })

  it('leaves a sideways first move (a row swipe) alone', () => {
    const { el, onPull, progress } = setup()
    touch(el, 'touchstart', 0, 0)
    touch(el, 'touchmove', 30, 5)
    touch(el, 'touchmove', 30, PULL_THRESHOLD * 2)
    touch(el, 'touchend')
    expect(progress.value).toBe(0)
    expect(onPull).not.toHaveBeenCalled()
  })

  it('ends the pull once the list scrolls under the finger', () => {
    const { el, onPull, progress, pulling } = setup()
    touch(el, 'touchstart', 0, 0)
    touch(el, 'touchmove', 0, PULL_THRESHOLD * 2)
    el.scrollTop = 10
    touch(el, 'touchmove', 0, PULL_THRESHOLD * 2)
    expect(progress.value).toBe(0)
    expect(pulling.value).toBe(false)
    touch(el, 'touchend')
    expect(onPull).not.toHaveBeenCalled()
  })

  it('does not fire on a cancelled touch', () => {
    const { el, onPull, pulling } = setup()
    touch(el, 'touchstart', 0, 0)
    touch(el, 'touchmove', 0, PULL_THRESHOLD * 2)
    touch(el, 'touchcancel')
    expect(onPull).not.toHaveBeenCalled()
    expect(pulling.value).toBe(false)
  })

  it('stops listening when its component unmounts', async () => {
    const { el, onPull, wrapper } = setup()
    wrapper.unmount()
    await nextTick()
    touch(el, 'touchstart', 0, 0)
    touch(el, 'touchmove', 0, PULL_THRESHOLD * 2)
    touch(el, 'touchend')
    expect(onPull).not.toHaveBeenCalled()
  })
})
