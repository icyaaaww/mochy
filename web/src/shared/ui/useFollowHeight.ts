import { onBeforeUnmount, watch, type Ref } from 'vue'
import { springDriver, type SpringDriver } from '@/shared/motion/springAnimate'

/**
 * `box` follows the height of `content` (its only child) on the layout spring: when
 * the content changes height (a step swapped in, rows gone), the box moves there
 * from where it was on screen, clipping, and lets go once at rest. A change while it
 * moves bends the motion and keeps its speed. `follow` says whether a resize at rest
 * is one to move (default: every one); under reduced motion none is.
 */
export function useFollowHeight(
  box: Ref<HTMLElement | undefined>,
  content: () => HTMLElement | undefined,
  follow: () => boolean = () => true
) {
  if (typeof ResizeObserver !== 'function') return
  const media = window.matchMedia('(prefers-reduced-motion: reduce)')
  let height: number | undefined
  let driver: SpringDriver | undefined
  const release = (outer: HTMLElement) => {
    outer.style.height = ''
    outer.style.overflowY = ''
  }
  const observer = new ResizeObserver(([entry]) => {
    const outer = box.value
    const next = entry?.borderBoxSize?.[0]?.blockSize
    if (!outer || next === undefined) return
    const was = height
    height = next
    if (was === undefined || !(driver?.running || follow()) || media.matches) return
    driver ??= springDriver((v) => (outer.style.height = `${v.height}px`), {
      motion: 'layout',
      from: { height: was },
      onRest: () => release(outer),
    })
    // This frame paints the new content: hold the box where it was; the spring
    // moves it from the next frame.
    if (!driver.running) outer.style.height = `${was}px`
    outer.style.overflowY = 'clip'
    driver.to({ height: next }, { height: was })
  })
  watch(
    content,
    (el, old) => {
      if (old) observer.unobserve(old)
      height = undefined
      if (el) observer.observe(el)
    },
    { flush: 'post', immediate: true }
  )
  onBeforeUnmount(() => {
    observer.disconnect()
    driver?.stop()
  })
}
