import { toRaw, watch, type Ref } from 'vue'
import type { Message, QueuedInput } from '@/features/chat/types'
import { FLOW_EASING, MOTION } from '@/shared/motion/tokens'

// A placeholder position only belongs to the delivery that removed it in the same flush
// (the draft line's room, to the turn its send appends).
const FRESH_MS = 1000

/**
 * Carries a delivered queued turn from its placeholder at the bottom of the
 * conversation up to where the real bubble lands. The placeholder's position is
 * read before the DOM patch that swaps one for the other. The real row opens like
 * any other, but its bubble moves up from there instead of popping
 * in: the bubble entrance's spring (--motion-flow-pop) along the move, so it lands with
 * the same give, carrying a little past its place and back. The move is relative to
 * the row, so it lands wherever the row's layout settles; the placeholder's space
 * closes below the row and doesn't move it.
 */
// Bubble to bubble, so the move starts where the placeholder's bubble was painted;
// a turn of images only moves row to row.
const bubbleRect = (row: HTMLElement, bubble: string) =>
  (row.querySelector(bubble) ?? row).getBoundingClientRect()

export function useQueuedHandoff(root: Ref<HTMLElement | null>, queued: Ref<QueuedInput[]>) {
  const media = window.matchMedia('(prefers-reduced-motion: reduce)')
  const origins = new Map<number, { rect: DOMRect; at: number }>()
  const handedOff = new Set<string>()

  watch(
    () => queued.value.map((item) => item.inboxId),
    (next) => {
      const now = performance.now()
      for (const [id, origin] of origins) if (now - origin.at > FRESH_MS) origins.delete(id)
      const kept = new Set(next)
      root.value?.querySelectorAll<HTMLElement>('[data-queued-inbox-id]').forEach((el) => {
        const id = Number(el.dataset.queuedInboxId)
        if (!kept.has(id)) origins.set(id, { rect: bubbleRect(el, '.queued-turn-bubble'), at: now })
      })
    },
    { flush: 'pre' }
  )

  /** The real bubble of a turn that was shown queued; it moves up rather than entering. */
  const isHandoff = (msg: Message) => {
    if (handedOff.has(msg.id)) return true
    if (msg.inboxId === undefined || !origins.has(msg.inboxId)) return false
    handedOff.add(msg.id)
    return true
  }

  const play = (row: HTMLElement) => {
    const id = Number(row.dataset.inboxId)
    const origin = origins.get(id)
    if (!origin) return
    origins.delete(id)
    if (media.matches || !row.animate) return
    const rect = bubbleRect(row, '.message-bubble-surface')
    const dx = origin.rect.right - rect.right
    const dy = origin.rect.top - rect.top
    if (!dx && !dy) return
    row.animate([{ transform: `translate(${dx}px, ${dy}px)` }, { transform: 'none' }], {
      duration: MOTION.pop.duration,
      easing: FLOW_EASING.pop,
    })
  }

  return { isHandoff, play }
}

/**
 * Opens a sent turn in the draft line's place (DraftRouteHint): the user turn the send
 * appends mounts as the line's dots and holds the line's room while it opens
 * (MessageBubble's fromPill, holdRoom). A send the conversation queues appends nothing
 * (its placeholder pops in instead), and the room goes stale.
 */
export function useDraftHandoff() {
  let room: { height: number; at: number } | undefined
  let claimed: Message | undefined

  /** At the send: the room the line took, when it showed. */
  const sent = (height: number | undefined) => {
    room = height === undefined ? undefined : { height, at: performance.now() }
    claimed = undefined
  }
  /** An appended source: the send's own turn, with a bubble to open, takes the room. */
  const claim = (msg: Message) => {
    if (!room || claimed || performance.now() - room.at > FRESH_MS) return
    if (msg.role !== 'user' || msg.inboxId !== undefined || !msg.content?.trim()) return
    claimed = toRaw(msg)
  }
  const isHandoff = (msg: Message) => !!claimed && claimed === toRaw(msg)
  /** The room the claimed turn holds while it opens. */
  const roomOf = (msg: Message) => (isHandoff(msg) ? room?.height : undefined)

  return { sent, claim, isHandoff, roomOf }
}
