import { nextTick, onUnmounted, ref, type Ref } from 'vue'
import { springDriver, type SpringDriver } from '@/shared/motion/springAnimate'
import { layoutSize } from '@/shared/motion/sharedSpring'
import { layoutSpring } from '@/shared/motion/tokens'

/**
 * A block that folds to a shorter height and back (a long command, its output, an
 * Agent's result), moving its height on the layout spring. A toggle mid-flight bends
 * the motion from the frame on screen, keeping its speed. `openness` runs from 0
 * (folded) to 1 (open) while it moves, for a fade that follows the height; at rest
 * it is undefined and the block's own classes say how it looks.
 *
 * While it moves the block carries `data-tool-fold`, so the open tool pane around it
 * leaves its height to layout instead of following it on a second spring.
 */
export function useHeightFold(target: Ref<HTMLElement | undefined>) {
  const moving = ref(false)
  const openness = ref<number>()
  const media = window.matchMedia('(prefers-reduced-motion: reduce)')
  let driver: SpringDriver | undefined
  let element: HTMLElement | undefined
  // The two resting heights of this fold, folded first.
  let ends: [number, number] = [0, 0]
  let version = 0

  const rest = () => {
    moving.value = false
    openness.value = undefined
    if (!element) return
    Object.assign(element.style, { height: '', maxHeight: '', overflow: '' })
    delete element.dataset.toolFold
  }
  const write = ({ height = 0 }: { height?: number }) => {
    if (!element) return
    element.style.height = `${height}px`
    const [folded, open] = ends
    openness.value =
      open > folded ? Math.min(1, Math.max(0, (height - folded) / (open - folded))) : 1
  }

  /** Flip the block's state with `apply`; its height follows to the new state's. */
  const toggle = async (apply: () => void) => {
    const el = target.value
    if (!el || media.matches) {
      driver?.stop()
      rest()
      apply()
      return
    }
    const running = driver?.running && element === el ? driver : undefined
    const from = running?.state().at.height ?? layoutSize(el).height
    apply()
    const current = ++version
    await nextTick()
    if (current !== version || !el.isConnected) return
    // The new state's resting height, measured with the motion's styles off.
    Object.assign(el.style, { height: '', maxHeight: '' })
    const to = layoutSize(el).height
    if (!running) ends = to < from ? [to, from] : [from, to]
    let fold = running
    if (!fold) {
      if (element !== el) driver?.stop()
      element = el
      fold = driver = springDriver(write, {
        motion: layoutSpring,
        from: { height: from },
        onRest: rest,
      })
    }
    el.dataset.toolFold = 'true'
    // Folded classes cap the height; the spring holds it from here.
    Object.assign(el.style, { maxHeight: 'none', overflow: 'hidden' })
    moving.value = true
    write({ height: from })
    // Mid-flight it bends from the frame on screen at its speed; from rest it starts here.
    fold.to({ height: to }, running ? undefined : { height: from })
  }

  onUnmounted(() => {
    version++
    driver?.stop()
    rest()
  })
  return { moving, openness, toggle }
}
