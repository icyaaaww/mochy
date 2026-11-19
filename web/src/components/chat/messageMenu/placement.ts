// Where a message's menu opens. Pure geometry, in viewport (client) coordinates.
//
// Touch: the panel opens just above where the finger pressed, clear of the fingertip,
// its arrow pointing at the press; below it only when there is no room above. Pointer:
// a list at the cursor, flipped away from the edges it would cross, as a native
// context menu.

export interface Box {
  left: number
  top: number
  right: number
  bottom: number
}
export interface Point {
  x: number
  y: number
}
export interface Size {
  width: number
  height: number
}
export interface MenuPlacement {
  left: number
  top: number
  /** Touch only: the side of the point pressed the panel is on, its arrow's x within it. */
  side?: 'above' | 'below'
  arrowX?: number
}

/** Space kept between the touch panel and the point pressed: the fingertip's reach. */
export const FINGER_CLEARANCE = 24
/** Space kept between the panel and the screen's edges. */
export const MENU_GUTTER = 16
/** The arrow stays this far from the panel's corners. */
const ARROW_INSET = 20

const clamp = (value: number, min: number, max: number) =>
  Math.min(Math.max(value, min), Math.max(min, max))

export function placeTouchMenu(finger: Point, menu: Size, view: Box): MenuPlacement {
  const left = clamp(finger.x - menu.width / 2, view.left, view.right - menu.width)
  const arrowX = clamp(finger.x - left, ARROW_INSET, menu.width - ARROW_INSET)
  const above = finger.y - FINGER_CLEARANCE - menu.height
  if (above >= view.top) return { left, top: above, side: 'above', arrowX }
  const below = clamp(finger.y + FINGER_CLEARANCE, view.top, view.bottom - menu.height)
  return { left, top: below, side: 'below', arrowX }
}

export function placePointerMenu(point: Point, menu: Size, view: Box): MenuPlacement {
  const right = point.x + menu.width <= view.right
  const down = point.y + menu.height <= view.bottom
  return {
    left: clamp(right ? point.x : point.x - menu.width, view.left, view.right - menu.width),
    top: clamp(down ? point.y : point.y - menu.height, view.top, view.bottom - menu.height),
  }
}
