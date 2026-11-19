import { describe, expect, it } from 'vitest'
import { COMPACT_CYCLE_MS, COMPACT_MOTION, PRESS, visibleAt } from './compactSymbolMotion'

// Rest gaps: arrow tip to last line 3.5, between lines 3; strokes are 1.5 wide.
const STROKE = 1.5
const PRESS_END = 1440
const times = Array.from({ length: PRESS_END / 4 }, (_, i) => i * 4)

describe('compact symbol press', () => {
  it('the arrow leads and the lines give way in order, so every gap narrows before the merge', () => {
    for (const t of times) {
      expect(PRESS.arrow(t)).toBeGreaterThanOrEqual(PRESS.bottom(t) - 1e-9)
      expect(PRESS.bottom(t)).toBeGreaterThanOrEqual(PRESS.middle(t) - 1e-9)
    }
    // Compressed but not yet merging: all three gaps visibly smaller, every line still solid.
    const t = 840
    expect(3.5 - (PRESS.arrow(t) - PRESS.bottom(t))).toBeLessThan(2.6)
    expect(3 - (PRESS.bottom(t) - PRESS.middle(t))).toBeLessThan(2.2)
    expect(3 - PRESS.middle(t)).toBeLessThan(2.3)
    expect(visibleAt(3 - (PRESS.bottom(t) - PRESS.middle(t)))).toBeGreaterThan(0.9)
  })

  it('a visible line never touches the one above or the arrow', () => {
    for (const t of times) {
      const [a, b, m] = [PRESS.arrow(t), PRESS.bottom(t), PRESS.middle(t)]
      const lineGaps: [number, number][] = [
        [3 - m, visibleAt(3 - m)],
        [3 - (b - m), visibleAt(3 - (b - m))],
      ]
      for (const [gap, opacity] of lineGaps)
        if (opacity > 0) expect(gap).toBeGreaterThan(STROKE - 0.3)
      // The arrow keeps a gap to the last line (its tip is 3.5 below it at rest).
      if (visibleAt(3 - (b - m)) > 0) expect(3.5 - (a - b)).toBeGreaterThan(STROKE)
    }
  })

  it('slows under the strain without stopping, with no sudden jumps in speed', () => {
    const speed = (t: number) => (PRESS.arrow(t + 4) - PRESS.arrow(t)) / 4
    const during = times.filter((t) => t > 400 && t < 1200)
    for (const t of during) {
      expect(speed(t)).toBeGreaterThan(0)
      expect(Math.abs(speed(t + 4) - speed(t))).toBeLessThan(0.002)
    }
    const strained = Math.min(...times.filter((t) => t > 700 && t < 900).map(speed))
    const peak = Math.max(...times.filter((t) => t < 700).map(speed))
    expect(strained).toBeLessThan(peak * 0.6)
  })

  it('keeps the short last line short while it moves; only the scroll-down shortens it', () => {
    const bottom = COMPACT_MOTION.bottom
    const pressing = bottom.filter((k) => (k.offset as number) * COMPACT_CYCLE_MS < PRESS_END)
    expect(pressing.length).toBeGreaterThan(0)
    for (const k of pressing) expect(k.strokeDashoffset).toBe(0.3)
    expect(bottom.at(-1)).toMatchObject({ offset: 1, strokeDashoffset: 0.3, opacity: 1 })
  })

  it('every track loops seamlessly with ordered keyframes', () => {
    for (const frames of Object.values(COMPACT_MOTION)) {
      const offsets = frames.map((k) => k.offset as number)
      expect(offsets[0]).toBe(0)
      expect(offsets.at(-1)).toBe(1)
      offsets.slice(1).forEach((o, i) => expect(o).toBeGreaterThanOrEqual(offsets[i]!))
      const { offset: _a, easing: _b, ...first } = frames[0]!
      const { offset: _c, easing: _d, ...last } = frames.at(-1)!
      expect(last).toEqual(expect.objectContaining(first))
    }
  })
})
