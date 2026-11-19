import { watch } from 'vue'
import { getRuntimeApiUrl, isAuthEnabled, onRuntimeApiOriginChange } from '@/shared/api/base'
import { streamSse } from '@/shared/api/sse/sseClient'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { useAuth } from '@/features/auth/composables/useAuth'
import type { UserPreferences } from '@/shared/api/preferencesApi'
import { isApiClientError } from '@/shared/api/errors'

export const PREFERENCES_RETRY_MS = 2000
export const PREFERENCES_RETRY_MAX_MS = 30_000
// The server has no preference stream (older build, a proxy that strips it):
// retrying cannot help, the GET snapshot stands until the next reconnect.
const STREAM_UNSUPPORTED = new Set([404, 405, 501])

/**
 * Server preferences: an initial snapshot plus change notifications over SSE.
 * Reconnects (online, origin switch) keep the last confirmed values until the
 * next snapshot corrects them. Only a real account switch resets them. When the
 * stream cannot deliver a snapshot (older server, proxy), a plain GET supplies
 * the first-screen values once per connection generation.
 *
 * A stream the server does not serve is not retried; any other failure retries
 * with doubling delays up to PREFERENCES_RETRY_MAX_MS, and a delivered message
 * resets the delay. reconnect (login, origin switch, online) is always immediate.
 */
export function startPreferencesSync() {
  const prefs = usePreferenceStore()
  const { user } = useAuth()
  let generation = 0
  let controller: AbortController | undefined
  let timer: ReturnType<typeof setTimeout> | undefined
  let confirmed = false
  let delay = PREFERENCES_RETRY_MS
  const connect = async (token: number) => {
    const isCurrent = () => token === generation
    if (!isCurrent()) return
    const current = new AbortController()
    controller = current
    let unsupported = false
    try {
      await streamSse(
        getRuntimeApiUrl('/api/v1/preferences/events'),
        { method: 'GET', ...(isAuthEnabled ? { credentials: 'include' as const } : {}) },
        {
          signal: current.signal,
          timeoutMs: 0,
          retryCount: 0,
          onMessage: (message) => {
            if (!isCurrent()) return
            // The stream works again: a later drop starts from the shortest delay.
            delay = PREFERENCES_RETRY_MS
            if (message.event !== 'preferences') return
            prefs.applyServerPreferences(JSON.parse(message.data) as UserPreferences)
            confirmed = true
          },
        }
      )
    } catch (error) {
      // The last confirmed preference remains in force.
      unsupported =
        isApiClientError(error) &&
        error.status !== undefined &&
        STREAM_UNSUPPORTED.has(error.status)
    }
    if (isCurrent() && !confirmed) {
      const loaded = await prefs.loadServerPreferences(isCurrent)
      if (isCurrent()) confirmed = loaded
    }
    if (!isCurrent() || unsupported) return
    timer = setTimeout(() => void connect(token), delay)
    delay = Math.min(delay * 2, PREFERENCES_RETRY_MAX_MS)
  }
  const reconnect = () => {
    generation++
    confirmed = false
    delay = PREFERENCES_RETRY_MS
    controller?.abort()
    clearTimeout(timer)
    if (!isAuthEnabled || user.value) void connect(generation)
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
  return () => {
    generation++
    controller?.abort()
    clearTimeout(timer)
    stopWatch()
    stopOrigin()
    window.removeEventListener('online', reconnect)
  }
}
