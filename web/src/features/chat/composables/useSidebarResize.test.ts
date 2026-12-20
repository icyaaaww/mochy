import { afterEach, describe, expect, it } from 'vitest'
import { defineComponent, ref } from 'vue'
import { mount, type VueWrapper } from '@vue/test-utils'
import { useSidebarResize } from './useSidebarResize'

let wrapper: VueWrapper | undefined
afterEach(() => wrapper?.unmount())

// The header hide button only shows on the expanded list.
const setupHidden = (collapsedWidth?: () => number, split?: () => boolean) => {
  const showChatSidebar = ref(true)
  let api!: ReturnType<typeof useSidebarResize>
  wrapper = mount(
    defineComponent({
      setup() {
        api = useSidebarResize(showChatSidebar, collapsedWidth, split)
        return () => null
      },
    })
  )
  api.hidden.value = true
  return { showChatSidebar, api }
}

const pointer = (type: string, clientX: number) =>
  Object.assign(new Event(type), { clientX, preventDefault() {} }) as unknown as PointerEvent

// A grip press, optional move, and release.
const grip = (api: ReturnType<typeof useSidebarResize>, from: number, to = from) => {
  api.onPointerDown(pointer('pointerdown', from))
  if (to !== from) window.dispatchEvent(pointer('pointermove', to))
  window.dispatchEvent(pointer('pointerup', to))
}

describe('useSidebarResize hidden list', () => {
  it('brings the list back on a grip click', () => {
    const { showChatSidebar, api } = setupHidden()
    grip(api, 48)
    expect(api.hidden.value).toBe(false)
    expect(showChatSidebar.value).toBe(true)
  })

  it('keeps the grip click toggling icon-only when the list is not hidden', () => {
    const { showChatSidebar, api } = setupHidden()
    api.hidden.value = false
    grip(api, 300)
    expect(showChatSidebar.value).toBe(false)
    grip(api, 120)
    expect(showChatSidebar.value).toBe(true)
    expect(api.hidden.value).toBe(false)
  })

  it('reveals on keyboard toggle and right nudge, stays hidden on left nudge', () => {
    const { showChatSidebar, api } = setupHidden()
    api.nudgeWidth(-16)
    expect(api.hidden.value).toBe(true)
    api.nudgeWidth(16)
    expect(api.hidden.value).toBe(false)
    expect(showChatSidebar.value).toBe(true)

    api.hidden.value = true
    api.toggleCollapse()
    expect(api.hidden.value).toBe(false)
    expect(showChatSidebar.value).toBe(true)
  })

  it('drags out of hidden into the list at the dragged width', () => {
    const { showChatSidebar, api } = setupHidden()
    grip(api, 48, 248)
    expect(api.hidden.value).toBe(false)
    expect(showChatSidebar.value).toBe(true)
    expect(api.sidebarWidth.value).toBe(248)
  })

  it('a short drag out of hidden lands on icon-only', () => {
    const { showChatSidebar, api } = setupHidden()
    grip(api, 48, 80)
    expect(api.hidden.value).toBe(false)
    expect(showChatSidebar.value).toBe(false)
  })

  it('toggleCollapse still flips icon-only when not hidden', () => {
    const { showChatSidebar, api } = setupHidden()
    api.hidden.value = false
    api.toggleCollapse()
    expect(showChatSidebar.value).toBe(false)
  })
})

describe('useSidebarResize grip press and drag', () => {
  const setup = (collapsedWidth = 124) => {
    const { showChatSidebar, api } = setupHidden(() => collapsedWidth)
    api.hidden.value = false
    return { showChatSidebar, api }
  }
  const move = (x: number) => window.dispatchEvent(pointer('pointermove', x))

  it('a press is not a drag until it moves 3px (the glass stays on for a click)', () => {
    const { api } = setup()
    api.onPointerDown(pointer('pointerdown', 300))
    expect(api.isDragging.value).toBe(false)
    move(302)
    expect(api.isDragging.value).toBe(false)
    move(296)
    expect(api.isDragging.value).toBe(true)
    window.dispatchEvent(pointer('pointerup', 296))
    expect(api.isDragging.value).toBe(false)
  })

  it('a drag from the icon rail starts at the rail width, the grip under the finger', () => {
    const { showChatSidebar, api } = setup(124)
    showChatSidebar.value = false
    api.onPointerDown(pointer('pointerdown', 124))
    // Short of the narrowest legible list (168): still the rail.
    move(160)
    expect(showChatSidebar.value).toBe(false)
    // Reached it: the list opens at the finger.
    move(200)
    expect(showChatSidebar.value).toBe(true)
    expect(api.sidebarWidth.value).toBe(200)
    window.dispatchEvent(pointer('pointerup', 200))
  })

  it('collapses past the threshold and re-expands only at the legible minimum', () => {
    const { showChatSidebar, api } = setup(124)
    // The grip sits at the list's width, so the finger's x is the proposed width.
    const start = api.sidebarWidth.value
    api.onPointerDown(pointer('pointerdown', start))
    move(140)
    expect(showChatSidebar.value).toBe(false)
    // Back above the collapse threshold (144) but short of 168: stays the rail.
    move(150)
    expect(showChatSidebar.value).toBe(false)
    move(170)
    expect(showChatSidebar.value).toBe(true)
    expect(api.sidebarWidth.value).toBe(170)
    window.dispatchEvent(pointer('pointerup', 170))
  })
})

it('reserves the working panes before shrinking the list and restores the dragged width', () => {
  const split = ref(false)
  const { api, showChatSidebar } = setupHidden(undefined, () => split.value)
  const resize = (clientWidth: number) => api.setContainer({ clientWidth } as HTMLElement)
  resize(1400)
  grip(api, 48, 360)
  expect(api.sidebarWidth.value).toBe(360)
  split.value = true
  resize(1160)
  expect(api.sidebarWidth.value).toBe(300)
  resize(1060)
  expect(api.autoHidden.value).toBe(false)
  resize(1059)
  expect(api.autoHidden.value).toBe(true)
  expect(showChatSidebar.value).toBe(true)
  split.value = false
  expect(api.autoHidden.value).toBe(false)
  expect(api.sidebarWidth.value).toBe(360)
  resize(800)
  expect(api.autoHidden.value).toBe(true)
  resize(1400)
  split.value = true
  expect(api.autoHidden.value).toBe(false)
  expect(api.sidebarWidth.value).toBe(360)
})

it('keeps the list usable after leaving a large monitor and restores its width on return', () => {
  const split = ref(true)
  const { api } = setupHidden(undefined, () => split.value)
  const resize = (clientWidth: number) => api.setContainer({ clientWidth } as HTMLElement)
  resize(1920)
  grip(api, 48, 620)
  resize(1280)
  expect(api.autoHidden.value).toBe(false)
  expect(api.sidebarWidth.value).toBe(420)
  resize(960)
  expect(api.autoHidden.value).toBe(true)
  split.value = false
  expect(api.autoHidden.value).toBe(false)
  resize(1920)
  expect(api.sidebarWidth.value).toBe(620)
})
