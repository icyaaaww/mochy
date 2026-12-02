import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'
import { useFollowHeight } from './useFollowHeight'

let resize: (height: number) => void = () => {}
let frames: FrameRequestCallback[] = []
let now = 0
const frame = () => {
  now += 1000 / 60
  const run = frames
  frames = []
  for (const cb of run) cb(now)
}

beforeEach(() => {
  vi.spyOn(window, 'matchMedia').mockReturnValue({
    matches: false,
    addEventListener: vi.fn(),
    removeEventListener: vi.fn(),
  } as unknown as MediaQueryList)
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: ResizeObserverCallback) {
        resize = (height) =>
          callback(
            [{ borderBoxSize: [{ blockSize: height }] } as unknown as ResizeObserverEntry],
            this as unknown as ResizeObserver
          )
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    }
  )
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => frames.push(cb))
  vi.stubGlobal('cancelAnimationFrame', () => {})
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function host(options: { follow?: boolean; opens?: boolean }) {
  const box = ref<HTMLElement>()
  const content = ref<HTMLElement>()
  return mount(
    defineComponent({
      setup() {
        useFollowHeight(
          box,
          () => content.value,
          () => options.follow ?? true,
          { opens: options.opens === undefined ? undefined : () => options.opens! }
        )
        // An owner that opens the box creates it shut.
        const shut = options.opens === undefined ? undefined : { height: '0px', overflowY: 'clip' }
        return () => h('div', { ref: box, style: shut }, [h('div', { ref: content })])
      },
    })
  )
}

it('holds a box that opens shut from mount, then opens it from nothing on the layout spring', async () => {
  const wrapper = host({ opens: true, follow: false })
  const box = wrapper.element as HTMLElement
  expect(box.style.height).toBe('0px')
  expect(box.style.overflowY).toBe('clip')
  // The observer reports at the next frame, after the mount has flushed.
  await nextTick()

  // Its content's first height is where it opens to, followed or not.
  resize(250)
  const heights: number[] = []
  for (let i = 0; i < 6; i++) {
    frame()
    heights.push(parseFloat(box.style.height))
  }
  // Shut until the beat a row opening around it starts moving: the second frame.
  expect(heights.slice(0, 2)).toEqual([0, 0])
  expect(heights.at(-1)!).toBeGreaterThan(0)
  expect(heights.at(-1)!).toBeLessThan(250)
  for (let i = 0; i < 120; i++) frame()
  expect(box.style.height).toBe('')
  expect(box.style.overflowY).toBe('')
  wrapper.unmount()
})

it('lets a box created shut go to its own height when it does not open', () => {
  const wrapper = host({ opens: false })
  const box = wrapper.element as HTMLElement
  expect(box.style.height).toBe('')
  expect(box.style.overflowY).toBe('')
  wrapper.unmount()
})

it('leaves a box at its own height on its first resize, and moves only later changes', async () => {
  const wrapper = host({})
  const box = wrapper.element as HTMLElement
  expect(box.style.height).toBe('')
  await nextTick()
  resize(250)
  expect(box.style.height).toBe('')
  resize(140)
  expect(box.style.height).toBe('250px')
  expect(box.style.overflowY).toBe('clip')
  wrapper.unmount()
})

// A box its owner can take away and mount again, as a v-if does.
function remountingHost(options: { opens?: boolean }) {
  const box = ref<HTMLElement>()
  const content = ref<HTMLElement>()
  const shown = ref(true)
  const wrapper = mount(
    defineComponent({
      setup() {
        useFollowHeight(
          box,
          () => content.value,
          () => true,
          { opens: options.opens === undefined ? undefined : () => options.opens === true }
        )
        const shut = options.opens ? { height: '0px', overflowY: 'clip' } : undefined
        return () =>
          h('section', [
            shown.value ? h('div', { ref: box, style: shut }, [h('div', { ref: content })]) : null,
          ])
      },
    })
  )
  const current = () => wrapper.element.firstElementChild as HTMLElement
  const remount = async () => {
    shown.value = false
    await nextTick()
    shown.value = true
    await nextTick()
  }
  return { wrapper, current, remount }
}

it('opens a box mounted again from nothing, as it opened the first', async () => {
  const { wrapper, current, remount } = remountingHost({ opens: true })
  await nextTick()
  resize(250)
  for (let i = 0; i < 120; i++) frame()
  expect(current().style.height).toBe('')

  await remount()
  expect(current().style.height).toBe('0px')
  resize(200)
  for (let i = 0; i < 6; i++) frame()
  expect(parseFloat(current().style.height)).toBeGreaterThan(0)
  for (let i = 0; i < 120; i++) frame()
  expect(current().style.height).toBe('')
  expect(current().style.overflowY).toBe('')
  wrapper.unmount()
})

it('moves the box mounted again, not the one it replaced', async () => {
  const { wrapper, current, remount } = remountingHost({})
  await nextTick()
  resize(250)
  resize(140)
  const first = current()
  frame()
  expect(first.style.overflowY).toBe('clip')

  await remount()
  const second = current()
  expect(second).not.toBe(first)
  resize(300)
  resize(180)
  expect(second.style.height).toBe('300px')
  for (let i = 0; i < 120; i++) frame()
  expect(second.style.height).toBe('')
  expect(second.style.overflowY).toBe('')
  wrapper.unmount()
})

it('drops an open still to come once its box is gone', async () => {
  const { wrapper, current } = remountingHost({ opens: true })
  await nextTick()
  resize(250)
  const box = current()
  wrapper.unmount()
  for (let i = 0; i < 10; i++) frame()
  expect(box.style.height).toBe('0px')
})
