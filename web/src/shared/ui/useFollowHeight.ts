import { onBeforeUnmount, watch, type Ref } from 'vue'
import { springDriver, type SpringDriver } from '@/shared/motion/springAnimate'
import type { Spring } from '@/shared/motion/spring'

/**
 * `box` follows the height of `content` (its only child) on the layout spring: when
 * the content changes height (a step swapped in, rows gone), the box moves there
 * from where it was on screen, clipping, and lets go once at rest. A change while it
 * moves bends the motion and keeps its speed. `follow` says whether a resize at rest
 * is one to move (default: every one); under reduced motion none is.
 *
 * `opens` is for a box its owner creates shut (height 0, clipped): a row around it that
 * measures itself while it mounts finds it shut, before any ref or hook here runs. Asked
 * once the box's ref is set, it says whether the box opens from nothing, its content's
 * first height being the first one it moves to; if not, the box is let go to its own
 * height at once. While `waits` says so, a box that opens stays shut. `spring` gives the
 * spring for a distance (default: the layout spring).
 *
 * `hold()`, called before a patch that changes the content, keeps the box at its height
 * through the patch's layout: a box that shrinks there for a frame, before its observer
 * holds it, has already pulled a view pinned to the bottom up by as much.
 */
export function useFollowHeight(
  box: Ref<HTMLElement | undefined>,
  content: () => HTMLElement | undefined,
  follow: () => boolean = () => true,
  options: {
    opens?: (box: HTMLElement) => boolean
    waits?: () => boolean
    spring?: (distance: number) => Spring
  } = {}
) {
  const { opens, waits, spring } = options
  if (typeof ResizeObserver !== 'function') return { hold: () => {} }
  const media = window.matchMedia('(prefers-reduced-motion: reduce)')
  let height: number | undefined
  // Where the content's first observed height moves from: 0 once the box opens.
  let start: number | undefined
  let held = false
  let driver: SpringDriver | undefined
  const release = (outer: HTMLElement) => {
    outer.style.height = ''
    outer.style.overflowY = ''
  }
  const move = (outer: HTMLElement, from: number, to: number) => {
    driver ??= springDriver((v) => (outer.style.height = `${v.height}px`), {
      motion: spring ?? 'layout',
      from: { height: from },
      onRest: () => release(outer),
    })
    // This frame paints the new content: hold the box where it was; the spring
    // moves it from the next frame.
    if (!driver.running) outer.style.height = `${from}px`
    outer.style.overflowY = 'clip'
    driver.to({ height: to }, { height: from })
  }
  // A row that opens whole is carried up from the second frame after it mounts
  // (followLayout's afterPaint): a box opening before then adds its growth to the carry and
  // paints below the row's place. It opens on that beat instead, to whatever its content
  // has grown to by then.
  let opening: HTMLElement | undefined
  const open = (outer: HTMLElement) => {
    // A box replaced meanwhile opens on its own.
    if (box.value !== outer) return
    if (waits?.()) return void requestAnimationFrame(() => open(outer))
    opening = undefined
    held = false
    if (height !== undefined) move(outer, 0, height)
  }
  const openSoon = (outer: HTMLElement) => {
    if (opening === outer) return
    opening = outer
    requestAnimationFrame(() => requestAnimationFrame(() => open(outer)))
  }
  const observer = new ResizeObserver(([entry]) => {
    const outer = box.value
    const next = entry?.borderBoxSize?.[0]?.blockSize
    if (!outer || next === undefined) return
    const was = height
    height = next
    if (held) return openSoon(outer)
    if (was === undefined || !(driver?.running || follow()) || media.matches) return
    move(outer, was, next)
  })
  // Template refs are set before any other post-render job, among them the enter hooks of
  // the rows around the box: let go here, the box is at its own height when they measure.
  // A box its owner mounts again starts over: the motion of the one it replaces goes.
  watch(
    box,
    (outer, old) => {
      if (old) {
        driver?.stop()
        driver = undefined
        opening = undefined
        held = false
      }
      if (!outer || !opens) return
      if (media.matches || !opens(outer)) return release(outer)
      start = 0
      held = true
    },
    { flush: 'sync' }
  )
  watch(
    content,
    (el, old) => {
      if (old) observer.unobserve(old)
      height = start
      start = undefined
      if (el) observer.observe(el)
    },
    { flush: 'post', immediate: true }
  )
  onBeforeUnmount(() => {
    observer.disconnect()
    driver?.stop()
  })
  const hold = () => {
    const outer = box.value
    if (!outer || height === undefined || held || driver?.running || media.matches) return
    outer.style.height = `${height}px`
    outer.style.overflowY = 'clip'
    // A patch that left the height as it was gets no resize: let go once its frame is
    // past (observers run after the first frame's callbacks, so the second one).
    requestAnimationFrame(() =>
      requestAnimationFrame(() => {
        if (!driver?.running && box.value === outer) release(outer)
      })
    )
  }
  return { hold }
}
