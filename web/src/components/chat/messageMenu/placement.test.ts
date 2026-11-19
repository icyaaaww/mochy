import { describe, expect, it } from 'vitest'
import { FINGER_CLEARANCE, placePointerMenu, placeTouchMenu } from './placement'

const view = { left: 16, top: 16, right: 374, bottom: 784 }
const menu = { width: 288, height: 80 }

describe('placeTouchMenu', () => {
  it('opens just above the point pressed, clear of the fingertip, its arrow at it', () => {
    const p = placeTouchMenu({ x: 200, y: 430 }, menu, view)
    expect(p.side).toBe('above')
    expect(p.top).toBe(430 - FINGER_CLEARANCE - menu.height)
    expect(p.left + p.arrowX!).toBe(200)
  })

  it('goes below the point only when there is no room above it', () => {
    const roomJustFits = view.top + FINGER_CLEARANCE + menu.height
    expect(placeTouchMenu({ x: 200, y: roomJustFits }, menu, view).side).toBe('above')
    const p = placeTouchMenu({ x: 200, y: roomJustFits - 1 }, menu, view)
    expect(p).toMatchObject({ side: 'below', top: roomJustFits - 1 + FINGER_CLEARANCE })
  })

  it('stays on screen at the edges, its arrow kept off the corners', () => {
    const left = placeTouchMenu({ x: 20, y: 430 }, menu, view)
    expect(left.left).toBe(view.left)
    expect(left.arrowX).toBe(20)
    const right = placeTouchMenu({ x: 370, y: 430 }, menu, view)
    expect(right.left + menu.width).toBe(view.right)
    expect(right.arrowX).toBe(menu.width - 20)
  })

  it('keeps inside a viewport shorter than the panel needs, from its top', () => {
    const short = { ...view, bottom: 60 }
    expect(placeTouchMenu({ x: 200, y: 40 }, menu, short).top).toBe(short.top)
  })
})

describe('placePointerMenu', () => {
  const list = { width: 160, height: 136 }
  const screen = { left: 16, top: 16, right: 1264, bottom: 784 }

  it('opens at the cursor, down and to the right', () => {
    expect(placePointerMenu({ x: 300, y: 200 }, list, screen)).toEqual({ left: 300, top: 200 })
  })

  it('flips left and up away from the edges it would cross', () => {
    expect(placePointerMenu({ x: 1200, y: 700 }, list, screen)).toEqual({
      left: 1200 - list.width,
      top: 700 - list.height,
    })
  })

  it('stays on screen when neither side has room', () => {
    const tiny = { left: 16, top: 16, right: 200, bottom: 150 }
    expect(placePointerMenu({ x: 100, y: 100 }, list, tiny)).toEqual({ left: 16, top: 16 })
  })
})
