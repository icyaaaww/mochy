import { computed, onScopeDispose, ref, watch, type Ref } from 'vue'
import { STREAM_STALL_DELAY } from './messageBubble/useStreamCursor'
import { WAITING_INDICATOR_ATTR } from './streamWaitingIndicator'

/** Marks the indicator's own nodes: showing or hiding it is not new output. */
export const STALL_INDICATOR_ATTR = 'data-stall-indicator'

const NON_OUTPUT_SELECTOR = `[${STALL_INDICATOR_ATTR}], [${WAITING_INDICATOR_ATTR}], [data-run-trouble], .run-trouble-row, [data-elapsed-time]`

const isIndicator = (node: Node) => {
  const el = node instanceof Element ? node : node.parentElement
  return !!el?.closest(NON_OUTPUT_SELECTOR)
}

// Comments are Vue's v-if placeholders; blank text is template whitespace.
const isVisibleNode = (node: Node) =>
  node instanceof Element
    ? !isIndicator(node)
    : node.nodeType === Node.TEXT_NODE && !!node.textContent?.trim() && !isIndicator(node)

/**
 * Whether a batch of mutations changes what the reader sees. A node removed and
 * inserted again is a move (a reorder, a TransitionGroup shuffle), not output.
 * At the list's own level only an appended row counts: virtualization mounts and
 * unmounts rows above the tail as the reader scrolls. Inside a row, any text or
 * element change counts; attribute changes (a lamp's class, a cursor's transform,
 * motion styles) are presentation, not output.
 */
function changesOutput(root: Element, records: MutationRecord[]): boolean {
  const added = new Set(records.flatMap((record) => [...record.addedNodes]))
  const removed = new Set(records.flatMap((record) => [...record.removedNodes]))
  const changed = (node: Node) => isVisibleNode(node) && !(added.has(node) && removed.has(node))
  return records.some((record) => {
    if (isIndicator(record.target)) return false
    if (record.type === 'characterData') return true
    if (record.target === root) {
      return [...record.addedNodes].some(
        (node) => node instanceof Element && changed(node) && !node.nextElementSibling
      )
    }
    return [...record.addedNodes, ...record.removedNodes].some(changed)
  })
}

/**
 * Stalled: while armed, the list's rendered output has not changed for
 * STREAM_STALL_DELAY. Watches the DOM rather than data, so a typewriter still
 * catching up, a step queued for display and a tool's live output all count as
 * motion without each reporting it.
 */
export function useStallIndicator(options: { root: Ref<Element | null>; armed: Ref<boolean> }) {
  const stalled = ref(false)
  /** Counts output changes the reader saw. */
  const changes = ref(0)
  let timer: ReturnType<typeof setTimeout> | undefined
  let observer: MutationObserver | undefined

  const restart = () => {
    clearTimeout(timer)
    stalled.value = false
    timer = setTimeout(() => (stalled.value = true), STREAM_STALL_DELAY)
  }
  const stop = () => {
    clearTimeout(timer)
    observer?.disconnect()
    observer = undefined
    stalled.value = false
  }

  watch(
    [options.armed, options.root],
    ([armed, root]) => {
      stop()
      if (!armed || !root) return
      observer = new MutationObserver((records) => {
        if (!changesOutput(root, records)) return
        changes.value++
        restart()
      })
      observer.observe(root, { childList: true, subtree: true, characterData: true })
      restart()
    },
    { immediate: true, flush: 'post' }
  )
  onScopeDispose(stop)

  // A caller that knows output just changed (before the DOM says so) starts over.
  const reset = () => {
    if (observer) restart()
  }
  return { stalled, changes, reset }
}

/** Once shown, the dots stay at least this long (their entrance included). */
export const STALL_MIN_SHOW_MS = 600

/**
 * The dots as a step of the display. Once shown they hold it (nothing new plays) for
 * STALL_MIN_SHOW_MS; then the display plays on under them, and they stay until what
 * plays changes the screen. Output that only changes data stays off screen and leaves
 * them up. A reply that opens a row of its own takes their place instead: nothing else
 * takes them away meanwhile. A stop, an error or a dropped stream takes them away at once.
 */
export function useStallPill(options: {
  /** A reply that arrived meanwhile will open a row of its own from them. */
  opensOwnRow: () => boolean
  /** Back to no dots. */
  onRelease: () => void
}) {
  const phase = ref<'none' | 'holding' | 'live'>('none')
  // Leaving is due as soon as the hold ends (the run ended while they held).
  let due = false
  let timer: ReturnType<typeof setTimeout> | undefined

  const release = () => {
    clearTimeout(timer)
    timer = undefined
    due = false
    if (phase.value === 'none') return
    phase.value = 'none'
    options.onRelease()
  }
  const show = () => {
    if (phase.value !== 'none') return
    phase.value = 'holding'
    timer = setTimeout(() => {
      timer = undefined
      if (due && !options.opensOwnRow()) release()
      else phase.value = 'live'
    }, STALL_MIN_SHOW_MS)
  }
  /** Go once the dots have shown long enough: at once when they have. */
  const depart = () => {
    if (phase.value === 'holding') due = true
    else if (!options.opensOwnRow()) release()
  }
  onScopeDispose(() => clearTimeout(timer))

  return {
    phase,
    visible: computed(() => phase.value !== 'none'),
    /** Nothing new plays: the dots are within their minimum. */
    frozen: computed(() => phase.value === 'holding'),
    show,
    depart,
    release,
  }
}
