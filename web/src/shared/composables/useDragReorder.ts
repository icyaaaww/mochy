import { nextTick, ref } from 'vue'
import { springDriver, type SpringDriver } from '@/shared/motion/springAnimate'
import { MOTION } from '@/shared/motion/tokens'
import '@/shared/styles/drag-indicators.css'

/** Pointer travel (px) before a press on the handle becomes a drag; less is a click. */
const SLOP = 4
/** Depth (px) of the band inside the scroller's top and bottom edges that scrolls it. */
const EDGE = 48
/** Scroll speed (px/s) with the pointer at the scroller's edge; twice that a band past it. */
const EDGE_SPEED = 800

interface Drag {
  pointerId: number
  item: HTMLElement
  scroller: HTMLElement
  from: number
  startY: number
  startScroll: number
  /** The pointer's latest clientY. */
  y: number
  lifted: boolean
  /** The row's offset from its place, as painted. */
  lift: number
  /** Each other row's offset from its place, slid aside (its target, mid-slide). */
  shifts: Map<HTMLElement, number>
  frame: number
  /** The previous frame's time; 0 before the first. */
  last: number
}

/** The nearest ancestor that scrolls vertically, else the document's scroller. */
function scrollerOf(el: HTMLElement): HTMLElement {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const { overflowY } = getComputedStyle(p)
    if (/auto|scroll|overlay/.test(overflowY) && p.scrollHeight > p.clientHeight) return p
  }
  return (document.scrollingElement ?? document.documentElement) as HTMLElement
}

/** Scroll speed (px/s, signed) for a pointer at clientY `y`: zero outside the edge bands,
 *  growing toward the scroller's visible edge and past it. */
function edgeSpeed(y: number, scroller: HTMLElement): number {
  const doc = scroller === document.scrollingElement
  const r = doc ? null : scroller.getBoundingClientRect()
  const top = Math.max(r?.top ?? 0, 0)
  const bottom = Math.min(r?.bottom ?? window.innerHeight, window.innerHeight)
  const band = Math.min(EDGE, (bottom - top) / 4)
  if (band <= 0) return 0
  // How deep into the band, in bands: 0 at its inner side, 1 at the edge, more past it.
  const into = Math.max(top + band - y, y - (bottom - band), 0) / band
  const speed = EDGE_SPEED * (into <= 1 ? into * into : Math.min(into, 2))
  return y < (top + bottom) / 2 ? -speed : speed
}

/**
 * Reorders a list by dragging a row's handle with any pointer (mouse, pen, touch).
 *
 * The rows are siblings marked `data-drag-item`; each binds `itemClass(index)`, and its
 * handle calls `onPointerDown($event, index)` and carries `touch-none select-none`.
 * The row lifts and follows the pointer, kept within the list, and the rows between its
 * place and its slot slide aside, so the gap shows where it lands. Its slot comes from
 * the row's centre against the other rows' midpoints at their places, so it changes
 * exactly when the row is half over a neighbour, and anywhere above the first or below
 * the last row is first or last. Near or past the top or bottom edge of the list's
 * scroller the scroller scrolls, faster the closer, and the slot follows the scroll with
 * the pointer at rest. On release every row glides from where it is on screen to its
 * place in the new order; Escape or a cancelled pointer puts them back.
 *
 * Pointer events rather than HTML5 drag-and-drop: dragover only fires over a row (not
 * past the ends, not in the gaps), its auto-scroll is the browser's, and touch has none.
 */
