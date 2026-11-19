import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { BATCH_STAGGER_CAP_MS, BATCH_STAGGER_MS, staggerBatchEntrance } from './batchEntrance'

const ROW = 100

/** A scroller showing [scrollTop, scrollTop + 500) of its content, rows stacked ROW apart. */
function layout(count: number, scrollTop = 0) {
  const scroller = document.createElement('div')
  Object.defineProperty(scroller, 'scrollTop', { value: scrollTop })
  scroller.getBoundingClientRect = () => ({ top: 50 }) as DOMRect
  const rows = Array.from({ length: count }, (_, i) => {
    const el = document.createElement('div')
    el.getBoundingClientRect = () => ({ top: 50 - scrollTop + i * ROW, height: ROW }) as DOMRect
    return el
  })
  return { scroller, rows }
}
const delays = (rows: HTMLElement[]) =>
  rows.map((el) => el.style.getPropertyValue('--entry-delay') || null)
const ms = (...values: number[]) => values.map((v) => `${v}ms`)

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('staggerBatchEntrance', () => {
  it('starts the visible rows top to bottom, a small step apart', () => {
    const { scroller, rows } = layout(3)
    staggerBatchEntrance(rows, scroller, { top: 0, bottom: 500 })
    expect(delays(rows)).toEqual(ms(0, BATCH_STAGGER_MS, 2 * BATCH_STAGGER_MS))
  })

  it('caps the stagger so a long batch still lands quickly', () => {
    const { scroller, rows } = layout(8)
    staggerBatchEntrance(rows, scroller, { top: 0, bottom: 800 })
    expect(delays(rows)).toEqual(ms(0, 30, 60, 90, 120, 150, 150, 150))
    expect(BATCH_STAGGER_CAP_MS).toBe(150)
  })

  it('leaves off-screen rows undelayed; the stagger counts visible rows only', () => {
    // Content is scrolled to 250: rows 2..7 overlap [250, 750); 0..1 and 8..9 do not.
    const { scroller, rows } = layout(10, 250)
    staggerBatchEntrance(rows, scroller, { top: 250, bottom: 750 })
    expect(delays(rows)).toEqual([null, null, ...ms(0, 30, 60, 90, 120, 150), null, null])
  })

  it('clears the delay once the entrance has played, so later entrances inside start at once', () => {
    const { scroller, rows } = layout(2)
    staggerBatchEntrance(rows, scroller, { top: 0, bottom: 500 })
    vi.advanceTimersByTime(600)
    expect(delays(rows)).toEqual([null, ms(BATCH_STAGGER_MS)[0]])
    vi.advanceTimersByTime(BATCH_STAGGER_MS)
    expect(delays(rows)).toEqual([null, null])
  })

  it('does nothing for an empty batch', () => {
    const { scroller } = layout(0)
    expect(() => staggerBatchEntrance([], scroller, { top: 0, bottom: 500 })).not.toThrow()
  })
})
