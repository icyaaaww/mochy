import { onUnmounted, ref, watch, type Ref } from 'vue'

// Hold after the call's args finish typing, so it registers before the gate opens.
const DWELL_MS = 300
// Args gated behind earlier text may take long to type; the gate cannot wait on
// them. This caps how long the call shows alone once the prompt arrives.
const MAX_WAIT_MS = 4000

/**
 * When a server-written gate opens under its tool call. One still pending is
 * live, even when already present on mount (the row mounts only once its step
 * reveals, which may be after the prompt arrived): the call shows alone first,
 * then the gate opens shortly after its args finish typing. One already settled
 * on mount (history) is open from the start.
 */
export function useToolGateReveal(
  gated: () => boolean,
  pending: () => boolean,
  argsComplete: Ref<boolean>
) {
  const showGate = ref(gated() && !pending())
  let timer: ReturnType<typeof setTimeout> | undefined
  let deadline = 0

  const open = () => (showGate.value = true)
  // Dwell after the args finish, but never past the deadline set on arrival.
  const holdFor = () => {
    clearTimeout(timer)
    const left = deadline - Date.now()
    timer = setTimeout(open, argsComplete.value ? Math.min(DWELL_MS, left) : left)
  }
  const arrive = () => {
    deadline = Date.now() + MAX_WAIT_MS
    holdFor()
  }

  watch(gated, (on) => {
    if (!on) {
      clearTimeout(timer)
      showGate.value = false
    } else if (!showGate.value) arrive()
  })
  watch(argsComplete, (done) => {
    if (done && gated() && !showGate.value) holdFor()
  })
  if (gated() && !showGate.value) arrive()
  onUnmounted(() => clearTimeout(timer))

  return { showGate }
}
