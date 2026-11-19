import { onScopeDispose, ref, watch, type Ref } from 'vue'
import type { AskUserPresence } from './askUserQuestion'

// The server lease is 30s; renewing every 10s survives one lost heartbeat.
export const ASK_USER_HEARTBEAT_MS = 10_000
// No input for this long counts as away even with the page visible and focused.
export const ASK_USER_IDLE_MS = 60_000

const INPUT_EVENTS = ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchstart', 'scroll']

interface Options {
  active: Ref<boolean>
  engaged: Ref<boolean>
  report: (presence: AskUserPresence) => Promise<void>
  idleMs?: number
}

// Tracks whether this tab is watching a pending question (visible, focused and
// used recently) and reports it to the server, which only runs the away clock
// while no client is watching. A tab that closes or sleeps never says goodbye;
// its lease simply lapses on the server.
export function useAskUserPresence({
  active,
  engaged,
  report,
  idleMs = ASK_USER_IDLE_MS,
}: Options) {
  const watching = ref(false)
  // Whether the last report reached the server; until it fails, assume it did.
  const delivered = ref(true)
  let lastInput = Date.now()
  let sent: AskUserPresence | undefined
  let heartbeat: ReturnType<typeof setInterval> | undefined
  let idleTimer: ReturnType<typeof setTimeout> | undefined

  const isWatching = () =>
    document.visibilityState === 'visible' && document.hasFocus() && Date.now() - lastInput < idleMs

  const send = () => {
    sent = { watching: watching.value, engaged: engaged.value }
    report(sent).then(
      () => (delivered.value = true),
      () => (delivered.value = false)
    )
  }

  const refresh = () => {
    if (!active.value) return
    watching.value = isWatching()
    if (idleTimer) clearTimeout(idleTimer)
    idleTimer = watching.value
      ? setTimeout(refresh, Math.max(0, lastInput + idleMs - Date.now()))
      : undefined
    if (!sent || sent.watching !== watching.value || sent.engaged !== engaged.value) send()
  }

  const onInput = () => {
    lastInput = Date.now()
    if (!watching.value) refresh()
  }

  const listen = (on: boolean) => {
    const method = on ? 'addEventListener' : 'removeEventListener'
    for (const name of INPUT_EVENTS) window[method](name, onInput, { capture: true, passive: true })
    window[method]('focus', refresh)
    window[method]('blur', refresh)
    document[method]('visibilitychange', refresh)
  }

  const start = () => {
    lastInput = Date.now()
    listen(true)
    heartbeat = setInterval(() => watching.value && send(), ASK_USER_HEARTBEAT_MS)
    refresh()
  }

  const stop = (sayAway: boolean) => {
    listen(false)
    if (heartbeat) clearInterval(heartbeat)
    if (idleTimer) clearTimeout(idleTimer)
    heartbeat = idleTimer = undefined
    // Leaving the question (e.g. switching conversation) starts the clock now
    // instead of after the lease runs out.
    if (sayAway && sent?.watching) {
      watching.value = false
      send()
    }
    sent = undefined
  }

  watch(active, (on) => (on ? start() : stop(false)), { immediate: true })
  watch(engaged, refresh)
  onScopeDispose(() => active.value && stop(true))

  return { watching, delivered }
}
