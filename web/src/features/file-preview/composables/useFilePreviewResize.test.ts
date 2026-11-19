import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick } from 'vue'
import { mount } from '@vue/test-utils'
import { useFilePreviewResize } from './useFilePreviewResize'

let now = 0
let pending: Array<(t: number) => void> = []
const frames = (n: number) => {
  for (let i = 0; i < n; i++) {
    now += 1000 / 60
    const run = pending
    pending = []
    for (const cb of run) cb(now)
  }
}
let observed: ResizeObserverCallback | undefined
beforeEach(() => {
  localStorage.clear()
  now = 0
  pending = []
  vi.spyOn(performance, 'now').mockImplementation(() => now)
  vi.stubGlobal('requestAnimationFrame', (cb: (t: number) => void) => pending.push(cb))
  vi.stubGlobal('cancelAnimationFrame', () => {
    pending = []
  })
  vi.stubGlobal(
    'ResizeObserver',
    vi.fn((cb: ResizeObserverCallback) => {
      observed = cb
      return { observe: vi.fn(), unobserve: vi.fn(), disconnect: vi.fn() }
    })
  )
})
afterEach(() => {
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

const setup = () => {
  const root = document.createElement('div')
  const sidebar = document.createElement('div')
  let api!: ReturnType<typeof useFilePreviewResize>
  mount(
    defineComponent({
      setup() {
        api = useFilePreviewResize()
        api.setRoot(root)
        api.setSidebar(sidebar)
        return () => h('div')
      },
    })
  )
  const resize = (target: Element, width: number) =>
    observed?.(
      [{ target, contentRect: { width }, borderBoxSize: [{ inlineSize: width }] }] as never,
      {} as ResizeObserver
    )
  const width = () => parseFloat(root.style.getPropertyValue('--file-preview-width'))
  return { api, root, sidebar, resize, width }
}

describe('useFilePreviewResize', () => {
  it('takes its share of what the sidebar leaves as painted, frame by frame', async () => {
    const { api, root, sidebar, resize, width } = setup()
    resize(root, 1280)
    resize(sidebar, 356)
    await nextTick()
    expect(api.previewWidth.value).toBeCloseTo((1280 - 356) * 0.42)
    expect(width()).toBeCloseTo(api.previewWidth.value)
    // The sidebar collapsing passes through its in-between widths; the preview follows each.
    resize(sidebar, 300)
    expect(width()).toBeCloseTo((1280 - 300) * 0.42)
    resize(sidebar, 124)
    expect(width()).toBeCloseTo((1280 - 124) * 0.42)
  })

  it('a window resize moves the width at once, with no lag behind the edge', () => {
    const { root, sidebar, resize, width } = setup()
    resize(sidebar, 356)
    resize(root, 1280)
    // Wide enough that the share stays above the pane's 360px floor.
    resize(root, 1340)
    expect(width()).toBeCloseTo((1340 - 356) * 0.42)
    expect(pending).toHaveLength(0)
  })

  it('an arrow-key step eases there on the layout spring instead of jumping', () => {
    const { api, root, sidebar, resize, width } = setup()
    resize(root, 1280)
    resize(sidebar, 356)
    const start = width()
    api.grow()
    expect(api.previewWidth.value).toBeCloseTo(start + 16)
    frames(1)
    expect(width()).toBe(start)
    frames(1)
    expect(width() - start).toBeGreaterThan(0)
    expect(width() - start).toBeLessThan(16 / 6)
    frames(40)
    expect(width()).toBeCloseTo(start + 16)
  })

  it('held keys carry on from the last step without stopping', () => {
    const { api, root, sidebar, resize, width } = setup()
    resize(root, 1280)
    resize(sidebar, 356)
    const start = width()
    api.grow()
    frames(3)
    const mid = width()
    api.grow()
    frames(1)
    expect(width()).toBeGreaterThan(mid)
    frames(40)
    expect(width()).toBeCloseTo(start + 32)
  })

  it('drags 1:1 with the pointer', () => {
    const { api, root, sidebar, resize, width } = setup()
    resize(root, 1280)
    resize(sidebar, 356)
    const start = width()
    api.onPointerDown(new MouseEvent('pointerdown', { clientX: 800 }) as PointerEvent)
    window.dispatchEvent(new MouseEvent('pointermove', { clientX: 760 }))
    expect(width()).toBeCloseTo(start + 40)
    window.dispatchEvent(new MouseEvent('pointerup'))
  })
})