export function useDragReorder(onReorder: (from: number, to: number) => void) {
  const draggedIndex = ref<number | null>(null)
  /** The gap (0…n) the row will land in; null while it would land where it is. */
  const insertPosition = ref<number | null>(null)
  let drag: Drag | null = null
  const settling = new WeakMap<HTMLElement, SpringDriver>()
  const reduced = () => window.matchMedia('(prefers-reduced-motion: reduce)').matches

  // The list's rows; one that MotionList is fading out stands outside the flow.
  const rowsOf = (item: HTMLElement) =>
    [...(item.parentElement?.children ?? [])].filter(
      (el): el is HTMLElement =>
        el instanceof HTMLElement &&
        el.hasAttribute('data-drag-item') &&
        el.style.position !== 'absolute'
    )

  // Puts the row under the pointer, picks its slot and slides the rows in between aside.
  // Places come from layout (offsetTop), not from the screen, so rows sliding aside do
  // not move the midpoints they are measured by.
  const update = () => {
    const d = drag
    if (!d?.lifted) return
    const rows = rowsOf(d.item)
    const index = rows.indexOf(d.item)
    const own = rows[index]
    const first = rows[0]
    const last = rows[rows.length - 1]
    if (!own || !first || !last) return
    // On screen: each row's place, from the dragged row's place.
    const slot = own.getBoundingClientRect().top - d.lift
    const top = (el: HTMLElement) => slot + el.offsetTop - own.offsetTop
    const height = own.offsetHeight
    const want = d.y - d.startY + (d.scroller.scrollTop - d.startScroll)
    // Painted within the list: from the first row's top to the last row's bottom.
    d.lift = Math.min(
      Math.max(want, top(first) - slot),
      top(last) + last.offsetHeight - height - slot
    )
    own.style.transform = `translateY(${d.lift}px)`
    // The slot uses the unclamped centre: past either end is first or last.
    const centre = slot + want + height / 2
    const gap = rows.filter((el) => centre > top(el) + el.offsetHeight / 2).length
    insertPosition.value = gap === index || gap === index + 1 ? null : gap
    // The rows it passes move into its place: by its height and the space beside it.
    const prev = rows[index - 1]
    const next = rows[index + 1]
    const up = next ? next.offsetTop - own.offsetTop : 0
    const down = prev ? own.offsetTop + height - prev.offsetTop - prev.offsetHeight : 0
    const transition = reduced()
      ? ''
      : `transform ${MOTION.layout.duration}ms ${MOTION.layout.easing}`
    rows.forEach((el, i) => {
      if (el === own) return
      const shift = i > index && i < gap ? -up : i < index && i >= gap ? down : 0
      d.shifts.set(el, shift)
      el.style.transition = transition
      el.style.transform = shift ? `translateY(${shift}px)` : ''
    })
  }

  const tick = (now: number) => {
    if (!drag) return
    // Time-based, so a slow frame scrolls as far; a stall does not jump.
    const dt = drag.last ? Math.min(Math.max(now - drag.last, 0), 100) / 1000 : 0
    drag.last = now
    if (drag.lifted) {
      const speed = edgeSpeed(drag.y, drag.scroller)
      if (speed) drag.scroller.scrollTop += speed * dt
      update()
    }
    drag.frame = requestAnimationFrame(tick)
  }

  const onMove = (e: PointerEvent) => {
    if (!drag || e.pointerId !== drag.pointerId) return
    drag.y = e.clientY
    if (!drag.lifted) {
      if (Math.abs(e.clientY - drag.startY) < SLOP) return
      // Rows still settling from the last drop go on from where they are; the row taken
      // up starts from its place.
      for (const el of rowsOf(drag.item)) {
        settling.get(el)?.stop()
        settling.delete(el)
      }
      drag.item.style.transform = ''
      drag.item.style.transition = ''
      drag.lifted = true
      draggedIndex.value = drag.from
    }
    update()
  }

  // The click that ends a drag is not the row's click (a keyboard click has detail 0).
  const swallowClick = (e: MouseEvent) => {
    if (e.detail === 0) return
    e.preventDefault()
    e.stopPropagation()
    stopSwallowing()
  }
  const stopSwallowing = () => {
    window.removeEventListener('click', swallowClick, true)
    window.removeEventListener('pointerdown', stopSwallowing, true)
  }

  // From `from` px off its place to its place, on the layout spring.
  const settle = (el: HTMLElement, from: number) => {
    if (Math.abs(from) < 0.5 || reduced()) {
      el.style.transform = ''
      return
    }
    const driver = springDriver((v) => (el.style.transform = `translateY(${v.y}px)`), {
      motion: 'layout',
      from: { y: from },
      onRest: () => {
        el.style.transform = ''
        settling.delete(el)
      },
    })
    settling.set(el, driver)
    driver.to({ y: 0 })
  }

  // Ends on pointerup or pointercancel on window, captured or not: Chrome may drop the
  // capture before pointerup, which still reaches window.
  const end = (commit: boolean) => {
    const d = drag
    if (!d) return
    drag = null
    window.removeEventListener('pointermove', onMove)
    window.removeEventListener('pointerup', onUp)
    window.removeEventListener('pointercancel', onCancel)
    window.removeEventListener('keydown', onKey, true)
    cancelAnimationFrame(d.frame)
    const to = insertPosition.value
    draggedIndex.value = null
    insertPosition.value = null
    if (!d.lifted) return
    window.addEventListener('click', swallowClick, true)
    window.addEventListener('pointerdown', stopSwallowing, true)
    // Where each row is on screen now (one still sliding aside, where it has got to) and
    // its place, behind its offset.
    const held = rowsOf(d.item).map((el) => {
      const offset = el === d.item ? d.lift : (d.shifts.get(el) ?? 0)
      return { el, at: el.getBoundingClientRect().top, offset }
    })
    for (const { el } of held) el.style.transition = ''
    if (commit && to !== null) onReorder(d.from, to > d.from ? to - 1 : to)
    // Once the list has laid out the new order (and any glide of its own has started),
    // each row carries on from where it was.
    void nextTick(() => {
      for (const { el, at, offset } of held)
        settle(el, offset + at - el.getBoundingClientRect().top)
    })
  }
  const onUp = (e: PointerEvent) => {
    if (drag && e.pointerId === drag.pointerId) end(true)
  }
  const onCancel = (e: PointerEvent) => {
    if (drag && e.pointerId === drag.pointerId) end(false)
  }
  const onKey = (e: KeyboardEvent) => {
    if (e.key !== 'Escape' || !drag?.lifted) return
    e.preventDefault()
    e.stopPropagation()
    end(false)
  }

  const onPointerDown = (event: PointerEvent, index: number) => {
    if (drag || !event.isPrimary || event.button !== 0) return
    const handle = event.currentTarget as HTMLElement
    const item = handle.closest<HTMLElement>('[data-drag-item]')
    if (!item) return
    const scroller = scrollerOf(item)
    // Keeps hover and the cursor on the handle; the drag itself listens on window.
    handle.setPointerCapture?.(event.pointerId)
    drag = {
      pointerId: event.pointerId,
      item,
      scroller,
      from: index,
      startY: event.clientY,
      startScroll: scroller.scrollTop,
      y: event.clientY,
      lifted: false,
      lift: 0,
      shifts: new Map(),
      frame: 0,
      last: 0,
    }
    window.addEventListener('pointermove', onMove)
    window.addEventListener('pointerup', onUp)
    window.addEventListener('pointercancel', onCancel)
    window.addEventListener('keydown', onKey, true)
    drag.frame = requestAnimationFrame(tick)
  }

  /** Lifts the dragged row. */
  const itemClass = (index: number) => draggedIndex.value === index && 'drag-lifted'

  return { draggedIndex, insertPosition, onPointerDown, itemClass }
}
