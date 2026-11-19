import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, nextTick, ref } from 'vue'
import { mount } from '@vue/test-utils'
import { useFloatingDock } from './useFloatingDock'

let resize: (() => void) | undefined
let disconnect: ReturnType<typeof vi.fn>

function size(el: HTMLElement, key: 'offsetHeight' | 'offsetTop', value: number) {
  Object.defineProperty(el, key, { configurable: true, value })
}

function mountDock(onResize = vi.fn()) {
  const showDock = ref(true)
  const host = ref<HTMLElement | null>(null)
  const dock = ref<HTMLElement | null>(null)
  const Harness = defineComponent({
    setup() {
      useFloatingDock(
        dock,
        host,
        () => dock.value?.querySelector<HTMLElement>('[data-composer]'),
        onResize
      )
      return () =>
        h('div', { ref: host }, [
          showDock.value
            ? h('div', {
                ref: (el) => {
                  const node = el as HTMLElement | null
                  if (node) {
                    size(node, 'offsetHeight', 140)
                    if (!node.firstChild) {
                      const composer = document.createElement('div')
                      composer.setAttribute('data-composer', '')
                      size(composer, 'offsetTop', 36)
                      node.appendChild(composer)
                    }
                  }
                  dock.value = node
                },
              })
            : null,
        ])
    },
  })
  const wrapper = mount(Harness)
  return { wrapper, showDock, host, dock, onResize }
}

beforeEach(() => {
  resize = undefined
  disconnect = vi.fn()
  ;(globalThis as unknown as Record<string, unknown>).ResizeObserver = class {
    constructor(callback: () => void) {
      resize = callback
    }
    observe() {}
    disconnect = disconnect
  }
})

afterEach(() => {
  resize = undefined
})

describe('useFloatingDock', () => {
  it('publishes the dock and composer heights on the host when mounted', async () => {
    const { host, onResize } = mountDock()
    await nextTick()
    expect(host.value!.style.getPropertyValue('--dock-height')).toBe('140px')
    // The composer starts 36px into the dock (below the activity row).
    expect(host.value!.style.getPropertyValue('--composer-height')).toBe('104px')
    // The first measurement only sets the layout; there is nothing to re-pin.
    expect(onResize).not.toHaveBeenCalled()
  })

  it('re-measures and asks to re-pin when the composer grows', async () => {
    const { host, dock, onResize } = mountDock()
    await nextTick()
    size(dock.value!, 'offsetHeight', 188)
    resize!()
    expect(host.value!.style.getPropertyValue('--dock-height')).toBe('188px')
    expect(host.value!.style.getPropertyValue('--composer-height')).toBe('152px')
    expect(onResize).toHaveBeenCalledTimes(1)
  })

  it('ignores observer callbacks that do not change either height', async () => {
    const { onResize } = mountDock()
    await nextTick()
    resize!()
    resize!()
    expect(onResize).not.toHaveBeenCalled()
  })

  it('clears the reserved space and stops observing when the dock is removed', async () => {
    const { host, showDock } = mountDock()
    await nextTick()
    showDock.value = false
    await nextTick()
    await nextTick()
    expect(host.value!.style.getPropertyValue('--dock-height')).toBe('')
    expect(host.value!.style.getPropertyValue('--composer-height')).toBe('')
    expect(disconnect).toHaveBeenCalled()
  })

  it('measures again from scratch when the dock returns', async () => {
    const { host, showDock, onResize } = mountDock()
    await nextTick()
    showDock.value = false
    await nextTick()
    showDock.value = true
    await nextTick()
    await nextTick()
    expect(host.value!.style.getPropertyValue('--dock-height')).toBe('140px')
    expect(onResize).not.toHaveBeenCalled()
  })

  it('disconnects on unmount', async () => {
    const { wrapper } = mountDock()
    await nextTick()
    wrapper.unmount()
    expect(disconnect).toHaveBeenCalled()
  })
})
