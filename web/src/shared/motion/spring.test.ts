// @vitest-environment node
import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it, vi } from 'vitest'
import { springDuration, springEasing, springProgress, springVelocity } from './spring'
import { FLOW_EASING, MOTION, SPRINGS, motionCssFile } from './tokens'

const FRAME = 1000 / 60
const frames = (spring: { response: number; damping: number }, v0 = 0) => {
  const out: number[] = []
  for (let t = 0; t <= springDuration(spring, v0) + FRAME; t += FRAME)
    out.push(springProgress(spring, t, v0))
  return out
}
const steps = (xs: number[]) => xs.slice(1).map((x, i) => x - xs[i]!)

// Evaluates a CSS linear() easing at progress x (stops given as "y x%").
function evalLinear(easing: string, x: number) {
  const stops = easing
    .slice('linear('.length, -1)
    .split(',')
    .map((s, i, all) => {
      const [y, at] = s.trim().split(' ')
      return [at ? parseFloat(at) / 100 : i === 0 ? 0 : i === all.length - 1 ? 1 : NaN, +y!]
    })
  for (let i = 1; i < stops.length; i++) {
    const [x0, y0] = stops[i - 1]!
    const [x1, y1] = stops[i]!
    if (x <= x1!) return y0! + ((y1! - y0!) * (x - x0!)) / (x1! - x0!)
  }
  return 1
}

describe('spring: the curve itself', () => {
  it('starts at 0 from rest and ends at 1 at rest', () => {
    for (const spring of Object.values(SPRINGS)) {
      expect(springProgress(spring, 0)).toBeCloseTo(0, 10)
      expect(springVelocity(spring, 0)).toBeCloseTo(0, 10)
      const end = springDuration(spring)
      expect(Math.abs(springProgress(spring, end) - 1)).toBeLessThan(0.001)
    }
  })

  it('a given start velocity is the velocity at t = 0', () => {
    expect(springVelocity(SPRINGS.layout, 0, 0.004)).toBeCloseTo(0.004, 10)
    expect(springVelocity(SPRINGS.pop, 0, -0.002)).toBeCloseTo(-0.002, 10)
  })

  it('velocity is the slope of progress', () => {
    for (const spring of Object.values(SPRINGS))
      for (const t of [5, 40, 120, 250]) {
        const slope = (springProgress(spring, t + 0.01) - springProgress(spring, t - 0.01)) / 0.02
        expect(springVelocity(spring, t)).toBeCloseTo(slope, 6)
      }
  })
})

describe('JS springs: what each one promises', () => {
  it('nothing jumps in: the first frame moves under a sixth of the way (bubble entrance)', () => {
    expect(springProgress(SPRINGS.pop, FRAME)).toBeLessThan(1 / 6)
    expect(springProgress(SPRINGS.layout, FRAME)).toBeLessThan(1 / 6)
  })

  it('pop and layout move almost together: a bubble and its row read as one gesture', () => {
    for (const n of [1, 2, 3, 4, 6])
      expect(
        Math.abs(springProgress(SPRINGS.pop, n * FRAME) - springProgress(SPRINGS.layout, n * FRAME))
      ).toBeLessThan(0.08)
  })

  it('nothing stops and starts again: speed rises once, then only falls', () => {
    // The stitched curve this replaces came to rest at its overshoot, then moved back
    // faster than it had arrived. A spring slows into its turn and eases out of it.
    for (const spring of Object.values(SPRINGS)) {
      const speed = steps(frames(spring)).map(Math.abs)
      const peakAt = speed.indexOf(Math.max(...speed))
      for (let i = 1; i <= peakAt; i++) expect(speed[i]!).toBeGreaterThanOrEqual(speed[i - 1]!)
      // After the main stroke, any later motion stays a small fraction of it.
      const turn = steps(frames(spring)).findIndex((x) => x < 0)
      const end = turn < 0 ? speed.length : turn
      for (let i = peakAt + 1; i < end; i++) expect(speed[i]!).toBeLessThanOrEqual(speed[i - 1]!)
      for (const x of speed.slice(end)) expect(x).toBeLessThan(speed[peakAt]! * 0.05)
    }
  })

  it('pop overshoots once, about 2% of its travel; the swing back is gentler than the approach', () => {
    const xs = frames(SPRINGS.pop)
    const peak = Math.max(...xs)
    expect(peak - 1).toBeGreaterThan(0.012)
    expect(peak - 1).toBeLessThan(0.03)
    // Never a visible second swing below rest.
    expect(Math.min(...xs.slice(xs.indexOf(peak)))).toBeGreaterThan(1 - 0.002)
    // The swing back carries on from the arrival, much gentler than the approach a
    // little before the turn. The stitched curve this replaces stopped at its peak and
    // came back at 0.68 of that approach: a twitch at full speed.
    const d = steps(xs)
    const turn = d.findIndex((x) => x < 0)
    const approach = Math.abs(d[turn - 6]!)
    const back = Math.max(...d.slice(turn).map(Math.abs))
    expect(back / approach).toBeLessThan(0.2)
  })

  it('layout and fade never overshoot: nothing around them bounces', () => {
    for (const spring of [SPRINGS.layout, SPRINGS.fade])
      expect(Math.max(...frames(spring))).toBeLessThanOrEqual(1 + 1e-9)
  })

  it('a bubble entrance is done well inside the row’s entrance window (600ms)', () => {
    expect(MOTION.pop.duration).toBeLessThan(450)
    expect(MOTION.layout.duration).toBeLessThan(450)
    expect(MOTION.fade.duration).toBeLessThan(MOTION.pop.duration)
  })
})

