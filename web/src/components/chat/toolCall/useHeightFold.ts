import { nextTick, onUnmounted, ref, type Ref } from 'vue'
import { springDriver, type Lengths, type SpringDriver } from '@/shared/motion/springAnimate'
import { layoutSize } from '@/shared/motion/sharedSpring'
import { layoutSpring } from '@/shared/motion/tokens'

type FoldTarget = Ref<HTMLElement | undefined> | (() => HTMLElement[])

/**
 * One or more blocks that fold to a shorter height and back (a long command, its
 * output, an Agent's result, or a paired Edit diff), moving their heights in lock-step
 * on a single layout spring. A toggle mid-flight bends every target from the frame on
 * screen, keeping its speed. `openness` runs from 0 (folded) to 1 (open) while moving,
 * for a fade that follows the height; at rest it is undefined and the blocks' own
 * classes say how they look.
 *
 * While moving each target carries `data-tool-fold`, so the open tool pane around it
 * leaves its height to layout instead of following it on a second spring.
 */
export function useHeightFold(target: FoldTarget) {
  const moving = ref(false)
  const openness = ref<number>()
  const media =
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-reduced-motion: reduce)')
      : null
  let driver: SpringDriver | undefined
  let activeElements: HTMLElement[] = []
  // Combined resting height across all tracked targets, folded first.
  let ends: [number, number] = [0, 0]
  let version = 0

  const resolveTargets = (): HTMLElement[] => {
    const list = typeof target === 'function' ? target() : target.value ? [target.value] : []
    return list.filter((el) => el.isConnected)
  }

  const clearElement = (el: HTMLElement) => {
    Object.assign(el.style, { height: '', maxHeight: '', overflow: '' })
    delete el.dataset.toolFold
  }

  const rest = () => {
    moving.value = false
    openness.value = undefined
    for (const el of activeElements) clearElement(el)
    activeElements = []
  }

  const write = (values: Lengths) => {
    let total = 0
    for (let i = 0; i < activeElements.length; i++) {
      const el = activeElements[i]
      if (!el) continue
      const h = Math.max(0, values[String(i)] ?? 0)
      el.style.height = `${h}px`
      total += h
    }
    const [folded, open] = ends
    openness.value =
      open > folded ? Math.min(1, Math.max(0, (total - folded) / (open - folded))) : 1
  }

  const sameTargets = (a: HTMLElement[], b: HTMLElement[]) =>
    a.length === b.length && a.every((el, idx) => el === b[idx])

  /** Flip the fold state with `apply`; every target's height follows in lock-step. */
  const toggle = async (apply: () => void) => {
    const targets = resolveTargets()
    if (!targets.length || media?.matches) {
      driver?.stop()
      rest()
      apply()
      return
    }
    const running = driver?.running && sameTargets(activeElements, targets) ? driver : undefined
    const from: Lengths = {}
    let fromTotal = 0
    const runningAt = running?.state().at
    for (let i = 0; i < targets.length; i++) {
      const el = targets[i]
      if (!el) continue
      const key = String(i)
      const h = runningAt?.[key] ?? layoutSize(el).height
      from[key] = h
      fromTotal += h
    }
    // Mark moving before apply() so callers that defer unmounting clipped rows while
    // folding (ToolInnerFold) keep them mounted across the nextTick measurement.
    moving.value = true
    apply()
    const current = ++version
    await nextTick()
    if (current !== version) return
    const liveTargets = targets.filter((el) => el.isConnected)
    if (liveTargets.length !== targets.length) {
      driver?.stop()
      rest()
      return
    }
    // The new state's resting heights, measured with the motion's styles off.
    const to: Lengths = {}
    let toTotal = 0
    for (let i = 0; i < liveTargets.length; i++) {
      const el = liveTargets[i]
      if (!el) continue
      Object.assign(el.style, { height: '', maxHeight: '' })
      const h = layoutSize(el).height
      to[String(i)] = h
      toTotal += h
    }
    if (!running) ends = toTotal < fromTotal ? [toTotal, fromTotal] : [fromTotal, toTotal]
    let fold = running
    if (!fold) {
      driver?.stop()
      for (const el of activeElements) {
        if (!liveTargets.includes(el)) clearElement(el)
      }
      activeElements = liveTargets
      fold = driver = springDriver(write, {
        motion: layoutSpring,
        from,
        onRest: rest,
      })
    }
    for (const el of activeElements) {
      el.dataset.toolFold = 'true'
      // Folded classes cap the height; the spring holds it from here.
      Object.assign(el.style, { maxHeight: 'none', overflow: 'hidden' })
    }
    moving.value = true
    write(from)
    // Mid-flight it bends from the frame on screen at its speed; from rest it starts here.
    fold.to(to, running ? undefined : from)
  }

  onUnmounted(() => {
    version++
    driver?.stop()
    rest()
  })
  return { moving, openness, toggle }
}
