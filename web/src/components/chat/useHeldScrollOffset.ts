import { nextTick, onUnmounted, ref, type Ref } from 'vue'

// Scrolling stays the reader's for this long after its last scroll event (momentum).
const SCROLL_IDLE_MS = 150

/**
 * A virtualized list in normal flow: a row above the reader that changes size
 * (its estimate replaced by the real height, a block opening) pushes everything
 * the reader sees. Compensating with scrollTop mid-scroll is impossible on iOS,
 * where a write stops momentum (the virtualizer defers it until the scroll ends,
 * and the content jumps meanwhile). The change is held in the spacer above the
 * rows instead, and handed over to scrollTop once scrolling stops.
 */
export function useHeldScrollOffset(scrollRef: Ref<HTMLElement | null>) {
  /** Size change above the reader not yet in scrollTop; the top spacer is this much shorter. */
  const held = ref(0)
  let idleTimer: ReturnType<typeof setTimeout> | undefined
  let touching = false
  // Handed over, not yet written: the spacer regrows in the next patch, scrollTop after it.
  // Reactive so callers reading viewTop (the virtualizer) recompute when a patch settles.
  const inFlight = ref(0)
  // The offset before that patch: one that shrinks the list clamps it on the way.
  let from = 0

  // The spacer regrows by `amount` in this patch; move by the same before the next paint.
  // Hand-overs before one patch add up into one write.
  const handOver = async (amount: number) => {
    const el = scrollRef.value
    if (!inFlight.value) from = el?.scrollTop ?? 0
    held.value -= amount
    inFlight.value += amount
    await nextTick()
    if (!inFlight.value) return
    const total = inFlight.value
    inFlight.value = 0
    if (el) el.scrollTop = from + total
  }
  const scheduleRelease = () => {
    clearTimeout(idleTimer)
    if (!touching)
      idleTimer = setTimeout(() => {
        if (held.value) void handOver(held.value)
      }, SCROLL_IDLE_MS)
  }

  /** A row above the reader changed size by `delta`. */
  const hold = (delta: number) => {
    held.value += delta
    scheduleRelease()
  }

  /**
   * The spacer stands for the unmounted rows above, `limit` tall; it cannot hold more.
   * Where they run out (the start of history mounting) the rest goes to scrollTop now.
   */
  const clamp = (limit: number) => {
    if (held.value > limit) void handOver(held.value - limit)
  }

  /** Another writer placed scrollTop against the patched layout; the hand-over is done. */
  const settle = () => {
    inFlight.value = 0
  }

  /** The reader's scrollTop, counting a hand-over the current patch is completing. */
  const viewTop = (el: HTMLElement) =>
    inFlight.value ? Math.max(0, from + inFlight.value) : el.scrollTop

  /** Another conversation: nothing to hand over. */
  const reset = () => {
    clearTimeout(idleTimer)
    held.value = 0
    inFlight.value = 0
  }

  const onTouchStart = () => {
    touching = true
    clearTimeout(idleTimer)
  }
  const onTouchEnd = () => {
    touching = false
    scheduleRelease()
  }
  const start = () => {
    const el = scrollRef.value
    if (!el) return
    el.addEventListener('scroll', scheduleRelease, { passive: true })
    el.addEventListener('touchstart', onTouchStart, { passive: true })
    for (const type of ['touchend', 'touchcancel'])
      el.addEventListener(type, onTouchEnd, { passive: true })
  }
  onUnmounted(() => {
    clearTimeout(idleTimer)
    const el = scrollRef.value
    if (!el) return
    el.removeEventListener('scroll', scheduleRelease)
    el.removeEventListener('touchstart', onTouchStart)
    for (const type of ['touchend', 'touchcancel']) el.removeEventListener(type, onTouchEnd)
  })

  return { held, inFlight, hold, clamp, settle, viewTop, reset, start }
}
