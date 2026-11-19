import { onUnmounted, ref, watch, type Ref } from 'vue'

/**
 * Debounced visibility for the user message's "送达中" (in-flight) spinner.
 *
 * Phase A — the gap between "message sent" and "backend returned its first SSE
 * event" — is usually <150ms and a raw on/off would just flicker. Two guards:
 *
 * - APPEAR_DELAY: only show the spinner once the wait has lasted this long. A
 *   fast connection that settles sooner never shows it at all (no flash).
 * - MIN_VISIBLE: once shown, keep it for at least this long before hiding, so a
 *   wait that crosses the appear threshold by a hair doesn't blink out instantly.
 *
 * On a slow/stalled connection the spinner naturally lingers — exactly when the
 * "did my message even send?" reassurance matters.
 */
const APPEAR_DELAY = 150
const MIN_VISIBLE = 400

export function useSendingIndicator(isSending: Ref<boolean>): Ref<boolean> {
  const visible = ref(false)
  let appearTimer: ReturnType<typeof setTimeout> | null = null
  let hideTimer: ReturnType<typeof setTimeout> | null = null
  let shownAt = 0

  const clearTimers = () => {
    if (appearTimer) {
      clearTimeout(appearTimer)
      appearTimer = null
    }
    if (hideTimer) {
      clearTimeout(hideTimer)
      hideTimer = null
    }
  }

  watch(
    isSending,
    (sending) => {
      if (sending) {
        // Restart cleanly: a new send cancels any pending hide from a prior one.
        clearTimers()
        if (visible.value) return
        appearTimer = setTimeout(() => {
          visible.value = true
          shownAt = Date.now()
          appearTimer = null
        }, APPEAR_DELAY)
      } else {
        // Sending ended. If the spinner never appeared, just cancel the pending
        // appear (no flash). If it did, honour the minimum-visible floor.
        if (appearTimer) {
          clearTimeout(appearTimer)
          appearTimer = null
          return
        }
        if (!visible.value) return
        const elapsed = Date.now() - shownAt
        const wait = Math.max(0, MIN_VISIBLE - elapsed)
        hideTimer = setTimeout(() => {
          visible.value = false
          hideTimer = null
        }, wait)
      }
    },
    { immediate: true }
  )

  onUnmounted(clearTimers)

  return visible
}
