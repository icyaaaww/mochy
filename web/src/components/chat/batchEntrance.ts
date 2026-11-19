import { BUBBLE_ENTRANCE_MS } from './useFlowEnterMotion'

// Rows entering together (docs/design/stream-display-sequencing.md), a replay's batch
// or live rows revealed at once, play their bubbles' own entrance; the ones on screen
// start top to bottom, a little apart. Off-screen rows start at once, so the entrance
// takes the same short time however many rows it holds.
export const BATCH_STAGGER_MS = 30
export const BATCH_STAGGER_CAP_MS = 150

/**
 * Delays the entrance of the rows that intersect `band` (scroll-content
 * coordinates) through `--entry-delay`, which the entrance classes read.
 */
export function staggerBatchEntrance(
  rows: readonly HTMLElement[],
  scroller: HTMLElement,
  band: { top: number; bottom: number }
): void {
  const origin = scroller.getBoundingClientRect().top - scroller.scrollTop
  // Measure every row before writing any delay: one layout, not one per row.
  const visible = rows.filter((el) => {
    const rect = el.getBoundingClientRect()
    const top = rect.top - origin
    return top + rect.height > band.top && top < band.bottom
  })
  visible.forEach((el, slot) => {
    const delay = Math.min(slot * BATCH_STAGGER_MS, BATCH_STAGGER_CAP_MS)
    el.style.setProperty('--entry-delay', `${delay}ms`)
    // Cleared once played, so nothing entering inside the row later waits.
    setTimeout(() => el.style.removeProperty('--entry-delay'), delay + BUBBLE_ENTRANCE_MS)
  })
}
