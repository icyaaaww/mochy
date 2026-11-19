import { onScopeDispose, watch, type Ref } from 'vue'
import { useChatStore } from '../stores/chatStore'

const FAILURE_DELAY_MS = 1000
const MAX_FAILURE_DELAY_MS = 15000

/**
 * Coordinates message catch-up separately from the account status transport.
 * `reconcile` reports whether a request failed. Catch-up runs on the events that
 * change what it would find: the open entry, its activity (version, latest run),
 * its stream starting or ending, and each feed snapshot (a reconnect, back online,
 * visible again), even one equal to what the store holds. Changes in one tick are
 * one event. Only a failure is retried on a timer, with capped backoff.
 */
export function useConversationSync(
  reconcile: () => Promise<boolean>,
  snapshots: Readonly<Ref<number>>
) {
  const store = useChatStore()
  let disposed = false
  let timer: ReturnType<typeof setTimeout> | undefined
  let generation = 0
  let failures = 0
  const request = async () => {
    const current = ++generation
    if (timer) clearTimeout(timer)
    timer = undefined
    let failed = true
    try {
      failed = await reconcile()
    } catch (error) {
      if (!disposed) console.warn('Conversation message sync failed; retrying', error)
    }
    if (disposed || current !== generation) return
    if (!failed) {
      failures = 0
      return
    }
    const delay = Math.min(FAILURE_DELAY_MS * 2 ** failures, MAX_FAILURE_DELAY_MS)
    failures++
    timer = setTimeout(() => void request(), delay)
  }
  const activity = () => {
    const id = store.activeConversationId
    return id ? store.activities[id] : undefined
  }
  watch(
    [
      () => store.activeConversationId,
      () => activity()?.version,
      () => activity()?.running,
      () => activity()?.latest_run?.run_id,
      () => activity()?.latest_run?.session_id,
      () => activity()?.latest_run?.status,
      () => store.isConversationStreaming(store.activeConversationId),
      snapshots,
    ],
    () => void request(),
    { immediate: true }
  )
  onScopeDispose(() => {
    disposed = true
    generation++
    if (timer) clearTimeout(timer)
  })
}
