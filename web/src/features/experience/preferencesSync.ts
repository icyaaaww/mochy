import { watch } from 'vue'
import { isAuthEnabled, onRuntimeApiOriginChange } from '@/shared/api/base'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { useAuth } from '@/features/auth/composables/useAuth'

export const PREFERENCES_RETRY_MS = 2000
export const PREFERENCES_RETRY_MAX_MS = 30_000

/**
 * Server preferences lifecycle: loads initial values over HTTP on login, origin
 * switch, reconnect, and tab focus/visibility return, retrying with bounded
 * backoff while unconfirmed. Live cross-tab/server updates arrive on
 * `/api/activity/stream` (`pref-changed`) while ChatLayout is mounted and
 * reload the changed topic through `useConversationActivity`; focus/visibility
 * reloads keep non-ChatLayout routes (e.g. `/chat/experience`) synced across
 * tabs without opening a second SSE stream.
 *
 * Reconnects keep the last confirmed values until fresh values replace them;
 * only a real account switch resets them.
 */
export function startPreferencesSync() {
  const prefs = usePreferenceStore()
  const { user } = useAuth()
  let generation = 0
  let inFlight = false
  let timer: ReturnType<typeof setTimeout> | undefined
  let delay = PREFERENCES_RETRY_MS

  const load = async (token: number) => {
    const isCurrent = () => token === generation
    if (!isCurrent()) return
    inFlight = true
    let confirmed = false
    try {
      confirmed = await prefs.loadServerPreferences(isCurrent)
    } finally {
      if (isCurrent()) inFlight = false
    }
    if (!isCurrent()) return
    if (confirmed) {
      delay = PREFERENCES_RETRY_MS
      return
    }
    timer = setTimeout(() => void load(token), delay)
    delay = Math.min(delay * 2, PREFERENCES_RETRY_MAX_MS)
  }

  const reconnect = () => {
    generation++
    inFlight = false
    delay = PREFERENCES_RETRY_MS
    clearTimeout(timer)
    if (!isAuthEnabled || user.value) void load(generation)
  }

  const refreshIfIdle = () => {
    if (inFlight) return
    reconnect()
  }

  const onVisibilityChange = () => {
    if (typeof document !== 'undefined' && !document.hidden) refreshIfIdle()
  }

  const stopWatch = watch(
    () => user.value?.sub,
    (next, previous) => {
      if (previous !== undefined && next !== previous) prefs.resetServerPreferences()
      reconnect()
    },
    { immediate: true }
  )
  const stopOrigin = onRuntimeApiOriginChange(reconnect)
  window.addEventListener('online', reconnect)
  window.addEventListener('focus', refreshIfIdle)
  document.addEventListener('visibilitychange', onVisibilityChange)

  return () => {
    generation++
    inFlight = false
    clearTimeout(timer)
    stopWatch()
    stopOrigin()
    window.removeEventListener('online', reconnect)
    window.removeEventListener('focus', refreshIfIdle)
    document.removeEventListener('visibilitychange', onVisibilityChange)
  }
}
