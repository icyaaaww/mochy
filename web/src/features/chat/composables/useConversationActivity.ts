import { useAgentStore } from '@/features/agent/stores/agentStore'
import { onRuntimeApiOriginChange } from '@/shared/api/base'
import { usePreferenceStore } from '@/shared/stores/preferenceStore'
import { onMounted, onScopeDispose, readonly, ref, type Ref } from 'vue'
import { streamActivity, type ActivityUpdate } from '../api/activityApi'
import { useChatStore } from '../stores/chatStore'

/**
 * The feed's state as the list shows it: `live` once the current connection's
 * snapshot arrived, `syncing` until then, `offline` from a failed or silent
 * connection until one delivers its snapshot again.
 */
export type ActivityFeedState = 'live' | 'syncing' | 'offline'

// The server writes a keepalive every 2s; three missed mean the connection is dead
// even when the device never told us (a network switch without an `online` event).
export const ACTIVITY_SILENCE_MS = 6000
// The most a dropped connection waits before trying again: this feed and the run stream.
export const MAX_RECONNECT_DELAY_MS = 4000

/** One account feed per mounted chat shell, independent of the displayed run stream. */
export function useConversationActivity() {
  const store = useChatStore()
  const preferences = usePreferenceStore()
  const agents = useAgentStore()
  const state: Ref<ActivityFeedState> = ref('syncing')
  // Counts arrived snapshots: one equal to what the store holds still arrived.
  const snapshots = ref(0)
  let disposed = false
  let controller: AbortController | undefined
  let reconnect: ReturnType<typeof setTimeout> | undefined
  let silence: ReturnType<typeof setTimeout> | undefined
  let delay = 1000
  let waiters: (() => void)[] = []
  const settle = () => {
    const pending = waiters
    waiters = []
    for (const resolve of pending) resolve()
  }
  const apply = (update: ActivityUpdate) => {
    if (disposed) return
    if (update.snapshot) store.applySnapshot(update.activities)
    else store.applyActivities(update.activities)
  }
  const watchSilence = (current: AbortController) => {
    if (silence) clearTimeout(silence)
    silence = setTimeout(() => {
      // Hidden, the page may just not be reading; becoming visible reconnects anyway.
      if (controller !== current || disposed || document.visibilityState !== 'visible') return
      console.warn('Conversation activity silent; reconnecting')
      state.value = 'offline'
      settle()
      void connect()
    }, ACTIVITY_SILENCE_MS)
  }
  const connect = async () => {
    controller?.abort()
    if (reconnect) clearTimeout(reconnect)
    reconnect = undefined
    const current = new AbortController()
    controller = current
    if (state.value === 'live') state.value = 'syncing'
    watchSilence(current)
    let failed = false
    try {
      await streamActivity(
        current.signal,
        (update) => {
          delay = 1000
          if (controller !== current || current.signal.aborted) return
          apply(update)
          if (update.snapshot) {
            snapshots.value++
            state.value = 'live'
            settle()
          }
        },
        () => {
          if (controller === current) watchSilence(current)
        },
        (topic) => {
          if (disposed || controller !== current || current.signal.aborted) return
          void preferences.reloadPreferenceTopic(topic)
        },
        () => {
          if (disposed || controller !== current || current.signal.aborted) return
          void agents.refreshInBackground()
        }
      )
    } catch (error) {
      failed = !current.signal.aborted
      if (failed) console.warn('Conversation activity disconnected; retrying', error)
    }
    if (disposed || current.signal.aborted || controller !== current) return
    if (silence) clearTimeout(silence)
    // A stream the server ended cleanly is no outage; one that failed is.
    state.value = failed ? 'offline' : 'syncing'
    if (failed) settle()
    reconnect = setTimeout(() => void connect(), delay)
    // Capped like the run stream's reconnect: after an outage (a redeploy) the list's
    // run states, which gate Continue and send-or-queue, come back as soon as it does.
    delay = Math.min(delay * 2, MAX_RECONNECT_DELAY_MS)
  }
  const refresh = () => {
    if (document.visibilityState !== 'visible') return
    // A new SSE connection includes its initial snapshot; do not also issue GET.
    void connect()
  }
  const onPageShow = (event: PageTransitionEvent) => {
    if (event.persisted) refresh()
  }
  /** Reconnects now; resolves once the new connection delivers its snapshot or fails. */
  const sync = () => {
    const synced = new Promise<void>((resolve) => waiters.push(resolve))
    delay = 1000
    void connect()
    return synced
  }
  const removeOriginListener = onRuntimeApiOriginChange(() => {
    controller?.abort()
    store.forgetActivity()
    refresh()
  })
  onMounted(() => {
    void connect()
    document.addEventListener('visibilitychange', refresh)
    window.addEventListener('online', refresh)
    window.addEventListener('pageshow', onPageShow)
  })
  onScopeDispose(() => {
    disposed = true
    removeOriginListener()
    controller?.abort()
    if (reconnect) clearTimeout(reconnect)
    if (silence) clearTimeout(silence)
    settle()
    document.removeEventListener('visibilitychange', refresh)
    window.removeEventListener('online', refresh)
    window.removeEventListener('pageshow', onPageShow)
  })
  return { state: readonly(state), snapshots: readonly(snapshots), sync }
}
