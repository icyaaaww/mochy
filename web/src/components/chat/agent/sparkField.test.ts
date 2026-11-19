import { describe, expect, it } from 'vitest'
import {
  launch,
  maxSparks,
  newSparks,
  shine,
  sparksAt,
  speedAt,
  step,
  type Spark,
} from './sparkField'

// A seeded generator, so a run is the same every time.
function seeded(seed = 7) {
  let s = seed
  return () => {
    s = (s * 16807) % 2147483647
    return (s - 1) / 2147483646
  }
}

const dt = 1 / 120

/**
 * Flies spark 0 from the thumb until it is sent again, the thumb's place and centre following
 * `at(t)`. Returns it as sent, where its last step took it, and where it was before that.
 */
function flyOnce(at: (t: number) => { place: number; origin: number }) {
  const sparks = newSparks()
  const rand = seeded()
  launch(sparks[0]!, at(0).origin, 28, rand)
  const first = { ...sparks[0]! }
  let t = 0
  let seen = sparks[0]!.x
  for (;;) {
    t += dt
    const { place, origin } = at(t)
    const reached = sparks[0]!.x - speedAt(place) * sparks[0]!.pace * dt
    step(sparks, dt, origin, 28, place, rand)
    // Sent again: back under the thumb, to the right of where it flew to.
    if (sparks[0]!.x > seen) return { first, reached, seen }
    seen = sparks[0]!.x
    if (t > 60) throw new Error('never left')
  }
}

describe('sparkField', () => {
  it.each([
    [0, 14],
    [0.4, 100],
    [1, 214],
  ])(
    'at place %d a spark flies until it is just out of sight, then leaves the thumb again',
    (place, origin) => {
      const { first, reached, seen } = flyOnce(() => ({ place, origin }))
      // Sent again only once its whole dot is past the left end, and no step later.
      expect(reached + first.size / 2).toBeLessThan(0)
      expect(seen + first.size / 2).toBeGreaterThanOrEqual(0)
    }
  )

  it('every run ends just out of sight even when the thumb moves under it', () => {
    const jumps = [
      (t: number) => (t < 0.3 ? { place: 1, origin: 214 } : { place: 0.2, origin: 54 }),
      (t: number) => (t < 0.3 ? { place: 0.2, origin: 54 } : { place: 1, origin: 214 }),
    ]
    for (const at of jumps) {
      const { first, reached, seen } = flyOnce(at)
      expect(reached + first.size / 2).toBeLessThan(0)
      expect(seen + first.size / 2).toBeGreaterThanOrEqual(0)
    }
  })

  it('a spark sent again leaves from where the thumb is now', () => {
    const sparks = newSparks()
    const rand = seeded()
    launch(sparks[0]!, 200, 28, rand)
    sparks[0]!.x = -10
    step(sparks, dt, 80, 28, 0.3, rand)
    expect(sparks[0]).toMatchObject({ live: true, x: 80, age: 0 })
  })

  it('how fast they fly goes by the place alone: the same place, the same speed, faster further', () => {
    const travel = (place: number) => {
      const sparks = newSparks()
      const rand = seeded(11)
      step(sparks, 0, 200, 28, place, rand)
      const before = sparks.map((s) => s.x)
      step(sparks, 0.01, 200, 28, place, rand)
      // Per spark, the distance over its own pace: the place's speed.
      return (
        sparks
          // Clear of the left end, so none is sent again within the step.
          .map((s, i) => (before[i]! > 10 ? (before[i]! - s.x) / 0.01 / s.pace : NaN))
          .filter(Number.isFinite)
      )
    }
    for (const place of [0, 0.5, 1]) {
      for (const v of travel(place)) expect(v).toBeCloseTo(speedAt(place), 6)
    }
    expect(speedAt(0)).toBeLessThan(speedAt(0.5))
    expect(speedAt(0.5)).toBeLessThan(speedAt(1))
    // Past the ends it is the end's.
    expect(speedAt(1.03)).toBe(speedAt(1))
    expect(speedAt(-0.02)).toBe(speedAt(0))
  })

  it('how many fly goes by the place alone: more further right, the most at the right end', () => {
    const counts = [0, 0.2, 0.25, 1 / 3, 0.5, 2 / 3, 0.75, 0.8, 1].map(sparksAt)
    counts.slice(1).forEach((n, i) => expect(n).toBeGreaterThanOrEqual(counts[i]!))
    expect(counts[0]).toBeGreaterThan(0)
    expect(sparksAt(1)).toBe(maxSparks)
    expect(sparksAt(1.03)).toBe(maxSparks)

    const sparks = newSparks()
    const rand = seeded()
    step(sparks, 0, 100, 28, 0.5, rand)
    expect(sparks.filter((s) => s.live)).toHaveLength(sparksAt(0.5))
    // Further left: the extra sparks finish their run and rest.
    for (let i = 0; i < 120 * 10; i++) step(sparks, dt, 30, 28, 0, rand)
    expect(sparks.filter((s) => s.live)).toHaveLength(sparksAt(0))
    // Off: every one lands and rests.
    for (let i = 0; i < 120 * 10; i++) step(sparks, dt, 30, 28, null, rand)
    expect(sparks.some((s) => s.live)).toBe(false)
  })

  it('a thicker trail joins along its length, never bunched at the thumb', () => {
    const sparks = newSparks()
    const rand = seeded()
    step(sparks, 0, 40, 28, 0, rand)
    // The thumb goes right: the sparks whose turn has come appear all along behind it.
    step(sparks, dt, 214, 28, 1, rand)
    const joined = sparks.slice(sparksAt(0))
    expect(joined.every((s) => s.live)).toBe(true)
    const near = joined.filter((s) => s.x > 214 - 10).length
    expect(near).toBeLessThan(joined.length / 3)
    for (const s of joined) {
      expect(s.x).toBeGreaterThanOrEqual(0)
      expect(s.x).toBeLessThanOrEqual(214)
    }
  })

  it('sparks differ in pace, size and height, inside the track', () => {
    const sparks = newSparks()
    step(sparks, 0, 200, 28, 1, seeded())
    const distinct = (pick: (s: Spark) => number) => new Set(sparks.map(pick)).size
    expect(distinct((s) => s.pace)).toBe(maxSparks)
    expect(distinct((s) => s.size)).toBe(maxSparks)
    for (const s of sparks) {
      expect(s.pace).toBeGreaterThanOrEqual(0.6)
      expect(s.pace).toBeLessThanOrEqual(1.4)
      expect(s.size).toBeGreaterThanOrEqual(1.4)
      expect(s.size).toBeLessThanOrEqual(3)
      expect(s.y).toBeGreaterThanOrEqual(5)
      expect(s.y).toBeLessThanOrEqual(23)
    }
  })

  it('fades in over its first moment, out from under the thumb', () => {
    const spark: Spark = { live: true, age: 0, x: 100, y: 0, pace: 1, size: 2, alpha: 0.8 }
    expect(shine(spark)).toBe(0)
    spark.age = 0.075
    expect(shine(spark)).toBeCloseTo(0.4)
    spark.age = 1
    expect(shine(spark)).toBeCloseTo(0.8)
  })
})
