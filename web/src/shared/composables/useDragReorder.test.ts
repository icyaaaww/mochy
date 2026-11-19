import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { useDragReorder } from './useDragReorder'

// A list of equal rows in a scroller, laid out by hand (jsdom has no layout): row i is
// laid out at i·(ROW + gap) in the list, and on screen at TOP plus that, less the scroll,
// plus its own translateY.
const ROW = 40
const TOP = 100
const VIEW = { top: 0, bottom: 600 }
const box = (top: number, height: number) =>
  ({ top, height, bottom: top + height, left: 0, right: 100, width: 100 }) as DOMRect
const liftOf = (el: HTMLElement) =>
  Number(/translateY\((-?[\d.e-]+)px\)/.exec(el.style.transform)?.[1] ?? 0)

function setup(n = 5, gap = 0) {
  const scroller = document.createElement('div')
  scroller.style.overflowY = 'auto'
  let scrollTop = 0
  const maxScroll = 1000
  Object.defineProperties(scroller, {
    scrollHeight: { value: VIEW.bottom + maxScroll },
    clientHeight: { value: VIEW.bottom - VIEW.top },
    scrollTop: {
      get: () => scrollTop,
      set: (v: number) => (scrollTop = Math.min(Math.max(v, 0), maxScroll)),
    },
  })
  scroller.getBoundingClientRect = () => box(VIEW.top, VIEW.bottom - VIEW.top)
  const list = document.createElement('div')
  scroller.append(list)
  document.body.append(scroller)
  const rows = Array.from({ length: n }, (_, i) => {
    const row = document.createElement('div')
    row.setAttribute('data-drag-item', '')
    const at = i * (ROW + gap)
    Object.defineProperties(row, { offsetTop: { value: at }, offsetHeight: { value: ROW } })
    row.getBoundingClientRect = () => box(TOP + at - scrollTop + liftOf(row), ROW)
    const handle = document.createElement('button')
    row.append(handle)
    list.append(row)
    return row
  })
  const onReorder = vi.fn()
  const drag = useDragReorder(onReorder)
  const handleOf = (i: number) => rows[i]!.firstElementChild as HTMLElement
  /** Presses row i's handle at its centre (or `y`), as the template binds it. */
  const press = (i: number, y = TOP + i * ROW + ROW / 2 - scrollTop, extra = {}) =>
    drag.onPointerDown(
      {
        currentTarget: handleOf(i),
        clientY: y,
        button: 0,
        isPrimary: true,
        pointerId: 1,
        ...extra,
      } as unknown as PointerEvent,
      i
    )
  /** Each row's offset from its place: the dragged one's lift, the others' slide. */
  const offsets = () => rows.map(liftOf)
  return { scroller, rows, onReorder, drag, press, offsets }
}

const pointer = (type: string, clientY = 0, pointerId = 1) =>
  window.dispatchEvent(Object.assign(new MouseEvent(type, { clientY }), { pointerId }))
const move = (y: number) => pointer('pointermove', y)
const up = (y = 0) => pointer('pointerup', y)

// Frames run by hand, at chosen times.
let frames = new Map<number, FrameRequestCallback>()
let nextFrame = 1
const frame = (time: number) => {
  const due = frames
  frames = new Map()
  due.forEach((cb) => cb(time))
}

beforeEach(() => {
  frames = new Map()
  vi.stubGlobal('requestAnimationFrame', (cb: FrameRequestCallback) => {
    frames.set(nextFrame, cb)
    return nextFrame++
  })
  vi.stubGlobal('cancelAnimationFrame', (id: number) => frames.delete(id))
})
afterEach(() => {
  up()
  // A press clears a click swallow a drag left armed.
  window.dispatchEvent(new MouseEvent('pointerdown'))
  vi.unstubAllGlobals()
  document.body.innerHTML = ''
})

