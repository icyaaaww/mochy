import { computed, ref, type Ref } from 'vue'
import { useEventListener } from './useEventListener'

/** Finger travel (px) down from the top of the list that triggers a refresh. */
export const PULL_THRESHOLD = 64

/**
 * Pull-to-refresh on a scroller, read from touches only: the scroller's own
 * overscroll (the iOS bounce) stays native, nothing here moves the content.
 * `progress` runs 0→1 while a pull from the top is under way and resets on release.
 */
export function usePullToRefresh(scroller: Ref<HTMLElement | null>, onPull: () => void) {
  const progress = ref(0)
  const pulling = computed(() => progress.value > 0)
  let startX = 0
  let startY = 0
  // Undecided until the finger moves; a sideways first move (a row swipe) is not a pull.
  let tracking: 'undecided' | 'pull' | 'none' = 'none'

  const start = (event: TouchEvent) => {
    const touch = event.touches[0]
    if (event.touches.length !== 1 || !touch || (scroller.value?.scrollTop ?? 1) > 0) {
      tracking = 'none'
      return
    }
    startX = touch.clientX
    startY = touch.clientY
    tracking = 'undecided'
  }
  const move = (event: TouchEvent) => {
    const touch = event.touches[0]
    if (tracking === 'none' || !touch) return
    const dx = touch.clientX - startX
    const dy = touch.clientY - startY
    if (tracking === 'undecided') {
      if (Math.abs(dx) < 4 && Math.abs(dy) < 4) return
      tracking = dy > Math.abs(dx) ? 'pull' : 'none'
      if (tracking === 'none') return
    }
    // Scrolled back down under the finger: the pull is over.
    if ((scroller.value?.scrollTop ?? 0) > 0) {
      tracking = 'none'
      progress.value = 0
      return
    }
    progress.value = Math.min(Math.max(dy / PULL_THRESHOLD, 0), 1)
  }
  const release = (pull: boolean) => {
    const pulled = pull && tracking === 'pull' && progress.value >= 1
    tracking = 'none'
    progress.value = 0
    if (pulled) onPull()
  }
  const end = () => release(true)
  const cancel = () => release(false)

  useEventListener(scroller, 'touchstart', start, { passive: true })
  useEventListener(scroller, 'touchmove', move, { passive: true })
  useEventListener(scroller, 'touchend', end)
  useEventListener(scroller, 'touchcancel', cancel)
  return { progress, pulling }
}