describe('springEasing: the curve as CSS linear()', () => {
  it('follows the spring within 0.003 everywhere', () => {
    for (const spring of Object.values(SPRINGS)) {
      const duration = springDuration(spring)
      const easing = springEasing(spring, duration)
      for (let t = 0; t <= duration; t += 3)
        expect(Math.abs(evalLinear(easing, t / duration) - springProgress(spring, t))).toBeLessThan(
          0.003
        )
    }
  })

  it('with a start velocity, follows that spring too', () => {
    const v0 = 0.006
    const duration = springDuration(SPRINGS.layout, v0)
    const easing = springEasing(SPRINGS.layout, duration, v0)
    for (let t = 0; t <= duration; t += 3)
      expect(
        Math.abs(evalLinear(easing, t / duration) - springProgress(SPRINGS.layout, t, v0))
      ).toBeLessThan(0.003)
  })

  it('stays compact: a few dozen stops, ending exactly at 1', () => {
    for (const spring of Object.values(SPRINGS)) {
      const easing = springEasing(spring, springDuration(spring))
      expect(easing.split(',').length).toBeLessThan(40)
      expect(easing.endsWith(', 1)')).toBe(true)
    }
  })
})

// CSS cubic-bezier uses x(t) as time, so invert x before evaluating y.
function evalCubic(easing: string, x: number) {
  const [x1, y1, x2, y2] = easing.slice('cubic-bezier('.length, -1).split(',').map(Number)
  const at = (t: number, p1: number, p2: number) =>
    3 * (1 - t) ** 2 * t * p1 + 3 * (1 - t) * t ** 2 * p2 + t ** 3
  let lo = 0
  let hi = 1
  for (let i = 0; i < 40; i++) {
    const t = (lo + hi) / 2
    if (at(t, x1!, x2!) < x) lo = t
    else hi = t
  }
  return at((lo + hi) / 2, y1!, y2!)
}

describe('CSS/WAAPI fitted motion', () => {
  it('keeps the original duration and stays within 2.7% of the sampled spring', () => {
    for (const { spring, duration, easing } of Object.values(MOTION)) {
      expect(duration).toBe(springDuration(spring))
      expect(easing).toMatch(/^cubic-bezier\(/)
      const original = springEasing(spring, duration)
      for (let i = 0; i <= 2000; i++) {
        const x = i / 2000
        expect(Math.abs(evalCubic(easing, x) - evalLinear(original, x))).toBeLessThan(0.027)
      }
    }
  })

  it('retains a small pop overshoot and monotonic layout, fade and stream', () => {
    for (const name of Object.keys(MOTION) as (keyof typeof MOTION)[]) {
      const xs = Array.from({ length: 2001 }, (_, i) => evalCubic(MOTION[name].easing, i / 2000))
      expect(xs[0]).toBeCloseTo(0, 10)
      expect(xs[xs.length - 1]).toBeCloseTo(1, 10)
      if (name === 'pop') {
        expect(Math.max(...xs)).toBeGreaterThan(1.012)
        expect(Math.max(...xs)).toBeLessThan(1.03)
      } else {
        for (const step of steps(xs)) expect(step).toBeGreaterThanOrEqual(0)
      }
    }
  })
})

describe('flow motion: visuals stay with the JS row height', () => {
  it('retains the baseline sampled springs for transform and opacity', () => {
    for (const name of ['pop', 'layout', 'fade'] as const) {
      expect(FLOW_EASING[name]).toBe(springEasing(SPRINGS[name], MOTION[name].duration))
      expect(motionCssFile()).toContain(`--motion-flow-${name}: ${FLOW_EASING[name]};`)
    }
  })

  it('retains the old fallback only for coupled flow on browsers without linear()', async () => {
    vi.stubGlobal('CSS', { supports: () => false })
    vi.resetModules()
    try {
      const {
        FLOW_EASING: flow,
        MOTION: independent,
        motionCssFile: css,
      } = await import('./tokens')
      expect(flow).toEqual({
        pop: 'cubic-bezier(0.3, 1.18, 0.5, 1)',
        layout: 'cubic-bezier(0.3, 0.75, 0.35, 1)',
        fade: 'cubic-bezier(0.25, 0.8, 0.35, 1)',
      })
      for (const name of ['pop', 'layout', 'fade'] as const) {
        expect(css()).toContain(`--motion-flow-${name}: ${flow[name]};`)
        expect(independent[name].easing).toBe(MOTION[name].easing)
      }
    } finally {
      vi.unstubAllGlobals()
      vi.resetModules()
    }
  })
})

describe('motion.css: the stylesheet the CSS animations read', () => {
  it('is the checked-in file, generated from these tokens', () => {
    const file = new URL('../../assets/styles/tokens/motion.css', import.meta.url)
    expect(readFileSync(fileURLToPath(file), 'utf8')).toBe(motionCssFile())
  })

  it('uses the same easing and duration as WAAPI for every token', () => {
    const css = motionCssFile()
    for (const name of Object.keys(SPRINGS)) {
      expect(css).toContain(`--motion-${name}: ${MOTION[name as 'pop'].easing};`)
      expect(css).toContain(`--motion-${name}-duration: ${MOTION[name as 'pop'].duration}ms;`)
    }
  })
})