describe('useDragReorder', () => {
  it('starts with nothing dragged', () => {
    const { drag } = setup()
    expect(drag.draggedIndex.value).toBeNull()
    expect(drag.insertPosition.value).toBeNull()
    expect(drag.itemClass(0)).toBe(false)
  })

  it('a press that does not travel is a click, not a drag', () => {
    const { press, drag, onReorder, rows } = setup()
    const click = vi.fn()
    rows[0]!.addEventListener('click', click)
    press(0, 120)
    move(122)
    expect(drag.draggedIndex.value).toBeNull()
    up(122)
    rows[0]!.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }))
    expect(onReorder).not.toHaveBeenCalled()
    expect(click).toHaveBeenCalledOnce()
  })

  it('ignores secondary buttons and non-primary pointers', () => {
    const { press, drag } = setup()
    press(0, 120, { button: 2 })
    move(300)
    expect(drag.draggedIndex.value).toBeNull()
    press(0, 120, { isPrimary: false })
    move(300)
    expect(drag.draggedIndex.value).toBeNull()
  })

  it('lifts the dragged row and moves it with the pointer', () => {
    const { press, drag, rows } = setup()
    press(1, 160)
    move(190)
    expect(drag.draggedIndex.value).toBe(1)
    expect(drag.itemClass(1)).toBe('drag-lifted')
    expect(drag.itemClass(0)).toBe(false)
    expect(liftOf(rows[1]!)).toBe(30)
  })

  it('anywhere below the last row, however far, lands last; the row stays within the list', () => {
    const { press, drag, onReorder, offsets } = setup(5)
    press(0, 120)
    move(5000)
    expect(drag.insertPosition.value).toBe(5)
    // Kept at the list's end; every other row slid up into its place.
    expect(offsets()).toEqual([4 * ROW, -ROW, -ROW, -ROW, -ROW])
    up(5000)
    expect(onReorder).toHaveBeenCalledWith(0, 4)
  })

  it('anywhere above the first row, however far, lands first', () => {
    const { press, drag, onReorder, offsets } = setup(5)
    press(4, 280)
    move(-3000)
    expect(drag.insertPosition.value).toBe(0)
    expect(offsets()).toEqual([ROW, ROW, ROW, ROW, -4 * ROW])
    up(-3000)
    expect(onReorder).toHaveBeenCalledWith(4, 0)
  })

  it('the slot changes exactly when the row is half over a neighbour, once per crossing', () => {
    const { press, drag } = setup(5)
    // Row 0's centre is at 120; row i's midpoint is at 120 + 40i.
    press(0, 120)
    const changes: [number, number | null][] = []
    for (let y = 121; y <= 330; y++) {
      const before = drag.insertPosition.value
      move(y)
      if (drag.insertPosition.value !== before) changes.push([y, drag.insertPosition.value])
    }
    expect(changes).toEqual([
      [161, 2],
      [201, 3],
      [241, 4],
      [281, 5],
    ])
    // And back up, the same points in reverse.
    move(281)
    move(280)
    expect(drag.insertPosition.value).toBe(4)
    move(161)
    expect(drag.insertPosition.value).toBe(2)
    move(160)
    expect(drag.insertPosition.value).toBeNull()
  })

  it('moving up, the slot is before the row the dragged one is half over', () => {
    const { press, drag } = setup(5)
    press(3, 240) // centre 240; row 2's midpoint 200, row 1's 160
    move(201)
    expect(drag.insertPosition.value).toBeNull()
    move(200)
    expect(drag.insertPosition.value).toBe(2)
    move(160)
    expect(drag.insertPosition.value).toBe(1)
  })

  it('the rows it passes slide aside, opening the gap where it lands; the drop lands there', () => {
    const { press, drag, onReorder, offsets } = setup(5)
    press(0, 120)
    move(205)
    expect(drag.insertPosition.value).toBe(3)
    // Rows 1 and 2 slid up into row 0's place: the gap is before row 3.
    expect(offsets()).toEqual([85, -ROW, -ROW, 0, 0])
    up(205)
    expect(onReorder).toHaveBeenCalledWith(0, 2)
    expect(drag.draggedIndex.value).toBeNull()
    expect(drag.insertPosition.value).toBeNull()
  })

  it('over its own place nothing slides and nothing moves', () => {
    const { press, drag, onReorder, offsets } = setup(5)
    press(2, 200)
    move(215)
    expect(drag.draggedIndex.value).toBe(2)
    expect(drag.insertPosition.value).toBeNull()
    expect(offsets()).toEqual([0, 0, 15, 0, 0])
    up(215)
    expect(onReorder).not.toHaveBeenCalled()
  })

  it("rows slide by the dragged row's height and the space beside it, either way", () => {
    const { press, offsets } = setup(5, 6)
    press(2, TOP + 2 * 46 + 20)
    move(TOP + 2 * 46 + 20 + 100) // down past rows 3 and 4's midpoints
    expect(offsets().slice(3)).toEqual([-46, -46])
    move(TOP + 2 * 46 + 20 - 100) // up past rows 1 and 0's
    expect(offsets()).toEqual([46, 46, -92, 0, 0])
  })

  it('a row passed back over slides back', () => {
    const { press, offsets } = setup(5)
    press(0, 120)
    move(205)
    expect(offsets()[2]).toBe(-ROW)
    move(195)
    expect(offsets()[2]).toBe(0)
    expect(offsets()[1]).toBe(-ROW)
  })

  it('the slot is the gap the rows open, not their slid positions: no flicker', () => {
    const { press, drag } = setup(5)
    press(0, 120)
    // Row 1 slides up at 161; its new screen position must not undo the crossing.
    move(161)
    expect(drag.insertPosition.value).toBe(2)
    for (let y = 162; y < 201; y++) {
      move(y)
      expect(drag.insertPosition.value).toBe(2)
    }
  })

  it('on drop every row carries on from where it was to its new place', async () => {
    const { press, rows, offsets } = setup(5)
    press(0, 120)
    move(205)
    up(205)
    // The list here does not re-render, so each row holds where it was and settles.
    await nextTick()
    expect(offsets()).toEqual([85, -ROW, -ROW, 0, 0])
    for (let t = 0; t <= 3000 && rows.some((r) => r.style.transform); t += 16) frame(t)
    expect(offsets()).toEqual([0, 0, 0, 0, 0])
    expect(rows.every((r) => !r.style.transition)).toBe(true)
  })

  it('on release the row glides from where it floated to its place', async () => {
    const { press, rows } = setup(5)
    press(2, 200)
    move(215)
    up(215)
    await nextTick()
    expect(liftOf(rows[2]!)).toBe(15)
    for (let t = 0; t <= 3000 && rows[2]!.style.transform; t += 16) frame(t)
    expect(rows[2]!.style.transform).toBe('')
  })

  describe('edge auto-scroll', () => {
    it('scrolls while the pointer rests near the bottom edge, faster past it', () => {
      const { press, scroller } = setup(5)
      press(0, 120)
      move(580) // inside the bottom band (552–600)
      frame(1000)
      frame(1100)
      const slow = scroller.scrollTop
      expect(slow).toBeGreaterThan(0)
      // By time, not by frame: the same again in the next 100ms.
      frame(1200)
      expect(scroller.scrollTop).toBeCloseTo(slow * 2)
      move(700) // past the edge
      const before = scroller.scrollTop
      frame(1300)
      expect(scroller.scrollTop - before).toBeGreaterThan(slow * 2)
    })

    it('the slot keeps updating as it scrolls with the pointer still', () => {
      const { press, drag, scroller } = setup(30)
      press(0, 120)
      move(570)
      frame(1000)
      const first = drag.insertPosition.value
      for (let t = 1100; t <= 3000; t += 100) frame(t)
      expect(scroller.scrollTop).toBeGreaterThan(0)
      expect(drag.insertPosition.value).toBeGreaterThan(first!)
    })

    it('scrolls up near the top edge', () => {
      const { press, scroller } = setup(5)
      scroller.scrollTop = 500
      press(0, 220)
      move(10) // in the top band
      frame(1000)
      frame(1100)
      expect(scroller.scrollTop).toBeLessThan(500)
    })

    it('does not scroll outside the edge bands, nor after the drag ends', () => {
      const { press, scroller } = setup(5)
      press(0, 120)
      move(300)
      frame(1000)
      frame(1100)
      expect(scroller.scrollTop).toBe(0)
      move(590)
      up(590)
      frame(1200)
      frame(1300)
      expect(scroller.scrollTop).toBe(0)
    })
  })

  it('Escape puts the row back', () => {
    const { press, drag, onReorder } = setup(5)
    press(0, 120)
    move(300)
    const esc = new KeyboardEvent('keydown', { key: 'Escape', cancelable: true })
    window.dispatchEvent(esc)
    expect(esc.defaultPrevented).toBe(true)
    expect(drag.draggedIndex.value).toBeNull()
    up(300)
    expect(onReorder).not.toHaveBeenCalled()
  })

  it('a cancelled pointer puts the row back', () => {
    const { press, drag, onReorder } = setup(5)
    press(0, 120)
    move(300)
    pointer('pointercancel', 300)
    expect(drag.draggedIndex.value).toBeNull()
    expect(onReorder).not.toHaveBeenCalled()
  })

  it('a lost capture does not end the drag; pointerup on window does', () => {
    const { press, rows, onReorder } = setup(5)
    press(0, 120)
    move(300)
    rows[0]!.firstElementChild!.dispatchEvent(new Event('lostpointercapture'))
    up(300)
    expect(onReorder).toHaveBeenCalledWith(0, 4)
  })

  it('other pointers do not move or end it', () => {
    const { press, drag, onReorder } = setup(5)
    press(0, 120)
    move(205)
    pointer('pointermove', 5000, 2)
    pointer('pointerup', 5000, 2)
    expect(drag.insertPosition.value).toBe(3)
    up(205)
    expect(onReorder).toHaveBeenCalledWith(0, 2)
  })

  it('swallows the click that ends a drag, not a keyboard click or a later press', () => {
    const { press, rows } = setup(5)
    const click = vi.fn()
    rows[0]!.addEventListener('click', click)
    press(0, 120)
    move(300)
    up(300)
    rows[0]!.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 0 }))
    expect(click).toHaveBeenCalledTimes(1)
    rows[0]!.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }))
    expect(click).toHaveBeenCalledTimes(1)

    press(0, 120)
    move(300)
    up(300)
    window.dispatchEvent(new MouseEvent('pointerdown'))
    rows[0]!.dispatchEvent(new MouseEvent('click', { bubbles: true, detail: 1 }))
    expect(click).toHaveBeenCalledTimes(2)
  })
})
