import { computed, onScopeDispose, ref, watch, type Ref } from 'vue'

const TICK_MS = 250

// Display-only countdown to a server-owned deadline. Recomputed from the wall
// clock each tick so a throttled background tab catches up instead of drifting.
export function useAskUserCountdown(expiresAt: Ref<number | undefined>) {
  const now = ref(Date.now())
  let timer: ReturnType<typeof setInterval> | undefined

  const stop = () => {
    if (timer) clearInterval(timer)
    timer = undefined
  }
  watch(
    expiresAt,
    (deadline) => {
      now.value = Date.now()
      if (deadline === undefined || deadline <= now.value) return stop()
      if (!timer)
        timer = setInterval(() => {
          now.value = Date.now()
          if (expiresAt.value === undefined || expiresAt.value <= now.value) stop()
        }, TICK_MS)
    },
    { immediate: true }
  )
  onScopeDispose(stop)

  const remainingMs = computed(() =>
    expiresAt.value === undefined ? 0 : Math.max(0, expiresAt.value - now.value)
  )
  return {
    remainingMs,
    seconds: computed(() => Math.ceil(remainingMs.value / 1000)),
    expired: computed(() => expiresAt.value !== undefined && remainingMs.value === 0),
  }
}
